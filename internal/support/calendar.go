package support

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// When a support teacher is free and a student isn't (spec 36.7): the one
// place that says where a teacher's booking may be. A support teacher is free
// inside their weekly hours but for their other sessions, their homework
// checks (43.3) and the lessons they teach themselves. A student is busy in
// their own lessons and support sessions.
//
// The owner hasn't confirmed yet that the time comes from the weekly hours:
// changing that is changing freeAt and slots.

const (
	bookDays   = 14               // teachers book today and the days after it, this many in all
	slotStep   = 30               // minutes: free times start on the clock's half hours…
	slotRound  = 5                // …and right after something that ends, on the next five minutes
	checkTakes = 15 * time.Minute // a homework check keeps the support teacher this long in the lesson (homework.ClashWindow)
	nearestMax = 3
)

// The kinds of what stands at a time.
const (
	busyLesson  = "lesson"         // a lesson of the student's groups
	busySupport = "support"        // another support session
	busyCheck   = "homework_check" // the support teacher checks homework in a lesson
	busyOwn     = "support_lesson" // the support teacher teaches a group themselves
)

// Busy is something a person has at a time.
type Busy struct {
	Kind     string    `json:"kind"` // lesson | support
	Name     string    `json:"name"` // the group's, or the topic's
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	session  pgtype.UUID
}

func (b Busy) meets(start, end time.Time) bool {
	return b.StartsAt.Before(end) && b.EndsAt.After(start)
}

// calendar is what support teachers and students have between two times.
type calendar struct {
	s        *Service
	from, to time.Time
	hours    map[int32][]Window
	support  map[int32][]Busy
	students map[int32][]Busy
}

// calendar reads what the support teachers and the students have between two
// times.
func (s *Service) calendar(ctx context.Context, q *supportdb.Queries, supports, students []int32, from, to time.Time) (*calendar, error) {
	c := &calendar{s: s, from: from, to: to, support: map[int32][]Busy{}, students: map[int32][]Busy{}}
	var err error
	if c.hours, err = s.hours(ctx, q, supports); err != nil {
		return nil, err
	}
	sessions, err := q.SessionsBetween(ctx, supportdb.SessionsBetweenParams{TeacherIds: supports, Since: ts(from), Until: ts(to)})
	if err != nil {
		return nil, err
	}
	for _, r := range sessions {
		c.support[r.TeacherID] = append(c.support[r.TeacherID], Busy{Kind: busySupport, Name: r.TopicName,
			StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(), session: r.ID})
	}
	own, err := q.StudentSessionsBetween(ctx, supportdb.StudentSessionsBetweenParams{StudentIds: students, Since: ts(from), Until: ts(to)})
	if err != nil {
		return nil, err
	}
	for _, r := range own {
		c.students[r.StudentClientID] = append(c.students[r.StudentClientID], Busy{Kind: busySupport, Name: r.TopicName,
			StartsAt: r.StartsAt.Time.UTC(), EndsAt: r.EndsAt.Time.UTC(), session: r.ID})
	}
	if err := c.readLessons(ctx, q, supports, students); err != nil {
		return nil, err
	}
	for _, m := range []map[int32][]Busy{c.support, c.students} {
		for id := range m {
			sort.SliceStable(m[id], func(i, j int) bool { return m[id][i].StartsAt.Before(m[id][j].StartsAt) })
		}
	}
	return c, nil
}

func (s *Service) day(t time.Time) pgtype.Date {
	y, m, d := t.In(s.location).Date()
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

// at is a time of a school day.
func (s *Service) at(day time.Time, minutes int) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, minutes, 0, 0, s.location).UTC()
}

func minutesOf(t pgtype.Time) int { return int(t.Microseconds / 60_000_000) }

// readLessons adds the lessons of the students' groups, those the support
// teachers teach, and the checks they go to.
func (c *calendar) readLessons(ctx context.Context, q *supportdb.Queries, supports, students []int32) error {
	since, until := c.s.day(c.from), c.s.day(c.to)
	enrolled, err := q.EnrollmentsOf(ctx, supportdb.EnrollmentsOfParams{StudentIds: students, Since: since})
	if err != nil {
		return err
	}
	inGroup := map[int32][]supportdb.EnrollmentsOfRow{}
	groups := []int32{}
	for _, e := range enrolled {
		inGroup[e.GroupID] = append(inGroup[e.GroupID], e)
		groups = append(groups, e.GroupID)
	}
	attachments, err := q.LiveAttachments(ctx)
	if err != nil {
		return err
	}
	supportOf := map[int32]int32{}
	teachers := slices.Clone(supports)
	for _, a := range attachments {
		supportOf[a.TeacherID] = a.SupportTeacherID
		if slices.Contains(supports, a.SupportTeacherID) {
			teachers = append(teachers, a.TeacherID)
		}
	}
	taught, err := q.GroupsTaughtBy(ctx, supportdb.GroupsTaughtByParams{TeacherIds: teachers, Since: since})
	if err != nil {
		return err
	}
	groups = append(groups, taught...)
	slices.Sort(groups)
	rows, err := q.LessonPeriods(ctx, supportdb.LessonPeriodsParams{GroupIds: slices.Compact(groups), Since: since, Until: until})
	if err != nil {
		return err
	}
	for i := 0; i < len(rows); {
		// One group's day at a time.
		j := i
		for j < len(rows) && rows[j].GroupID == rows[i].GroupID && rows[j].Day == rows[i].Day {
			j++
		}
		c.addDay(rows[i:j], supports, inGroup[rows[i].GroupID], supportOf)
		i = j
	}
	return nil
}

