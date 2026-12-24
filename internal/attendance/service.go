// Package attendance runs QR attendance (spec 8): a teacher opens a session
// for one of their lessons, students scan the rotating QR, the teacher
// finishes it (or it finishes on its own) and may correct marks for 24 hours.
//
// Finished lessons, and later corrections, are queued in hollihop_outbox;
// Writer sends them to HolliHop (spec 8.6).
package attendance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/attendance/attendancedb"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/lessons"
)

// Timing rules (spec 8.1, D13).
const (
	// LateAfter: a scan this long after the lesson starts counts as late.
	LateAfter = 10 * time.Minute
	// EditWindow: teachers may correct marks until this long after the lesson.
	EditWindow = 24 * time.Hour
)

// Mark states.
const (
	StatePending = "pending"
	StatePresent = "present"
	StateLate    = "late"
	StateAbsent  = "absent"
)

var (
	ErrNotFound         = errors.New("no such session")
	ErrNoLesson         = errors.New("no such lesson of yours on that date")
	ErrDisabled         = errors.New("this lesson doesn't take attendance in the app")
	ErrLessonOver       = errors.New("the lesson is over")
	ErrSessionClosed    = errors.New("attendance for this lesson is closed")
	ErrInvalidCode      = errors.New("not a valid attendance code")
	ErrCodeExpired      = errors.New("this code has expired")
	ErrNotInRoster      = errors.New("not on this lesson's list")
	ErrDeviceUsed       = errors.New("this phone already checked in another student")
	ErrMarkedAbsent     = errors.New("the teacher marked this student absent")
	ErrEditWindowClosed = errors.New("marks can only be changed until 24 hours after the lesson")
	ErrBadState         = errors.New("state must be present, late or absent")
	ErrSetByAdmin       = errors.New("the office corrected this mark; ask them to change it")
)

// TooEarlyError: attendance opens OpensBefore the lesson starts.
type TooEarlyError struct{ OpensAt time.Time }

func (e *TooEarlyError) Error() string { return "attendance opens 15 minutes before the lesson" }

