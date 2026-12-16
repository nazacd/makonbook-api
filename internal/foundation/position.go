package foundation

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
)

// The group's place in the course ("follow the class", spec 41.10, D63).
//
// A group's anchor says "on this day the group was at lesson N". Every lesson
// day held after it, up to yesterday, moves the group one lesson on: a lesson
// day is held when attendance was taken for it, in the app or in HolliHop;
// a group that never takes attendance counts its scheduled lesson days. So
// after the 6th held lesson from an anchor at lesson 1, the group is at
// lesson 7, on that lesson's day and until the next one is held. The
// default anchor is lesson 1 on the later of the group's start (its schedule's
// first day) and the day the course was first imported; it is written the
// first time it is needed, so it never moves. A teacher's "Today: lesson N"
// writes a new anchor (lesson N, today).

// Who set an anchor.
const (
	SetBySchedule = "schedule"
	SetByTeacher  = "teacher"
)

// Counted says what moved a group on since its anchor.
const (
	CountedAttendance = "attendance"
	CountedSchedule   = "schedule"
)

// Position is a group's place in the course today.
type Position struct {
	Lesson      int    `json:"lesson"`
	LessonID    string `json:"lesson_id"`
	Title       string `json:"title"`
	Anchor      Anchor `json:"anchor"`
	Held        int    `json:"held"`         // lessons counted since the anchor
	Counted     string `json:"counted"`      // attendance or schedule
	LessonToday bool   `json:"lesson_today"` // the group has a lesson day today
}

// Anchor is where a group's count starts.
type Anchor struct {
	Lesson    int       `json:"lesson"`
	Since     string    `json:"since"` // a date, YYYY-MM-DD
	SetBy     string    `json:"set_by"`
	TeacherID *int32    `json:"teacher_id"`
	UpdatedAt time.Time `json:"updated_at"`
}

// position is a group's place today, writing its default anchor if it has none.
func (s *Service) position(ctx context.Context, q *foundationdb.Queries, g foundationdb.GroupInfoRow, lc *liveCourse) (Position, error) {
	today := s.today()
	row, err := q.GetPosition(ctx, foundationdb.GetPositionParams{GroupID: g.ID, Course: CourseID})
	if errors.Is(err, pgx.ErrNoRows) {
		first, err := q.FirstImport(ctx)
		if err != nil {
			return Position{}, err
		}
		since := today
		if first.Valid {
			y, m, d := first.Time.In(s.loc).Date()
			since = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
		}
		if g.StartsOn.Valid && g.StartsOn.Time.After(since) {
			since = g.StartsOn.Time
		}
		if err := q.InsertPosition(ctx, foundationdb.InsertPositionParams{GroupID: g.ID, Course: CourseID, Lesson: 1, Since: date(since)}); err != nil {
			return Position{}, err
		}
		row, err = q.GetPosition(ctx, foundationdb.GetPositionParams{GroupID: g.ID, Course: CourseID})
		if err != nil {
			return Position{}, err
		}
	} else if err != nil {
		return Position{}, err
	}
	days, err := q.HeldDays(ctx, foundationdb.HeldDaysParams{GroupID: g.ID, Since: row.Since, Today: date(today)})
	if err != nil {
		return Position{}, err
	}
	p := Position{
		Anchor:  Anchor{Lesson: int(row.Lesson), Since: row.Since.Time.Format(time.DateOnly), SetBy: SetBySchedule, UpdatedAt: row.UpdatedAt.Time},
		Held:    int(days.Held),
		Counted: CountedAttendance, LessonToday: days.LessonToday,
	}
	if row.SetByTeacher.Valid {
		p.Anchor.SetBy, p.Anchor.TeacherID = SetByTeacher, &row.SetByTeacher.Int32
	}
	if !days.TakesAttendance {
		p.Held, p.Counted = int(days.Scheduled), CountedSchedule
	}
	n := len(lc.route.Lessons)
	p.Lesson = min(max(p.Anchor.Lesson+p.Held, 1), n)
	if n > 0 {
		l := lc.route.Lessons[p.Lesson-1]
		p.LessonID, p.Title = l.ID, l.Title
	}
	return p, nil
}
