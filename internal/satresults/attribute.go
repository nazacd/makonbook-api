package satresults

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// Who taught a student a subject before a sitting (spec 37.4).
//
// A group has one teacher at a time; the teacher can change, and another
// teacher sometimes covers a lesson. HolliHop keeps this as schedule items,
// each with its dates and teacher (a cover is an item of a day or two). The
// teacher of a subject is the one who taught the student it last, among
// those who taught it more than a month (D67), so covers never win. A test
// more than two months after the student left the subject's groups still
// counts, for that teacher, but earns no points and no bonus.

// Subject is English (Reading and Writing) or Math.
type Subject string

const (
	English Subject = "english"
	Math    Subject = "math"
)

// Subjects in the order results show them.
var Subjects = []Subject{English, Math}

// Credit is the teacher of one subject for one sitting, and the group that
// says so.
type Credit struct {
	TeacherID   int32     `json:"teacher_id"`
	TeacherName string    `json:"teacher_name,omitempty"`
	GroupID     int32     `json:"group_id"`
	GroupName   string    `json:"group_name"`
	OfficeID    int32     `json:"office_id"`
	OfficeName  string    `json:"office_name"`
	Until       time.Time `json:"until"` // the last day of the group counted: the test, or when the student left
	// Facts: whether the credit earns points and a bonus (spec 37.4).
	Facts Facts `json:"-"`
}

var (
	reMath    = regexp.MustCompile(`MATH|CALC`)
	reEnglish = regexp.MustCompile(`\bENG|ENGLISH|VERBAL|READING|\bRW\b`)
)

// nameSubject is the subject a group's name says, if it says one.
func nameSubject(name string) Subject {
	n := strings.ToUpper(name)
	m, e := reMath.MatchString(n), reEnglish.MatchString(n)
	switch {
	case m && !e:
		return Math
	case e && !m:
		return English
	}
	return ""
}

// disciplineSubject is HolliHop's discipline, which is often wrong: many
// English groups are filed as math. The last word, after the name and the
// teacher's usual subject.
func disciplineSubject(d string) Subject {
	d = strings.ToUpper(d)
	switch {
	case strings.Contains(d, "MATH"):
		return Math
	case strings.Contains(d, "ENG"):
		return English
	}
	return ""
}

// GroupSubject is a group's subject for whoever has no more than the group:
// what its name says, else its discipline (often wrong, see above); "" when
// neither says one, or one says both.
func GroupSubject(name, discipline string) Subject {
	if n := strings.ToUpper(name); reMath.MatchString(n) || reEnglish.MatchString(n) {
		return nameSubject(name)
	}
	return nameSubject(discipline)
}

// Groups is HolliHop's groups, and each teacher's usual subject learned from
// the groups whose names say theirs.
type Groups struct {
	byID  map[int32]hollihop.EdUnit
	usual map[int32]Subject
	// online is the online branch, as HolliHop's groups name it.
	onlineID   int32
	onlineName string
}

// NewGroups indexes groups.
func NewGroups(units []hollihop.EdUnit) *Groups {
	g := &Groups{byID: make(map[int32]hollihop.EdUnit, len(units)), usual: map[int32]Subject{}, onlineName: "Online"}
	count := map[int32]map[Subject]int{}
	for _, u := range units {
		g.byID[u.ID] = u
		if strings.EqualFold(strings.TrimSpace(u.OfficeOrCompanyName), "online") && u.OfficeOrCompanyID != 0 {
			g.onlineID, g.onlineName = u.OfficeOrCompanyID, strings.TrimSpace(u.OfficeOrCompanyName)
		}
		s := nameSubject(u.Name)
		if s == "" {
			continue
		}
		for _, it := range u.ScheduleItems {
			for _, t := range it.TeacherIDs {
				if count[t] == nil {
					count[t] = map[Subject]int{}
				}
				count[t][s]++
			}
		}
	}
	for t, c := range count {
		for _, s := range Subjects {
			n, all := c[s], c[English]+c[Math]
			if n >= 3 && float64(n) >= 0.8*float64(all) {
				g.usual[t] = s
			}
		}
	}
	return g
}

// Group is one group by id.
func (g *Groups) Group(id int32) (hollihop.EdUnit, bool) {
	u, ok := g.byID[id]
	return u, ok
}

// Usual is a teacher's usual subject ("" when they teach both or few groups
// say).
func (g *Groups) Usual(teacher int32) Subject { return g.usual[teacher] }

