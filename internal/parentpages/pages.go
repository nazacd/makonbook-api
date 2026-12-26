// Package parentpages is what a child's parents read in the phone app (spec
// 12.6, 12.7), a call a page: home, grades, the diary, the teachers. It
// answers with codes and facts, no sentences: the app writes those, in Uzbek
// and Russian. It decides nothing that is decided elsewhere: whether a child
// was at a lesson is the parents' alerts' rule (internal/homework), a weekly
// grade is the rating's, the course grade the exams', what is seen of a
// teacher people's.
package parentpages

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/exams"
	"github.com/nazacd/makonbook-api/internal/homework"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/parentpages/parentpagesdb"
	"github.com/nazacd/makonbook-api/internal/parents"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

const (
	newsDays     = 7  // the home page's lessons and weekly grades, today with them
	newsExamDays = 14 // its exams, by the day the result came out
	newsMost     = 20
	weeksBack    = 26 // weekly grades on the grades' page
	monthsBack   = 6  // the diary's months, this one with them

	// attentionBelow: a grade of 0 to 5 under it is something to look at.
	attentionBelow = 3.0

	// oneTime: a place on the schedule for less than a week is a lesson moved
	// or a substitute's, not a teacher of the group.
	oneTime = 7
	// Who taught a group's last lessons says who its teachers are.
	taughtDays  = 28
	lastLessons = 6
)

const (
	dayLayout   = time.DateOnly
	monthLayout = "2006-01"
)

// ErrMonth: not a month the diary has.
var ErrMonth = errors.New("no such month in the diary")

// Service reads the pages from the features that have them.
type Service struct {
	pool       *pgxpool.Pool
	attendance *attendance.Service
	parents    *parents.Service
	homework   *homework.Service
	rating     *rating.Service
	exams      *exams.Service
	people     *people.Directory
	push       *push.Service
	now        func() time.Time
}

// Sources are the features the pages are read from.
type Sources struct {
	Attendance *attendance.Service
	Parents    *parents.Service
	Homework   *homework.Service
	Rating     *rating.Service
	Exams      *exams.Service
	People     *people.Directory
	Push       *push.Service
}

