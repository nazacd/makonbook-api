package school

import (
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
)

// Stats is the school statistics page (spec 38). Hours are academic hours
// (HourMinutes each); a place (spec 38.5: the Online department, the offline
// branches, a region's or one) narrows every figure, the branches' table to
// the branches in it. Offices left out of the statistics count nowhere.
type Stats struct {
	AsOf          time.Time      `json:"as_of"` // when HolliHop was read
	Today         string         `json:"today"`
	Year          int            `json:"year"`
	Years         []int          `json:"years"`
	Place         places.Filter  `json:"place"`  // zero: the whole school
	Places        places.Options `json:"places"` // the places to narrow to, for the filter
	HourMinutes   int            `json:"hour_minutes"`
	Now           Now            `json:"now"`
	Period        Period         `json:"period"`
	Before        Period         `json:"before"`
	Months        []Month        `json:"months"`
	Cohorts       []Cohort       `json:"cohorts"`
	Branches      []Branch       `json:"branches"`
	Teachers      []TeacherRow   `json:"teachers"`
	Courses       []Count        `json:"courses"`
	LearningTypes []Count        `json:"learning_types"`
	Sources       []Source       `json:"sources"`
	Timetable     []Slot         `json:"timetable"`
	// LeadStatuses is the period's leads by their status in HolliHop's CRM,
	// in the CRM's order; empty when the leads couldn't be read.
	LeadStatuses []LeadCount `json:"lead_statuses"`
}

// Now is the school today, and the same figures on this day a year ago.
type Now struct {
	Studying       int     `json:"studying"`     // HolliHop's "studying" status
	Paused         int     `json:"paused"`       // postponed their studies
	InGroups       int     `json:"in_groups"`    // in a group today
	NotInGroup     int     `json:"not_in_group"` // studying, in no group today
	Groups         int     `json:"groups"`       // groups with lessons and students
	GroupSize      float64 `json:"group_size"`   // students in a group, on average
	Teachers       int     `json:"teachers"`     // teaching a group now
	Staff          int     `json:"staff"`        // teachers not dismissed
	PerTeacher     float64 `json:"per_teacher"`  // students a working teacher has, on average
	WeekHours      float64 `json:"week_hours"`   // on the timetable, a week
	MonthHours     float64 `json:"month_hours"`  // held this month so far
	MonthPlanned   float64 `json:"month_planned"`
	LastMonthHours float64 `json:"last_month_hours"`
	YearAgo        Then    `json:"year_ago"`
}

// Then is the same figures on an earlier day.
type Then struct {
	Date       string  `json:"date"`
	InGroups   int     `json:"in_groups"`
	Groups     int     `json:"groups"`
	Teachers   int     `json:"teachers"`
	WeekHours  float64 `json:"week_hours"`
	MonthHours float64 `json:"month_hours"` // held in that month up to that day
}

// Period is what happened between two days. The students who came are
// counted by what they are now; those who stopped, by when HolliHop's dates
// say they did.
type Period struct {
	From          string  `json:"from"`
	To            string  `json:"to"`
	New           int     `json:"new"`            // students' cards made
	Stayed        int     `json:"stayed"`         // of them, studied after the trial
	StillStudying int     `json:"still_studying"` // of them, studying now
	TrialLeft     int     `json:"trial_left"`     // of them, left after the trial lesson
	Trials        *Trials `json:"trials"`         // null when HolliHop's leads couldn't be read
	Left          int     `json:"left"`           // left before finishing
	Finished      int     `json:"finished"`
	Paused        int     `json:"paused"`
	LeftMonths    float64 `json:"left_months"`     // months those who left had studied (median)
	FinishedMonth float64 `json:"finished_months"` // and those who finished
	Hours         float64 `json:"hours"`           // held
	Lessons       int     `json:"lessons"`
	NewTeachers   int     `json:"new_teachers"` // teachers' cards made
}

// Trials is the leads made in a period, by where they stand now. The
// school books trial lessons in HolliHop's CRM and marks there whether the
// lead came; a student's first day is marked absent ("demo") either way, so
// attendance can't tell.
type Trials struct {
	Leads     int `json:"leads"`
	Came      int `json:"came"`      // a successful status: came to the trial lesson
	NoShow    int `json:"no_show"`   // an unsuccessful one: didn't come
	Postponed int `json:"postponed"` // put off
	Waiting   int `json:"waiting"`   // still being worked on: booked, or waiting for an answer
}

