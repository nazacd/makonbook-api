// Package homework is the support teacher's homework check and the parent
// alerts (spec 43; the curriculum's docs/workflow-plan.md, sections 4, 5
// and 7):
//
//   - support teachers attached to teachers (one each; a support teacher
//     serves several), refused when two of their teachers' lessons start
//     within 15 minutes of each other on a weekday, and the managers told
//     when a HolliHop schedule change makes them;
//   - the check: on a lesson day of a group whose teacher has a support
//     teacher, from the lesson's start, that support teacher marks each
//     student enrolled done or not done (the homework given since the
//     group's previous check: the app's, by the homework rule, and paper or
//     PDF homework the app doesn't know about), then finishes it;
//   - the alerts: the parents of each student marked not done are told once
//     per check, by SMS (Playmobile) to each of their numbers, by the parents'
//     Telegram bot to each linked chat, and in the app.
package homework

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
)

// The rules that aren't the office's to set.
const (
	// ClashWindow: two lessons of one support teacher's teachers on the same
	// weekday clash when they start less than this apart (the check is in
	// each lesson's first 15 minutes).
	ClashWindow = 15 * time.Minute
	// OpensBefore: a check can be marked this long before its lesson starts.
	OpensBefore = 15 * time.Minute
	// SendFrom and SendUntil: the hours of the school's day an SMS or a bot
	// message may go to a parent; one due outside them waits for SendFrom
	// (the app's push has quiet hours of its own, spec 39).
	SendFrom  = 8 * time.Hour
	SendUntil = 22 * time.Hour
	// AlertLife: an alert not sent this long after its check was finished,
	// or its lesson ended (an absence), isn't sent any more.
	AlertLife = 24 * time.Hour
	// AbsenceAfter: parents are told of an absence this long after the
	// latest of the lesson's end, the moment its attendance was finished and
	// the last change of any of its marks.
	AbsenceAfter = 10 * time.Minute
	// AttendanceNever: homework not done of a student the attendance says
	// nothing of is told this long after the lesson's end, when the
	// attendance still isn't finished.
	AttendanceNever = 30 * time.Minute
	// ReportEvery: the admins' chat is told of alerts that failed at most
	// this often.
	ReportEvery = time.Hour
	// sendFor: one send may take this long; leaseFor: a claimed alert with
	// no result after this long is given up as unknown.
	sendFor  = 20 * time.Second
	leaseFor = 10 * time.Minute
	// planLock keeps two plans of the day's checks from crossing.
	planLock int64 = 0x4d616b6f6e486d77 // "MakonHmw"
	// historyDays: what a student and a group's teachers see of the checks.
	historyDays = 60
)

// retryGaps: an SMS or a Telegram message clearly refused is tried again
// after these, then every last one, until the alert expires (AlertLife). One
// whose result isn't clear is never tried again.
var retryGaps = [...]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// Errors.
var (
	ErrNotFound  = errors.New("homework: not found")
	ErrForbidden = errors.New("homework: not yours")
)

// StateError is a request the state doesn't allow now (409 Code).
type StateError struct{ Code, Message string }

func (e *StateError) Error() string { return e.Message }

// UnmarkedError is finishing a check with students not marked, unsaid
// (409 students_unmarked, with how many): the app asks, then confirms.
type UnmarkedError struct{ Unmarked int }

func (e *UnmarkedError) Error() string {
	return fmt.Sprintf("%d students aren't marked yet; finish anyway?", e.Unmarked)
}

// CodeUnmarked is UnmarkedError's code.
const CodeUnmarked = "students_unmarked"

// The codes of StateError.
const (
	CodeAttached      = "support_attached"      // the teacher has another support teacher
	CodeLessonClash   = "lesson_clash"          // their lessons would clash
	CodeNotOpen       = "check_not_open"        // before the lesson
	CodeClosed        = "check_closed"          // finished, or closed after its day
	CodeMarkChanged   = "mark_changed"          // take back named another student than the last mark
	CodeNothingToTake = "nothing_to_take_back"  // no mark to take back
	CodeNotSupport    = "not_support_teacher"   // the teacher isn't a support teacher (403)
	CodeNotEmployed   = "support_not_available" // the support teacher is off or gone
)

// InputError is a request that can't be right (422 invalid_homework_check).
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// AppHomework is the app's homework of a group's students (the courses,
// internal/foundation).
type AppHomework interface {
	GroupHomework(ctx context.Context, groupID int32, from *time.Time, day time.Time, students []foundation.CheckStudent) (*foundation.CheckHomework, error)
}