// subject is what a group teaches: its name, else its teacher's usual
// subject, else HolliHop's discipline.
func (g *Groups) subject(u hollihop.EdUnit, from, to time.Time) Subject {
	if s := nameSubject(u.Name); s != "" {
		return s
	}
	if t := mainTeacher(u, from, to); t != 0 {
		if s := g.usual[t]; s != "" {
			return s
		}
	}
	return disciplineSubject(u.Discipline)
}

func day(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// lessons counts an item's lessons between from and to, both included.
func lessons(it hollihop.ScheduleItem, from, to time.Time) int {
	if b := day(it.BeginDate); !b.IsZero() && b.After(from) {
		from = b
	}
	if e := day(it.EndDate); !e.IsZero() && e.Before(to) {
		to = e
	}
	n := 0
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		// HolliHop's weekdays: Mon=1, Tue=2 … Sun=64.
		if it.Weekdays&(1<<((int(d.Weekday())+6)%7)) != 0 {
			n++
		}
	}
	return n
}

// mainTeacher is who taught most of a group's lessons between from and to
// (0: nobody is recorded). A tie goes to whoever taught last.
func mainTeacher(u hollihop.EdUnit, from, to time.Time) int32 {
	if to.Before(from) {
		return 0
	}
	count := map[int32]int{}
	last := map[int32]time.Time{}
	for _, it := range u.ScheduleItems {
		n := lessons(it, from, to)
		if n == 0 {
			continue
		}
		end := day(it.EndDate)
		if end.IsZero() || end.After(to) {
			end = to
		}
		for _, t := range it.TeacherIDs {
			count[t] += n
			if end.After(last[t]) {
				last[t] = end
			}
		}
	}
	var best int32
	for t, n := range count {
		if best == 0 || n > count[best] || (n == count[best] && last[t].After(last[best])) || (n == count[best] && last[t].Equal(last[best]) && t < best) {
			best = t
		}
	}
	return best
}

// window is how far back from the last day a group's teacher is looked for.
const window = 60 * 24 * time.Hour

// Studied reports whether the student was in any group that began on or
// before the test day: results of students who joined later are never
// counted (the owner's choice).
func Studied(enrollments []hollihop.EdUnitStudent, test time.Time) bool {
	for _, e := range enrollments {
		if b := day(e.BeginDate); !b.IsZero() && !b.After(test) {
			return true
		}
	}
	return false
}

// Attribute finds each subject's teacher for a sitting on day test from the
// student's enrollments (spec 37.4): the teacher who taught the student
// the subject last, among those who taught it more than a month (D67); when
// the last one taught a month or less, the one before. Nobody over a month:
// the last teacher, whose credit earns nothing. A subject the student had
// no group in before the test has no credit; a credit with TeacherID 0
// means HolliHop names no teacher for that group.
func (g *Groups) Attribute(enrollments []hollihop.EdUnitStudent, test time.Time) map[Subject]Credit {
	all := g.stints(enrollments, test)
	out := make(map[Subject]Credit, len(all))
	for s, st := range all {
		u := st.latest
		c := Credit{GroupID: u.ID, GroupName: strings.TrimSpace(u.Name), OfficeID: u.OfficeOrCompanyID,
			OfficeName: u.OfficeOrCompanyName, Until: st.latestUntil, Facts: Facts{StudiedUntil: st.until}}
		if t := st.credited(); t != nil {
			c.TeacherID, c.GroupID, c.GroupName = t.teacher, t.group.ID, strings.TrimSpace(t.group.Name)
			c.OfficeID, c.OfficeName, c.Until = t.group.OfficeOrCompanyID, t.group.OfficeOrCompanyName, t.groupUntil
			c.Facts.TaughtDays, c.Facts.LastDay = t.days(), t.last
		}
		out[s] = c
	}
	return out
}

// Facts is what HolliHop says about a credit (spec 37.4), for whether it
// earns points and a bonus: the student's last day in the subject's groups
// (the test day while still in one) and the credited teacher's days with
// them and last lesson. Zero values: HolliHop says nothing, and the credit
// earns.
type Facts struct {
	StudiedUntil time.Time
	TaughtDays   int
	LastDay      time.Time
}