// LeadCount is the leads of one CRM status, in the period and a year before.
type LeadCount struct {
	Name   string `json:"name"` // as HolliHop names it
	Kind   string `json:"kind"` // regular, successful, unsuccessful or pending
	Leads  int    `json:"leads"`
	Before int    `json:"before"`
}

// Month is one month of the year and the same month a year before; null
// for months still to come, or before HolliHop has anything.
type Month struct {
	Month int           `json:"month"`
	This  *MonthFigures `json:"this"`
	Last  *MonthFigures `json:"last"`
}

type MonthFigures struct {
	New       int     `json:"new"`
	Stayed    int     `json:"stayed"`
	TrialLeft int     `json:"trial_left"`
	NoShow    int     `json:"no_show"` // leads who didn't come to the trial lesson
	Left      int     `json:"left"`
	Finished  int     `json:"finished"`
	Hours     float64 `json:"hours"`
	InGroups  int     `json:"in_groups"` // on the month's last day, or today
}

// Cohort is the students who came in one month, by what they are now.
type Cohort struct {
	Month     string `json:"month"` // "2026-03"
	New       int    `json:"new"`
	Studying  int    `json:"studying"`
	Finished  int    `json:"finished"`
	Paused    int    `json:"paused"`
	Left      int    `json:"left"`
	TrialLeft int    `json:"trial_left"`
}

type Branch struct {
	ID              int32   `json:"id"` // 0: students whose branch HolliHop doesn't say
	Name            string  `json:"name"`
	Department      string  `json:"department"` // online or offline ("" for no branch)
	Region          string  `json:"region"`     // an offline branch's, "" when none yet
	Studying        int     `json:"studying"`
	InGroups        int     `json:"in_groups"`
	InGroupsYearAgo int     `json:"in_groups_year_ago"`
	Groups          int     `json:"groups"`
	Teachers        int     `json:"teachers"`
	WeekHours       float64 `json:"week_hours"`
	MonthHours      float64 `json:"month_hours"`
	New             int     `json:"new"`
	NewBefore       int     `json:"new_before"`
	Stayed          int     `json:"stayed"`
	TrialLeft       int     `json:"trial_left"`
	Came            int     `json:"came"`    // leads who came to the trial lesson
	NoShow          int     `json:"no_show"` // and who didn't
	Left            int     `json:"left"`
	LeftBefore      int     `json:"left_before"`
	Hours           float64 `json:"hours"`
	HoursBefore     float64 `json:"hours_before"`
}

type TeacherRow struct {
	ID             int32    `json:"id"`
	Name           string   `json:"name"`
	Branches       []string `json:"branches"`
	Working        bool     `json:"working"` // teaches a group now
	Fired          bool     `json:"fired"`
	Since          *string  `json:"since"` // when their card was made
	Groups         int      `json:"groups"`
	Students       int      `json:"students"`
	WeekHours      float64  `json:"week_hours"`
	MonthHours     float64  `json:"month_hours"`
	LastMonthHours float64  `json:"last_month_hours"`
	Hours          float64  `json:"hours"`        // in the period
	HoursBefore    float64  `json:"hours_before"` // in the period a year before
}

// Count is students studying now by one of their groups' traits; a student
// in two groups counts in each.
type Count struct {
	Name     string `json:"name"` // "" for those in no group now
	Students int    `json:"students"`
}

// Source is how the period's new students heard of the school.
type Source struct {
	Name      string `json:"name"` // as typed in HolliHop, in capitals
	Kind      string `json:"kind"` // source, other (the rest together) or none (not given)
	New       int    `json:"new"`
	Stayed    int    `json:"stayed"`
	TrialLeft int    `json:"trial_left"`
	Before    int    `json:"before"` // new in the period a year before
}

// Slot is the lessons a week starting in one hour of one weekday.
type Slot struct {
	Day      int `json:"day"` // Monday 0 to Sunday 6
	Hour     int `json:"hour"`
	Lessons  int `json:"lessons"`
	Students int `json:"students"`
}

// sourcesShown is how many sources are named; the rest are Other.
const sourcesShown = 8

// view is the snapshot narrowed to a place, or to what has no branch.
type view struct {
	*snapshot
	pl    *places.Places
	place places.Filter
	none  bool // only the students and groups with no branch
}