func NewService(pool *pgxpool.Pool, s Sources) *Service {
	return &Service{pool: pool, attendance: s.Attendance, parents: s.Parents, homework: s.Homework, rating: s.Rating, exams: s.Exams, people: s.People, push: s.Push, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// Lesson is a lesson of the child's.
type Lesson = homework.ChildLesson

// Group names a group.
type Group = homework.ChildGroup

// Week is a weekly grade.
type Week struct {
	Week    string              `json:"week"`
	Until   string              `json:"until"`
	GivenOn string              `json:"given_on"`
	Group   Group               `json:"group"`
	Subject *satresults.Subject `json:"subject"`
	Grade   float64             `json:"grade"`
	From    string              `json:"from"` // week | lessons
	rating.Scores
	Comment     *string `json:"comment"`
	TeacherName *string `json:"teacher_name"`
}

// Exam is an exam's result; its figures are null when the child missed it.
type Exam struct {
	ExamID  *string             `json:"exam_id"`
	Kind    string              `json:"kind"`
	Title   string              `json:"title"`
	Date    string              `json:"date"`
	Group   Group               `json:"group"`
	Subject *satresults.Subject `json:"subject"`
	Status  string              `json:"status"`
	Score   *float64            `json:"score"`
	Maximum *int                `json:"maximum"`
	Percent *float64            `json:"percent"`
	Grade   *float64            `json:"grade"`
	// Counts: false for the lowest monthly test, when it is left out of the grade.
	Counts bool `json:"counts"`
}

// subjects answers a group's subject, asking once a group.
func (s *Service) subjects(ctx context.Context) func(Group) (*satresults.Subject, error) {
	known := map[int32]*satresults.Subject{}
	return func(g Group) (*satresults.Subject, error) {
		if v, ok := known[g.ID]; ok {
			return v, nil
		}
		v, err := s.homework.Subject(ctx, g.ID, g.Name)
		if err == nil {
			known[g.ID] = v
		}
		return v, err
	}
}

// weeks are the child's weekly grades of the weeks that ended on or after since.
func (s *Service) weeks(ctx context.Context, child int32, since time.Time, subject func(Group) (*satresults.Subject, error)) ([]Week, error) {
	rows, err := s.rating.StudentWeeks(ctx, child, since)
	if err != nil {
		return nil, err
	}
	out := make([]Week, 0, len(rows))
	for _, r := range rows {
		w := Week{Week: r.Week, Until: r.Until, GivenOn: r.GivenOn, Group: Group{ID: r.GroupID, Name: r.GroupName}, Grade: r.Grade, From: r.From,
			Scores: r.Scores, Comment: r.Comment, TeacherName: r.TeacherName}
		if w.Subject, err = subject(w.Group); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// examOf is a result of the course grade's, as a parent reads it.
func examOf(r exams.CourseResult, g Group, subject *satresults.Subject) Exam {
	e := Exam{ExamID: r.ExamID, Kind: r.Kind, Title: r.Title, Date: r.Date, Group: g, Subject: subject, Status: r.Status, Score: r.Score, Maximum: r.Maximum, Counts: !r.Dropped}
	if r.Score != nil {
		percent, grade := r.Percent, r.OutOfFive()
		e.Percent, e.Grade = &percent, &grade
	}
	return e
}

// Home ------------------------------------------------------------------------------

// Home is the first page.
type Home struct {
	Child        parents.Child `json:"child"`
	Today        string        `json:"today"`
	Now          time.Time     `json:"now"`
	LessonsToday []Lesson      `json:"lessons_today"`
	NextLesson   *Lesson       `json:"next_lesson"`
	Unread       int           `json:"unread"`
	News         []News        `json:"news"`
}

// News is something of the last days: one of the three is there.
type News struct {
	Kind string `json:"kind"` // lesson | week | exam
	// Attention: worth a parent's look, and shown first.
	Attention bool   `json:"attention"`
	Date      string `json:"date"`
	// Open is where it opens, as a notification's link.
	Open   string  `json:"open"`
	Lesson *Lesson `json:"lesson"`
	Week   *Week   `json:"week"`
	Exam   *Exam   `json:"exam"`
}

// Home reads the first page.
func (s *Service) Home(ctx context.Context, sess parents.Session) (Home, error) {
	today := s.homework.SchoolDay()
	out := Home{Today: today.Format(dayLayout), Now: s.now().UTC(), LessonsToday: []Lesson{}, News: []News{}}
	var err error
	if out.Child, err = s.parents.ChildOf(ctx, sess); err != nil {
		return Home{}, err
	}
	if out.Unread, err = s.push.ParentUnread(ctx, sess.Student, sess.DeviceID); err != nil {
		return Home{}, err
	}
	since := today.AddDate(0, 0, 1-newsDays)
	list, err := s.homework.ChildLessons(ctx, sess.Student, since, today.AddDate(0, 0, lessons.WindowForward))
	if err != nil {
		return Home{}, err
	}
	told := map[string]bool{} // one item a group and day: the attendance is taken once
	for i := range list {
		l := &list[i]
		if l.Date == out.Today {
			out.LessonsToday = append(out.LessonsToday, *l)
		}
		if l.State == homework.LessonPlanned && out.NextLesson == nil {
			out.NextLesson = l
		}
		key := fmt.Sprint(l.Date, l.Group.ID)
		if told[key] {
			continue
		}
		told[key] = true
		switch l.State {
		case homework.LessonPresent, homework.LessonLate, homework.LessonAbsent:
			n := News{Kind: "lesson", Date: l.Date, Lesson: l, Open: push.LinkLesson(l.Group.ID, l.Date)}
			n.Attention = l.State == homework.LessonAbsent || l.Homework != nil && *l.Homework == homework.HomeworkNotDone
			out.News = append(out.News, n)
		}
	}
	more, err := s.gradeNews(ctx, sess.Student, since, today)
	if err != nil {
		return Home{}, err
	}
	out.News = append(out.News, more...)
	order(out.News)
	out.News = out.News[:min(len(out.News), newsMost)]
	return out, nil
}

// order puts what needs attention first, then the newest first.
func order(news []News) {
	slices.SortStableFunc(news, func(a, b News) int {
		if a.Attention != b.Attention {
			if a.Attention {
				return -1
			}
			return 1
		}
		later := func(n News) time.Time { // of one day's lessons
			if n.Lesson != nil && n.Lesson.StartsAt != nil {
				return *n.Lesson.StartsAt
			}
			return time.Time{}
		}
		return cmp.Or(cmp.Compare(b.Date, a.Date), later(b).Compare(later(a)))
	})
}

// gradeNews are the last days' weekly grades and exam results.
func (s *Service) gradeNews(ctx context.Context, child int32, since, today time.Time) ([]News, error) {
	subject := s.subjects(ctx)
	weeks, err := s.weeks(ctx, child, since.AddDate(0, 0, -newsDays), subject)
	if err != nil {
		return nil, err
	}
	var out []News
	for i := range weeks {
		if w := &weeks[i]; w.GivenOn >= since.Format(dayLayout) {
			out = append(out, News{Kind: "week", Attention: w.Grade < attentionBelow, Date: w.GivenOn, Open: push.LinkWeek(w.Group.ID, w.Week), Week: w})
		}
	}
	grades, err := s.exams.StudentGrades(ctx, child)
	if err != nil {
		return nil, err
	}
	came, err := s.exams.ResultDays(ctx, child)
	if err != nil {
		return nil, err
	}
	from := today.AddDate(0, 0, 1-newsExamDays).Format(dayLayout)
	for _, c := range grades.Courses {
		for _, r := range c.Results {
			day, id := r.Date, ""
			if r.ExamID != nil {
				if id = *r.ExamID; came[id] != "" {
					day = came[id]
				}
			}
			if day < from {
				continue
			}
			g := Group(c.Group)
			sub, err := subject(g)
			if err != nil {
				return nil, err
			}
			e := examOf(r, g, sub)
			out = append(out, News{Kind: "exam", Attention: e.Grade == nil || *e.Grade < attentionBelow, Date: day, Open: push.LinkExam(g.ID, id), Exam: &e})
		}
	}
	return out, nil
}

// Grades ------------------------------------------------------------------------------

// Grades is the grades' page.
type Grades struct {
	Today    string             `json:"today"`
	Subjects []SubjectGrades    `json:"subjects"`
	Month    *rating.MonthPlace `json:"month"`
}

// SubjectGrades is a group's grades: one the child is in now, or was.
type SubjectGrades struct {
	Subject *satresults.Subject `json:"subject"`
	Group   Group               `json:"group"`
	Now     bool                `json:"now"`
	Course  CourseGrade         `json:"course"`
	Weeks   []Week              `json:"weeks"`
	Exams   []Exam              `json:"exams"`
	Earlier []CourseGrade       `json:"earlier"`
}

// CourseGrade is a course's grade, 0 to 5; null while nothing counts.
type CourseGrade struct {
	Grade   *float64    `json:"grade"`
	Percent *float64    `json:"percent"`
	SoFar   bool        `json:"so_far"`
	From    *string     `json:"from"`
	To      *string     `json:"to"`
	Parts   []GradePart `json:"parts"`
}

// GradePart is something a course grade is made of.
type GradePart struct {
	Part    string  `json:"part"` // teachers | monthly | midterm | final
	Grade   float64 `json:"grade"`
	Percent float64 `json:"percent"`
	Weight  float64 `json:"weight"`
	Count   int     `json:"count"`
}

func courseOf(c exams.MyCourse) CourseGrade {
	out := CourseGrade{SoFar: c.Course.SoFar, From: c.Course.From, To: c.Course.To, Parts: []GradePart{}}
	if c.Grade != nil {
		percent, grade := c.Grade.Percent, c.Grade.OutOfFive()
		out.Percent, out.Grade = &percent, &grade
	}
	for _, p := range []struct {
		name string
		part *exams.Part
	}{{"teachers", c.Parts.Rating}, {"monthly", c.Parts.Monthly}, {"midterm", c.Parts.Midterm}, {"final", c.Parts.Final}} {
		if p.part != nil {
			out.Parts = append(out.Parts, GradePart{Part: p.name, Grade: p.part.OutOfFive(), Percent: p.part.Percent, Weight: p.part.Weight, Count: p.part.Count})
		}
	}
	return out
}

// present is a group's course to show, and the ones before it, newest first: of
// the courses that have begun, the last with a grade. A final that is only
// planned ends nothing, and a finished course's grade stays until the next one
// has its first.
func present(courses []exams.MyCourse, today string) (CourseGrade, []CourseGrade) {
	begun := slices.DeleteFunc(slices.Clone(courses), func(c exams.MyCourse) bool { return c.Course.From != nil && *c.Course.From > today })
	slices.SortFunc(begun, func(a, b exams.MyCourse) int { return cmp.Compare(b.Course.Number, a.Course.Number) })
	at := slices.IndexFunc(begun, func(c exams.MyCourse) bool { return c.Grade != nil })
	earlier := []CourseGrade{}
	if at < 0 {
		return CourseGrade{SoFar: true, Parts: []GradePart{}}, earlier
	}
	for _, c := range begun[at+1:] {
		earlier = append(earlier, courseOf(c))
	}
	return courseOf(begun[at]), earlier
}

// Grades reads the grades' page.
func (s *Service) Grades(ctx context.Context, child int32) (Grades, error) {
	today := s.homework.SchoolDay()
	out := Grades{Today: today.Format(dayLayout), Subjects: []SubjectGrades{}}
	subject := s.subjects(ctx)
	groups, err := parentpagesdb.New(s.pool).ChildGroups(ctx, parentpagesdb.ChildGroupsParams{Student: child, Today: pgtype.Date{Time: today, Valid: true}})
	if err != nil {
		return Grades{}, err
	}
	at := map[int32]int{}
	entry := func(g Group, now bool) (*SubjectGrades, error) {
		i, ok := at[g.ID]
		if !ok {
			i = len(out.Subjects)
			at[g.ID] = i
			sub, err := subject(g)
			if err != nil {
				return nil, err
			}
			out.Subjects = append(out.Subjects, SubjectGrades{Subject: sub, Group: g, Now: now, Weeks: []Week{}, Exams: []Exam{}})
		}
		return &out.Subjects[i], nil
	}
	for _, g := range groups {
		if _, err := entry(Group{ID: g.ID, Name: g.Name}, true); err != nil {
			return Grades{}, err
		}
	}
	grades, err := s.exams.StudentGrades(ctx, child)
	if err != nil {
		return Grades{}, err
	}
	courses := map[int32][]exams.MyCourse{}
	for _, c := range grades.Courses {
		courses[c.Group.ID] = append(courses[c.Group.ID], c)
		e, err := entry(Group(c.Group), false)
		if err != nil {
			return Grades{}, err
		}
		for _, r := range c.Results {
			e.Exams = append(e.Exams, examOf(r, e.Group, e.Subject))
		}
	}
	weeks, err := s.weeks(ctx, child, today.AddDate(0, 0, -7*weeksBack), subject)
	if err != nil {
		return Grades{}, err
	}
	for _, w := range weeks {
		e, err := entry(w.Group, false)
		if err != nil {
			return Grades{}, err
		}
		e.Weeks = append(e.Weeks, w)
	}
	for i := range out.Subjects {
		e := &out.Subjects[i]
		e.Course, e.Earlier = present(courses[e.Group.ID], out.Today)
		slices.SortStableFunc(out.Subjects[i].Exams, func(a, b Exam) int { return cmp.Compare(b.Date, a.Date) })
	}
	if out.Month, err = s.rating.StudentMonth(ctx, child); err != nil {
		return Grades{}, err
	}
	return out, nil
}

// The diary ------------------------------------------------------------------------------

// Diary is a month, day by day.
type Diary struct {
	Month   string   `json:"month"`
	Months  []string `json:"months"`
	Today   string   `json:"today"`
	Summary Summary  `json:"summary"`
	Days    []Day    `json:"days"`   // up to today, newest first
	Coming  []Day    `json:"coming"` // after it, soonest first
}

// Summary counts a month's lessons whose attendance is certain; Came has the
// late ones too.
type Summary struct {
	Lessons         int `json:"lessons"`
	Came            int `json:"came"`
	Late            int `json:"late"`
	Absent          int `json:"absent"`
	HomeworkDone    int `json:"homework_done"`
	HomeworkNotDone int `json:"homework_not_done"`
}

// Day is a day with lessons.
type Day struct {
	Date    string   `json:"date"`
	Lessons []Lesson `json:"lessons"`
}

// Diary reads a month; the zero time is this one. ErrMonth for one that isn't
// among the last monthsBack.
func (s *Service) Diary(ctx context.Context, child int32, month time.Time) (Diary, error) {
	today := s.homework.SchoolDay()
	this := rating.MonthOf(today)
	first := this.AddDate(0, 1-monthsBack, 0)
	if month.IsZero() {
		month = this
	}
	if month.Before(first) || month.After(this) {
		return Diary{}, ErrMonth
	}
	out := Diary{Month: month.Format(monthLayout), Months: []string{this.Format(monthLayout)}, Today: today.Format(dayLayout), Days: []Day{}, Coming: []Day{}}
	months, err := s.homework.ChildMonths(ctx, child, first)
	if err != nil {
		return Diary{}, err
	}
	for _, m := range months {
		if !m.Equal(this) {
			out.Months = append(out.Months, m.Format(monthLayout))
		}
	}
	list, err := s.homework.ChildLessons(ctx, child, month, month.AddDate(0, 1, -1))
	if err != nil {
		return Diary{}, err
	}
	for _, l := range list {
		days := &out.Days
		if l.Date > out.Today {
			days = &out.Coming
		}
		if n := len(*days); n == 0 || (*days)[n-1].Date != l.Date {
			*days = append(*days, Day{Date: l.Date})
		}
		d := &(*days)[len(*days)-1]
		d.Lessons = append(d.Lessons, l)
		out.Summary.add(l)
	}
	slices.Reverse(out.Days)
	return out, nil
}

func (s *Summary) add(l Lesson) {
	switch l.State {
	case homework.LessonPresent:
		s.Came++
	case homework.LessonLate:
		s.Came++
		s.Late++
	case homework.LessonAbsent:
		s.Absent++
	}
	s.Lessons = s.Came + s.Absent
	if l.Homework != nil {
		if *l.Homework == homework.HomeworkDone {
			s.HomeworkDone++
		} else {
			s.HomeworkNotDone++
		}
	}
}

// Attendance is the child's attendance for the page of the app's versions
// before these (GET /v1/parent/attendance, spec 12.3): the student's table,
// without the days nobody knows, and as the diary has the others.
func (s *Service) Attendance(ctx context.Context, child int32) ([]attendance.GroupAttendance, error) {
	today := s.homework.SchoolDay()
	table, err := s.attendance.StudentTable(ctx, child, today)
	if err != nil {
		return nil, err
	}
	list, err := s.homework.ChildLessons(ctx, child, today.AddDate(0, 0, -attendance.RecordsBackFull), today)
	if err != nil {
		return nil, err
	}
	type key struct {
		group int32
		date  string
	}
	states := map[key]string{}
	for _, l := range list {
		if k := (key{l.Group.ID, l.Date}); states[k] == "" {
			states[k] = l.State
		}
	}
	out := []attendance.GroupAttendance{}
	for _, g := range table {
		days := []attendance.RecordDay{}
		g.Summary = attendance.Summary{}
		for _, d := range g.Days {
			switch d.State = states[key{g.GroupID, d.Date}]; d.State {
			case homework.LessonPresent:
				g.Summary.Present++
			case homework.LessonLate:
				g.Summary.Late++
			case homework.LessonAbsent:
				g.Summary.Absent++
			default:
				continue
			}
			g.Summary.Lessons++
			days = append(days, d)
		}
		if g.Days = days; len(days) > 0 {
			out = append(out, g)
		}
	}
	return out, nil
}
