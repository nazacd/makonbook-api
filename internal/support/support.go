// Package support is the support lessons (spec 36): extra lessons in small
// groups with a branch's support teachers. HolliHop has no mark for a support
// teacher, so admins choose them among the synced teachers, or make an
// account for one HolliHop has no card for, each for one branch (a branch
// admin only for their own). A student of the branch asks
// for a topic; the support teacher plans a session for it inside their weekly
// hours and the waiting requests join it, oldest first; later requests join a
// planned session that is still open. Students cancel online until a few
// hours before, and rate a lesson they had, privately.
package support

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// The rules that aren't the office's to set.
const (
	OpenLimit      = 5                   // waiting or coming requests a student may have at once
	closeAfter     = 24 * time.Hour      // a session nobody closed is done this long after it ends
	planAhead      = 60 * 24 * time.Hour // sessions are planned at most this far ahead
	missedWithin   = 7 * 24 * time.Hour  // a no-show is marked (or taken back) until this long after the end
	historySince   = 60 * 24 * time.Hour // the planner's past sessions
	minHours       = 30                  // minutes of a weekly window, at least
	maxWindows     = 21
	noteMax        = 500
	reasonMax      = 300
	feedbackMax    = 1000
	sessionNoteMax = 1000
	headlineMax    = 120
	bioMax         = 2000
	languagesMax   = 120
	roomMax        = 80
	linkMax        = 500
	topicNameMax   = 80
	topicDescMax   = 500
)

// Request statuses.
const (
	StatusWaiting   = "waiting"
	StatusBooked    = "booked"
	StatusDone      = "done"
	StatusMissed    = "missed"
	StatusCancelled = "cancelled"
)

// Session statuses.
const (
	SessionScheduled = "scheduled"
	SessionDone      = "done"
	SessionCancelled = "cancelled"
)

var (
	ErrNotFound  = errors.New("support: not found")
	ErrForbidden = errors.New("support: not yours")
)

// InputError is a request that can't be right as it stands (422 invalid_support).
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// StateError is a request the state doesn't allow now (409 Code).
type StateError struct{ Code, Message string }

func (e *StateError) Error() string { return e.Message }

// The codes of StateError.
const (
	CodeRequested = "support_requested" // a request for this teacher and topic is open already
	CodeTooMany   = "support_too_many"  // OpenLimit reached
	CodeTooLate   = "support_too_late"  // cancelling online has closed
	CodeClosed    = "support_closed"    // the request or session can't change like that now
	CodeClash     = "support_clash"     // the teacher has another session then
	CodeTaken     = "support_taken"     // already a support teacher
	CodeUsed      = "support_used"      // has lessons: turned off, not removed
)

// Service is the support lessons' rules.
type Service struct {
	pool     *pgxpool.Pool
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
	// plan lays out the day's homework checks again (homework.Service.Plan);
	// ownPassword says whether someone set a password of their own. nil: not
	// wired (tests).
	plan        func(ctx context.Context) error
	ownPassword func(ctx context.Context, kind string, id int32) (bool, error)
	portraits   Portraits
}

// Portraits keeps the teachers' public photos (satresults.Service).
type Portraits interface {
	SetPortrait(ctx context.Context, teacher int32, data []byte) (int32, error)
	RemovePortrait(ctx context.Context, teacher int32) error
}

// WithPortraits lets the office set a support teacher's public photo.
func (s *Service) WithPortraits(p Portraits) *Service {
	s.portraits = p
	return s
}

// WithPlan has the day's homework checks laid out again after a support
// teacher is switched off, removed or joined.
func (s *Service) WithPlan(plan func(ctx context.Context) error) *Service {
	s.plan = plan
	return s
}

// WithOwnPassword lets the office see who still signs in with the first
// password.
func (s *Service) WithOwnPassword(f func(ctx context.Context, kind string, id int32) (bool, error)) *Service {
	s.ownPassword = f
	return s
}