// in says whether a figure of an office belongs in the view.
func (v view) in(office int32) bool {
	if v.none {
		return office == 0
	}
	return v.pl.Match(v.place, office)
}

// whole: the whole school, nothing narrowed.
func (v view) whole() bool { return !v.none && v.place.All() }

func (v view) student(p *student) bool { return v.in(p.branch) }

func (v view) lead(l lead) bool { return v.in(l.office) }

func (v view) unit(u *unit) bool { return v.in(u.office) }

// yearCards is how many students' cards make a year worth showing: a
// school's first cards are often a handful made before it moved in.
const yearCards = 10

// years are the years HolliHop has students for, this one last.
func (s *snapshot) years() []int {
	now := s.today.time().Year()
	cards := map[int]int{}
	for _, p := range s.students {
		if p.created > 0 {
			cards[p.created.time().Year()]++
		}
	}
	first := now
	for y := now - 10; y < now; y++ {
		if cards[y] >= yearCards {
			first = y
			break
		}
	}
	var out []int
	for y := first; y <= now; y++ {
		out = append(out, y)
	}
	return out
}

// bounds is the year's period: up to today in the current year, the whole
// of an earlier one; and the same days a year before.
func (s *snapshot) bounds(year int) (from, to, bfrom, bto day) {
	from = date(year, time.January, 1)
	to = date(year, time.December, 31)
	if year == s.today.time().Year() {
		to = s.today
	}
	return from, to, from.yearStart(-1), to.yearAgo()
}

func (s *snapshot) stats(year int, pl *places.Places, place places.Filter) Stats {
	v := view{snapshot: s, pl: pl, place: place}
	from, to, bfrom, bto := s.bounds(year)
	out := Stats{
		AsOf: s.at, Today: s.today.String(), Year: year, Years: s.years(), Place: place, Places: pl.Options(s.offices),
		HourMinutes: AcademicMinutes,
		Now:         v.now(),
		Period:      v.period(from, to),
		Before:      v.period(bfrom, bto),
		Months:      v.months(year),
		Cohorts:     v.cohorts(bfrom, to),
		Branches:    v.branches(from, to, bfrom, bto),
		Teachers:    v.teacherRows(from, to, bfrom, bto),
		Sources:     v.sources(from, to, bfrom, bto),
		Timetable:   v.timetable(),
	}
	out.LeadStatuses = v.leadCounts(from, to, bfrom, bto)
	out.Courses, out.LearningTypes = v.courses()
	return out
}

// moment is the school on one day: its groups with students, their
// students, the slots and teachers.
type moment struct {
	inGroups map[*student]bool
	groups   map[*unit]map[*student]bool
	items    []*item
	teachers map[int32]map[*unit]bool
}

func (v view) at(d day) moment {
	m := moment{inGroups: map[*student]bool{}, groups: map[*unit]map[*student]bool{}, teachers: map[int32]map[*unit]bool{}}
	for _, u := range v.units {
		if !v.unit(u) {
			continue
		}
		var slots []*item
		for _, it := range u.items {
			if it.covers(d) {
				slots = append(slots, it)
			}
		}
		if len(slots) == 0 {
			continue
		}
		who := map[*student]bool{}
		for _, sp := range u.members {
			if sp.covers(d) && sp.student.inGroupOn(d) {
				who[sp.student] = true
			}
		}
		if len(who) == 0 {
			continue
		}
		m.groups[u] = who
		for p := range who {
			m.inGroups[p] = true
		}
		for _, it := range slots {
			m.items = append(m.items, it)
			for _, t := range it.teachers {
				if tt := v.teachers[t]; tt != nil && tt.fired {
					continue
				}
				if m.teachers[t] == nil {
					m.teachers[t] = map[*unit]bool{}
				}
				m.teachers[t][u] = true
			}
		}
	}
	return m
}

func (m moment) weekHours() float64 {
	n := 0
	for _, it := range m.items {
		n += it.weekMinutes()
	}
	return hours(float64(n))
}

