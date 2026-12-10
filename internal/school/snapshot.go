package school

import (
	"math"
	"math/bits"
	"sort"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// day is a calendar day, counted from 1 January 1970. HolliHop's dates have
// no time zone: they are the school's days.
type day int32

// never is the end of an enrollment with no end date.
const never day = math.MaxInt32

func dayOf(t time.Time) day {
	y, m, d := t.Date()
	return day(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400) //nolint:gosec // days since 1970 fit for millennia
}

// parseDay reads "2006-01-02", or the date of "2006-01-02T15:04:05"; ok is
// false for anything else, an empty value included.
func parseDay(s string) (day, bool) {
	if len(s) < 10 {
		return 0, false
	}
	t, err := time.Parse(time.DateOnly, s[:10])
	if err != nil {
		return 0, false
	}
	return dayOf(t), true
}

func (d day) time() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }

func (d day) String() string { return d.time().Format(time.DateOnly) }

func date(y int, m time.Month, d int) day { return dayOf(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)) }

// yearStart is 1 January of d's year plus n years.
func (d day) yearStart(n int) day { return date(d.time().Year()+n, time.January, 1) }

func (d day) monthStart() day {
	t := d.time()
	return date(t.Year(), t.Month(), 1)
}

func (d day) monthEnd() day {
	t := d.time()
	return date(t.Year(), t.Month()+1, 1) - 1
}

// yearAgo is the same day a year before; 29 February becomes the 28th.
func (d day) yearAgo() day {
	t := d.time()
	if t.Month() == time.February && t.Day() == 29 {
		return date(t.Year()-1, time.February, 28)
	}
	return date(t.Year()-1, t.Month(), t.Day())
}

// weekday is Monday 0 to Sunday 6.
func (d day) weekday() int { return (int(d.time().Weekday()) + 6) % 7 }

// HolliHop's student statuses (GetStudents' StatusId).
const (
	statusStudying  = 2 // Занимается
	statusFinished  = 3 // Закончил обучение
	statusLeft      = 4 // Ушел (старый ученик): left before finishing
	statusTrialLeft = 5 // Ушел (после пробного урока): left after the trial lesson
	statusPaused    = 6 // Отложил обучение
)

// AcademicMinutes is one academic hour as HolliHop counts it (а.ч.): one
// lesson of the school's 90 minutes. Hours are always these.
const AcademicMinutes = 90

// snapshot is HolliHop as it was at one moment, ready to be counted.
type snapshot struct {
	at       time.Time
	today    day
	offices  map[int32]string
	teachers map[int32]*teacher
	units    map[int32]*unit
	items    map[int32]*item
	students []*student
	byID     map[int32]*student
	days     []lessonDay
	// The CRM's leads, when they could be read (leadsRead).
	leadsRead    bool
	leadStatuses []leadStatus // in the CRM's order
	leads        []lead
}

// The kinds of the CRM's lead statuses (GetLeadStatuses' Type).
const (
	leadCame   = "successful"   // a finished lead: came to the trial lesson
	leadNoShow = "unsuccessful" // a finished lead: didn't come
	leadPutOff = "pending"      // put off; "regular" is still being worked on
)

type leadStatus struct {
	id         int32
	name, kind string
}

// lead is one who got in touch: when, in which branch (0 when the CRM
// doesn't say) and their status now, an index into leadStatuses.
type lead struct {
	created day
	office  int32
	status  int
}

type teacher struct {
	id      int32
	name    string
	fired   bool
	created day // 0 when unknown
}

// unit is a group.
type unit struct {
	id           int32
	office       int32
	discipline   string
	learningType string
	items        []*item
	members      []span // its students' enrollments
}

// item is a recurring lesson slot of a group: its teachers, days and times.
type item struct {
	id         int32
	unit       *unit
	begin, end day // end is never when open
	weekdays   int16
	start      int // minutes from midnight
	minutes    int
	teachers   []int32
}

func (it *item) covers(d day) bool { return it.begin <= d && d <= it.end }

// weekMinutes is the slot's minutes in a week.
func (it *item) weekMinutes() int {
	return it.minutes * bits.OnesCount16(uint16(it.weekdays&0x7f)) //nolint:gosec // masked to seven bits
}