// addDay adds a group's lesson of a day, a row for each of its periods.
func (c *calendar) addDay(periods []supportdb.LessonPeriodsRow, supports []int32, enrolled []supportdb.EnrollmentsOfRow, supportOf map[int32]int32) {
	first := periods[0]
	day := first.Day.Time
	weekday := (int(day.Weekday()) + 6) % 7 // Monday 0
	teachers := []int32{}
	for _, p := range periods {
		// A lesson moved to a day the group doesn't usually have is everybody's,
		// whatever days a student comes on.
		moved := p.Weekdays&(1<<weekday) == 0
		b := Busy{Kind: busyLesson, Name: p.GroupName, StartsAt: c.s.at(day, minutesOf(p.BeginTime)), EndsAt: c.s.at(day, minutesOf(p.EndTime))}
		for _, e := range enrolled {
			if (e.BeginDate.Valid && e.BeginDate.Time.After(day)) || (e.EndDate.Valid && e.EndDate.Time.Before(day)) ||
				(e.Weekdays != 0 && !moved && e.Weekdays&(1<<weekday) == 0) || slices.Contains(c.students[e.StudentClientID], b) {
				continue
			}
			c.students[e.StudentClientID] = append(c.students[e.StudentClientID], b)
		}
		b.Kind = busyOwn
		for _, id := range supports {
			if slices.Contains(p.TeacherIds, id) {
				c.support[id] = append(c.support[id], b)
			}
		}
		teachers = append(teachers, p.TeacherIds...)
	}
	if lessons.Online(first.LearningType, first.Office) {
		return // no classroom, no check
	}
	// The check is the support teacher's of the first of the day's teachers
	// with one (homework.Service.plan).
	slices.Sort(teachers)
	for _, t := range teachers {
		id, ok := supportOf[t]
		if !ok {
			continue
		}
		if slices.Contains(supports, id) {
			start := c.s.at(day, minutesOf(first.BeginTime))
			c.support[id] = append(c.support[id], Busy{Kind: busyCheck, Name: first.GroupName, StartsAt: start, EndsAt: start.Add(checkTakes)})
		}
		return
	}
}

// supportHas is what a support teacher has then, but for one session.
func (c *calendar) supportHas(support int32, start, end time.Time, but pgtype.UUID) *Busy {
	for i, b := range c.support[support] {
		if b.meets(start, end) && (!but.Valid || b.session != but) {
			return &c.support[support][i]
		}
	}
	return nil
}

// freeAt: the support teacher can give a session then, not counting one of
// theirs.
func (c *calendar) freeAt(support int32, start, end time.Time, but pgtype.UUID) bool {
	return c.s.inHours(c.hours[support], start, end) && c.supportHas(support, start, end, but) == nil
}

// studentHas is what a student has then, but for one session.
func (c *calendar) studentHas(student int32, start, end time.Time, but pgtype.UUID) []Busy {
	var out []Busy
	for _, b := range c.students[student] {
		if b.meets(start, end) && (!but.Valid || b.session != but) {
			out = append(out, b)
		}
	}
	return out
}

// Slot is a free time of a support teacher.
type Slot struct {
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Suits    bool      `json:"suits"` // none of the chosen students is busy
	Busy     []int32   `json:"busy"`  // the students who are
}

// leaving is what a session to be moved leaves behind: its own place counts as
// free for the support teacher (support) and for its students (students).
type leaving struct{ support, students pgtype.UUID }

func (c *calendar) busyOf(students []int32, start, end time.Time, but pgtype.UUID) []int32 {
	out := []int32{}
	for _, id := range students {
		if len(c.studentHas(id, start, end, but)) > 0 {
			out = append(out, id)
		}
	}
	return out
}

