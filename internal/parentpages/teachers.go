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
	subject := s.subjects(ctx)
	teaches := map[int32][]GroupSubject{}
	for _, g := range groups {
		gs := GroupSubject{Group: Group{ID: g.ID, Name: g.Name}}
		if gs.Subject, err = subject(gs.Group); err != nil {
			return Teachers{}, err
		}
		for _, id := range teachersOf(slots, g.ID, g.Weekdays, today) {
			teaches[id] = append(teaches[id], gs)
		}
	}
	all := slices.Sorted(maps.Keys(teaches))
	cards, err := s.people.TeacherCards(ctx, all)
	if err != nil {
		return Teachers{}, err
	}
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

// teachersOf are a group's teachers now, for a child who goes on weekdays (0:
// all): those of the schedule that runs today. One who has a place on it for
// less than a week is a substitute and left out. A group whose schedule
// begins later has the teachers it begins with.
func teachersOf(slots []parentpagesdb.GroupSlotsRow, group, weekdays int32, today time.Time) []int32 {
	var now, next []int32
	var begins time.Time
	add := func(to []int32, ids []int32) []int32 {
		for _, id := range ids {
			if !slices.Contains(to, id) {
				to = append(to, id)
			}
		}
		return to
	}
	for _, s := range slots {
		if s.GroupID != group || weekdays != 0 && s.Weekdays != 0 && weekdays&int32(s.Weekdays) == 0 {
			continue
		}
		if s.BeginDate.Valid && s.EndDate.Valid && s.EndDate.Time.Before(s.BeginDate.Time.AddDate(0, 0, oneTime-1)) {
			continue
		}
		switch {
		case !s.BeginDate.Valid || !s.BeginDate.Time.After(today):
			now = add(now, s.TeacherIds)
		case begins.IsZero() || s.BeginDate.Time.Equal(begins): // by begin_date
			begins, next = s.BeginDate.Time, add(next, s.TeacherIds)
		}
	}
	if len(now) > 0 {
		return now
	}
	return next
}
