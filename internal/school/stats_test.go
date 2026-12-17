package school

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/places"
)

// tashkent is the school's time zone in the tests.
var tashkent = time.FixedZone("UZT", 5*3600)

// A small made-up school: two branches, three groups (one of them
// finished last year), eight students, three teachers and seven leads.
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
	s := build(at, dayOf(at), teachers, units, students, enrollments, days)
	statuses := []hollihop.LeadStatus{{ID: 1, Name: "MEETING", Type: "regular"}, {ID: 2, Name: "CAME", Type: "successful"},
		{ID: 3, Name: "NO SHOW", Type: "unsuccessful"}, {ID: 4, Name: "PUT OFF", Type: "pending"}}
	lead := func(created string, status int32, office int32) hollihop.Lead {
		l := hollihop.Lead{Created: created, StatusID: status, Status: "OLD"}
		if office != 0 {
			l.OfficesAndCompanies = []hollihop.Office{{ID: office}}
		}
		return l
	}
	s.addLeads([]hollihop.Lead{
		lead("2026-02-01T05:00:00", 2, 1),
		lead("2026-03-01T05:00:00", 2, 2),
		lead("2026-04-01T05:00:00", 3, 1),
		lead("2025-12-31T20:00:00", 3, 1), // 1 January at the school
		lead("2025-04-10T05:00:00", 2, 0),
		lead("2025-05-01T05:00:00", 4, 0),
		lead("2026-06-01T05:00:00", 99, 2), // a status the list doesn't have
	}, statuses, tashkent)
	return s
}

