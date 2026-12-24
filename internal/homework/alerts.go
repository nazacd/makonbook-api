package homework

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/push"
)

// The parent alerts (spec 43.4). When a support teacher finishes a check,
// the parents of each student marked not done are told, once per check (a
// group's lesson day): an SMS to each of the student's valid Uzbek parents'
// numbers, a message from the parents' bot to each chat linked with one of
// those numbers, and the app's notice to the phones that hold the child's
// code. Each is a row of homework_alerts (the admin panel's log); the worker
// sends the SMS and the bot's messages, each tried alertTries times, and a
// sent one is never sent again.

// Alert channels and statuses.
const (
	ChannelSMS      = "sms"
	ChannelTelegram = "telegram"
	ChannelApp      = "app"

	AlertPending = "pending"
	AlertSent    = "sent"
	AlertFailed  = "failed"
	AlertSkipped = "skipped"
)

// alertParents writes the alerts of a check being finished, in its transaction.
func (s *Service) alertParents(ctx context.Context, tx pgx.Tx, c homeworkdb.HomeworkCheck) error {
	q := homeworkdb.New(tx)
	g, err := q.GetCheck(ctx, c.ID)
	if err != nil {
		return err
	}
	marks, err := q.CheckMarks(ctx, []pgtype.UUID{c.ID})
	if err != nil {
		return err
	}
	now := s.now()
	add := func(student int32, channel, target, status, why string) error {
		p := homeworkdb.InsertAlertParams{CheckID: c.ID, StudentClientID: student, Channel: channel, Target: target, Status: status, Error: why}
		if status == AlertSent {
			p.SentAt = ts(now)
		}
		return q.InsertAlert(ctx, p)
	}
	for _, m := range marks {
		if m.Done {
			continue
		}
		phones, err := q.ParentPhones(ctx, m.StudentClientID)
		if err != nil {
			return err
		}
		if s.channels.SMS {
			if len(phones) == 0 {
				if err := add(m.StudentClientID, ChannelSMS, "", AlertSkipped, "no parent's number in HolliHop"); err != nil {
					return err
				}
			}
			for _, p := range phones {
				status, why := AlertPending, ""
				if !strings.HasPrefix(p, "+998") {
					status, why = AlertSkipped, "not an Uzbek number: no SMS"
				}
				if err := add(m.StudentClientID, ChannelSMS, p, status, why); err != nil {
					return err
				}
			}
		}
		if s.channels.Telegram && len(phones) > 0 {
			chats, err := q.LinkedChats(ctx, phones)
			if err != nil {
				return err
			}
			for _, chat := range chats {
				if err := add(m.StudentClientID, ChannelTelegram, strconv.FormatInt(chat, 10), AlertPending, ""); err != nil {
					return err
				}
			}
		}
		wrote, err := push.TellParents(ctx, tx, now, m.StudentClientID, push.Notice{Kind: "homework", Link: "/parent/homework",
			Dedup: "homework:" + uuidString(c.ID) + ":" + strconv.Itoa(int(m.StudentClientID))},
			func(child string) (uz, ru, en push.Text) {
				ut, ub, rt, rb, et, eb := AppTexts(child, g.GroupName, c.Day.Time)
				return push.Text{Title: ut, Body: ub}, push.Text{Title: rt, Body: rb}, push.Text{Title: et, Body: eb}
			})
		if err != nil {
			return err
		}
		status, why := AlertSent, ""
		if !wrote {
			status, why = AlertSkipped, "no phone holds the child's parent code"
		}
		if err := add(m.StudentClientID, ChannelApp, "app", status, why); err != nil {
			return err
		}
	}
	return nil
}

// Deliver sends the alerts due now (the worker, every half minute): an SMS
// through the gateway, a message through the parents' bot. A failure is
// tried again a minute, then five minutes later; after alertTries it stays
// failed. A chat that blocked the bot is unlinked. It returns how many were
// sent.
func (s *Service) Deliver(ctx context.Context) (int, error) {
	q := homeworkdb.New(s.pool)
	now := s.now()
	rows, err := q.ClaimAlerts(ctx, homeworkdb.ClaimAlertsParams{Lease: ts(now.Add(leaseFor)), Now: ts(now), Lim: 50})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, a := range rows {
		retryIn, err := s.send(ctx, a)
		if err == nil {
			if err := q.AlertSent(ctx, a.ID); err != nil {
				return sent, err
			}
			sent++
			continue
		}
		s.log.Warn("homework: an alert wasn't sent", "alert", a.ID, "channel", a.Channel, "try", a.Tries, "err", err)
		why := clip(err.Error(), 300)
		if retryIn < 0 || int(a.Tries) >= alertTries {
			if err := q.AlertFailed(ctx, homeworkdb.AlertFailedParams{ID: a.ID, Error: why}); err != nil {
				return sent, err
			}
			continue
		}
		if retryIn == 0 {
			retryIn = time.Minute
			if a.Tries > 1 {
				retryIn = 5 * time.Minute
			}
		}
		if err := q.AlertRetry(ctx, homeworkdb.AlertRetryParams{ID: a.ID, Error: why, NextAt: ts(now.Add(retryIn))}); err != nil {
			return sent, err
		}
	}
	return sent, nil
}