// Session is what the teacher's screen shows.
type Session struct {
	ID            string     `json:"id"`
	GroupID       int32      `json:"group_id"`
	GroupName     string     `json:"group_name"`
	Date          string     `json:"date"`
	StartsAt      time.Time  `json:"starts_at"`
	EndsAt        time.Time  `json:"ends_at"`
	LateAfter     time.Time  `json:"late_after"`
	OpenedAt      time.Time  `json:"opened_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	Status        string     `json:"status"` // "open" or "finished"
	EditableUntil time.Time  `json:"editable_until"`
	QR            *QR        `json:"qr,omitempty"` // only while open
	Counts        Counts     `json:"counts"`
	Marks         []Mark     `json:"marks"`
	// ParentsToTell is how many students' parents would be told of an
	// absence, were it finished now (finished: with the marks as they are).
	ParentsToTell int `json:"parents_to_tell"`
}

// Why the absences of a lesson aren't told to parents (spec 43.4).
const (
	doubtNobody = "nobody is marked present or late: the attendance may not have been taken"
	doubtMost   = "the attendance closed by itself with more than half of the group absent: it may not have been taken to the end"
)

// Doubt says why a finished attendance doesn't look taken ("": it does):
// nobody was there, or it closed by itself and most are absent. The parents of
// students nobody marked (pending until the finish) aren't told of an absence
// then; one that a teacher or an admin marked is always told.
func Doubt(there, absent int, byItself bool) string {
	switch {
	case there == 0 && absent > 0:
		return doubtNobody
	case byItself && absent > there:
		return doubtMost
	}
	return ""
}

// QR is what the teacher's device needs to draw codes (see token.go).
type QR struct {
	Secret        string    `json:"secret"` // base64url, no padding
	WindowSeconds int       `json:"window_seconds"`
	ServerTime    time.Time `json:"server_time"` // lets the app correct its clock
}

type Counts struct {
	Total   int `json:"total"`
	Present int `json:"present"`
	Late    int `json:"late"`
	Absent  int `json:"absent"`
	Pending int `json:"pending"`
}

type Mark struct {
	ClientID  int32      `json:"client_id"`
	FirstName string     `json:"first_name"`
	LastName  string     `json:"last_name"`
	State     string     `json:"state"`
	Source    *string    `json:"source"` // "scan", "teacher", "admin", "auto"; null while pending
	ScannedAt *time.Time `json:"scanned_at"`
	// Admin panel only: the latest write of this mark to HolliHop.
	HolliHop *Write `json:"hollihop,omitempty"`
}

// ScanResult is what the student's screen shows after a scan.
type ScanResult struct {
	State     string    `json:"state"`   // "present" or "late"
	Already   bool      `json:"already"` // they had scanned before
	GroupName string    `json:"group_name"`
	At        time.Time `json:"at"`
}

type Service struct {
	pool    *pgxpool.Pool
	lessons *lessons.Service
	now     func() time.Time
	xp      func(context.Context, gamification.Event) // nil: no XP (spec 27)
}

// WithXP awards XP for being at the lesson (spec 27).
func (s *Service) WithXP(award func(context.Context, gamification.Event)) *Service {
	s.xp = award
	return s
}

// WithClock makes the service read the time from now instead of the wall
// clock, so a caller (a test) can pin the moment attendance is taken.
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

func NewService(pool *pgxpool.Pool, lessonsSvc *lessons.Service) *Service {
	return &Service{pool: pool, lessons: lessonsSvc, now: time.Now}
}

// Open starts attendance for one of the teacher's lessons, or returns the
// session already started for it (by this or another teacher of the lesson),
// so reopening the app never loses the QR.
func (s *Service) Open(ctx context.Context, teacherID, groupID int32, day time.Time) (Session, error) {
	lesson, err := s.teacherLesson(ctx, teacherID, groupID, day)
	if err != nil {
		return Session{}, err
	}
	q := attendancedb.New(s.pool)
	if existing, err := q.SessionByLesson(ctx, attendancedb.SessionByLessonParams{GroupID: groupID, Date: date(day)}); err == nil {
		return s.get(ctx, existing.ID)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Session{}, fmt.Errorf("find session: %w", err)
	}

	if !lesson.Attendance {
		return Session{}, ErrDisabled
	}
	now := s.now()
	if opens := lesson.StartsAt.Add(-lessons.OpensBefore); now.Before(opens) {
		return Session{}, &TooEarlyError{OpensAt: opens}
	}
	if now.After(lesson.EndsAt) {
		return Session{}, ErrLessonOver
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return Session{}, err
	}
	var id pgtype.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := attendancedb.New(tx)
		row, err := q.CreateSession(ctx, attendancedb.CreateSessionParams{
			GroupID: groupID, Date: date(day), TeacherID: teacherID, Secret: secret,
			StartsAt: ts(lesson.StartsAt), EndsAt: ts(lesson.EndsAt), OpenedAt: ts(now),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // created concurrently; picked up below
		}
		if err != nil {
			return fmt.Errorf("create session: %w", err)
		}
		id = row.ID
		_, err = q.InsertRoster(ctx, attendancedb.InsertRosterParams{SessionID: row.ID, At: ts(now), GroupID: groupID, Date: date(day)})
		if err != nil {
			return fmt.Errorf("roster: %w", err)
		}
		return nil
	})
	if err != nil {
		return Session{}, err
	}
	if !id.Valid {
		existing, err := q.SessionByLesson(ctx, attendancedb.SessionByLessonParams{GroupID: groupID, Date: date(day)})
		if err != nil {
			return Session{}, fmt.Errorf("find session: %w", err)
		}
		id = existing.ID
	}
	return s.get(ctx, id)
}

// Get returns a session to a teacher of its lesson.
func (s *Service) Get(ctx context.Context, teacherID int32, sessionID string) (Session, error) {
	id, err := s.authorize(ctx, teacherID, sessionID)
	if err != nil {
		return Session{}, err
	}
	return s.get(ctx, id)
}

// Finish closes the session: everyone who hasn't scanned is marked absent.
// Finishing twice is harmless.
func (s *Service) Finish(ctx context.Context, teacherID int32, sessionID string) (Session, error) {
	id, err := s.authorize(ctx, teacherID, sessionID)
	if err != nil {
		return Session{}, err
	}
	if err := s.finish(ctx, id, "teacher"); err != nil {
		return Session{}, err
	}
	return s.get(ctx, id)
}

// SetMark is a teacher's correction (a dead phone, a mistake), allowed while
// the session is open and until EditWindow after the lesson — except for a
// mark the office already corrected, which stays theirs. Every change is
// audited.
func (s *Service) SetMark(ctx context.Context, teacherID int32, sessionID string, clientID int32, state string) (Session, error) {
	if !validState(state) {
		return Session{}, ErrBadState
	}
	id, err := s.authorize(ctx, teacherID, sessionID)
	if err != nil {
		return Session{}, err
	}
	row, err := attendancedb.New(s.pool).GetSession(ctx, id)
	if err != nil {
		return Session{}, fmt.Errorf("load session: %w", err)
	}
	if s.now().After(row.EndsAt.Time.Add(EditWindow)) {
		return Session{}, ErrEditWindowClosed
	}
	if err := s.setMark(ctx, id, clientID, state, Actor{Kind: ActorTeacher, ID: teacherID}); err != nil {
		return Session{}, err
	}
	return s.get(ctx, id)
}

// Actor is who changes a mark.
type Actor struct {
	Kind string // ActorTeacher or ActorAdmin
	ID   int32  // teacher id, or the admin's HolliHop employee/teacher id
	// Admins only: HolliHop member type ("Employee", "Teacher") and name.
	MemberType string
	Name       string
}

const (
	ActorTeacher = "teacher"
	ActorAdmin   = "admin"
)

func validState(state string) bool {
	return state == StatePresent || state == StateLate || state == StateAbsent
}

// setMark changes one mark, audits it and, once the session is finished,
// queues the change for HolliHop.
func (s *Service) setMark(ctx context.Context, id pgtype.UUID, clientID int32, state string, actor Actor) error {
	now := s.now()
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := attendancedb.New(tx)
		finished, err := q.IsFinished(ctx, id)
		if err != nil {
			return fmt.Errorf("load session: %w", err)
		}
		mark, err := q.GetMarkForUpdate(ctx, attendancedb.GetMarkForUpdateParams{SessionID: id, StudentClientID: clientID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotInRoster
		}
		if err != nil {
			return fmt.Errorf("load mark: %w", err)
		}
		// The same mark again changes nothing, except on one the closing set:
		// then a person confirms it, and an absence's parents are told (spec 43).
		if mark.State == state && mark.Source.String != "auto" {
			return nil
		}
		if actor.Kind == ActorTeacher && mark.Source.String == ActorAdmin {
			return ErrSetByAdmin
		}
		if err := q.SetMark(ctx, attendancedb.SetMarkParams{State: state, Source: pgtype.Text{String: actor.Kind, Valid: true}, At: ts(now), SessionID: id, StudentClientID: clientID}); err != nil {
			return fmt.Errorf("set mark: %w", err)
		}
		audit := attendancedb.InsertAuditParams{
			SessionID: id, StudentClientID: clientID, ActorKind: actor.Kind, ActorID: pgtype.Int4{Int32: actor.ID, Valid: true},
			FromState: mark.State, ToState: state, At: ts(now),
		}
		if actor.Kind == ActorAdmin {
			audit.ActorMemberType = pgtype.Text{String: actor.MemberType, Valid: true}
			audit.ActorName = pgtype.Text{String: actor.Name, Valid: true}
		}
		if err := q.InsertAudit(ctx, audit); err != nil {
			return err
		}
		// After the session finished, a change between present/late and
		// absent goes to HolliHop again; present↔late is the same there.
		if !finished || (mark.State == StateAbsent) == (state == StateAbsent) {
			return nil
		}
		if err := q.SupersedePending(ctx, attendancedb.SupersedePendingParams{At: ts(now), SessionID: id, StudentClientID: clientID}); err != nil {
			return fmt.Errorf("supersede write-back: %w", err)
		}
		return q.EnqueueMark(ctx, attendancedb.EnqueueMarkParams{StudentClientID: clientID, Pass: state == StateAbsent, At: ts(now), SessionID: id})
	})
	if err == nil && s.xp != nil && (state == StatePresent || state == StateLate) {
		s.xp(ctx, gamification.AttendanceEvent(clientID, uuidString(id), now))
	}
	return err
}

// Scan records a student's scan of the teacher's QR (spec 8.3).
func (s *Service) Scan(ctx context.Context, clientID int32, sessionID string, window int64, sig, deviceID string) (ScanResult, error) {
	id, ok := parseUUID(sessionID)
	if !ok {
		return ScanResult{}, ErrInvalidCode
	}
	row, err := attendancedb.New(s.pool).GetSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ScanResult{}, ErrInvalidCode
	}
	if err != nil {
		return ScanResult{}, fmt.Errorf("load session: %w", err)
	}
	if !validSig(row.Secret, uuidString(id), window, sig) {
		return ScanResult{}, ErrInvalidCode
	}
	now := s.now()
	if !freshWindow(window, now) {
		return ScanResult{}, ErrCodeExpired
	}
	if row.FinishedAt.Valid || now.After(row.EndsAt.Time.Add(lessons.ClosesAfter)) {
		return ScanResult{}, ErrSessionClosed
	}

	res := ScanResult{GroupName: row.GroupName, At: now}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := attendancedb.New(tx)
		mark, err := q.GetMarkForUpdate(ctx, attendancedb.GetMarkForUpdateParams{SessionID: id, StudentClientID: clientID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotInRoster
		}
		if err != nil {
			return fmt.Errorf("load mark: %w", err)
		}
		switch mark.State {
		case StatePresent, StateLate:
			res.State, res.Already = mark.State, true
			return nil
		case StateAbsent:
			return ErrMarkedAbsent
		}

		res.State = StatePresent
		if now.After(row.StartsAt.Time.Add(LateAfter)) {
			res.State = StateLate
		}
		n, err := q.ScanMark(ctx, attendancedb.ScanMarkParams{
			State: res.State, At: ts(now), DeviceID: pgtype.Text{String: deviceID, Valid: true},
			SessionID: id, StudentClientID: clientID,
		})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrDeviceUsed
		}
		if err != nil {
			return fmt.Errorf("record scan: %w", err)
		}
		if n == 0 {
			return ErrSessionClosed // finished between the checks above and now
		}
		return q.InsertAudit(ctx, attendancedb.InsertAuditParams{
			SessionID: id, StudentClientID: clientID, ActorKind: "student", ActorID: pgtype.Int4{Int32: clientID, Valid: true},
			FromState: StatePending, ToState: res.State, At: ts(now),
		})
	})
	if err != nil {
		return ScanResult{}, err
	}
	if !res.Already && s.xp != nil {
		s.xp(ctx, gamification.AttendanceEvent(clientID, sessionID, now))
	}
	return res, nil
}

// FinishDue finishes open sessions whose lesson ended more than ClosesAfter
// ago (spec 8.1). The worker calls it every minute.
func (s *Service) FinishDue(ctx context.Context) (int, error) {
	ids, err := attendancedb.New(s.pool).DueSessions(ctx, ts(s.now().Add(-lessons.ClosesAfter)))
	if err != nil {
		return 0, fmt.Errorf("due sessions: %w", err)
	}
	for _, id := range ids {
		if err := s.finish(ctx, id, "auto"); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (s *Service) finish(ctx context.Context, id pgtype.UUID, by string) error {
	now := ts(s.now())
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := attendancedb.New(tx)
		n, err := q.FinishSession(ctx, attendancedb.FinishSessionParams{At: now, FinishedBy: pgtype.Text{String: by, Valid: true}, ID: id})
		if err != nil {
			return fmt.Errorf("finish session: %w", err)
		}
		if n == 0 {
			return nil // already finished
		}
		absent, err := q.MarkPendingAbsent(ctx, attendancedb.MarkPendingAbsentParams{At: now, SessionID: id})
		if err != nil {
			return fmt.Errorf("mark absent: %w", err)
		}
		if len(absent) > 0 {
			if err := q.InsertAbsentAudit(ctx, attendancedb.InsertAbsentAuditParams{SessionID: id, StudentClientIds: absent, At: now}); err != nil {
				return fmt.Errorf("audit absences: %w", err)
			}
		}
		// Queue the whole lesson for HolliHop (spec 8.6).
		if err := q.EnqueueSession(ctx, attendancedb.EnqueueSessionParams{At: now, SessionID: id}); err != nil {
			return fmt.Errorf("queue write-back: %w", err)
		}
		return nil
	})
}

// teacherLesson finds the teacher's lesson of a group on a date. A teacher
// who isn't on the lesson's schedule item has none (spec D12).
func (s *Service) teacherLesson(ctx context.Context, teacherID, groupID int32, day time.Time) (lessons.Lesson, error) {
	list, err := s.lessons.TeacherLessons(ctx, teacherID, day)
	if err != nil {
		return lessons.Lesson{}, err
	}
	for _, l := range list {
		if l.GroupID == groupID {
			return l, nil
		}
	}
	return lessons.Lesson{}, ErrNoLesson
}

// authorize returns the session id if the teacher teaches its lesson.
// Unknown and other teachers' sessions look the same: not found.
func (s *Service) authorize(ctx context.Context, teacherID int32, sessionID string) (pgtype.UUID, error) {
	id, ok := parseUUID(sessionID)
	if !ok {
		return id, ErrNotFound
	}
	row, err := attendancedb.New(s.pool).GetSession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, ErrNotFound
	}
	if err != nil {
		return id, fmt.Errorf("load session: %w", err)
	}
	if _, err := s.teacherLesson(ctx, teacherID, row.GroupID, row.Date.Time); errors.Is(err, ErrNoLesson) {
		return id, ErrNotFound
	} else if err != nil {
		return id, err
	}
	return id, nil
}

// get builds the teacher's view, finishing the session first if it is due —
// so nobody sees an open session the worker hasn't caught up with yet.
func (s *Service) get(ctx context.Context, id pgtype.UUID) (Session, error) {
	q := attendancedb.New(s.pool)
	row, err := q.GetSession(ctx, id)
	if err != nil {
		return Session{}, fmt.Errorf("load session: %w", err)
	}
	now := s.now()
	if !row.FinishedAt.Valid && now.After(row.EndsAt.Time.Add(lessons.ClosesAfter)) {
		if err := s.finish(ctx, id, "auto"); err != nil {
			return Session{}, err
		}
		if row, err = q.GetSession(ctx, id); err != nil {
			return Session{}, fmt.Errorf("load session: %w", err)
		}
	}
	local := now.In(s.lessons.Location())
	marks, err := q.SessionMarks(ctx, attendancedb.SessionMarksParams{SessionID: id,
		Today: date(time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC))})
	if err != nil {
		return Session{}, fmt.Errorf("load marks: %w", err)
	}

	out := Session{
		ID:            uuidString(row.ID),
		GroupID:       row.GroupID,
		GroupName:     row.GroupName,
		Date:          row.Date.Time.Format(time.DateOnly),
		StartsAt:      row.StartsAt.Time,
		EndsAt:        row.EndsAt.Time,
		LateAfter:     row.StartsAt.Time.Add(LateAfter),
		OpenedAt:      row.OpenedAt.Time,
		Status:        "open",
		EditableUntil: row.EndsAt.Time.Add(EditWindow),
		Marks:         make([]Mark, 0, len(marks)),
	}
	if row.FinishedAt.Valid {
		t := row.FinishedAt.Time
		out.FinishedAt, out.Status = &t, "finished"
	} else {
		out.QR = &QR{Secret: encodeSecret(row.Secret), WindowSeconds: WindowSeconds, ServerTime: now}
	}
	byHand, unmarked := 0, 0 // absent, whose parents would be told
	for _, m := range marks {
		if m.InGroup && (m.State == StateAbsent || m.State == StatePending) {
			if s := m.Source.String; m.State == StateAbsent && (s == "teacher" || s == ActorAdmin) {
				byHand++
			} else {
				unmarked++
			}
		}
		mark := Mark{ClientID: m.StudentClientID, FirstName: m.FirstName, LastName: m.LastName, State: m.State}
		if m.Source.Valid {
			src := m.Source.String
			mark.Source = &src
		}
		if m.ScannedAt.Valid {
			t := m.ScannedAt.Time
			mark.ScannedAt = &t
		}
		out.Marks = append(out.Marks, mark)
		out.Counts.Total++
		switch m.State {
		case StatePresent:
			out.Counts.Present++
		case StateLate:
			out.Counts.Late++
		case StateAbsent:
			out.Counts.Absent++
		default:
			out.Counts.Pending++
		}
	}
	// Group ids below zero are the demo's: nobody is told.
	if c := out.Counts; row.GroupID > 0 {
		out.ParentsToTell = byHand
		if Doubt(c.Present+c.Late, c.Absent+c.Pending, row.FinishedBy.String == "auto") == "" {
			out.ParentsToTell += unmarked
		}
	}
	return out, nil
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if len(s) != 36 || u.Scan(s) != nil {
		return pgtype.UUID{}, false
	}
	return u, true
}

func uuidString(u pgtype.UUID) string {
	b := hex.EncodeToString(u.Bytes[:])
	return b[0:8] + "-" + b[8:12] + "-" + b[12:16] + "-" + b[16:20] + "-" + b[20:32]
}
