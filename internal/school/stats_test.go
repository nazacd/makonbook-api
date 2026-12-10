package school

import (
	"context"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// A small made-up school: two branches, three groups (one of them
// finished last year), eight students and three teachers.
func sample() *snapshot {
	teachers := []hollihop.Teacher{
		{ID: 10, FirstName: "Aziza", LastName: "Karimova", Created: "2025-01-02T10:00:00"},
		{ID: 11, FirstName: "Bekzod", LastName: "Tursunov", Created: "2026-01-03T10:00:00"},
		{ID: 12, FirstName: "Gone", LastName: "Teacher", Fired: true},
	}
	units := []hollihop.EdUnit{
		{ID: 100, OfficeOrCompanyID: 1, OfficeOrCompanyName: "NORTH", Discipline: "SAT MATH", LearningType: "GROUP",
			ScheduleItems: []hollihop.ScheduleItem{{ID: 1000, BeginDate: "2025-09-01", Weekdays: 1 | 4 | 16,
				BeginTime: "14:00", EndTime: "15:30", TeacherIDs: []int32{10}}}},
		{ID: 101, OfficeOrCompanyID: 2, OfficeOrCompanyName: "SOUTH", Discipline: "SAT ENG", LearningType: "GROUP",
			ScheduleItems: []hollihop.ScheduleItem{{ID: 1010, BeginDate: "2026-01-05", Weekdays: 2 | 8,
				BeginTime: "10:00", EndTime: "11:30", TeacherIDs: []int32{11}}}},
		{ID: 102, OfficeOrCompanyID: 1, OfficeOrCompanyName: "NORTH", Discipline: "PRE SAT MATH", LearningType: "GROUP",
			ScheduleItems: []hollihop.ScheduleItem{{ID: 1020, BeginDate: "2025-01-06", EndDate: "2025-06-30", Weekdays: 1 | 4,
				BeginTime: "16:00", EndTime: "17:30", TeacherIDs: []int32{10}}}},
	}
	st := func(id, status int32, created, updated, source string, offices ...int32) hollihop.Student {
		s := hollihop.Student{ClientID: id, StatusID: status, Created: created + "T09:00:00", Updated: updated, AdSource: source}
		for _, o := range offices {
			s.OfficesAndCompanies = append(s.OfficesAndCompanies, hollihop.Office{ID: o})
		}
		return s
	}
	students := []hollihop.Student{
		st(1, statusStudying, "2026-02-01", "2026-02-02T09:00:00", "INSTA"),
		st(2, statusStudying, "2026-03-01", "", "-"),
		st(3, statusTrialLeft, "2026-04-01", "2026-04-10T09:00:00", "insta "),
		st(4, statusLeft, "2025-01-05", "2026-05-13T01:00:00", "FRIEND"),
		st(5, statusFinished, "2025-02-01", "2025-07-02T09:00:00", ""),
		st(6, statusStudying, "2025-03-01", "", "", 2), // online: in no group
		st(7, statusTrialLeft, "2025-04-10", "2025-04-20T09:00:00", "="),
		st(8, statusPaused, "2025-12-01", "2026-06-03T09:00:00", ""),
	}
	en := func(unit, student int32, begin, end string) hollihop.EdUnitStudent {
		return hollihop.EdUnitStudent{EdUnitID: unit, StudentClientID: student, BeginDate: begin, EndDate: end}
	}
	enrollments := []hollihop.EdUnitStudent{
		en(100, 1, "2026-02-02", ""),
		en(101, 2, "2026-03-02", ""),
		en(100, 3, "2026-04-03", "2026-04-03"),
		en(102, 4, "2025-01-06", "2025-06-30"),
		en(100, 4, "2025-09-01", ""), // left, but the enrollment was never closed
		en(102, 5, "2025-02-03", "2025-06-30"),
		en(102, 7, "2025-04-14", "2025-04-14"),
		en(101, 8, "2026-01-05", "2026-06-01"),
		en(101, 8, "", ""), // added with no dates: never placed
	}
	ld := func(d string, pass bool, items ...int32) hollihop.LessonDay {
		return hollihop.LessonDay{Date: d, Minutes: 90, Pass: pass, ScheduleItemIDs: items}
	}
	days := []hollihop.EdUnitDays{
		{ID: 100, Days: []hollihop.LessonDay{ld("2025-12-03", false, 1000), ld("2026-11-30", false, 1000),
			ld("2026-12-02", false, 1000), ld("2026-12-04", false, 1000), ld("2026-12-07", false, 1000),
			ld("2026-12-09", true, 1000), ld("2026-12-11", false, 1000)}},
		{ID: 101, Days: []hollihop.LessonDay{ld("2026-12-08", false, 1010), ld("2026-12-10", false)}},
	}
	at := time.Date(2026, time.December, 10, 12, 0, 0, 0, time.UTC)
	return build(at, dayOf(at), teachers, units, students, enrollments, days)
}

func TestStats(t *testing.T) {
	s := sample()
	out := s.stats(2026, 0, map[int32]bool{7: false})

	n := out.Now
	if n.Studying != 3 || n.InGroups != 2 || n.NotInGroup != 1 || n.Paused != 1 || n.Groups != 2 || n.Teachers != 2 || n.Staff != 2 {
		t.Errorf("now = %+v", n)
	}
	if n.WeekHours != 5 || n.PerTeacher != 1 || n.GroupSize != 1 {
		t.Errorf("week hours %v, per teacher %v, group size %v", n.WeekHours, n.PerTeacher, n.GroupSize)
	}
	// December so far: five lessons held (one called off), one to come.
	if n.MonthHours != 5 || n.MonthPlanned != 6 || n.LastMonthHours != 1 {
		t.Errorf("month %v of %v, last month %v", n.MonthHours, n.MonthPlanned, n.LastMonthHours)
	}
	// A year ago: the student who left later was still in the maths group.
	if y := n.YearAgo; y.Date != "2025-12-10" || y.InGroups != 1 || y.Groups != 1 || y.Teachers != 1 || y.WeekHours != 3 || y.MonthHours != 1 {
		t.Errorf("a year ago = %+v", y)
	}

	p := out.Period
	if p.From != "2026-01-01" || p.To != "2026-12-10" {
		t.Errorf("period %s to %s", p.From, p.To)
	}
	if p.New != 3 || p.Stayed != 2 || p.StillStudying != 2 || p.TrialLeft != 1 || p.Left != 1 || p.Finished != 0 || p.Paused != 1 {
		t.Errorf("period = %+v", p)
	}
	if p.NoShow != nil || p.TrialsChecked != 0 {
		t.Errorf("this year's trial isn't checked yet: no show %v, checked %d", p.NoShow, p.TrialsChecked)
	}
	if p.Hours != 6 || p.Lessons != 6 || p.LeftMonths != 16.2 || p.NewTeachers != 1 {
		t.Errorf("hours %v, lessons %d, left after %v months, new teachers %d", p.Hours, p.Lessons, p.LeftMonths, p.NewTeachers)
	}
	b := out.Before
	if b.From != "2025-01-01" || b.To != "2025-12-10" || b.New != 5 || b.Stayed != 4 || b.TrialLeft != 1 || b.Finished != 1 || b.Hours != 1 {
		t.Errorf("before = %+v", b)
	}
	if b.NoShow == nil || *b.NoShow != 1 || b.TrialsChecked != 1 {
		t.Errorf("last year's trial leaver never came: %v", b.NoShow)
	}

	if len(out.Months) != 12 || out.Months[11].This == nil || out.Months[11].This.Hours != 5 || out.Months[0].Last == nil {
		t.Fatalf("months = %+v", out.Months)
	}
	// On 30 April: the two studying, the one who left in May and the one
	// who paused in June.
	if m := out.Months[3].This; m.New != 1 || m.TrialLeft != 1 || m.InGroups != 4 {
		t.Errorf("April = %+v", m)
	}
	// December so far against 1 to 10 December last year.
	if m := out.Months[11].Last; m == nil || m.Hours != 1 {
		t.Errorf("last December so far = %+v", m)
	}
	if m := out.Months[4].This; m.Left != 1 {
		t.Errorf("May = %+v", m)
	}
	if len(out.Cohorts) == 0 || out.Cohorts[0].Month != "2025-01" || out.Cohorts[len(out.Cohorts)-1].Month != "2026-12" {
		t.Errorf("cohorts from %v", out.Cohorts)
	}

	if len(out.Teachers) != 2 {
		t.Fatalf("teachers = %+v", out.Teachers)
	}
	a := out.Teachers[0]
	if a.Name != "Aziza Karimova" || a.Students != 1 || a.WeekHours != 3 || a.MonthHours != 3 || a.LastMonthHours != 1 ||
		a.Hours != 4 || a.HoursBefore != 1 || !a.Working || len(a.Branches) != 1 || a.Branches[0] != "NORTH" {
		t.Errorf("first teacher = %+v", a)
	}
	if out.Teachers[1].MonthHours != 2 { // Thursday's lesson names no slot: it is the timetable's
		t.Errorf("second teacher = %+v", out.Teachers[1])
	}

	if len(out.Branches) != 2 || out.Branches[0].Studying+out.Branches[1].Studying != 3 {
		t.Errorf("branches = %+v", out.Branches)
	}
	if len(out.Courses) != 3 || out.Courses[2].Name != "" || out.Courses[2].Students != 1 {
		t.Errorf("courses = %+v", out.Courses)
	}
	if len(out.Sources) != 3 || out.Sources[0].Name != "INSTA" || out.Sources[0].New != 2 || out.Sources[0].TrialLeft != 1 ||
		out.Sources[1].Name != "FRIEND" || out.Sources[1].Before != 1 || out.Sources[2].Kind != "none" || out.Sources[2].Before != 4 {
		t.Errorf("sources = %+v", out.Sources)
	}
	if len(out.Timetable) != 5 || out.Timetable[0] != (Slot{Day: 0, Hour: 14, Lessons: 1, Students: 1}) {
		t.Errorf("timetable = %+v", out.Timetable)
	}

	south := s.stats(2026, 2, nil)
	if south.Now.Studying != 2 || south.Now.InGroups != 1 || south.Now.Teachers != 1 || south.Now.WeekHours != 2 ||
		len(south.Teachers) != 1 || south.Period.New != 1 {
		t.Errorf("SOUTH = %+v, teachers %+v", south.Now, south.Teachers)
	}
}

// A trial leaver came when they were at any lesson; absent from every one,
// or never placed on one, they didn't.
func TestTrials(t *testing.T) {
	s := sample()
	s.today = dayOf(time.Date(2026, time.December, 10, 0, 0, 0, 0, time.UTC))
	hh := &fakeDays{days: map[int32][]hollihop.StudentDay{
		3: {{Date: "2026-04-03", Pass: true}, {Date: "2026-04-06"}}, // moved, then came
		7: {{Date: "2025-04-14", Pass: true}},
	}}
	tr := newTrials(hh)
	tr.check(context.Background(), s)
	came := tr.came(s)
	if !came[3] || came[7] || len(came) != 2 {
		t.Fatalf("came = %v", came)
	}
	hh.calls = 0
	tr.check(context.Background(), s)
	if hh.calls != 0 {
		t.Errorf("read again with nothing changed: %d calls", hh.calls)
	}
	s.byID[3].changed = "2026-12-01T09:00:00" // the card changed: read again
	if len(tr.came(s)) != 1 {
		t.Errorf("a changed card's mark is still used")
	}
	tr.check(context.Background(), s)
	if hh.calls != 1 {
		t.Errorf("calls = %d", hh.calls)
	}
}

type fakeDays struct {
	HolliHop
	days  map[int32][]hollihop.StudentDay
	calls int
}

func (f *fakeDays) GetStudentDaysOf(_ context.Context, id int32, _, _ string) ([]hollihop.EdUnitStudentDays, error) {
	f.calls++
	return []hollihop.EdUnitStudentDays{{StudentClientID: id, Days: f.days[id]}}, nil
}