func (v view) now() Now {
	t := v.today
	m := v.at(t)
	out := Now{InGroups: len(m.inGroups), Groups: len(m.groups), Teachers: len(m.teachers), WeekHours: m.weekHours()}
	for _, p := range v.students {
		if !v.student(p) {
			continue
		}
		switch p.status {
		case statusStudying:
			out.Studying++
			if !m.inGroups[p] {
				out.NotInGroup++
			}
		case statusPaused:
			out.Paused++
		}
	}
	seats := 0
	for _, who := range m.groups {
		seats += len(who)
	}
	out.GroupSize = ratio(seats, len(m.groups))
	students := 0
	for _, units := range m.teachers {
		students += len(studentsOf(m, units))
	}
	out.PerTeacher = ratio(students, len(m.teachers))
	if v.whole() {
		for _, tt := range v.teachers {
			if !tt.fired {
				out.Staff++
			}
		}
	} else {
		out.Staff = len(m.teachers)
	}
	out.MonthHours, _ = v.held(t.monthStart(), t)
	out.MonthPlanned, _ = v.held(t.monthStart(), t.monthEnd())
	last := t.monthStart() - 1
	out.LastMonthHours, _ = v.held(last.monthStart(), last)

	ago := t.yearAgo()
	ma := v.at(ago)
	out.YearAgo = Then{Date: ago.String(), InGroups: len(ma.inGroups), Groups: len(ma.groups), Teachers: len(ma.teachers),
		WeekHours: ma.weekHours()}
	out.YearAgo.MonthHours, _ = v.held(ago.monthStart(), ago)
	return out
}

func studentsOf(m moment, units map[*unit]bool) map[*student]bool {
	out := map[*student]bool{}
	for u := range units {
		for p := range m.groups[u] {
			out[p] = true
		}
	}
	return out
}

// held is the academic hours and lessons held between two days.
func (v view) held(from, to day) (float64, int) {
	minutes, n := 0.0, 0
	for _, d := range v.days {
		if d.date >= from && d.date <= to && v.unit(d.unit) {
			minutes += d.minutes
			n++
		}
	}
	return hours(minutes), n
}

// teacherMinutes is each teacher's minutes taught between two days: a
// lesson's minutes go to the teachers of its slots, shared by the slots'
// lengths when it has several.
func (v view) teacherMinutes(from, to day) map[int32]float64 {
	out := map[int32]float64{}
	for _, d := range v.days {
		if d.date < from || d.date > to || !v.unit(d.unit) || len(d.items) == 0 {
			continue
		}
		total := 0
		for _, it := range d.items {
			total += it.minutes
		}
		for _, it := range d.items {
			share := d.minutes / float64(len(d.items))
			if total > 0 {
				share = d.minutes * float64(it.minutes) / float64(total)
			}
			for _, t := range it.teachers {
				out[t] += share
			}
		}
	}
	return out
}

func (v view) period(from, to day) Period {
	out := Period{From: from.String(), To: to.String()}
	out.Hours, out.Lessons = v.held(from, to)
	var leftFor, finishedFor []float64
	out.Trials = v.trials(from, to)
	for _, p := range v.students {
		if !v.student(p) {
			continue
		}
		if p.created >= from && p.created <= to {
			out.New++
			switch p.status {
			case statusTrialLeft:
				out.TrialLeft++
			case statusStudying, statusFinished, statusLeft, statusPaused:
				out.Stayed++
				if p.status == statusStudying {
					out.StillStudying++
				}
			}
		}
		if p.left < from || p.left > to {
			continue
		}
		switch p.status {
		case statusLeft:
			out.Left++
			if p.first > 0 {
				leftFor = append(leftFor, months(p.left-p.first))
			}
		case statusFinished:
			out.Finished++
			if p.first > 0 {
				finishedFor = append(finishedFor, months(p.left-p.first))
			}
		case statusPaused:
			out.Paused++
		}
	}
	out.LeftMonths, out.FinishedMonth = median(leftFor), median(finishedFor)
	if v.whole() {
		for _, t := range v.teachers {
			if t.created >= from && t.created <= to {
				out.NewTeachers++
			}
		}
	}
	return out
}

// trials counts the leads made between two days by the kind of their
// status now; nil when the leads couldn't be read.
func (v view) trials(from, to day) *Trials {
	if !v.leadsRead {
		return nil
	}
	var t Trials
	for _, l := range v.leads {
		if l.created < from || l.created > to || !v.lead(l) {
			continue
		}
		t.Leads++
		switch v.leadStatuses[l.status].kind {
		case leadCame:
			t.Came++
		case leadNoShow:
			t.NoShow++
		case leadPutOff:
			t.Postponed++
		default:
			t.Waiting++
		}
	}
	return &t
}

