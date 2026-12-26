// Package ownhomework is teachers' own homework (spec 46): a teacher's PDF is
// read into questions (the exam library's import, internal/examtests, with
// no booklet), checked by the teacher one question at a time, kept as a set
// of theirs, and given to any of their groups as an ordinary assignment
// (internal/assignments). The questions are never the bank's: assignments and
// their work name them by id and read them through practice.Own.
//
// It also knows which groups have homework from their last lesson, reminds
// the teachers of those that have none (reminder.go), and shows the office
// (admin.go).
package ownhomework

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/assignments"
	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
)

// Codes of the errors (see api/openapi.yaml).
const (
	CodeInvalid      = "invalid_homework"
	CodeImportOff    = "import_off"
	CodeDayLimit     = "import_day_limit"
	CodeMonthLimit   = "import_month_limit"
	CodePartsMissing = "parts_missing"
	CodeSameFile     = "same_file"
	CodeSetState     = "set_state"
	CodeSetUsed      = "set_used"
	CodeSetNotReady  = "set_not_ready"
	CodeNoLesson     = "no_lesson"
)

var (
	// ErrNotFound: no such set, question or upload of this teacher's.
	ErrNotFound = errors.New("not found")
	// ErrForbidden: not a teacher with a group, or not their group.
	ErrForbidden = errors.New("you don't teach this group")
)

// InputError is a request that can't be right (422 invalid_homework).
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// StateError is a request refused for how things stand now: Status is the
// HTTP status, More what else the app needs (error.<name>).
type StateError struct {
	Status  int
	Code    string
	Message string
	More    map[string]any
}

func (e *StateError) Error() string { return e.Message }

// Store is MakonBook's private bucket, with links that expire.
type Store interface {
	GetUpTo(ctx context.Context, key string, max int64) (r2.Object, error)
	Put(ctx context.Context, key string, body []byte, contentType string) error
	Delete(ctx context.Context, key string) error
	PresignGet(key string, expires time.Duration) (string, error)
}

// Tools reads PDFs (internal/platform/pdfpages).
type Tools interface {
	examtests.Tools
	Pages(ctx context.Context, pdf []byte) (int, error)
}

// Reader reads PDFs and solves what is in them (examtests.Claude).
type Reader interface {
	examtests.Reader
	examtests.ManySolver
	examtests.Counter
}

// Service is teachers' own homework.
type Service struct {
	pool   *pgxpool.Pool
	loc    *time.Location
	log    *slog.Logger
	now    func() time.Time
	store  Store                // nil: no files, so no imports
	tools  Tools                // the worker's; nil: this process reads no PDFs
	reader Reader               // the worker's
	canAI  bool                 // the server has a key for reading
	marker *marker.Client       // marks typed maths; nil or without an address: only what Go can compare
	give   *assignments.Service // gives a set to a group

	alerts alert.Notifier // the worker's: what only the office can solve
	panel  string         // the panel's address, for them

	heldMu sync.Mutex
	held   int64         // the most the requests running now may cost (hold)
	freed  chan struct{} // closed when one of them ends; nil: nobody waits for it
}

// NewService: store may be nil (nothing can be imported).
func NewService(pool *pgxpool.Pool, store Store, loc *time.Location, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, store: store, loc: loc, log: log, now: time.Now}
}

// WithImports says the worker can read what is uploaded (a key is set).
func (s *Service) WithImports(on bool) *Service {
	s.canAI = on
	return s
}

// WithReader lets this process read PDFs (the worker).
func (s *Service) WithReader(r Reader, tools Tools) *Service {
	s.reader, s.tools, s.canAI = r, tools, true
	return s
}

// WithMarker marks typed maths answers.
func (s *Service) WithMarker(m *marker.Client) *Service {
	s.marker = m
	return s
}

// WithAssignments gives sets to groups.
func (s *Service) WithAssignments(a *assignments.Service) *Service {
	s.give = a
	return s
}

func (s *Service) q() *ownhomeworkdb.Queries { return ownhomeworkdb.New(s.pool) }

// today is the school's date, as midnight UTC.
func (s *Service) today() time.Time { return s.dayOf(s.now()) }