func NewService(pool *pgxpool.Pool, location *time.Location, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if location == nil {
		location = time.UTC
	}
	return &Service{pool: pool, location: location, log: log, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// today is the school's date, as midnight UTC.
func (s *Service) today() pgtype.Date {
	y, m, d := s.now().In(s.location).Date()
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

// closeOld closes the sessions their teachers forgot to close.
func (s *Service) closeOld(ctx context.Context, q *supportdb.Queries) error {
	return q.CloseOldSessions(ctx, ts(s.now().Add(-closeAfter)))
}

// closeOldNow is closeOld before a page is read; when someone is changing
// the same sessions, the next page does it.
func (s *Service) closeOldNow(ctx context.Context) error {
	err := s.closeOld(ctx, supportdb.New(s.pool))
	if postgres.Transient(err) {
		return nil
	}
	return err
}

// IsSupportTeacher says whether a teacher has the support lessons' planner
// (me.support): chosen by an admin, still working at SAT MAKON, not switched
// off.
func (s *Service) IsSupportTeacher(ctx context.Context, teacher int32) (bool, error) {
	q := supportdb.New(s.pool)
	ok, err := q.IsSupportTeacher(ctx, teacher)
	if err != nil || ok {
		return ok, err
	}
	// An account joined to its HolliHop card since the request came in.
	now, err := people.CurrentTeacher(ctx, s.pool, teacher)
	if errors.Is(err, people.ErrNotFound) || (err == nil && now == teacher) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return q.IsSupportTeacher(ctx, now)
}

// Shapes shared by the pages -----------------------------------------------------

// Person is someone by name.
type Person struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Office is a branch.
type Office struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Window is a weekly window of a support teacher's hours, in school time.
type Window struct {
	Weekday int    `json:"weekday"` // Monday = 1 … Sunday = 7
	Starts  string `json:"starts"`  // "15:00"
	Ends    string `json:"ends"`
}

// Topic is what students ask for.
type Topic struct {
	ID          int64  `json:"id"`
	Subject     string `json:"subject"` // english | math
	Name        string `json:"name"`
	Description string `json:"description"`
	Minutes     int    `json:"minutes"`  // a session's length by default
	Capacity    int    `json:"capacity"` // a session's seats by default
}

func topicOf(r supportdb.ActiveTopicsRow) Topic {
	return Topic{ID: r.ID, Subject: r.Subject, Name: r.Name, Description: r.Description, Minutes: int(r.Minutes), Capacity: int(r.Capacity)}
}

func (s *Service) topics(ctx context.Context, q *supportdb.Queries) ([]Topic, error) {
	rows, err := q.ActiveTopics(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Topic, 0, len(rows))
	for _, r := range rows {
		out = append(out, topicOf(r))
	}
	return out, nil
}

func (s *Service) hours(ctx context.Context, q *supportdb.Queries, teachers []int32) (map[int32][]Window, error) {
	rows, err := q.HoursOf(ctx, teachers)
	if err != nil {
		return nil, err
	}
	out := map[int32][]Window{}
	for _, r := range rows {
		out[r.TeacherID] = append(out[r.TeacherID], Window{Weekday: int(r.Weekday), Starts: clock(r.Starts), Ends: clock(r.Ends)})
	}
	return out, nil
}

// Notifications ---------------------------------------------------------------------

func (s *Service) notify(ctx context.Context, q *supportdb.Queries, kind string, id int32, title, body string) error {
	return q.Notify(ctx, supportdb.NotifyParams{PersonKind: kind, PersonID: id, Title: title, Body: body,
		Link: pgtype.Text{String: "/support", Valid: true}})
}

// when is a session's time for people: "Mon 7 Dec, 16:00".
func (s *Service) when(t time.Time) string { return t.In(s.location).Format("Mon 2 Jan, 15:04") }

// Checks -------------------------------------------------------------------------------

func trimmed(v string, max int, what string) (string, error) {
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > max {
		return "", &InputError{fmt.Sprintf("%s is %d characters at most", what, max)}
	}
	return v, nil
}

func checkLink(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(v) > linkMax {
		return "", &InputError{"the meeting link is a web address starting with https://"}
	}
	return v, nil
}

func checkSubjects(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		if v != "english" && v != "math" {
			return nil, &InputError{"subjects are english and math"}
		}
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out, nil
}

// teaches: a support teacher with no subjects gives both.
func teaches(subjects []string, subject string) bool {
	if len(subjects) == 0 {
		return true
	}
	for _, v := range subjects {
		if v == subject {
			return true
		}
	}
	return false
}

// parseClock reads "15:30" as minutes after midnight.
func parseClock(v string) (int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(v), ":")
	if !ok || len(h) == 0 || len(h) > 2 || len(m) != 2 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 24 || mm < 0 || mm > 59 || (hh == 24 && mm != 0) {
		return 0, false
	}
	return hh*60 + mm, true
}

func clock(t pgtype.Time) string {
	m := t.Microseconds / 60_000_000
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func timeOfDay(minutes int) pgtype.Time {
	return pgtype.Time{Microseconds: int64(minutes) * 60_000_000, Valid: true}
}

// checkWindows reads a week of hours, as (weekday, from, to) in minutes:
// each window on a day, at least minHours long, none overlapping another of
// its day; ordered.
func checkWindows(in []Window) ([][3]int, error) {
	if len(in) > maxWindows {
		return nil, &InputError{fmt.Sprintf("%d windows a week at most", maxWindows)}
	}
	type span struct{ day, from, to int }
	spans := make([]span, 0, len(in))
	for _, w := range in {
		from, ok1 := parseClock(w.Starts)
		to, ok2 := parseClock(w.Ends)
		if w.Weekday < 1 || w.Weekday > 7 || !ok1 || !ok2 {
			return nil, &InputError{"each window is a day (1 to 7) with a start and an end like 15:00"}
		}
		if to-from < minHours {
			return nil, &InputError{fmt.Sprintf("a window is %d minutes at least and ends after it starts", minHours)}
		}
		spans = append(spans, span{w.Weekday, from, to})
	}
	for i := range spans {
		for j := i + 1; j < len(spans); j++ {
			a, b := spans[i], spans[j]
			if a.day == b.day && a.from < b.to && b.from < a.to {
				return nil, &InputError{"two windows of the same day overlap"}
			}
		}
	}
	// Ordered by day, then start.
	for i := 1; i < len(spans); i++ {
		for j := i; j > 0 && (spans[j].day < spans[j-1].day || (spans[j].day == spans[j-1].day && spans[j].from < spans[j-1].from)); j-- {
			spans[j], spans[j-1] = spans[j-1], spans[j]
		}
	}
	raw := make([][3]int, len(spans))
	for i, sp := range spans {
		raw[i] = [3]int{sp.day, sp.from, sp.to}
	}
	return raw, nil
}

func saveWindows(ctx context.Context, q *supportdb.Queries, teacher int32, raw [][3]int) error {
	if err := q.DeleteHours(ctx, teacher); err != nil {
		return err
	}
	for _, w := range raw {
		if err := q.InsertHours(ctx, supportdb.InsertHoursParams{TeacherID: teacher, Weekday: int16(w[0]), //nolint:gosec // 1…7
			Starts: timeOfDay(w[1]), Ends: timeOfDay(w[2])}); err != nil {
			return err
		}
	}
	return nil
}

// inHours: [start, end) lies inside one window of its day, in school time.
func (s *Service) inHours(windows []Window, start, end time.Time) bool {
	a, b := start.In(s.location), end.In(s.location)
	ya, ma, da := a.Date()
	yb, mb, db := b.Date()
	from := a.Hour()*60 + a.Minute()
	to := b.Hour()*60 + b.Minute()
	if ya != yb || ma != mb || da != db {
		// Ending at midnight is the same day's 24:00.
		if b.Hour() != 0 || b.Minute() != 0 || b.Sub(a) >= 24*time.Hour {
			return false
		}
		to = 24 * 60
	}
	day := int(a.Weekday())
	if day == 0 {
		day = 7
	}
	for _, w := range windows {
		ws, _ := parseClock(w.Starts)
		we, _ := parseClock(w.Ends)
		if w.Weekday == day && from >= ws && to <= we {
			return true
		}
	}
	return false
}

// Helpers -------------------------------------------------------------------------------

func name(first, last string) string { return strings.TrimSpace(first + " " + last) }

// teacherPhoto is photoURL for a query that answers "" for none.
func teacherPhoto(id string) *string { return photoURL(pgtype.Text{String: id, Valid: id != ""}) }

func photoURL(id pgtype.Text) *string {
	if !id.Valid || id.String == "" {
		return nil
	}
	u := "/v1/photos/" + id.String
	return &u
}

func uuidString(u pgtype.UUID) string {
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func parseUUID(v string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(v); err != nil {
		return u, false
	}
	return u, u.Valid
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func optText(v string) pgtype.Text { return pgtype.Text{String: v, Valid: v != ""} }