type student struct {
	id      int32
	status  int32
	created day    // 0 when unknown
	changed string // the card's Updated, as HolliHop sends it
	source  string
	types   []string
	offices []int32
	spans   []span // enrollments with a start date, earliest first
	first   day    // the first enrollment's start, 0 without one
	// left is when, by HolliHop's dates, a student who no longer studies
	// stopped: the end of their last group, or the day their card last
	// changed, whichever came first. never for those studying.
	left   day
	branch int32 // where they study or studied last, 0 when unknown
}

type span struct {
	unit       *unit
	student    *student
	begin, end day
}

func (s span) covers(d day) bool { return s.begin <= d && d <= s.end }

// inGroupOn: the student was in a group on d, and hadn't left by then (the
// school doesn't always close the enrollments of those who leave).
func (s *student) inGroupOn(d day) bool {
	if d > s.left {
		return false
	}
	for _, sp := range s.spans {
		if sp.covers(d) {
			return true
		}
	}
	return false
}

// lessonDay is one lesson of a group that was held, or is to come.
type lessonDay struct {
	unit    *unit
	date    day
	minutes float64
	items   []*item
}

func build(at time.Time, today day, teachers []hollihop.Teacher, units []hollihop.EdUnit, students []hollihop.Student,
	enrollments []hollihop.EdUnitStudent, days []hollihop.EdUnitDays) *snapshot {
	s := &snapshot{
		at: at, today: today,
		offices:  map[int32]string{},
		teachers: make(map[int32]*teacher, len(teachers)),
		units:    make(map[int32]*unit, len(units)),
		items:    map[int32]*item{},
		byID:     make(map[int32]*student, len(students)),
	}
	for _, t := range teachers {
		tt := &teacher{id: t.ID, name: name(t.FirstName, t.LastName), fired: t.Fired}
		tt.created, _ = parseDay(t.Created)
		s.teachers[t.ID] = tt
	}
	for _, u := range units {
		uu := &unit{id: u.ID, office: u.OfficeOrCompanyID, discipline: strings.TrimSpace(u.Discipline),
			learningType: strings.TrimSpace(u.LearningType)}
		if u.OfficeOrCompanyID != 0 && strings.TrimSpace(u.OfficeOrCompanyName) != "" {
			s.offices[u.OfficeOrCompanyID] = strings.TrimSpace(u.OfficeOrCompanyName)
		}
		for _, si := range u.ScheduleItems {
			it := &item{id: si.ID, unit: uu, weekdays: si.Weekdays, teachers: si.TeacherIDs, end: never}
			var ok bool
			if it.begin, ok = parseDay(si.BeginDate); !ok {
				continue
			}
			if e, ok := parseDay(si.EndDate); ok {
				it.end = e
			}
			b, okb := clock(si.BeginTime)
			e, oke := clock(si.EndTime)
			if okb && oke && e > b {
				it.start, it.minutes = b, e-b
			}
			uu.items = append(uu.items, it)
			s.items[it.id] = it
		}
		s.units[u.ID] = uu
	}
	for _, st := range students {
		if st.ClientID == 0 {
			continue
		}
		p := &student{id: st.ClientID, status: st.StatusID, changed: st.Updated, source: st.AdSource, types: st.LearningTypes,
			left: never}
		p.created, _ = parseDay(st.Created)
		for _, o := range st.OfficesAndCompanies {
			p.offices = append(p.offices, o.ID)
			if o.ID != 0 && strings.TrimSpace(o.Name) != "" && s.offices[o.ID] == "" {
				s.offices[o.ID] = strings.TrimSpace(o.Name)
			}
		}
		if u, ok := parseDay(st.Updated); ok {
			p.left = u // for now: the day the card last changed
		}
		s.students = append(s.students, p)
		s.byID[p.id] = p
	}
	for _, e := range enrollments {
		p, u := s.byID[e.StudentClientID], s.units[e.EdUnitID]
		if p == nil || u == nil {
			continue
		}
		b, ok := parseDay(e.BeginDate)
		if !ok {
			continue // added to a group with no dates: never placed on a lesson
		}
		sp := span{unit: u, student: p, begin: b, end: never}
		if d, ok := parseDay(e.EndDate); ok && d >= b {
			sp.end = d
		}
		p.spans = append(p.spans, sp)
	}
	for _, p := range s.students {
		sort.Slice(p.spans, func(i, j int) bool { return p.spans[i].begin < p.spans[j].begin })
		settle(p, today)
		for _, sp := range p.spans {
			sp.unit.members = append(sp.unit.members, sp)
		}
	}
	for _, u := range days {
		uu := s.units[u.ID]
		if uu == nil {
			continue
		}
		for _, d := range u.Days {
			dd, ok := parseDay(d.Date)
			if !ok || d.Pass || d.Minutes <= 0 {
				continue // called off
			}
			ld := lessonDay{unit: uu, date: dd, minutes: d.Minutes}
			for _, id := range d.ScheduleItemIDs {
				if it := s.items[id]; it != nil {
					ld.items = append(ld.items, it)
				}
			}
			if len(ld.items) == 0 { // the slot of that day, when HolliHop names none
				for _, it := range uu.items {
					if it.covers(dd) && it.weekdays&(1<<dd.weekday()) != 0 {
						ld.items = append(ld.items, it)
					}
				}
			}
			s.days = append(s.days, ld)
		}
	}
	return s
}

