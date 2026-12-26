package parentpages

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/parentpages/parentpagesdb"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// GroupSubject is a group with what it is taught.
type GroupSubject struct {
	Group
	Subject *satresults.Subject `json:"subject"`
}

// Teacher is a teacher of the child's, with how to reach them.
type Teacher struct {
	ID       int32          `json:"id"`
	Name     string         `json:"name"`
	PhotoURL *string        `json:"photo_url"`
	Phone    *string        `json:"phone"`
	Telegram *string        `json:"telegram"`
	Groups   []GroupSubject `json:"groups"`
}

// SupportTeacher is one who serves a teacher of the child's: never a number.
type SupportTeacher struct {
	ID       int32          `json:"id"`
	Name     string         `json:"name"`
	PhotoURL *string        `json:"photo_url"`
	Groups   []GroupSubject `json:"groups"`
}

// Teachers is the teachers' page.
type Teachers struct {
	Teachers        []Teacher        `json:"teachers"`
	SupportTeachers []SupportTeacher `json:"support_teachers"`
	School          School           `json:"school"`
}

// School is how to reach the school.
type School struct {
	Phone *string `json:"phone"`
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func photoURL(id string) *string {
	if id == "" {
		return nil
	}
	return orNull("/v1/photos/" + id)
}

// Teachers reads who teaches the child now, and how to reach them.
func (s *Service) Teachers(ctx context.Context, child int32) (Teachers, error) {
	out := Teachers{Teachers: []Teacher{}, SupportTeachers: []SupportTeacher{}}
	var err error
	if out.School.Phone, err = s.parents.SchoolPhone(ctx); err != nil {
		return Teachers{}, err
	}
	q := parentpagesdb.New(s.pool)
	today := s.homework.SchoolDay()
	day := pgtype.Date{Time: today, Valid: true}
	groups, err := q.ChildGroups(ctx, parentpagesdb.ChildGroupsParams{Student: child, Today: day})
	if err != nil || len(groups) == 0 {
		return out, err
	}
	ids := make([]int32, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	slots, err := q.GroupSlots(ctx, parentpagesdb.GroupSlotsParams{GroupIds: ids, Today: day})
	if err != nil {
		return Teachers{}, err
	}
	taught, err := q.LessonsTaught(ctx, parentpagesdb.LessonsTaughtParams{GroupIds: ids, Since: pgtype.Date{Time: today.AddDate(0, 0, -taughtDays), Valid: true}, Today: day})
	if err != nil {
		return Teachers{}, err
	}
	var all []int32
	for _, r := range slots {
		all = append(all, r.TeacherIds...)
	}
	for _, r := range taught {
		all = append(all, r.TeacherIds...)
	}
	slices.Sort(all)
	cards, err := s.people.TeacherCards(ctx, slices.Compact(all)) // those who work here
	if err != nil {
		return Teachers{}, err
	}
	subject := s.subjects(ctx)
	teaches := map[int32][]GroupSubject{}
	for _, g := range groups {
		gs := GroupSubject{Group: Group{ID: g.ID, Name: g.Name}}
		if gs.Subject, err = subject(gs.Group); err != nil {
			return Teachers{}, err
		}
		works := func(id int32) bool { _, ok := cards[id]; return ok }
		for _, id := range teachersOf(slotsOf(slots, g.ID, g.Weekdays, today), lessonsOf(taught, g.ID), works, today) {
			teaches[id] = append(teaches[id], gs)
		}
	}
	all = slices.Sorted(maps.Keys(teaches))
	for _, id := range all {
		if c, ok := cards[id]; ok {
			out.Teachers = append(out.Teachers, Teacher{ID: id, Name: c.Name, PhotoURL: photoURL(c.PhotoID), Phone: orNull(c.Phone),
				Telegram: orNull(c.Telegram), Groups: teaches[id]})
		}
	}
	slices.SortFunc(out.Teachers, func(a, b Teacher) int {
		return cmp.Or(cmp.Compare(a.Groups[0].Name, b.Groups[0].Name), cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
	support, err := q.SupportOf(ctx, all)
	if err != nil {
		return Teachers{}, err
	}
	at := map[int32]int{}
	for _, r := range support {
		i, ok := at[r.SupportID]
		if !ok {
			i = len(out.SupportTeachers)
			at[r.SupportID] = i
			out.SupportTeachers = append(out.SupportTeachers, SupportTeacher{ID: r.SupportID, Name: strings.TrimSpace(r.FirstName + " " + r.LastName), PhotoURL: photoURL(r.PhotoID)})
		}
		t := &out.SupportTeachers[i]
		for _, g := range teaches[r.TeacherID] {
			if !slices.ContainsFunc(t.Groups, func(o GroupSubject) bool { return o.ID == g.ID }) {
				t.Groups = append(t.Groups, g)
			}
		}
	}
	return out, nil
}

// slot is a place on a group's schedule: on which weekdays, by whom.
type slot struct {
	weekdays int32 // 0: all
	teachers []int32
}

// slotsOf are a group's places on the schedule that runs today, for a child who
// goes on weekdays (0: all). One of less than a week is a substitute's and
// left out. A group whose schedule begins later has the ones it begins with.
func slotsOf(rows []parentpagesdb.GroupSlotsRow, group, weekdays int32, today time.Time) []slot {
	var now, next []slot
	var begins time.Time
	for _, r := range rows {
		on := int32(r.Weekdays)
		if weekdays != 0 {
			if on != 0 && weekdays&on == 0 {
				continue
			}
			if on == 0 {
				on = weekdays
			} else {
				on &= weekdays
			}
		}
		if r.GroupID != group {
			continue
		}
		if r.BeginDate.Valid && r.EndDate.Valid && r.EndDate.Time.Before(r.BeginDate.Time.AddDate(0, 0, oneTime-1)) {
			continue
		}
		switch {
		case !r.BeginDate.Valid || !r.BeginDate.Time.After(today):
			now = append(now, slot{on, r.TeacherIds})
		case begins.IsZero() || r.BeginDate.Time.Equal(begins): // by begin_date
			begins, next = r.BeginDate.Time, append(next, slot{on, r.TeacherIds})
		}
	}
	if len(now) > 0 {
		return now
	}
	return next
}

// taughtLesson is who taught a lesson of a group.
type taughtLesson struct {
	day      time.Time
	teachers []int32
}

// lessonsOf are a group's lessons of the last weeks, newest first.
func lessonsOf(rows []parentpagesdb.LessonsTaughtRow, group int32) (out []taughtLesson) {
	for _, r := range rows {
		if r.GroupID == group {
			out = append(out, taughtLesson{r.Day.Time, r.TeacherIds})
		}
	}
	return out
}

// teachersOf are the teachers of a group's places on the schedule, each place
// by itself (regulars): one lesson a week is as good as five.
func teachersOf(slots []slot, lessons []taughtLesson, works func(int32) bool, today time.Time) (out []int32) {
	for _, s := range slots {
		mine := slices.DeleteFunc(slices.Clone(lessons), func(l taughtLesson) bool {
			return s.weekdays != 0 && s.weekdays&(1<<((int(l.day.Weekday())+6)%7)) == 0 // Monday: 1
		})
		for _, id := range regulars(s.teachers, mine, works, today) {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// regulars are the own teachers of a place on the schedule. The office can put
// a substitute there in the teacher's place for a day (spec D12), so who
// taught its last lessons tells them apart: its teacher taught at least a
// third of them, the first a week ago or longer. Somebody who hasn't is a
// substitute, or new: they aren't shown yet, and the teacher who is missing
// from it stays meanwhile. When none of those works here any more, or nobody
// wrote down who taught, it is the schedule's.
func regulars(now []int32, lessons []taughtLesson, works func(int32) bool, today time.Time) []int32 {
	if len(lessons) == 0 {
		return now
	}
	oldest := lessons[len(lessons)-1].day
	last := lessons[:min(len(lessons), lastLessons)]
	taught, first := map[int32]int{}, map[int32]time.Time{}
	for i, l := range lessons {
		for _, id := range l.teachers {
			first[id] = l.day
			if i < len(last) {
				taught[id]++
			}
		}
	}
	regular := func(id int32) bool {
		return works(id) && taught[id]*3 >= len(last) && taught[id] > 0 && (first[id].Equal(oldest) || !first[id].After(today.AddDate(0, 0, -oneTime)))
	}
	var out []int32
	instead := false // somebody there isn't its own teacher
	for _, id := range now {
		if regular(id) {
			out = append(out, id)
		} else {
			instead = true
		}
	}
	if instead {
		for _, id := range slices.Sorted(maps.Keys(taught)) {
			if !slices.Contains(now, id) && regular(id) {
				out = append(out, id)
			}
		}
	}
	if len(out) == 0 {
		return now
	}
	return out
}