// slots are a support teacher's free times that start after a moment, by
// time: at the clock's half hours, and right after something that ends.
// students are looked at, chosen are those it must suit.
func (c *calendar) slots(support int32, minutes int, after time.Time, students, chosen []int32, but leaving) []Slot {
	out := []Slot{}
	first := c.s.day(c.from).Time
	for d := range bookDays {
		day := first.AddDate(0, 0, d)
		weekday := (int(day.Weekday())+6)%7 + 1
		for _, w := range c.hours[support] {
			if w.Weekday != weekday {
				continue
			}
			from, _ := parseClock(w.Starts)
			to, _ := parseClock(w.Ends)
			for m := from; m+minutes <= to; {
				start, end := c.s.at(day, m), c.s.at(day, m+minutes)
				if b := c.supportHas(support, start, end, but.support); b != nil {
					// Free again when that ends.
					next := int(b.EndsAt.Sub(c.s.at(day, 0)) / time.Minute)
					m = max(m+slotRound, (next+slotRound-1)/slotRound*slotRound)
					continue
				}
				if start.After(after) {
					busy := c.busyOf(students, start, end, but.students)
					suits := true
					for _, id := range busy {
						suits = suits && !slices.Contains(chosen, id)
					}
					out = append(out, Slot{StartsAt: start, EndsAt: end, Suits: suits, Busy: busy})
				}
				m = (m/slotStep + 1) * slotStep
			}
		}
	}
	return out
}

// bestFirst puts the times that suit all the chosen students first, then
// those with the fewest of them busy, each by time.
func bestFirst(in []Slot, chosen []int32) []Slot {
	busy := func(s Slot) int {
		n := 0
		for _, id := range s.Busy {
			if slices.Contains(chosen, id) {
				n++
			}
		}
		return n
	}
	sort.SliceStable(in, func(i, j int) bool {
		a, b := busy(in[i]), busy(in[j])
		return a < b || (a == b && in[i].StartsAt.Before(in[j].StartsAt))
	})
	return in
}

// nearest are the free times that suit every student and are the closest to
// a wanted one, by time.
func (c *calendar) nearest(support int32, minutes int, after, wanted time.Time, students []int32, but leaving) []Slot {
	free := slices.DeleteFunc(c.slots(support, minutes, after, students, students, but), func(s Slot) bool { return !s.Suits || s.StartsAt.Equal(wanted) })
	sort.SliceStable(free, func(i, j int) bool { return free[i].StartsAt.Sub(wanted).Abs() < free[j].StartsAt.Sub(wanted).Abs() })
	free = free[:min(len(free), nearestMax)]
	sort.Slice(free, func(i, j int) bool { return free[i].StartsAt.Before(free[j].StartsAt) })
	return free
}

// SlotError is a time that can't be had: the support teacher isn't free, or
// a student isn't (Clashes), with the nearest times that would do.
type SlotError struct {
	Message string
	Clashes []Clash
	Nearest []Slot
}

func (e *SlotError) Error() string { return e.Message }

// Clash is a student who has something else at the time.
type Clash struct {
	Student Person `json:"student"`
	Busy    Busy   `json:"busy"`
}

// check says whether a support teacher can have the students then
// (*SlotError otherwise).
func (c *calendar) check(support int32, start, end, after time.Time, students []int32, names map[int32]string, but leaving) error {
	minutes := int(end.Sub(start) / time.Minute)
	if !c.freeAt(support, start, end, but.support) {
		return &SlotError{Message: "This time is not free any more. Please choose another one.", Clashes: []Clash{},
			Nearest: c.nearest(support, minutes, after, start, students, but)}
	}
	clashes := c.clashes(students, start, end, names, but.students)
	if len(clashes) == 0 {
		return nil
	}
	return &SlotError{Message: clashText(clashes) + " Please choose another time.", Clashes: clashes,
		Nearest: c.nearest(support, minutes, after, start, students, but)}
}

func (c *calendar) clashes(students []int32, start, end time.Time, names map[int32]string, but pgtype.UUID) []Clash {
	out := []Clash{}
	for _, id := range students {
		for _, b := range c.studentHas(id, start, end, but) {
			out = append(out, Clash{Student: Person{id, names[id]}, Busy: b})
		}
	}
	return out
}

// clashText: "Ali Valiyev has English B then." or "3 students have lessons then."
func clashText(clashes []Clash) string {
	who := map[int32]bool{}
	for _, c := range clashes {
		who[c.Student.ID] = true
	}
	if len(who) > 1 {
		return fmt.Sprintf("%d students have something else then.", len(who))
	}
	what := clashes[0].Busy.Name
	if clashes[0].Busy.Kind == busySupport {
		what = "another support lesson"
	}
	return clashes[0].Student.Name + " has " + what + " then."
}
