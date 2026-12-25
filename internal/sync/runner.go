// Package sync mirrors HolliHop into MakonBook's database (spec 6): it fetches
// teachers, groups, students, enrollments and lesson days, applies them in one
// transaction, and keeps a log of runs.
package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/sync/syncdb"
)

// Mode selects how students are pulled. Teachers, groups and enrollments are
// always pulled in full.
type Mode string

const (
	// ModeFull pulls every student; students no longer in HolliHop are
	// deactivated. Run nightly, because incremental pulls miss name changes.
	ModeFull Mode = "full"
	// ModeIncremental pulls only students whose status or contacts changed
	// since the last run.
	ModeIncremental Mode = "incremental"
)

const (
	cursorStudents = "hollihop_students_updated_since"
	// lockKey is the Postgres advisory lock that keeps runs from overlapping.
	lockKey int64 = 0x4d616b6f6e53796e // "MakonSyn"
)

var (
	// ErrAlreadyRunning means another process holds the sync lock.
	ErrAlreadyRunning = errors.New("another sync run is in progress")
	// ErrBlocked means the mass-change guard rejected the run; nothing was
	// written. An admin re-runs it with AllowMassChange once satisfied the
	// change is real.
	ErrBlocked = errors.New("sync blocked by mass-change guard")
)

// Source is the subset of the HolliHop client the sync uses.
type Source interface {
	GetTeachers(ctx context.Context) ([]hollihop.Teacher, error)
	GetEdUnits(ctx context.Context) ([]hollihop.EdUnit, error)
	GetStudents(ctx context.Context, updatedSince string) ([]hollihop.Student, string, error)
	GetEdUnitStudents(ctx context.Context) ([]hollihop.EdUnitStudent, error)
	GetLessonDays(ctx context.Context, from, to string) ([]hollihop.EdUnitDays, error)
	GetStudentDays(ctx context.Context, from, to string) ([]hollihop.EdUnitStudentDays, error)
}

// Guard rejects a run that would deactivate too many people at once — the
// signature of a broken or partial HolliHop response, not of real life
// (spec 6.2).
type Guard struct {
	MaxRatio float64 // of the people active before the run
	MinCount int     // never block for fewer deactivations than this
}

// DefaultGuard blocks runs deactivating more than 10 % of active students or
// teachers, ignoring changes of fewer than 5 people.
var DefaultGuard = Guard{MaxRatio: 0.10, MinCount: 5}

// Check returns an ErrBlocked error describing what would change, or nil.
func (g Guard) Check(res people.Result) error {
	var problems []string
	if n, before := len(res.DeactivatedStudents), res.ActiveStudentsBefore; g.exceeded(before, n) {
		problems = append(problems, fmt.Sprintf("%d of %d active students would be deactivated", n, before))
	}
	if n, before := len(res.DeactivatedTeachers), res.ActiveTeachersBefore; g.exceeded(before, n) {
		problems = append(problems, fmt.Sprintf("%d of %d active teachers would be deactivated", n, before))
	}
	if len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrBlocked, strings.Join(problems, "; "))
	}
	return nil
}

func (g Guard) exceeded(before, deactivated int) bool {
	return deactivated >= g.MinCount && float64(deactivated) > float64(before)*g.MaxRatio
}

// Runner performs sync runs.
type Runner struct {
	Source   Source
	Pool     *pgxpool.Pool
	Notifier alert.Notifier
	Location *time.Location // school time zone: defines "today"
	Guard    Guard
	Log      *slog.Logger
	Now      func() time.Time // for tests; defaults to time.Now
	// AfterRun, when set, runs after each successful run of the loop.
	AfterRun func(ctx context.Context)
}

// Options tweak a single run.
type Options struct {
	// AllowMassChange applies the run even if the guard would block it.
	AllowMassChange bool
}

// Report describes a finished run; it is also what sync_runs.stats stores.
type Report struct {
	RunID       int64         `json:"run_id"`
	Mode        Mode          `json:"mode"`
	Status      string        `json:"status"`
	Duration    time.Duration `json:"duration_ns"`
	Fetched     FetchCounts   `json:"fetched"`
	Skipped     []string      `json:"skipped,omitempty"`
	People      people.Result `json:"people"`
	MassChange  bool          `json:"mass_change_allowed,omitempty"`
	StudentsNow string        `json:"students_cursor,omitempty"`
	// Parents is the trouble with the parents' numbers of a run in
	// words ("" when there is none): HolliHop sent no contact persons at
	// all, or far fewer numbers than are stored.
	Parents string `json:"parents,omitempty"`
}