// leadCounts is the leads of each CRM status made in the period and the
// same days a year before; statuses with none in either are left out.
func (v view) leadCounts(from, to, bfrom, bto day) []LeadCount {
	if !v.leadsRead {
		return []LeadCount{}
	}
	out := make([]LeadCount, len(v.leadStatuses))
	for i, st := range v.leadStatuses {
		out[i] = LeadCount{Name: st.name, Kind: st.kind}
	}
	for _, l := range v.leads {
		if !v.lead(l) {
			continue
		}
		if l.created >= from && l.created <= to {
			out[l.status].Leads++
		}
		if l.created >= bfrom && l.created <= bto {
			out[l.status].Before++
		}
	}
	kept := out[:0]
	for _, c := range out {
		if c.Leads+c.Before > 0 {
			kept = append(kept, c)
		}
	}
	return kept
}

func (v view) months(year int) []Month {
	start := v.dataStart()
	out := make([]Month, 12)
	for i := range out {
		m := time.Month(i + 1)
		out[i].Month = i + 1
		for k, y := range []int{year, year - 1} {
			from := date(y, m, 1)
			to := from.monthEnd()
			if from > v.today || to < start {
				continue
			}
			to = min(to, v.today)
			if k == 1 && year == v.today.time().Year() && m == v.today.time().Month() {
				to = v.today.yearAgo() // this month so far: the same days of it
			}
			f := v.monthFigures(from, to)
			if k == 0 {
				out[i].This = &f
			} else {
				out[i].Last = &f
			}
		}
	}
	return out
}

// dataStart is the first day HolliHop has a student or a lesson for.
func (s *snapshot) dataStart() day {
	first := s.today
	for _, p := range s.students {
		if p.created > 0 {
			first = min(first, p.created)
		}
	}
	for _, d := range s.days {
		first = min(first, d.date)
	}
	return first
}

func (v view) monthFigures(from, to day) MonthFigures {
	var f MonthFigures
	f.Hours, _ = v.held(from, to)
	for _, p := range v.students {
		if !v.student(p) {
			continue
		}
		if p.created >= from && p.created <= to {
			f.New++
			switch p.status {
			case statusTrialLeft:
				f.TrialLeft++
			case statusStudying, statusFinished, statusLeft, statusPaused:
				f.Stayed++
			}
		}
		if p.left >= from && p.left <= to {
			switch p.status {
			case statusLeft:
				f.Left++
			case statusFinished:
				f.Finished++
			}
		}
		if p.inGroupOn(to) {
			f.InGroups++
		}
	}
	if t := v.trials(from, to); t != nil {
		f.NoShow = t.NoShow
	}
	return f
}

// cohorts are the students who came each month between two days.
func (v view) cohorts(from, to day) []Cohort {
	idx := map[string]int{}
	var out []Cohort
	for m := from.monthStart(); m <= to; m = m.monthEnd() + 1 {
		idx[m.time().Format("2006-01")] = len(out)
		out = append(out, Cohort{Month: m.time().Format("2006-01")})
	}
	for _, p := range v.students {
		if !v.student(p) || p.created < from || p.created > to {
			continue
		}
		i, ok := idx[p.created.time().Format("2006-01")]
		if !ok {
			continue
		}
		c := &out[i]
		c.New++
		switch p.status {
		case statusStudying:
			c.Studying++
		case statusFinished:
			c.Finished++
		case statusPaused:
			c.Paused++
		case statusLeft:
			c.Left++
		case statusTrialLeft:
			c.TrialLeft++
		}
	}
	start := v.dataStart().monthStart()
	for len(out) > 0 && out[0].New == 0 && idxDay(out[0].Month) < start {
		out = out[1:]
	}
	return out
}

func idxDay(month string) day {
	t, _ := time.Parse("2006-01", month)
	return dayOf(t)
}

