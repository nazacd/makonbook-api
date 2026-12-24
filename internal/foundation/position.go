package foundation

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
)

// The old count of a group's place ("follow the class", spec 41.10, D63),
// retired by the lesson flow (spec 42.3) and kept only to seed it once.
//
// A group's anchor said "on this day the group was at lesson N". Every lesson
// day held after it, up to yesterday, moved the group one lesson on: a lesson
// day was held when attendance was taken for it, in the app or in HolliHop;
// a group that never took attendance counted its scheduled lesson days. The
// default anchor was lesson 1 on the later of the group's start (its
// schedule's first day) and the day the course was first imported.

// seedLesson is the lesson the old count put a group at when the flow
// replaced it (foundation_flow_cutover: lesson days held up to the day
// before), and the course start that implies, for a group to be seeded: one
// with an anchor, or (the Foundation course only) one whose schedule began
// before the cutover. ok is false for any other. However late it is stored,
// the seed is the same.
func (s *Service) seedLesson(ctx context.Context, q *foundationdb.Queries, g foundationdb.GroupInfoRow, lc *liveCourse) (lesson int, start time.Time, ok bool, err error) {
	cut, err := q.FlowCutover(ctx)
	if err != nil {
		return 0, time.Time{}, false, err
	}
	today := s.today()
	if c := s.dayOf(cut.Time); c.Before(today) {
		today = c
	}
	anchor := 1
	var since time.Time
	row, err := q.GetPosition(ctx, foundationdb.GetPositionParams{GroupID: g.ID, Course: lc.id})
	switch {
	case err == nil:
		anchor, since = int(row.Lesson), row.Since.Time
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, time.Time{}, false, err
	case lc.id != CourseID || !g.StartsOn.Valid:
		return 0, time.Time{}, false, nil
	default:
		if !g.StartsOn.Time.Before(s.dayOf(cut.Time)) {
			return 0, time.Time{}, false, nil
		}
		first, err := q.FirstImport(ctx, lc.id)
		if err != nil {
			return 0, time.Time{}, false, err
		}
		since = today
		if first.Valid {
			since = s.dayOf(first.Time)
		}
		if g.StartsOn.Time.After(since) {
			since = g.StartsOn.Time
		}
	}
	days, err := q.HeldDays(ctx, foundationdb.HeldDaysParams{GroupID: g.ID, Since: date(since), Today: date(today)})
	if err != nil {
		return 0, time.Time{}, false, err
	}
	held := int(days.Held)
	if !days.TakesAttendance {
		held = int(days.Scheduled)
	}
	n := len(lc.route.Lessons)
	if n == 0 {
		return 0, time.Time{}, false, nil
	}
	lesson = min(max(anchor+held, 1), n)
	start = since
	if anchor > 1 {
		cals, err := calendars(ctx, q, []int32{g.ID})
		if err != nil {
			return 0, time.Time{}, false, err
		}
		start = cals[g.ID].back(since, anchor-1)
	}
	return lesson, start, true, nil
}

// dayOf is the school date of an instant, as midnight UTC.
func (s *Service) dayOf(t time.Time) time.Time {
	y, m, d := t.In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