type FetchCounts struct {
	Teachers    int `json:"teachers"`
	Groups      int `json:"groups"`
	Students    int `json:"students"`
	Enrollments int `json:"enrollments"`
	LessonDays  int `json:"lesson_days"`
	// HolliHop's per-student marks: 120 days back on full runs, 7 on
	// incremental ones.
	AttendanceRecords int `json:"attendance_records"`
}

// Run status values, as stored in sync_runs.status.
const (
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
	StatusBlocked   = "blocked"
)

// Run performs one sync. An incremental run without a stored cursor (first
// run ever) becomes a full run.
func (r *Runner) Run(ctx context.Context, mode Mode, opts Options) (Report, error) {
	conn, err := r.Pool.Acquire(ctx)
	if err != nil {
		return Report{}, fmt.Errorf("acquire connection: %w", err)
	}
	defer conn.Release()

	locked, err := syncdb.New(conn).TryLock(ctx, lockKey)
	if err != nil {
		return Report{}, fmt.Errorf("take sync lock: %w", err)
	}
	if !locked {
		return Report{}, ErrAlreadyRunning
	}
	// Bookkeeping must survive the caller cancelling (e.g. shutdown) so the
	// run is recorded as failed instead of staying "running" forever.
	bg := context.WithoutCancel(ctx)
	defer func() { _, _ = syncdb.New(conn).Unlock(bg, lockKey) }()

	q := syncdb.New(r.Pool)
	since := ""
	if mode == ModeIncremental {
		since, err = q.GetCursor(ctx, cursorStudents)
		if errors.Is(err, pgx.ErrNoRows) {
			mode = ModeFull
		} else if err != nil {
			return Report{}, fmt.Errorf("read cursor: %w", err)
		}
	}

	runID, err := q.CreateRun(ctx, string(mode))
	if err != nil {
		return Report{}, fmt.Errorf("record run: %w", err)
	}
	start := r.now()
	rep := Report{RunID: runID, Mode: mode, MassChange: opts.AllowMassChange}

	runErr := r.run(ctx, &rep, since, opts)

	rep.Duration = r.now().Sub(start)
	rep.Status = StatusSucceeded
	trouble, words := parentsTrouble(rep)
	rep.Parents = words
	errText := ""
	switch {
	case errors.Is(runErr, ErrBlocked):
		rep.Status, errText = StatusBlocked, runErr.Error()
	case runErr != nil:
		rep.Status, errText = StatusFailed, runErr.Error()
	}

	stats, _ := json.Marshal(rep)
	if err := q.FinishRun(bg, syncdb.FinishRunParams{ID: runID, Status: rep.Status, Stats: stats, Error: errText}); err != nil {
		r.Log.Error("record sync run result", slog.Int64("run_id", runID), slog.Any("err", err))
	}
	r.alertOnChange(bg, q, rep, errText)
	r.alertParents(bg, q, rep, trouble)
	return rep, runErr
}

// The troubles with the parents' numbers.
const (
	troubleNotSent = "not_sent" // HolliHop sends no contact persons
	troubleHeld    = "held"     // the guard holds deletions back
	// troubleAgain: the admins are reminded of one that holds this often.
	troubleAgain = 7 * 24 * time.Hour
)

// parentsTrouble says what is wrong with the parents' numbers of a run: the
// trouble, and in words.
func parentsTrouble(rep Report) (trouble, words string) {
	p := rep.People
	switch k := p.ParentPhonesKept; {
	case rep.Mode == ModeFull && rep.Fetched.Students > 0 && p.ParentsNotSent == rep.Fetched.Students:
		return troubleNotSent, fmt.Sprintf("HolliHop sent no contact persons (the Agents field) for any of the %d students: the parents' numbers can't be read, and the stored ones stay as they are",
			rep.Fetched.Students)
	case k != nil:
		lately := ""
		if k.DroppedLastDay > 0 {
			lately = fmt.Sprintf(" (%d more went in the last 24 hours)", k.DroppedLastDay)
		}
		return troubleHeld, fmt.Sprintf("this run would have dropped %d of the %d stored parents' numbers%s, so it dropped none; added and changed numbers went in",
			k.WouldDrop, k.Stored, lately)
	}
	return "", ""
}

