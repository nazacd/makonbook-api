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

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/delivery"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// The parent alerts (spec 43.4), of two kinds. When a support teacher
// finishes a check, the parents of each student marked not done are told,
// once per check (a group's lesson day), but not of one the attendance marks
// absent; and after each lesson the parents of those absent are (absences.go).
// Each tells by SMS to each of the student's valid Uzbek parents' numbers, by
// the parents' bot to each chat linked with one of those numbers, and by the
// app's notice to the phones that hold the child's code. A student in two
// groups with a lesson the same day (Math and English) may get their parents
// two alerts, each naming its subject. Each is a row of homework_alerts (the
// admin panel's log); the worker sends the SMS and the bot's messages in the
// sending hours (SendFrom to SendUntil), within AlertLife of the check or of
// the lesson's end. Only a clear refusal is tried again (retryGaps); when it
// isn't clear whether a message went, the alert is "unknown" and never sent
// again: better one too few than two. The admins' chat is told of those that
// failed or ended unknown (report.go).

// The kinds of alert.
const (
	KindHomework = "homework"
	KindAbsence  = "absence"
)

// Alert channels and statuses.
const (
	ChannelSMS      = "sms"
	ChannelTelegram = "telegram"
	ChannelApp      = "app"

	AlertPending = "pending"
	AlertSending = "sending" // a worker has it now
	AlertSent    = "sent"
	AlertFailed  = "failed"  // refused until it expired, or for good
	AlertSkipped = "skipped" // not to be sent (error says why)
	AlertUnknown = "unknown" // it may have arrived: not sent again
)

// StateAbsent is the attendance's mark of a student who wasn't there.
const StateAbsent = "absent"

// whyAbsent: a homework alert of a student who wasn't at the lesson.
const whyAbsent = "the student was absent from the lesson"

// whyLate: an alert that waited too long.
const whyLate = "too late: more than a day after the check was finished or the lesson ended"

// about is what an alert is about: a check, or a lesson's attendance.
type about struct {
	kind     string
	check    pgtype.UUID // homework
	session  pgtype.UUID // absence
	lesson   Lesson
	channels Channels // SMS and Telegram: whether to tell so
	notice   push.Notice
}

// subject is what a group is taught, for its parents: what its name says, else
// the course its teachers follow in the app; "" when neither says one (its
// name stands in the text then).
func (s *Service) subject(ctx context.Context, q *homeworkdb.Queries, group int32, name string) (satresults.Subject, error) {
	if subject, said := satresults.GroupSubject(name); said {
		return subject, nil
	}
	id, err := q.GroupCourse(ctx, group)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	course, _ := foundation.CourseByID(id)
	return satresults.Subject(course.Subject), nil
}

// alertParents has the parents of a check's students marked not done (those
// on the list, roster) told, in the transaction that finishes it: at once when
// the attendance says the student is there, else once that is decided (tellWaiting).
func (s *Service) alertParents(ctx context.Context, tx pgx.Tx, c homeworkdb.HomeworkCheck,
	roster []homeworkdb.RosterOnRow, marks []homeworkdb.CheckMarksRow) error {
	q := homeworkdb.New(tx)
	on := map[int32]bool{}
	for _, r := range roster {
		on[r.ClientID] = true
	}
	for _, m := range marks {
		if m.Done || !on[m.StudentClientID] {
			continue
		}
		if err := q.InsertWait(ctx, homeworkdb.InsertWaitParams{CheckID: c.ID, StudentClientID: m.StudentClientID}); err != nil {
			return err
		}
	}
	return s.tellWaiting(ctx, tx, c.ID)
}

// Waiting tells the parents of students marked not done whose attendance was
// waited for (the worker, every half minute).
func (s *Service) Waiting(ctx context.Context) error {
	now := s.now()
	ids, err := homeworkdb.New(s.pool).ChecksToTell(ctx, homeworkdb.ChecksToTellParams{Never: ts(now.Add(-AttendanceNever)), TooOld: ts(now.Add(-AlertLife))})
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.tellWaiting(ctx, tx, id) }); err != nil {
			errs = append(errs, fmt.Errorf("the check %s: %w", uuidString(id), err))
		}
	}
	return errors.Join(errs...)
}