// Facts is what HolliHop says about any teacher's credit of a subject: a
// credit a person gave, a share of a split, the sender's teacher.
func (g *Groups) Facts(enrollments []hollihop.EdUnitStudent, teacher int32, subject Subject, test time.Time) Facts {
	st, ok := g.stints(enrollments, test)[subject]
	if !ok {
		return Facts{}
	}
	f := Facts{StudiedUntil: st.until}
	if t := st.teachers[teacher]; t != nil && teacher != 0 {
		f.TaughtDays, f.LastDay = t.days(), t.last
	}
	return f
}

// monthDays: a teacher who taught a student more than this many days taught
// them more than a month (D67).
const monthDays = 30

// leftMonths: a test more than this many months after the student left the
// subject's groups earns its teacher no points and no bonus, and still
// counts (D67).
const leftMonths = 2

// stillOurs says whether the student was still in the subject's groups, or
// had left them leftMonths or less before the test (D67); a zero
// studiedUntil (HolliHop says nothing) is.
func stillOurs(test, studiedUntil time.Time) bool {
	return studiedUntil.IsZero() || !test.After(studiedUntil.AddDate(0, leftMonths, 0))
}

// earns reports whether a credit earns points and a bonus (spec 37.4), and
// if not, why in words: the student left the subject's groups more than
// two months before the test, or the teacher taught them a month or less.
func earns(test, studiedUntil time.Time, taughtDays int) (bool, string) {
	if !stillOurs(test, studiedUntil) {
		return false, "left the group " + spanWords(int(test.Sub(studiedUntil).Hours()/24)) + " before the test"
	}
	if taughtDays > 0 && taughtDays <= monthDays {
		return false, "taught them " + spanWords(taughtDays) + " only"
	}
	return true, ""
}

// spanWords is a number of days as people say it: 5 days, 3 weeks, 4 months.
func spanWords(days int) string {
	n, unit := days, "day"
	switch {
	case days >= 60:
		n, unit = days/30, "month"
	case days >= 14:
		n, unit = days/7, "week"
	}
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// stint is what one teacher taught one student of a subject: the spans of
// their lessons (from the first to the last of each schedule item while
// the student was in the group), the last lesson, and the group of it.
type stint struct {
	teacher    int32
	spans      [][2]time.Time
	last       time.Time
	group      hollihop.EdUnit
	groupUntil time.Time // the student's last day in that group (or the test)
}

// days is how many days the teacher taught the student: their spans
// joined, gaps left out, so a cover of a day stays a day.
func (t *stint) days() int {
	sp := append([][2]time.Time(nil), t.spans...)
	sort.Slice(sp, func(i, j int) bool { return sp[i][0].Before(sp[j][0]) })
	n := 0
	var cur [2]time.Time
	for i, s := range sp {
		switch {
		case i == 0:
			cur = s
		case !s[0].After(cur[1].AddDate(0, 0, 1)):
			cur[1] = later(cur[1], s[1])
		default:
			n += int(cur[1].Sub(cur[0]).Hours()/24) + 1
			cur = s
		}
	}
	if len(sp) > 0 {
		n += int(cur[1].Sub(cur[0]).Hours()/24) + 1
	}
	return n
}

// subjectStints is every teacher who taught a student a subject before a
// test, the student's last day in the subject's groups, and their latest
// group of it (for a credit when HolliHop names no teacher).
type subjectStints struct {
	teachers    map[int32]*stint
	until       time.Time
	latest      hollihop.EdUnit
	latestUntil time.Time
	latestBegin time.Time
}

// credited is the teacher the subject is credited to: the last among those
// over a month, else the last of all; nil when HolliHop names none.
func (st *subjectStints) credited() *stint {
	pick := func(over bool) *stint {
		var best *stint
		for _, t := range st.teachers {
			d := t.days()
			if over && d <= monthDays {
				continue
			}
			if best == nil || t.last.After(best.last) ||
				(t.last.Equal(best.last) && (d > best.days() || (d == best.days() && t.teacher < best.teacher))) {
				best = t
			}
		}
		return best
	}
	if t := pick(true); t != nil {
		return t
	}
	return pick(false)
}

// stints gathers, per subject, who taught the student before the test.
func (g *Groups) stints(enrollments []hollihop.EdUnitStudent, test time.Time) map[Subject]*subjectStints {
	out := map[Subject]*subjectStints{}
	sorted := append([]hollihop.EdUnitStudent(nil), enrollments...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].EdUnitID < sorted[j].EdUnitID })
	for _, e := range sorted {
		begin := day(e.BeginDate)
		if begin.IsZero() || begin.After(test) {
			continue
		}
		u, ok := g.byID[e.EdUnitID]
		if !ok {
			continue
		}
		until := test
		if end := day(e.EndDate); !end.IsZero() && end.Before(test) {
			until = end
		}
		if until.Before(begin) {
			continue
		}
		s := g.subject(u, begin, until)
		if s == "" {
			continue
		}
		st := out[s]
		if st == nil {
			st = &subjectStints{teachers: map[int32]*stint{}}
			out[s] = st
		}
		st.until = later(st.until, until)
		// The latest group (on the same last day, the longer one).
		if st.latest.ID == 0 || until.After(st.latestUntil) || (until.Equal(st.latestUntil) && begin.Before(st.latestBegin)) {
			st.latest, st.latestUntil, st.latestBegin = u, until, begin
		}
		for _, it := range u.ScheduleItems {
			if len(it.TeacherIDs) == 0 {
				continue
			}
			first, last, ok := lessonSpan(it, begin, until)
			if !ok {
				continue
			}
			for _, t := range it.TeacherIDs {
				if t == 0 {
					continue
				}
				ts := st.teachers[t]
				if ts == nil {
					ts = &stint{teacher: t}
					st.teachers[t] = ts
				}
				ts.spans = append(ts.spans, [2]time.Time{first, last})
				if ts.group.ID == 0 || last.After(ts.last) || (last.Equal(ts.last) && until.After(ts.groupUntil)) {
					ts.group, ts.groupUntil = u, until
				}
				ts.last = later(ts.last, last)
			}
		}
	}
	return out
}

