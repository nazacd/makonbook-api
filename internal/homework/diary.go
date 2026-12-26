package homework

import (
	"context"
	"slices"
	"strings"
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
	// told as an absence.
	Homework *string `json:"homework"`
	// InApp: the state is certain by the app's attendance. An absence that
	// isn't comes from HolliHop alone, which can't say that a child came:
	// the two are never counted together.
	InApp bool `json:"-"`
}

// sameLesson: places on the schedule with a shorter break between them are one
// lesson; after a longer one it is another lesson of the day.
const sameLesson = time.Hour

// line is a lesson of a group's day, as the schedule has it.
type line struct {
	starts, ends time.Time
	room         string
}

// linesOf are a day's lessons: its places on the schedule (by time), those
// that follow each other as one.
func (s *Service) linesOf(r homeworkdb.ChildLessonsRow) []line {
	var out []line
	for i := range r.Begins {
		l := line{s.at(r.Date.Time, r.Begins[i]).UTC(), s.at(r.Date.Time, r.Ends[i]).UTC(), r.Rooms[i]}
		if n := len(out); n > 0 && l.starts.Before(out[n-1].ends.Add(sameLesson)) {
			last := &out[n-1]
			if l.ends.After(last.ends) {
				last.ends = l.ends
			}
			if l.room != "" && !slices.Contains(strings.Split(last.room, ", "), l.room) {
				last.room = strings.TrimPrefix(last.room+", "+l.room, ", ")
			}
			continue
		}
		out = append(out, l)
	}
	if len(out) == 0 && r.Held {
		out = append(out, line{starts: r.StartsAt.Time.UTC(), ends: r.EndsAt.Time.UTC()})
	}
	return out
}

// ChildLessons are a child's lessons between two days, by time. The attendance
// is taken once a day: two lessons of a group on one day have the same state
// (but for one that hasn't begun), and the homework is on the first.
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
		day := ChildLesson{Group: ChildGroup{r.GroupID, r.GroupName}, Subject: subjects[r.GroupID], Date: dayString(r.Date)}
		a := sight{State: r.State, ByHand: r.ByHand, Finished: r.Finished, ByItself: r.ByItself, Since: r.Since.Time, There: int(r.There), Absent: int(r.Absent)}
		h := elsewhere{absent: r.Pass.Valid && r.Pass.Bool, written: r.Written}
		var homework *string
		if r.Done.Valid {
			// ParentChecks' rule: once it is decided that the child was there.
			if p := decide(now, r.CheckEndsAt.Time, a); p == wasThere || p == noWord {
				done := HomeworkNotDone
				if r.Done.Bool {
					done = HomeworkDone
				}
				homework = &done
			}
		}
		lines := s.linesOf(r)
		if len(lines) == 0 { // the schedule has forgotten it: some time of its day
			midnight := s.at(r.Date.Time, pgtype.Time{Valid: true})
			day.State, day.InApp = lessonState(now, midnight, midnight.AddDate(0, 0, 1), a, h)
			day.Homework = homework
			out = append(out, day)
			continue
		}
		ends := lines[len(lines)-1].ends
		if r.Held { // what the alerts go by
			ends = r.EndsAt.Time
		}
		for i, li := range lines {
			l := day
			b, e := li.starts.In(s.loc).Format("15:04"), li.ends.In(s.loc).Format("15:04")
			l.StartsAt, l.EndsAt, l.Begin, l.End, l.Room = &li.starts, &li.ends, &b, &e, li.room
			l.State, l.InApp = lessonState(now, li.starts, ends, a, h)
			switch {
			case i == 0:
				l.Homework = homework
			case now.Before(li.starts):
				l.State, l.InApp = LessonPlanned, false
			}
			out = append(out, l)
		}
	}
	slices.SortStableFunc(out, func(a, b ChildLesson) int {
		if c := strings.Compare(a.Date, b.Date); c != 0 || a.StartsAt == nil || b.StartsAt == nil {
			return c
		}
		return a.StartsAt.Compare(*b.StartsAt)
	})
	return out, nil
}

// elsewhere is what HolliHop says of a student's lesson, once its day is over.
type elsewhere struct {
	absent bool
	// written is what became of the app's own last write of it ("": none).
	written string
}

// lessonState is what parents read of a lesson: only what is known, and
// whether it is known in the app. The app's attendance, as the alerts have it
// (decide), counts for good: a parent who was told of an absence never reads
// that the child came. Where the app isn't certain, HolliHop can only say
// "absent", and only if a person must have set it: the app didn't write it
// there. That a child wasn't absent there says nothing: a lesson nobody marked
// is the same.
func lessonState(now, starts, ends time.Time, a sight, h elsewhere) (state string, inApp bool) {
	switch decide(now, ends, a) {
	case wasThere:
		if a.State == attendance.StateLate {
			return LessonLate, true
		}
		return LessonPresent, true
	case wasAbsent:
		return LessonAbsent, true
	case notKnown:
		if now.Before(starts) {
			return LessonPlanned, false
		}
		return LessonWaiting, false
	}
	if h.absent && (a.State != StateAbsent || h.written == "set_manually" || h.written == "dry_run") {
		return LessonAbsent, false
	}
	return LessonNotRecorded, false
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