func TestStats(t *testing.T) {
	s := sample()
	out := s.stats(2026, nil, places.Filter{})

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
	if p.Trials == nil || *p.Trials != (Trials{Leads: 5, Came: 2, NoShow: 2, Waiting: 1}) {
		t.Errorf("trials = %+v", p.Trials)
	}
	if p.Hours != 6 || p.Lessons != 6 || p.LeftMonths != 16.2 || p.NewTeachers != 1 {
		t.Errorf("hours %v, lessons %d, left after %v months, new teachers %d", p.Hours, p.Lessons, p.LeftMonths, p.NewTeachers)
	}
	b := out.Before
	if b.From != "2025-01-01" || b.To != "2025-12-10" || b.New != 5 || b.Stayed != 4 || b.TrialLeft != 1 || b.Finished != 1 || b.Hours != 1 {
		t.Errorf("before = %+v", b)
	}
	if b.Trials == nil || *b.Trials != (Trials{Leads: 2, Came: 1, Postponed: 1}) {
		t.Errorf("trials before = %+v", b.Trials)
	}
	want := []LeadCount{{Name: "CAME", Kind: "successful", Leads: 2, Before: 1}, {Name: "NO SHOW", Kind: "unsuccessful", Leads: 2},
		{Name: "PUT OFF", Kind: "pending", Before: 1}, {Name: "OLD", Leads: 1}}
	if len(out.LeadStatuses) != len(want) {
		t.Fatalf("lead statuses = %+v", out.LeadStatuses)
	}
	for i := range want {
		if out.LeadStatuses[i] != want[i] {
			t.Errorf("lead status %d = %+v, want %+v", i, out.LeadStatuses[i], want[i])
		}
	}

	if len(out.Months) != 12 || out.Months[11].This == nil || out.Months[11].This.Hours != 5 || out.Months[0].Last == nil {
		t.Fatalf("months = %+v", out.Months)
	}
	// On 30 April: the two studying, the one who left in May and the one
	// who paused in June.
	if m := out.Months[0].This; m.NoShow != 1 {
		t.Errorf("January = %+v", m)
	}
	if m := out.Months[3].This; m.New != 1 || m.TrialLeft != 1 || m.InGroups != 4 || m.NoShow != 1 {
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
	for _, br := range out.Branches {
		if br.Name == "NORTH" && (br.Came != 1 || br.NoShow != 2) || br.Name == "SOUTH" && (br.Came != 1 || br.NoShow != 0) {
			t.Errorf("branch %s: came %d, no show %d", br.Name, br.Came, br.NoShow)
		}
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

	south := s.stats(2026, nil, places.Filter{Office: 2})
	if south.Now.Studying != 2 || south.Now.InGroups != 1 || south.Now.Teachers != 1 || south.Now.WeekHours != 2 ||
		len(south.Teachers) != 1 || south.Period.New != 1 || south.Period.Trials.Leads != 2 {
		t.Errorf("SOUTH = %+v, teachers %+v, trials %+v", south.Now, south.Teachers, south.Period.Trials)
	}

	// The places (spec 38.5): SOUTH is the Online department, NORTH an
	// offline branch in a region; each department is its branch's figures.
	capital := int32(1)
	pl := places.New([]places.Region{{ID: 1, Name: "Capital"}}, []places.Office{
		{ID: 1, Name: "NORTH", Department: places.Offline, RegionID: &capital, Placed: true},
		{ID: 2, Name: "SOUTH", Department: places.Online, Placed: true},
	})
	online := s.stats(2026, pl, places.Filter{Dept: places.Online})
	if online.Now != south.Now || online.Period.New != south.Period.New || len(online.Branches) != 1 || online.Branches[0].Name != "SOUTH" ||
		online.Branches[0].Department != places.Online {
		t.Errorf("online = %+v, branches %+v", online.Now, online.Branches)
	}
	north := s.stats(2026, pl, places.Filter{Office: 1})
	offline := s.stats(2026, pl, places.Filter{Dept: places.Offline, Region: 1})
	if offline.Now != north.Now || len(offline.Branches) != 1 || offline.Branches[0].Region != "Capital" || offline.Now.Studying != 1 {
		t.Errorf("offline = %+v, branches %+v", offline.Now, offline.Branches)
	}
	if len(online.Places.Online) != 1 || len(online.Places.Regions) != 1 || len(online.Places.Regions[0].Branches) != 1 {
		t.Errorf("places = %+v", online.Places)
	}
	// NORTH left out: nowhere, the whole school included.
	pl = places.New(nil, []places.Office{{ID: 1, Name: "NORTH", Department: places.Excluded, Placed: true}})
	all := s.stats(2026, pl, places.Filter{})
	if all.Now.Studying != 2 || all.Now.Groups != 1 {
		t.Errorf("NORTH left out = %+v", all.Now)
	}
	for _, br := range all.Branches {
		if br.ID == 1 {
			t.Errorf("NORTH in the branches: %+v", br)
		}
	}
	for _, tr := range all.Teachers {
		for _, b := range tr.Branches {
			if b == "NORTH" {
				t.Errorf("NORTH on a teacher: %+v", tr)
			}
		}
	}

	s.leadsRead = false
	if out := s.stats(2026, nil, places.Filter{}); out.Period.Trials != nil || out.LeadStatuses == nil || len(out.LeadStatuses) != 0 || out.Months[0].This.NoShow != 0 {
		t.Errorf("leads not read: trials %+v, statuses %+v", out.Period.Trials, out.LeadStatuses)
	}
}

// When the CRM's leads can't be read, the rest of the page is still read.
func TestReadWithoutLeads(t *testing.T) {
	hh := &fakeHH{leadsErr: errors.New("no access to the CRM")}
	at := time.Date(2026, time.December, 10, 12, 0, 0, 0, time.UTC)
	s, err := read(context.Background(), hh, at, tashkent)
	if err != nil {
		t.Fatal(err)
	}
	if s.leadsRead || len(s.students) != 1 {
		t.Errorf("leads read %v, students %d", s.leadsRead, len(s.students))
	}
	hh.leadsErr = nil
	if s, err = read(context.Background(), hh, at, tashkent); err != nil || !s.leadsRead || len(s.leads) != 1 {
		t.Errorf("err %v, leads read %v, leads %d", err, s.leadsRead, len(s.leads))
	}
	if hh.createdFrom != "2023-12-31" {
		t.Errorf("leads asked from %s", hh.createdFrom)
	}
}

type fakeHH struct {
	leadsErr    error
	createdFrom string
}

func (f *fakeHH) GetTeachers(context.Context) ([]hollihop.Teacher, error) { return nil, nil }
func (f *fakeHH) GetEdUnits(context.Context) ([]hollihop.EdUnit, error)   { return nil, nil }
func (f *fakeHH) GetStudents(context.Context, string) ([]hollihop.Student, string, error) {
	return []hollihop.Student{{ClientID: 1, StatusID: statusStudying}}, "", nil
}
func (f *fakeHH) GetEnrollmentHistory(context.Context, int32) ([]hollihop.EdUnitStudent, error) {
	return nil, nil
}
func (f *fakeHH) GetLessonDays(context.Context, string, string) ([]hollihop.EdUnitDays, error) {
	return nil, nil
}
func (f *fakeHH) GetLeads(_ context.Context, from string) ([]hollihop.Lead, error) {
	f.createdFrom = from
	return []hollihop.Lead{{Created: "2026-12-01T10:00:00", StatusID: 1}}, f.leadsErr
}
func (f *fakeHH) GetLeadStatuses(context.Context) ([]hollihop.LeadStatus, error) {
	return []hollihop.LeadStatus{{ID: 1, Name: "CAME", Type: "successful"}}, nil
}