// alertParents tells the admins about a trouble with the parents' numbers:
// when it starts, and every troubleAgain while it holds. A full run without
// it ends it. A message that couldn't be sent is tried at the next run.
func (r *Runner) alertParents(ctx context.Context, q *syncdb.Queries, rep Report, trouble string) {
	if rep.Status != StatusSucceeded {
		return
	}
	warn := func(what string, err error) {
		if err != nil {
			r.Log.Warn("sync: "+what, slog.Any("err", err))
		}
	}
	if rep.Mode == ModeFull {
		warn("end the troubles with the parents' numbers", q.ClearTroubles(ctx, trouble))
	}
	if trouble == "" {
		return
	}
	r.Log.Warn("sync: the parents' numbers", slog.Int64("run_id", rep.RunID), slog.String("trouble", rep.Parents))
	told, err := q.TroubleTold(ctx, trouble)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		warn("read when the admins were told of the parents' numbers", err)
		return
	}
	if err == nil && r.now().Sub(told.Time) < troubleAgain {
		return
	}
	msg := fmt.Sprintf("MakonBook sync (run %d, %s): %s.", rep.RunID, rep.Mode, rep.Parents)
	if trouble == troubleHeld {
		msg += " If this is a real change in HolliHop, re-run with: makonbook sync full --allow-mass-change"
	} else {
		msg += " Check that the API key may read contact persons. Until then the parents' messages use the stored numbers."
	}
	if err := r.Notifier.Notify(ctx, msg); err != nil {
		warn("send sync alert", err)
		return
	}
	warn("record that the admins were told", q.SaveTroubleTold(ctx, syncdb.SaveTroubleToldParams{Trouble: trouble, Now: pgtype.Timestamptz{Time: r.now(), Valid: true}}))
}