// addLeads adds the CRM's leads. Their times are UTC: each is counted on
// its day at the school (loc).
func (s *snapshot) addLeads(leads []hollihop.Lead, statuses []hollihop.LeadStatus, loc *time.Location) {
	s.leadsRead = true
	idx := make(map[int32]int, len(statuses))
	for _, st := range statuses {
		idx[st.ID] = len(s.leadStatuses)
		s.leadStatuses = append(s.leadStatuses, leadStatus{id: st.ID, name: strings.TrimSpace(st.Name),
			kind: strings.ToLower(strings.TrimSpace(st.Type))})
	}
	for _, l := range leads {
		created, ok := utcDay(l.Created, loc)
		if !ok {
			continue
		}
		i, ok := idx[l.StatusID]
		if !ok { // a status the list doesn't have: counted, of no kind
			i = len(s.leadStatuses)
			idx[l.StatusID] = i
			s.leadStatuses = append(s.leadStatuses, leadStatus{id: l.StatusID, name: strings.TrimSpace(l.Status)})
		}
		ld := lead{created: created, status: i}
		for _, o := range l.OfficesAndCompanies {
			if o.ID != 0 {
				ld.office = o.ID
				break
			}
		}
		s.leads = append(s.leads, ld)
	}
}

// utcDay is the school's day (loc) of a UTC time as HolliHop sends it,
// "2006-01-02T15:04:05" (seconds and a zone optional).
func utcDay(s string, loc *time.Location) (day, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return dayOf(t.In(loc)), true
		}
	}
	return parseDay(s)
}

// settle works out when a student who no longer studies stopped, and their
// branch.
func settle(p *student, today day) {
	if len(p.spans) > 0 {
		p.first = p.spans[0].begin
	}
	if p.status == statusStudying {
		p.left = never
	} else {
		last, lastBegin := day(0), day(0)
		for _, sp := range p.spans {
			last = max(last, sp.end)
			lastBegin = max(lastBegin, sp.begin)
		}
		if len(p.spans) > 0 && last < p.left {
			p.left = last // their groups ended before the card last changed
		}
		if p.left == never { // nothing dated: when the card was made
			p.left = p.created
		}
		p.left = max(p.left, lastBegin, p.created)
		p.left = min(p.left, max(today, lastBegin))
	}
	// Their branch: where they are now, else where they were last.
	for i := len(p.spans) - 1; i >= 0; i-- {
		if p.spans[i].covers(today) && p.spans[i].unit.office != 0 {
			p.branch = p.spans[i].unit.office
			return
		}
	}
	for i := len(p.spans) - 1; i >= 0; i-- {
		if o := p.spans[i].unit.office; o != 0 {
			p.branch = o
			return
		}
	}
	if len(p.offices) > 0 {
		p.branch = p.offices[0]
	}
}

func clock(s string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

func name(first, last string) string {
	return strings.TrimSpace(strings.TrimSpace(first) + " " + strings.TrimSpace(last))
}