// tellWaiting tells the parents of a check's students who needn't wait any
// more, as presence decides. Those absent get no homework alert: one line in
// the log says why.
func (s *Service) tellWaiting(ctx context.Context, tx pgx.Tx, check pgtype.UUID) error {
	q := homeworkdb.New(tx)
	rows, err := q.LockWaits(ctx, homeworkdb.LockWaitsParams{CheckID: check, Today: date(s.today())})
	if err != nil || len(rows) == 0 {
		return err
	}
	now, first := s.now(), rows[0]
	subject, err := s.subject(ctx, q, first.GroupID, first.GroupName)
	if err != nil {
		return err
	}
	a := about{kind: KindHomework, check: check, channels: s.channels,
		lesson: Lesson{Group: first.GroupName, Subject: subject, Day: first.Day.Time},
		notice: push.Notice{Kind: "homework", Link: push.LinkHomework(first.GroupID, dayString(first.Day)), Dedup: "homework:" + uuidString(check)}}
	for _, w := range rows {
		at, err := s.presence(ctx, q, first.GroupID, first.Day, first.EndsAt.Time, w.StudentClientID)
		if err != nil {
			return err
		}
		why := ""
		switch {
		case at == wasAbsent:
			why = whyAbsent
		case !now.Before(w.FinishedAt.Time.Add(AlertLife)):
			why = whyLate
		case !w.InGroup:
			why = errLeft.Error()
		case at == notKnown:
			continue
		}
		if why != "" {
			err = s.addAlert(ctx, q, a, w.StudentClientID, ChannelApp, "app", AlertSkipped, why)
		} else {
			err = s.tellParents(ctx, tx, a, w.StudentClientID)
		}
		if err != nil {
			return err
		}
		if err := q.DeleteWait(ctx, homeworkdb.DeleteWaitParams{CheckID: check, StudentClientID: w.StudentClientID}); err != nil {
			return err
		}
	}
	return nil
}

// addAlert writes an alert's row; one already there (the same event, student
// and target) stays as it is.
func (s *Service) addAlert(ctx context.Context, q *homeworkdb.Queries, a about, student int32, channel, target, status, why string) error {
	now := s.now()
	p := homeworkdb.InsertAlertParams{Kind: a.kind, CheckID: a.check, SessionID: a.session, StudentClientID: student,
		Channel: channel, Target: target, Status: status, Error: why, NextAt: ts(s.sendAt(now))}
	if status == AlertSent {
		p.SentAt = ts(now)
	}
	return q.InsertAlert(ctx, p)
}