func (r *Runner) run(ctx context.Context, rep *Report, since string, opts Options) error {
	var f fetched
	var err error
	if f.teachers, err = r.Source.GetTeachers(ctx); err != nil {
		return err
	}
	if f.units, err = r.Source.GetEdUnits(ctx); err != nil {
		return err
	}
	var now string
	if f.students, now, err = r.Source.GetStudents(ctx, since); err != nil {
		return err
	}
	if f.enrollments, err = r.Source.GetEdUnitStudents(ctx); err != nil {
		return err
	}
	today := dateIn(r.now(), r.Location)
	daysFrom, daysTo := today.AddDate(0, 0, -lessons.WindowBack), today.AddDate(0, 0, lessons.WindowForward)
	if f.lessonDays, err = r.Source.GetLessonDays(ctx, daysFrom.Format(time.DateOnly), daysTo.Format(time.DateOnly)); err != nil {
		return err
	}
	days, daySkips := buildLessonDays(f.lessonDays)

	back := attendance.RecordsBackIncremental
	if rep.Mode == ModeFull {
		back = attendance.RecordsBackFull
	}
	recordsFrom := today.AddDate(0, 0, -back)
	// The attendance table is a convenience: if HolliHop fails on it, the
	// people sync still goes ahead and the stored records stay as they are.
	if f.studentDays, err = r.Source.GetStudentDays(ctx, recordsFrom.Format(time.DateOnly), today.Format(time.DateOnly)); err != nil {
		if ctx.Err() != nil {
			return err
		}
		r.Log.Warn("fetch attendance records failed; keeping the stored ones", slog.Any("err", err))
		f.studentDays = nil
	}
	records, recordSkips := buildRecords(f.studentDays)
	rep.Fetched = FetchCounts{len(f.teachers), len(f.units), len(f.students), len(f.enrollments), len(days), len(records)}
	rep.StudentsNow = now

	// An empty answer for data that is never empty is a HolliHop problem,
	// not a school with no teachers.
	if len(f.teachers) == 0 || len(f.units) == 0 || len(f.enrollments) == 0 ||
		(rep.Mode == ModeFull && len(f.students) == 0) {
		return fmt.Errorf("HolliHop returned an empty list (%+v); refusing to apply", rep.Fetched)
	}

	snap, skipped := buildSnapshot(f, today)
	snap.StudentsComplete, snap.AllowMassChange = rep.Mode == ModeFull, opts.AllowMassChange
	skipped = append(skipped, daySkips...)
	skipped = append(skipped, recordSkips...)
	rep.Skipped = skipped
	for _, s := range skipped {
		r.Log.Warn("sync skipped a HolliHop row", slog.String("row", s))
	}

	tx, err := r.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	snap.SupportRights = func(ctx context.Context, memberType string, memberID int32) (scope.Offices, error) {
		return admin.SupportRights(ctx, tx, memberType, memberID)
	}
	if rep.People, err = people.Apply(ctx, tx, snap); err != nil {
		return err
	}
	// Self-registered accounts that enrolled stay signed in (spec 21).
	for _, l := range rep.People.Linked {
		if err := auth.MoveStudent(ctx, tx, l.SelfID, l.ClientID); err != nil {
			return err
		}
	}
	if err := r.Guard.Check(rep.People); err != nil && !opts.AllowMassChange {
		return err // deferred rollback discards everything
	}
	// No lesson days at all over three weeks means a bad answer, not a
	// school on holiday: keep the days we have rather than wipe them.
	if len(days) == 0 {
		r.Log.Warn("HolliHop returned no lesson days; keeping the stored ones")
	} else if err := lessons.ApplyDays(ctx, tx, daysFrom, daysTo, days); err != nil {
		return err
	}
	// Likewise for attendance records.
	if len(records) == 0 {
		r.Log.Warn("HolliHop returned no attendance records; keeping the stored ones")
	} else if err := attendance.ApplyRecords(ctx, tx, recordsFrom, today, records); err != nil {
		return err
	}
	// The cursor moves only together with the data it describes.
	if err := syncdb.New(tx).SetCursor(ctx, syncdb.SetCursorParams{Name: cursorStudents, Value: now}); err != nil {
		return fmt.Errorf("save cursor: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	for _, l := range rep.People.Linked {
		r.Log.Info("self-registered account enrolled", slog.Int("self_id", int(l.SelfID)), slog.Int("client_id", int(l.ClientID)))
	}
	for _, j := range rep.People.JoinedTeachers {
		r.Log.Info("support teacher's account joined to their HolliHop card", slog.Int("account_id", int(j.AccountID)), slog.Int("teacher_id", int(j.TeacherID)))
	}
	for _, j := range rep.People.JoinsFailed {
		r.Log.Error("support teacher's account not joined; it waits in the panel (Support, Same phone)",
			slog.Int("account_id", int(j.AccountID)), slog.Int("teacher_id", int(j.TeacherID)), slog.String("err", j.Error))
	}
	return nil
}

// alertOnChange notifies admins when the sync starts failing or is blocked,
// and when it recovers — not on every run of a long outage.
func (r *Runner) alertOnChange(ctx context.Context, q *syncdb.Queries, rep Report, errText string) {
	prev, err := q.PreviousRunStatus(ctx, rep.RunID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		r.Log.Warn("read previous sync status", slog.Any("err", err))
		return
	}

	var msg string
	switch {
	case rep.Status == StatusBlocked && prev != StatusBlocked:
		msg = fmt.Sprintf("MakonBook sync is BLOCKED (run %d): %s.\nNothing was changed. If this is a real change in HolliHop, re-run with: makonbook sync full --allow-mass-change", rep.RunID, errText)
	case rep.Status == StatusFailed && prev != StatusFailed:
		msg = fmt.Sprintf("MakonBook sync FAILED (run %d, %s): %s", rep.RunID, rep.Mode, errText)
	case rep.Status == StatusSucceeded && (prev == StatusFailed || prev == StatusBlocked):
		msg = fmt.Sprintf("MakonBook sync recovered (run %d, %s).", rep.RunID, rep.Mode)
	default:
		return
	}
	if err := r.Notifier.Notify(ctx, msg); err != nil {
		r.Log.Warn("send sync alert", slog.Any("err", err))
	}
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}