// branches are the place's branches (the whole school's: with the Online
// department's office, and what has no branch), each on its own.
func (v view) branches(from, to, bfrom, bto day) []Branch {
	s := v.snapshot
	ids := map[int32]bool{}
	for id := range s.offices {
		ids[id] = true
	}
	for _, p := range s.students {
		ids[p.branch] = true
	}
	regions := map[int32]string{}
	for _, r := range v.pl.Options(nil).Regions {
		regions[r.ID] = r.Name
	}
	var out []Branch
	for id := range ids {
		if (id == 0 && !v.place.All()) || (id != 0 && !v.pl.Match(v.place, id)) {
			continue // not in the place, or left out
		}
		v := view{snapshot: s, pl: v.pl, place: places.Filter{Office: id}, none: id == 0}
		b := Branch{ID: id, Name: s.offices[id], Department: v.pl.Dept(id), Region: regions[v.pl.Region(id)]}
		now := v.now()
		b.Studying, b.InGroups, b.Groups, b.Teachers = now.Studying, now.InGroups, now.Groups, now.Teachers
		b.WeekHours, b.MonthHours, b.InGroupsYearAgo = now.WeekHours, now.MonthHours, now.YearAgo.InGroups
		p, q := v.period(from, to), v.period(bfrom, bto)
		b.New, b.NewBefore, b.Stayed, b.TrialLeft = p.New, q.New, p.Stayed, p.TrialLeft
		b.Left, b.LeftBefore, b.Hours, b.HoursBefore = p.Left, q.Left, p.Hours, q.Hours
		if p.Trials != nil {
			b.Came, b.NoShow = p.Trials.Came, p.Trials.NoShow
		}
		if id == 0 && b.Studying+b.New+b.NewBefore == 0 {
			continue
		}
		if b.Studying+b.InGroupsYearAgo+b.New+b.NewBefore+b.Groups == 0 && b.Hours+b.HoursBefore == 0 {
			continue // a branch with nothing in either year
		}
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Studying != out[j].Studying {
			return out[i].Studying > out[j].Studying
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (v view) teacherRows(from, to, bfrom, bto day) []TeacherRow {
	m := v.at(v.today)
	t := v.today
	last := t.monthStart() - 1
	month, lastMonth := v.teacherMinutes(t.monthStart(), t), v.teacherMinutes(last.monthStart(), last)
	period, before := v.teacherMinutes(from, to), v.teacherMinutes(bfrom, bto)
	week := map[int32]int{}
	for _, it := range m.items {
		for _, id := range it.teachers {
			week[id] += it.weekMinutes()
		}
	}
	// Where they teach: their groups now, else those of the period.
	where := map[int32]map[int32]bool{}
	note := func(id int32, office int32) {
		if where[id] == nil {
			where[id] = map[int32]bool{}
		}
		where[id][office] = true
	}
	for id, units := range m.teachers {
		for u := range units {
			note(id, u.office)
		}
	}
	for _, d := range v.days {
		if d.date < from || d.date > to || !v.unit(d.unit) {
			continue
		}
		for _, it := range d.items {
			for _, id := range it.teachers {
				if _, now := m.teachers[id]; !now {
					note(id, d.unit.office)
				}
			}
		}
	}
	ids := map[int32]bool{}
	for _, mm := range []map[int32]float64{period, before, month} {
		for id, n := range mm {
			if n > 0 {
				ids[id] = true
			}
		}
	}
	for id := range m.teachers {
		ids[id] = true
	}
	out := make([]TeacherRow, 0, len(ids))
	for id := range ids {
		r := TeacherRow{ID: id, Groups: len(m.teachers[id]), Students: len(studentsOf(m, m.teachers[id])),
			WeekHours: hours(float64(week[id])), MonthHours: hours(month[id]), LastMonthHours: hours(lastMonth[id]),
			Hours: hours(period[id]), HoursBefore: hours(before[id])}
		_, r.Working = m.teachers[id]
		if tt := v.teachers[id]; tt != nil {
			r.Name, r.Fired = tt.name, tt.fired
			if tt.created > 0 {
				s := tt.created.String()
				r.Since = &s
			}
		}
		for o := range where[id] {
			if n := v.offices[o]; n != "" && !v.pl.Excluded(o) {
				r.Branches = append(r.Branches, n)
			}
		}
		sort.Strings(r.Branches)
		if r.Branches == nil {
			r.Branches = []string{}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Students != b.Students {
			return a.Students > b.Students
		}
		if a.Hours != b.Hours {
			return a.Hours > b.Hours
		}
		return a.Name < b.Name
	})
	return out
}

// courses are the students in groups now by their groups' course and
// learning type; studying students in no group are counted under "".
func (v view) courses() (courses, types []Count) {
	m := v.at(v.today)
	byCourse, byType := map[string]map[*student]bool{}, map[string]map[*student]bool{}
	add := func(to map[string]map[*student]bool, k string, p *student) {
		if to[k] == nil {
			to[k] = map[*student]bool{}
		}
		to[k][p] = true
	}
	for u, who := range m.groups {
		for p := range who {
			add(byCourse, u.discipline, p)
			add(byType, u.learningType, p)
		}
	}
	none := 0
	for _, p := range v.students {
		if v.student(p) && p.status == statusStudying && !m.inGroups[p] {
			none++
		}
	}
	list := func(from map[string]map[*student]bool) []Count {
		out := []Count{}
		for k, who := range from {
			if k == "" {
				k = "Unnamed"
			}
			out = append(out, Count{Name: k, Students: len(who)})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Students != out[j].Students {
				return out[i].Students > out[j].Students
			}
			return out[i].Name < out[j].Name
		})
		if none > 0 {
			out = append(out, Count{Name: "", Students: none})
		}
		return out
	}
	return list(byCourse), list(byType)
}

// sourceName is how a student heard of the school, tidied; "" when not
// given (HolliHop's cards often hold a dash).
func sourceName(s string) string {
	t := strings.ToUpper(strings.Join(strings.Fields(s), " "))
	if strings.Trim(t, "-=.*_+/ ") == "" {
		return ""
	}
	return t
}

func (v view) sources(from, to, bfrom, bto day) []Source {
	by := map[string]*Source{}
	get := func(name string) *Source {
		if by[name] == nil {
			by[name] = &Source{Name: name, Kind: "source"}
			if name == "" {
				by[name].Kind = "none"
			}
		}
		return by[name]
	}
	for _, p := range v.students {
		if !v.student(p) {
			continue
		}
		switch {
		case p.created >= from && p.created <= to:
			s := get(sourceName(p.source))
			s.New++
			switch p.status {
			case statusTrialLeft:
				s.TrialLeft++
			case statusStudying, statusFinished, statusLeft, statusPaused:
				s.Stayed++
			}
		case p.created >= bfrom && p.created <= bto:
			get(sourceName(p.source)).Before++
		}
	}
	var named []Source
	var none *Source
	for _, s := range by {
		if s.Kind == "none" {
			none = s
			continue
		}
		named = append(named, *s)
	}
	sort.Slice(named, func(i, j int) bool {
		if named[i].New != named[j].New {
			return named[i].New > named[j].New
		}
		if named[i].Before != named[j].Before {
			return named[i].Before > named[j].Before
		}
		return named[i].Name < named[j].Name
	})
	out := []Source{}
	other := Source{Name: "", Kind: "other"}
	for i, s := range named {
		if i < sourcesShown {
			out = append(out, s)
			continue
		}
		other.New += s.New
		other.Stayed += s.Stayed
		other.TrialLeft += s.TrialLeft
		other.Before += s.Before
	}
	if other.New+other.Before > 0 {
		out = append(out, other)
	}
	if none != nil {
		out = append(out, *none)
	}
	return out
}

// timetable is the week's lessons now, by weekday and starting hour, with
// the students in them.
func (v view) timetable() []Slot {
	m := v.at(v.today)
	type key struct{ day, hour int }
	by := map[key]*Slot{}
	for _, it := range m.items {
		if it.minutes == 0 {
			continue
		}
		for d := 0; d < 7; d++ {
			if it.weekdays&(1<<d) == 0 {
				continue
			}
			k := key{d, it.start / 60}
			if by[k] == nil {
				by[k] = &Slot{Day: d, Hour: k.hour}
			}
			by[k].Lessons++
			by[k].Students += len(m.groups[it.unit])
		}
	}
	out := make([]Slot, 0, len(by))
	for _, s := range by {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Day != out[j].Day {
			return out[i].Day < out[j].Day
		}
		return out[i].Hour < out[j].Hour
	})
	return out
}

// hours turns minutes into academic hours, to a tenth.
func hours(minutes float64) float64 {
	return math.Round(minutes/AcademicMinutes*10) / 10
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return math.Round(float64(a)/float64(b)*10) / 10
}

// months is a length of time in months, to a tenth.
func months(d day) float64 { return math.Round(float64(d)/30.44*10) / 10 }

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	sort.Float64s(xs)
	n := len(xs)
	if n%2 == 1 {
		return xs[n/2]
	}
	return math.Round((xs[n/2-1]+xs[n/2])/2*10) / 10
}