// tellParents writes a student's alerts of an event: the SMS and the bot's
// messages for the worker to send, and the app's notice, told at once.
func (s *Service) tellParents(ctx context.Context, tx pgx.Tx, a about, student int32) error {
	q := homeworkdb.New(tx)
	numbers, err := q.ParentPhones(ctx, student)
	if err != nil {
		return err
	}
	if a.channels.SMS {
		if len(numbers) == 0 {
			if err := s.addAlert(ctx, q, a, student, ChannelSMS, "", AlertSkipped, "no parent's number in HolliHop"); err != nil {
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
			if err := s.addAlert(ctx, q, a, student, ChannelSMS, p.Phone, status, why); err != nil {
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
	if a.channels.Telegram && len(phones) > 0 {
		chats, err := q.LinkedChats(ctx, phones)
		if err != nil {
			return err
		}
		for _, chat := range chats {
			if err := s.addAlert(ctx, q, a, student, ChannelTelegram, strconv.FormatInt(chat, 10), AlertPending, ""); err != nil {
				return err
			}
		}
	}
	n := a.notice
	n.Dedup += ":" + strconv.Itoa(int(student))
	if a.kind == KindAbsence {
		n.Dedup += ":" + StateAbsent
	}
	wrote, err := push.TellParents(ctx, tx, s.now(), student, n,
		func(child string) (uz, ru, en push.Text) { return AppTexts(a.kind, child, a.lesson) })
	if err != nil {
		return err
	}
	if !wrote {
		return s.addAlert(ctx, q, a, student, ChannelApp, "app", AlertSkipped, "already told, or no phone holds the child's parent code")
	}
	return s.addAlert(ctx, q, a, student, ChannelApp, "app", AlertSent, "")
}

// Deliver sends the alerts due now (the worker, every half minute), one at a
// time, only in the sending hours: an SMS through the gateway, a message
// through the parents' bot. Alerts too old are skipped, and so is one whose
// number is no longer the student's, whose chat is no longer linked, or that
// the attendance now belies (homework of an absent student, an absence set
// right, a student who left the group). A clear refusal (delivery.IsNotSent) is tried again with growing
// gaps until the alert is too old, and then failed. Any other error leaves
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
	if _, err := q.ExpireAlerts(ctx, homeworkdb.ExpireAlertsParams{Error: whyLate, Before: ts(now.Add(-AlertLife))}); err != nil {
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
	a, err := q.ClaimAlert(dbctx, homeworkdb.ClaimAlertParams{Lease: ts(now.Add(leaseFor)), Now: ts(now), MaxStudents: people.ParentPhoneMax,
		Quiet: ts(now.Add(-AbsenceAfter)), Today: date(s.today())})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	at := wasThere
	if a.Kind == KindHomework {
		if at, err = s.presence(dbctx, q, a.GroupID, a.Day, a.EndsAt.Time, a.StudentClientID); err != nil {
			at = notKnown // looked at again
			s.log.Error("homework: whether a student was at the lesson", "alert", a.ID, "err", err)
		}
	}
	var retryIn time.Duration
	switch {
	case !a.Still:
		err = errGone
	case !a.InGroup:
		err = errLeft
	case at == wasAbsent:
		err = errAbsent
	case at == notKnown: // marked absent since, and that may be set right
		pctx, cancel := context.WithTimeout(ctx, sendFor)
		defer cancel()
		return false, true, q.AlertPostponed(pctx, homeworkdb.AlertPostponedParams{ID: a.ID, NextAt: ts(now.Add(time.Minute))})
	case a.Kind == KindAbsence && a.Attendance != StateAbsent:
		err = errThere
	default:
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
	if errors.Is(err, errGone) || errors.Is(err, errLeft) || errors.Is(err, errAbsent) || errors.Is(err, errThere) {
		return false, true, end(AlertSkipped)
	}
	s.log.Warn("homework: an alert wasn't sent", "alert", a.ID, "channel", a.Channel, "try", a.Tries, "err", err)
	switch {
	case !delivery.IsNotSent(err):
		why = clip("it may have arrived, so it isn't sent again: "+err.Error(), 300)
		return false, true, end(AlertUnknown)
	case retryIn < 0:
		return false, true, end(AlertFailed)
	}
	if retryIn == 0 {
		retryIn = retryGaps[min(max(int(a.Tries), 1), len(retryGaps))-1]
	}
	return false, true, q.AlertRetry(rctx, homeworkdb.AlertRetryParams{ID: a.ID, Error: why, NextAt: ts(s.sendAt(s.now().Add(retryIn)))})
}

// Why an alert isn't sent any more: nobody to send to; a homework alert of a
// student who turned out absent; an absence that was corrected.
var (
	errGone   = errors.New("the number is no longer the student's parent's, or the chat is no longer linked")
	errLeft   = errors.New("the student is no longer in the group")
	errAbsent = errors.New(whyAbsent)
	errThere  = errors.New("the attendance no longer says absent")
)

// send sends one alert; its error is a delivery.NotSent one when the alert
// surely wasn't sent. retryIn says when to try again then (0: the usual
// wait, negative: never).
func (s *Service) send(ctx context.Context, a homeworkdb.ClaimAlertRow) (time.Duration, error) {
	subject, err := s.subject(ctx, homeworkdb.New(s.pool), a.GroupID, a.GroupName)
	if err != nil {
		return 0, delivery.NotSent(fmt.Errorf("the group's subject: %w", err)) // nothing sent yet: tried again
	}
	l := Lesson{Group: a.GroupName, Subject: subject, Day: a.Day.Time}
	switch a.Channel {
	case ChannelSMS:
		via, ok := s.sms[a.Kind]
		if !ok {
			return -1, delivery.NotSent(errors.New("SMS isn't set up on the worker (PARENT_SMS, PARENT_SMS_ABSENCE, SMS_PROVIDER)"))
		}
		m := sms.Message{Text: SMSText(a.Kind, s.smsLang, a.FirstName, l), ID: fmt.Sprintf("hw%018d", a.ID)}
		if via.template != "" {
			m.Template, m.Vars = via.template, SMSVars(s.smsLang, a.FirstName, l)
		}
		return 0, via.sender.Send(ctx, a.Target, m)
	case ChannelTelegram:
		if s.tg == nil {
			return -1, delivery.NotSent(errors.New("the parents' bot isn't set up on the worker (TELEGRAM_PARENTS_TOKEN)"))
		}
		chat, err := strconv.ParseInt(a.Target, 10, 64)
		if err != nil {
			return -1, delivery.NotSent(errors.New("not a chat"))
		}
		_, err = s.tg.SendMessage(ctx, chat, TelegramText(a.Kind, a.Lang, a.FirstName, l), 0, nil)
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

// Loop plans the day's checks (and closes old ones) every two minutes and,
// every every, tells the absences of the lessons over and the homework that
// waited for the attendance, sends the alerts due and tells the admins of
// failures, until ctx ends; an alert being sent then is finished first, so
// wait for Loop to return before the pool closes.
func (s *Service) Loop(ctx context.Context, every time.Duration) {
	var planned time.Time
	for {
		if s.now().Sub(planned) >= 2*time.Minute {
			if err := s.Plan(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("homework: plan the checks", "err", err)
			}
			planned = s.now()
		}
		if n, err := s.Absences(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("homework: the absences", "err", err)
		} else if n > 0 {
			s.log.Info("homework: absences told", "students", n)
		}
		if err := s.Waiting(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("homework: the alerts that waited for the attendance", "err", err)
		}
		if n, err := s.Deliver(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("homework: send the alerts", "err", err)
		} else if n > 0 {
			s.log.Info("homework: alerts sent", "alerts", n)
		}
		if err := s.Report(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("homework: tell the admins of failed alerts", "err", err)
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
	ID   int64  `json:"id"`
	Kind string `json:"kind"` // homework, absence
	// CheckID is a homework alert's check ("" for an absence), SessionID an
	// absence's attendance session (null for homework).
	CheckID   string     `json:"check_id"`
	SessionID *string    `json:"session_id"`
	Day       string     `json:"day"`
	Group     Group      `json:"group"`
	Student   Person     `json:"student"`
	Channel   string     `json:"channel"` // sms, telegram, app
	Target    string     `json:"target"`  // "+998 •• ••• •• 67", "chat", "app", ""
	Status    string     `json:"status"`  // pending, sending, sent, failed, skipped, unknown
	Tries     int        `json:"tries"`
	Error     string     `json:"error"`
	Created   time.Time  `json:"created_at"`
	SentAt    *time.Time `json:"sent_at"`
	OfficeID  int32      `json:"office_id"`
}

// Alerts is the log of a day's alerts (their lessons' day) of the admin's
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
		var check string
		var session *string
		if r.CheckID.Valid {
			check = uuidString(r.CheckID)
		}
		if r.SessionID.Valid {
			id := uuidString(r.SessionID)
			session = &id
		}
		out = append(out, AlertView{ID: r.ID, Kind: r.Kind, CheckID: check, SessionID: session, Day: dayString(r.Day), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Student: Person{r.StudentClientID, name(r.FirstName, r.LastName)}, Channel: r.Channel, Target: target, Status: r.Status,
			Tries: int(r.Tries), Error: r.Error, Created: r.CreatedAt.Time, SentAt: timep(r.SentAt), OfficeID: r.OfficeID})
	}
	return out, nil
}