// Telegram sends the parents' bot's messages (internal/platform/telegram).
type Telegram interface {
	SendMessage(ctx context.Context, chatID int64, text string, replyTo int64, kb telegram.Keyboard) (telegram.Message, error)
}

// Channels are the alerts made: SMS of homework not done when the gateway and
// PARENT_SMS are on, of an absence when PARENT_SMS_ABSENCE is; Telegram (both)
// when the parents' bot has a token. The app's notice is always written (for
// the phones that hold the child's code).
type Channels struct {
	SMS, AbsenceSMS, Telegram bool
}

// smsRoute is how a kind of alert goes by SMS: the gateway, and its template
// for the kind ("": the text as it is).
type smsRoute struct {
	sender   sms.Sender
	template string
}

// Service is the homework check.
type Service struct {
	pool     *pgxpool.Pool
	loc      *time.Location
	log      *slog.Logger
	now      func() time.Time
	app      AppHomework
	notifier alert.Notifier
	adminURL string
	channels Channels
	// Delivery (the worker): the SMS by alert kind, and its language; the
	// parents' bot.
	sms     map[string]smsRoute
	smsLang string
	tg      Telegram
}

// NewService is the check without the app's homework, alerts by app only
// and nothing delivered.
func NewService(pool *pgxpool.Pool, loc *time.Location, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if loc == nil {
		loc = time.UTC
	}
	return &Service{pool: pool, loc: loc, log: log, now: time.Now, sms: map[string]smsRoute{}, smsLang: LangUz}
}

// WithApp reads the app's homework (the courses, while they are served).
func (s *Service) WithApp(a AppHomework) *Service { s.app = a; return s }

// WithNotifier tells the managers (the admins' chat) about clashes, and about
// alerts that failed.
func (s *Service) WithNotifier(n alert.Notifier, adminURL string) *Service {
	s.notifier, s.adminURL = n, adminURL
	return s
}

// WithChannels says which alerts are made (in the API by a finished check, in
// the worker by an absence).
func (s *Service) WithChannels(c Channels) *Service { s.channels = c; return s }

// WithSMS delivers a kind's SMS (KindHomework, KindAbsence) through a
// gateway: with a Playmobile template id, that template with the variables of
// SMSVars; lang uz, ru or both.
func (s *Service) WithSMS(kind string, sender sms.Sender, template, lang string) *Service {
	s.sms[kind] = smsRoute{sender, template}
	if lang != "" {
		s.smsLang = lang
	}
	return s
}

// WithTelegram delivers Telegram alerts through the parents' bot.
func (s *Service) WithTelegram(t Telegram) *Service { s.tg = t; return s }

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// today is the school's date, as midnight UTC.
func (s *Service) today() time.Time {
	y, m, d := s.now().In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// at is the instant of a school-time clock reading on a date.
func (s *Service) at(day time.Time, t pgtype.Time) time.Time {
	m := int(t.Microseconds / 60_000_000)
	y, mo, d := day.Date()
	return time.Date(y, mo, d, m/60, m%60, 0, 0, s.loc)
}

// Shapes -----------------------------------------------------------------------

// Person is someone by name.
type Person struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Group is a group by name.
type Group struct {
	ID     int32  `json:"id"`
	Name   string `json:"name"`
	Office string `json:"office"`
}

func name(first, last string) string { return strings.TrimSpace(first + " " + last) }

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func timep(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func dayp(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	v := d.Time
	return &v
}

func dayStringp(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	v := dayString(d)
	return &v
}

// sendAt is when a message due at t may go: t in the sending hours, else the
// next SendFrom.
func (s *Service) sendAt(t time.Time) time.Time {
	l := t.In(s.loc)
	y, m, d := l.Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, s.loc)
	switch since := time.Duration(l.Hour())*time.Hour + time.Duration(l.Minute())*time.Minute; {
	case since < SendFrom:
		return midnight.Add(SendFrom)
	case since >= SendUntil:
		return midnight.AddDate(0, 0, 1).Add(SendFrom)
	}
	return t
}

func dayString(d pgtype.Date) string { return d.Time.Format(time.DateOnly) }

func uuidString(u pgtype.UUID) string {
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return u, false
	}
	return u, u.Valid
}

func photoURL(id pgtype.Text) *string {
	if !id.Valid || id.String == "" {
		return nil
	}
	u := "/v1/photos/" + id.String
	return &u
}

var weekdays = [...]string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// daysOf names the weekdays of a HolliHop mask (Mon = 1 … Sun = 64).
func daysOf(mask int16) string {
	var out []string
	for i, d := range weekdays {
		if mask&(1<<i) != 0 {
			out = append(out, d)
		}
	}
	return strings.Join(out, ", ")
}