func (s *Service) dayOf(t time.Time) time.Time {
	y, m, d := t.In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// at is a time of a school day (midnight UTC) in the school's zone.
func (s *Service) at(day time.Time, clock time.Duration) time.Time {
	y, m, d := day.Date()
	return time.Date(y, m, d, int(clock/time.Hour), int(clock%time.Hour/time.Minute), 0, 0, s.loc)
}

// Teacher lets through a teacher who teaches a group (now or later): support
// teachers without groups have no homework of their own.
func (s *Service) Teacher(ctx context.Context, teacher int32) error {
	ok, err := s.q().TeachesAny(ctx, ownhomeworkdb.TeachesAnyParams{TeacherID: teacher, Today: date(s.today())})
	if err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

// The import's limits ----------------------------------------------------------------

// Limits is what a teacher can import now.
type Limits struct {
	On        bool    `json:"on"`
	WhyOff    *string `json:"why_off"` // off | ai_not_allowed | day_limit | month_limit
	MaxBytes  int     `json:"max_bytes"`
	MaxPages  int     `json:"max_pages"`
	PerDay    int     `json:"per_day"`
	LeftToday int     `json:"left_today"`

	money int64 // left this month, in millionths of a dollar
}

// limits reads them through db: the caller's transaction, when it is in one
// (a second connection could wait for ever on others doing the same).
func (s *Service) limits(ctx context.Context, db ownhomeworkdb.DBTX, teacher int32) (Limits, error) {
	q := ownhomeworkdb.New(db)
	set, err := q.Settings(ctx)
	if err != nil {
		return Limits{}, err
	}
	today := s.at(s.today(), 0)
	used, err := q.ImportsBy(ctx, ownhomeworkdb.ImportsByParams{TeacherID: teacher, Since: stamp(today)})
	if err != nil {
		return Limits{}, err
	}
	money, err := s.moneyLeft(ctx, q, set, 0)
	if err != nil {
		return Limits{}, err
	}
	out := Limits{On: true, MaxBytes: int(set.MaxMb) << 20, MaxPages: int(set.MaxPages), PerDay: int(set.PerDay),
		LeftToday: max(0, int(set.PerDay)-int(used)), money: money}
	refused, err := refusedAI(ctx, db, teacher)
	if err != nil {
		return Limits{}, err
	}
	off := func(why string) { out.On, out.WhyOff = false, &why }
	switch {
	case !set.ImportOn, !s.canAI, s.store == nil:
		off("off")
	case refused:
		off(permissions.CodeAINotAllowed)
	case money < importLeast:
		off(problemMonth)
	case out.LeftToday == 0:
		off("day_limit")
	}
	return out, nil
}

// refusedAI: the teacher doesn't want what they write to go to the AI (spec
// 45.1), and their PDF is that. Nothing of theirs is sent then.
func refusedAI(ctx context.Context, db ownhomeworkdb.DBTX, teacher int32) (bool, error) {
	return permissions.AIRefused(ctx, db, people.KindTeacher, teacher)
}

func (s *Service) monthStart(t time.Time) time.Time {
	y, m, _ := t.In(s.loc).Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, s.loc)
}

// refusal is why nothing can be imported now, or nil.
func (l Limits) refusal() error {
	if l.On {
		return nil
	}
	switch *l.WhyOff {
	case permissions.CodeAINotAllowed:
		return permissions.ErrAIRefused
	case "day_limit":
		return &StateError{Status: 429, Code: CodeDayLimit, Message: fmt.Sprintf("You can import %d files a day. Try again tomorrow, or use a saved set.", l.PerDay)}
	case problemMonth:
		return &StateError{Status: 429, Code: CodeMonthLimit, Message: "The school has used what it set aside for reading PDFs this month. Saved sets can still be given."}
	}
	return &StateError{Status: 409, Code: CodeImportOff, Message: "Importing a PDF is switched off at the moment. Saved sets can still be given."}
}

// room is refusal, and whether a file of so many pages (0: not known) still
// fits into the month's money.
func (l Limits) room(pages int) error {
	if err := l.refusal(); err != nil {
		return err
	}
	if l.money < aboutImport(pages) {
		return &StateError{Status: 429, Code: CodeMonthLimit, Message: "Little is left of what the school set aside for reading PDFs this month, and this file would go over it. " +
			"Fewer pages may still fit, and saved sets can be given."}
	}
	return nil
}

// Helpers -------------------------------------------------------------------------------

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()} }

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func textArg(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func uuidText(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func uuidPtr(u pgtype.UUID) *string {
	if !u.Valid {
		return nil
	}
	s := u.String()
	return &s
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(strings.TrimSpace(s)); err != nil {
		return pgtype.UUID{}, false
	}
	return u, u.Valid
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
