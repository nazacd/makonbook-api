package ownhomework

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/roadmap"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// Whether a group has homework from a lesson (spec 46.8): an assignment of
// kind homework given since the lesson began, or still to hand in on the day
// of the next lesson or later; the course's own homework of a lesson the
// teacher started for it (or its due date); or the teacher's word that it is
// on paper, or that there is none this time.

// What a lesson's homework is.
const (
	hwGiven    = "given"
	hwCourse   = "course"
	hwPaper    = "paper"
	hwSkipped  = "skipped"
	hwNone     = "none"
	hwNotAsked = "not_asked"
)

const (
	daysBack  = 21 // how far back lessons are looked for
	daysAhead = 21
)

// lesson is a lesson day of a group.
type lesson struct {
	day        time.Time // midnight UTC
	begin, end time.Time
	teachers   []int32
}

// facts is what a group's homework is told by.
type facts struct {
	lessons []lesson // by day
	given   []ownhomeworkdb.GivenRow
	starts  []time.Time // course lessons with homework, started by a teacher
	dues    []ownhomeworkdb.CourseDuesRow
	answers map[time.Time]string
}

// gather reads the facts of groups from a day on.
func (s *Service) gather(ctx context.Context, groups []int32, from time.Time) (map[int32]*facts, error) {
	out := map[int32]*facts{}
	for _, g := range groups {
		out[g] = &facts{answers: map[time.Time]string{}}
	}
	if len(groups) == 0 {
		return out, nil
	}
	q := s.q()
	days, err := q.Lessons(ctx, ownhomeworkdb.LessonsParams{Groups: groups, FromDay: date(from), ToDay: date(s.today().AddDate(0, 0, daysAhead))})
	if err != nil {
		return nil, err
	}
	for _, d := range days {
		out[d.GroupID].lessons = append(out[d.GroupID].lessons, lesson{day: d.Day.Time, teachers: d.TeacherIds,
			begin: s.at(d.Day.Time, time.Duration(d.BeginTime.Microseconds)*time.Microsecond),
			end:   s.at(d.Day.Time, time.Duration(d.EndTime.Microseconds)*time.Microsecond)})
	}
	since := stamp(s.at(from, 0))
	given, err := q.Given(ctx, ownhomeworkdb.GivenParams{Groups: groups, Since: since})
	if err != nil {
		return nil, err
	}
	for _, a := range given {
		out[a.GroupID].given = append(out[a.GroupID].given, a)
	}
	starts, err := q.CourseStarts(ctx, ownhomeworkdb.CourseStartsParams{Groups: groups, Since: stamp(s.at(from.AddDate(0, 0, -7), 0))})
	if err != nil {
		return nil, err
	}
	for _, c := range starts {
		out[c.GroupID].starts = append(out[c.GroupID].starts, c.CreatedAt.Time)
	}
	dues, err := q.CourseDues(ctx, ownhomeworkdb.CourseDuesParams{Groups: groups, Since: since})
	if err != nil {
		return nil, err
	}
	for _, d := range dues {
		out[d.GroupID].dues = append(out[d.GroupID].dues, d)
	}
	answers, err := q.LessonAnswers(ctx, ownhomeworkdb.LessonAnswersParams{Groups: groups, Since: date(from)})
	if err != nil {
		return nil, err
	}
	for _, a := range answers {
		out[a.GroupID].answers[a.Day.Time] = a.Answer
	}
	return out, nil
}

// last is the group's last lesson that has begun; -1: none.
func (f *facts) last(now time.Time) int {
	at := -1
	for i, l := range f.lessons {
		if !l.begin.After(now) {
			at = i
		}
	}
	return at
}

// next is the first lesson that begins after t; nil: none on the schedule.
func (f *facts) next(t time.Time) *lesson {
	for i := range f.lessons {
		if f.lessons[i].begin.After(t) {
			return &f.lessons[i]
		}
	}
	return nil
}

// homework says what the homework of the lesson at i is, as of now.
func (s *Service) homework(f *facts, i int, now time.Time) string {
	l := f.lessons[i]
	if a := f.answers[l.day]; a != "" {
		return a // the teacher's word
	}
	var following *lesson
	until := now // what is given after the next lesson began is that one's
	if i+1 < len(f.lessons) {
		following = &f.lessons[i+1]
		if following.begin.Before(until) {
			until = following.begin
		}
	}
	// open: still to hand in when the next lesson comes (or, with none on
	// the schedule, after this one).
	open := func(due time.Time) bool {
		if following == nil {
			return due.After(l.end)
		}
		return !s.dayOf(due).Before(following.day)
	}
	for _, a := range f.given {
		if a.CreatedAt.Time.After(until) {
			continue
		}
		if !a.CreatedAt.Time.Before(l.begin) {
			return hwGiven
		}
		if open(a.DueAt.Time) && (!a.ClosedAt.Valid || a.ClosedAt.Time.After(l.end)) {
			return hwGiven
		}
	}
	// A started course lesson is taught at the group's first lesson on or
	// after the day Start was pressed (spec 43.3), or it was pressed after
	// this one began.
	var previous time.Time
	if i > 0 {
		previous = f.lessons[i-1].day
	}
	for _, at := range f.starts {
		day := s.dayOf(at)
		if at.After(until) {
			continue
		}
		if !at.Before(l.begin) || (day.After(previous) && !day.After(l.day)) {
			return hwCourse
		}
	}
	for _, d := range f.dues {
		if !d.CreatedAt.Time.After(until) && open(d.DueAt.Time) {
			return hwCourse
		}
	}
	return hwNone
}

// asked: groups whose lessons are followed by homework: not one-to-one, not
// a trial or demo group. Online groups have homework like any other.
func asked(id int32, name, learningType string) bool {
	t := strings.ToUpper(strings.TrimSpace(learningType))
	if id <= 0 || (t != "GROUP" && t != "ONLINE") {
		return false
	}
	words := strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	return !slices.ContainsFunc(words, func(w string) bool {
		return slices.Contains([]string{"TRIAL", "DEMO", "PROBNIY", "ПРОБНЫЙ", "SINOV"}, w)
	})
}

// subjectOf is a group's subject as far as its name and course say ("" if
// they don't).
func subjectOf(name, discipline, level string) string {
	if sub, said := satresults.GroupSubject(name); said {
		return string(sub)
	}
	if course, ok := roadmap.GroupCourse(discipline, level); ok {
		subject, _, _ := strings.Cut(course, "-")
		return subject
	}
	return ""
}