// lessonSpan is an item's first and last lesson between from and to, both
// included; ok is false when it has none there.
func lessonSpan(it hollihop.ScheduleItem, from, to time.Time) (first, last time.Time, ok bool) {
	if b := day(it.BeginDate); !b.IsZero() && b.After(from) {
		from = b
	}
	if e := day(it.EndDate); !e.IsZero() && e.Before(to) {
		to = e
	}
	if to.Before(from) {
		return time.Time{}, time.Time{}, false
	}
	on := func(d time.Time) bool { return it.Weekdays&(1<<((int(d.Weekday())+6)%7)) != 0 }
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if on(d) {
			first, ok = d, true
			break
		}
	}
	if !ok {
		return time.Time{}, time.Time{}, false
	}
	for d := to; !d.Before(first); d = d.AddDate(0, 0, -1) {
		if on(d) {
			last = d
			break
		}
	}
	return first, last, true
}

// Taught is the group a teacher taught a subject in most before test (in
// the last two months, else ever): where a credit given to the teacher by
// hand, or by who sent the certificate, belongs.
func (g *Groups) Taught(teacher int32, subject Subject, test time.Time) Credit {
	var best Credit
	bestN := 0
	for _, from := range []time.Time{test.Add(-window), {}} {
		ids := make([]int32, 0, len(g.byID))
		for id := range g.byID {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			u := g.byID[id]
			n := 0
			last := time.Time{}
			for _, it := range u.ScheduleItems {
				if !slices.Contains(it.TeacherIDs, teacher) {
					continue
				}
				start := from
				if start.IsZero() {
					start = day(it.BeginDate)
				}
				if start.IsZero() {
					continue
				}
				if k := lessons(it, start, test); k > 0 {
					n += k
					end := day(it.EndDate)
					if end.IsZero() || end.After(test) {
						end = test
					}
					last = later(last, end)
				}
			}
			if n == 0 || g.subject(u, test.Add(-window), test) != subject {
				continue
			}
			if n > bestN {
				bestN = n
				best = Credit{TeacherID: teacher, GroupID: u.ID, GroupName: strings.TrimSpace(u.Name), OfficeID: u.OfficeOrCompanyID,
					OfficeName: u.OfficeOrCompanyName, Until: last}
			}
		}
		if bestN > 0 {
			return best
		}
	}
	return Credit{TeacherID: teacher, Until: test}
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Online is the credit of a student HolliHop doesn't have, sent by an
// account whose teacher is known (spec 37.4): an Online student of that
// teacher, in the Online department's office (0: HolliHop's office named
// Online), in the teacher's group of the subject there when they have one.
func (g *Groups) Online(teacher int32, subject Subject, test time.Time, office int32, name string) Credit {
	if office == 0 {
		office, name = g.onlineID, g.onlineName
	}
	c := g.Taught(teacher, subject, test)
	if office == 0 || c.OfficeID != office {
		c = Credit{TeacherID: teacher, OfficeID: office, OfficeName: name, Until: test}
	}
	return c
}
