package foundation

import (
	"context"
	"time"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
)

// A group's lesson days (spec 29.7): its schedule's slots (weekdays between
// a slot's first and last day), with the admins' changes laid over them (a
// day cancelled, a lesson added). The delays (spec 42.6) lay the course's
// places on them.

// maxDays bounds a walk over the calendar (about three years).
const maxDays = 3 * 366

// calendar is one group's lesson days.
type calendar struct {
	slots   []foundationdb.GroupSlotsRow
	changes map[time.Time]string // cancelled or added, by date (midnight UTC)
}

// calendars reads the lesson days of groups.
func calendars(ctx context.Context, q *foundationdb.Queries, groups []int32) (map[int32]*calendar, error) {
	out := map[int32]*calendar{}
	for _, g := range groups {
		out[g] = &calendar{changes: map[time.Time]string{}}
	}
	if len(groups) == 0 {
		return out, nil
	}
	slots, err := q.GroupSlots(ctx, groups)
	if err != nil {
		return nil, err
	}
	for _, s := range slots {
		out[s.GroupID].slots = append(out[s.GroupID].slots, s)
	}
	changes, err := q.GroupExceptions(ctx, groups)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		out[c.GroupID].changes[c.Date.Time] = c.Action
	}
	return out, nil
}

// lesson says whether the group has a lesson on d.
func (c *calendar) lesson(d time.Time) bool {
	switch c.changes[d] {
	case "cancelled":
		return false
	case "added":
		return true
	}
	bit := int16(1) << ((int(d.Weekday()) + 6) % 7) // Mon = 1 … Sun = 64
	for _, s := range c.slots {
		if s.Weekdays&bit != 0 && (!s.BeginDate.Valid || !s.BeginDate.Time.After(d)) && (!s.EndDate.Valid || !s.EndDate.Time.Before(d)) {
			return true
		}
	}
	return false
}

// next is the n-th lesson day (n ≥ 1) on or after from; false when the
// schedule has none within maxDays.
func (c *calendar) next(from time.Time, n int) (time.Time, bool) {
	d := from
	for range maxDays {
		if c.lesson(d) {
			n--
			if n <= 0 {
				return d, true
			}
		}
		d = d.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

// back is the day n lesson days before from (from itself when n ≤ 0, or
// when the schedule has too few).
func (c *calendar) back(from time.Time, n int) time.Time {
	d, out := from, from
	for i := 0; i < maxDays && n > 0; i++ {
		d = d.AddDate(0, 0, -1)
		if c.lesson(d) {
			out = d
			n--
		}
	}
	return out
}
