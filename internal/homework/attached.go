package homework

import (
	"context"
	"time"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/lessons"
)

// AttachedLessons lists the group lessons of day that the teachers a support
// teacher is attached to give, by time, each with their homework check of it
// (spec 43.3). Individual and online lessons aren't there: nothing is checked
// in them.
func (s *Service) AttachedLessons(ctx context.Context, support int32, day time.Time) ([]lessons.Attached, error) {
	q := homeworkdb.New(s.pool)
	rows, err := q.AttachedLessons(ctx, homeworkdb.AttachedLessonsParams{Day: date(day), SupportTeacherID: support})
	if err != nil {
		return nil, err
	}
	checks, err := s.Today(ctx, support, day)
	if err != nil {
		return nil, err
	}
	byGroup := map[int32]*lessons.AttachedCheck{}
	for _, c := range checks.Checks {
		byGroup[c.Group.ID] = &lessons.AttachedCheck{ID: c.ID, Status: c.Status, OpensAt: c.OpensAt, CanMarkNow: c.CanMarkNow,
			Students: c.Students, Marked: c.Marked, NotDone: c.NotDone}
	}
	var ids []int32
	for _, r := range rows {
		ids = append(ids, r.TeacherIds...)
	}
	faces := map[int32]lessons.AttachedTeacher{}
	if len(ids) > 0 {
		found, err := q.TeacherFaces(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			t := lessons.AttachedTeacher{ID: f.ID, Name: name(f.FirstName, f.LastName)}
			if f.PhotoID != "" {
				u := "/v1/photos/" + f.PhotoID
				t.PhotoURL = &u
			}
			faces[f.ID] = t
		}
	}
	out := []lessons.Attached{}
	for _, r := range rows {
		if !lessons.AttendanceEnabled(r.LearningType, r.Office) {
			continue
		}
		l := lessons.Attached{GroupID: r.GroupID, GroupName: r.GroupName, Discipline: r.Discipline, Office: r.Office, Classroom: r.Classroom,
			BeginTime: lessons.Clock(r.BeginTime), EndTime: lessons.Clock(r.EndTime), StartsAt: s.at(day, r.BeginTime), EndsAt: s.at(day, r.EndTime),
			Students: r.Students, Teachers: []lessons.AttachedTeacher{}, Check: byGroup[r.GroupID]}
		for _, id := range r.TeacherIds {
			if t, ok := faces[id]; ok {
				l.Teachers = append(l.Teachers, t)
			}
		}
		out = append(out, l)
	}
	return out, nil
}
