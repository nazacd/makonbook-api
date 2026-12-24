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
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/delivery"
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
// code. A student in two groups with a lesson the same day (Math and
// English) has two checks, so their parents may get two alerts. Each is a
// row of homework_alerts (the admin panel's log); the worker sends the SMS
// and the bot's messages in the sending hours (SendFrom to SendUntil),
// within AlertLife of the check. Only a clear refusal is tried again
// (alertTries); when it isn't clear whether a message went, the alert is
// "unknown" and never sent again: better one too few than two.

// Alert channels and statuses.
const (
	ChannelSMS      = "sms"
	ChannelTelegram = "telegram"
	ChannelApp      = "app"

	AlertPending = "pending"
	AlertSending = "sending" // a worker has it now
	AlertSent    = "sent"
	AlertFailed  = "failed"  // refused each time
	AlertSkipped = "skipped" // not to be sent (error says why)
	AlertUnknown = "unknown" // it may have arrived: not sent again
)

// alertParents writes the alerts of a check being finished, in its
// transaction, for the marks of the students on the list (roster).
func (s *Service) alertParents(ctx context.Context, tx pgx.Tx, c homeworkdb.HomeworkCheck,
	roster []homeworkdb.RosterOnRow, marks []homeworkdb.CheckMarksRow) error {
	q := homeworkdb.New(tx)
	g, err := q.GetCheck(ctx, c.ID)
	if err != nil {
		return err
	}
	on := map[int32]bool{}
	for _, r := range roster {
		on[r.ClientID] = true
	}
	now := s.now()
	due := ts(s.sendAt(now))
	add := func(student int32, channel, target, status, why string) error {
		p := homeworkdb.InsertAlertParams{CheckID: c.ID, StudentClientID: student, Channel: channel, Target: target, Status: status, Error: why, NextAt: due}
		if status == AlertSent {
			p.SentAt = ts(now)
		}
		return q.InsertAlert(ctx, p)
	}
	for _, m := range marks {
		if m.Done || !on[m.StudentClientID] {
			continue
		}
		numbers, err := q.ParentPhones(ctx, m.StudentClientID)
		if err != nil {
			return err
		}
		if s.channels.SMS {
			if len(numbers) == 0 {
				if err := add(m.StudentClientID, ChannelSMS, "", AlertSkipped, "no parent's number in HolliHop"); err != nil {
					return err
				}
			}
			for _, p := range numbers {
				status, why := AlertPending, ""
				switch {
				case p.Students > people.ParentPhoneMax:
					status, why = AlertSkipped, fmt.Sprintf("the number is on %d students: not a parent's", p.Students)
				case !strings.HasPrefix(p.Phone, "+998"):
					status, why = AlertSkipped, "not an Uzbek number: no SMS"
				}
				if err := add(m.StudentClientID, ChannelSMS, p.Phone, status, why); err != nil {
					return err
				}
			}
		}
		var phones []string
		for _, p := range numbers {
			if p.Students <= people.ParentPhoneMax {
				phones = append(phones, p.Phone)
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

// Deliver sends the alerts due now (the worker, every half minute), one at a
// time, only in the sending hours: an SMS through the gateway, a message
// through the parents' bot. Alerts too old are skipped, and so is one whose
// number is no longer the student's or whose chat is no longer linked. A
// clear refusal (delivery.IsNotSent) is tried again a minute, then five
// minutes later; after alertTries it stays failed. Any other error leaves
// open whether the message went: unknown, never tried again. Stopping ctx
// stops before the next alert, never in the middle of one. It returns how
// many were sent.
func (s *Service) Deliver(ctx context.Context) (int, error) {
	q := homeworkdb.New(s.pool)
	now := s.now()
	if n, err := q.LoseAlerts(ctx, ts(now)); err != nil {
		return 0, err
	} else if n > 0 {
		s.log.Warn("homework: alerts whose sending was cut off: not sent again", "alerts", n)
	}
	if _, err := q.ExpireAlerts(ctx, homeworkdb.ExpireAlertsParams{Error: "too late: the check was finished more than a day ago", FinishedBefore: ts(now.Add(-AlertLife))}); err != nil {
		return 0, err
	}
	sent := 0
	for range 50 {
		now = s.now()
		if ctx.Err() != nil || !s.sendAt(now).Equal(now) {
			return sent, nil
		}
		ok, more, err := s.deliverNext(context.WithoutCancel(ctx), q, now)
		if ok {
			sent++
		}
		if err != nil || !more {
			return sent, err
		}
	}
	return sent, nil
}

// deliverNext claims the next alert due, sends it and records how it ended.
// Its ctx is never cancelled (each part has its own time limit). more is
// false when nothing is due.
func (s *Service) deliverNext(ctx context.Context, q *homeworkdb.Queries, now time.Time) (sent, more bool, err error) {
	dbctx, cancel := context.WithTimeout(ctx, sendFor)
	defer cancel()
	a, err := q.ClaimAlert(dbctx, homeworkdb.ClaimAlertParams{Lease: ts(now.Add(leaseFor)), Now: ts(now), MaxStudents: people.ParentPhoneMax})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	var retryIn time.Duration
	if !a.Still {
		err = errGone
	} else {
		sctx, cancel := context.WithTimeout(ctx, sendFor)
		retryIn, err = s.send(sctx, a)
		cancel()
	}
	rctx, cancelRecord := context.WithTimeout(ctx, sendFor)
	defer cancelRecord()
	if err == nil {
		return true, true, q.AlertSent(rctx, homeworkdb.AlertSentParams{ID: a.ID, Now: ts(s.now())})
	}
	why := clip(err.Error(), 300)
	end := func(status string) error {
		return q.AlertEnded(rctx, homeworkdb.AlertEndedParams{ID: a.ID, Status: status, Error: why})
	}
	if errors.Is(err, errGone) {
		return false, true, end(AlertSkipped)
	}
	s.log.Warn("homework: an alert wasn't sent", "alert", a.ID, "channel", a.Channel, "try", a.Tries, "err", err)
	switch {
	case !delivery.IsNotSent(err):
		why = clip("it may have arrived, so it isn't sent again: "+err.Error(), 300)
		return false, true, end(AlertUnknown)
	case retryIn < 0 || int(a.Tries) >= alertTries:
		return false, true, end(AlertFailed)
	}
	if retryIn == 0 {
		retryIn = time.Minute
		if a.Tries > 1 {
			retryIn = 5 * time.Minute
		}
	}
	return false, true, q.AlertRetry(rctx, homeworkdb.AlertRetryParams{ID: a.ID, Error: why, NextAt: ts(s.sendAt(s.now().Add(retryIn)))})
}

// errGone: nobody to send to any more.
var errGone = errors.New("the number is no longer the student's parent's, or the chat is no longer linked")

// send sends one alert; its error is a delivery.NotSent one when the alert
// surely wasn't sent. retryIn says when to try again then (0: the usual
// wait, negative: never).
func (s *Service) send(ctx context.Context, a homeworkdb.ClaimAlertRow) (time.Duration, error) {
	day := a.Day.Time
	switch a.Channel {
	case ChannelSMS:
		if s.sms == nil {
			return -1, delivery.NotSent(errors.New("SMS isn't set up on the worker (PARENT_SMS, SMS_PROVIDER)"))
		}
		m := sms.Message{Text: SMSText(s.smsLang, a.FirstName, a.GroupName, day), ID: fmt.Sprintf("hw%018d", a.ID)}
		if s.smsTemplate != "" {
			m.Template, m.Vars = s.smsTemplate, SMSVars(s.smsLang, a.FirstName, a.GroupName, day)
		}
		return 0, s.sms.Send(ctx, a.Target, m)
	case ChannelTelegram:
		if s.tg == nil {
			return -1, delivery.NotSent(errors.New("the parents' bot isn't set up on the worker (TELEGRAM_PARENTS_TOKEN)"))
		}
		chat, err := strconv.ParseInt(a.Target, 10, 64)
		if err != nil {
			return -1, delivery.NotSent(errors.New("not a chat"))
		}
		_, err = s.tg.SendMessage(ctx, chat, TelegramText(a.Lang, a.FirstName, a.GroupName, day), 0, nil)
		var te *telegram.Error
		if errors.As(err, &te) {
			switch {
			case te.Code == 403 || (te.Code == 400 && strings.Contains(te.Description, "chat not found")):
				// The parent blocked the bot (or the chat is gone): unlinked.
				if uerr := homeworkdb.New(s.pool).UnlinkChat(ctx, chat); uerr != nil {
					s.log.Warn("homework: unlink a chat that blocked the bot", "err", uerr)
				}
				return -1, delivery.NotSent(fmt.Errorf("the chat blocked the bot: unlinked (%s)", te.Description))
			case te.RetryAfter > 0:
				return te.RetryAfter, err
			}
		}
		return 0, err
	}
	return -1, delivery.NotSent(fmt.Errorf("channel %s", a.Channel))
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Loop plans the day's checks (and closes old ones) every two minutes and
// sends the alerts due every every, until ctx ends; an alert being sent then
// is finished first, so wait for Loop to return before the pool closes.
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
	Status   string     `json:"status"`  // pending, sending, sent, failed, skipped, unknown
	Tries    int        `json:"tries"`
	Error    string     `json:"error"`
	Created  time.Time  `json:"created_at"`
	SentAt   *time.Time `json:"sent_at"`
	OfficeID int32      `json:"office_id"`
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
			target = people.MaskPhone(r.Target)
		case ChannelTelegram:
			target = "chat"
		}
		out = append(out, AlertView{ID: r.ID, CheckID: uuidString(r.CheckID), Day: dayString(r.Day), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Student: Person{r.StudentClientID, name(r.FirstName, r.LastName)}, Channel: r.Channel, Target: target, Status: r.Status,
			Tries: int(r.Tries), Error: r.Error, Created: r.CreatedAt.Time, SentAt: timep(r.SentAt), OfficeID: r.OfficeID})
	}
	return out, nil
}