// errNoRetry: not worth another try (retryIn < 0).
var errNoRetry = errors.New("not sent")

// send sends one alert; retryIn says when to try again (0: the usual wait,
// negative: never).
func (s *Service) send(ctx context.Context, a homeworkdb.ClaimAlertsRow) (time.Duration, error) {
	day := a.Day.Time
	switch a.Channel {
	case ChannelSMS:
		if s.sms == nil {
			return -1, fmt.Errorf("%w: SMS isn't set up on the worker (SMS_PROVIDER)", errNoRetry)
		}
		m := sms.Message{Text: SMSText(s.smsLang, a.FirstName, a.GroupName, day), ID: fmt.Sprintf("hw%018d", a.ID)}
		if s.smsTemplate != "" {
			m.Template, m.Vars = s.smsTemplate, SMSVars(s.smsLang, a.FirstName, a.GroupName, day)
		}
		return 0, s.sms.Send(ctx, a.Target, m)
	case ChannelTelegram:
		if s.tg == nil {
			return -1, fmt.Errorf("%w: the parents' bot isn't set up on the worker (TELEGRAM_PARENTS_TOKEN)", errNoRetry)
		}
		chat, err := strconv.ParseInt(a.Target, 10, 64)
		if err != nil {
			return -1, fmt.Errorf("%w: not a chat", errNoRetry)
		}
		_, err = s.tg.SendMessage(ctx, chat, TelegramText(a.Lang, a.FirstName, a.GroupName, day), 0, nil)
		var te *telegram.Error
		if errors.As(err, &te) {
			switch {
			case te.Code == 403 || (te.Code == 400 && strings.Contains(te.Description, "chat not found")):
				// The parent blocked the bot (or the chat is gone): unlinked.
				if uerr := homeworkdb.New(s.pool).UnlinkChat(ctx, chat); uerr != nil {
					return 0, uerr
				}
				return -1, fmt.Errorf("%w: the chat blocked the bot: unlinked (%s)", errNoRetry, te.Description)
			case te.RetryAfter > 0:
				return te.RetryAfter, err
			}
		}
		return 0, err
	}
	return -1, fmt.Errorf("%w: channel %s", errNoRetry, a.Channel)
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Loop plans the day's checks (and closes old ones) every two minutes and
// sends the alerts due every every, until ctx ends.
func (s *Service) Loop(ctx context.Context, every time.Duration) {
	var planned time.Time
	for {
		if s.now().Sub(planned) >= 2*time.Minute {
			if err := s.Plan(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("homework: plan the checks", "err", err)
			}
			planned = s.now()
		}
		if n, err := s.Deliver(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("homework: send the alerts", "err", err)
		} else if n > 0 {
			s.log.Info("homework: alerts sent", "alerts", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// The admin panel's log -----------------------------------------------------------

// AlertView is an alert in the panel's log. A number shows its last digits
// only.
type AlertView struct {
	ID       int64      `json:"id"`
	CheckID  string     `json:"check_id"`
	Day      string     `json:"day"`
	Group    Group      `json:"group"`
	Student  Person     `json:"student"`
	Channel  string     `json:"channel"` // sms, telegram, app
	Target   string     `json:"target"`  // "+998 •• ••• •• 67", "chat", "app", ""
	Status   string     `json:"status"`  // pending, sent, failed, skipped
	Tries    int        `json:"tries"`
	Error    string     `json:"error"`
	Created  time.Time  `json:"created_at"`
	SentAt   *time.Time `json:"sent_at"`
	OfficeID int32      `json:"office_id"`
}

// masked shows a number's last two digits.
func masked(phone string) string {
	if len(phone) < 4 {
		return ""
	}
	return phone[:4] + " •• ••• •• " + phone[len(phone)-2:]
}

// Alerts is the log of a day's alerts (the checks' day) of the admin's
// branches.
func (s *Service) Alerts(ctx context.Context, sc scope.Offices, day time.Time, office *int32) ([]AlertView, error) {
	if day.IsZero() {
		day = s.today()
	}
	p := homeworkdb.AdminAlertsParams{Day: date(day), AllOffices: sc.All, OfficeIds: sc.List()}
	if office != nil {
		p.OfficeID = pgtype.Int4{Int32: *office, Valid: true}
	}
	rows, err := homeworkdb.New(s.pool).AdminAlerts(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]AlertView, 0, len(rows))
	for _, r := range rows {
		target := r.Target
		switch r.Channel {
		case ChannelSMS:
			target = masked(r.Target)
		case ChannelTelegram:
			target = "chat"
		}
		out = append(out, AlertView{ID: r.ID, CheckID: uuidString(r.CheckID), Day: dayString(r.Day), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Student: Person{r.StudentClientID, name(r.FirstName, r.LastName)}, Channel: r.Channel, Target: target, Status: r.Status,
			Tries: int(r.Tries), Error: r.Error, Created: r.CreatedAt.Time, SentAt: timep(r.SentAt), OfficeID: r.OfficeID})
	}
	return out, nil
}
