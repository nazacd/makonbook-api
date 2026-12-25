package homework

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// A child's lessons as their parents read them (spec 12.6): what the
// attendance and the homework check say of each, by the rule the alerts go by
// (presence), so that the page and a message never disagree.

// The states of a lesson for a child.
const (
	LessonPlanned     = "planned"      // hasn't begun
	LessonWaiting     = "waiting"      // begun, or just over: not certain yet
	LessonPresent     = "present"      //
	LessonLate        = "late"         //
	LessonAbsent      = "absent"       //
	LessonNotRecorded = "not_recorded" // over, and nothing certain is written down
)

// What a lesson's homework check said.
const (
	HomeworkDone    = "done"
	HomeworkNotDone = "not_done"
)

// ChildGroup names a group.
type ChildGroup struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// ChildLesson is one of a child's lessons.
type ChildLesson struct {
	Group ChildGroup `json:"group"`
	// Subject is math or english, as the alerts name it; null when the group
	// says neither.
	Subject *satresults.Subject `json:"subject"`
	Date    string              `json:"date"`
	// The times are null for an old lesson the schedule has forgotten.
	Begin    *string    `json:"begin"` // "14:00", the school's clock
	End      *string    `json:"end"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   *time.Time `json:"ends_at"`
	Room     string     `json:"room"`
	State    string     `json:"state"`
	// Homework is done or not_done; null: not checked, not decided yet, or
	// the child was absent.
	Homework *string `json:"homework"`
}

// ChildLessons are a child's lessons between two days, by time.
func (s *Service) ChildLessons(ctx context.Context, student int32, from, to time.Time) ([]ChildLesson, error) {
	q := homeworkdb.New(s.pool)
	rows, err := q.ChildLessons(ctx, homeworkdb.ChildLessonsParams{Student: student, FromDay: date(from), ToDay: date(to), Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	now := s.now()
	subjects := map[int32]*satresults.Subject{}
	out := make([]ChildLesson, 0, len(rows))
	for _, r := range rows {
		if _, ok := subjects[r.GroupID]; !ok {
			if subjects[r.GroupID], err = s.Subject(ctx, r.GroupID, r.GroupName); err != nil {
				return nil, err
			}
		}
		l := ChildLesson{Group: ChildGroup{r.GroupID, r.GroupName}, Subject: subjects[r.GroupID], Date: dayString(r.Date), Room: r.Room}
		if r.BeginTime.Valid && r.EndTime.Valid {
			b, e := s.at(r.Date.Time, r.BeginTime).UTC(), s.at(r.Date.Time, r.EndTime).UTC()
			l.StartsAt, l.EndsAt = &b, &e
		} else if r.Held {
			b, e := r.StartsAt.Time.UTC(), r.EndsAt.Time.UTC()
			l.StartsAt, l.EndsAt = &b, &e
		}
		// Without times: from its day's midnight to the next one's.
		starts := s.at(r.Date.Time, pgtype.Time{Valid: true})
		ends := starts.AddDate(0, 0, 1)
		if l.StartsAt != nil {
			b, e := l.StartsAt.In(s.loc).Format("15:04"), l.EndsAt.In(s.loc).Format("15:04")
			l.Begin, l.End, starts, ends = &b, &e, *l.StartsAt, *l.EndsAt
		}
		if r.Held { // what the alerts go by
			ends = r.EndsAt.Time
		}
		a := sight{State: r.State, ByHand: r.ByHand, Finished: r.Finished, ByItself: r.ByItself, Since: r.Since.Time, There: int(r.There), Absent: int(r.Absent)}
		l.State = lessonState(now, starts, ends, a, r.Pass)
		if r.Done.Valid && l.State != LessonAbsent {
			// ParentChecks' rule: once it is decided that the child was there.
			if p := decide(now, r.CheckEndsAt.Time, a); p == wasThere || p == noWord {
				h := HomeworkNotDone
				if r.Done.Bool {
					h = HomeworkDone
				}
				l.Homework = &h
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// lessonState is what parents read of a lesson. pass is HolliHop's mark once
// the day is over (true: absent), null for none. As in the student's table
// (attendance.StudentTable) HolliHop's mark wins, with one exception: the app
// writes its own absences there, so one the app itself isn't certain of
// (presence) isn't made certain by HolliHop's.
func lessonState(now, starts, ends time.Time, a sight, pass pgtype.Bool) string {
	p := decide(now, ends, a)
	if pass.Valid {
		switch {
		case !pass.Bool && a.State == attendance.StateLate:
			return LessonLate
		case !pass.Bool:
			return LessonPresent
		case a.State != StateAbsent || p == wasAbsent:
			return LessonAbsent
		}
	}
	switch {
	case p == wasThere && a.State == attendance.StateLate:
		return LessonLate
	case p == wasThere:
		return LessonPresent
	case p == wasAbsent:
		return LessonAbsent
	case now.Before(starts):
		return LessonPlanned
	case p == notKnown:
		return LessonWaiting
	}
	return LessonNotRecorded
}

// ChildMonths are the months from a day to today the child has a lesson in,
// newest first (the months' first days).
func (s *Service) ChildMonths(ctx context.Context, student int32, from time.Time) ([]time.Time, error) {
	rows, err := homeworkdb.New(s.pool).ChildMonths(ctx, homeworkdb.ChildMonthsParams{Student: student, FromDay: date(from), Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	out := make([]time.Time, len(rows))
	for i, r := range rows {
		out[i] = r.Time
	}
	return out, nil
}

// Subject is what a group is taught, as its students' parents are told it
// (spec 43.4); nil when nothing says.
func (s *Service) Subject(ctx context.Context, group int32, name string) (*satresults.Subject, error) {
	subject, err := s.subject(ctx, homeworkdb.New(s.pool), group, name)
	if err != nil || subject == "" {
		return nil, err
	}
	return &subject, nil
}

// SchoolDay is the school's date, as midnight UTC.
func (s *Service) SchoolDay() time.Time { return s.today() }
