package satresults

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// Who taught a student a subject before a sitting (spec 37.4).
//
// A group has one teacher at a time; the teacher can change, and another
// teacher sometimes covers a lesson. HolliHop keeps this as schedule items,
// each with its dates and teacher (a cover is an item of a day or two). The
// teacher of a subject is the one who taught the student's latest group of
// that subject most in its last two months before the test (or before the
// student left it), so covers never win. How long ago the student left
// doesn't matter (the owner's choice).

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
// student's enrollments. A subject the student had no group in before the
// test has no credit; a credit with TeacherID 0 means HolliHop names no
// teacher for that group.
func (g *Groups) Attribute(enrollments []hollihop.EdUnitStudent, test time.Time) map[Subject]Credit {
	type cand struct {
		credit Credit
		begin  time.Time
	}
	best := map[Subject]cand{}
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
		s := g.subject(u, begin, until)
		if s == "" {
			continue
		}
		if c, ok := best[s]; ok && (c.credit.Until.After(until) || (c.credit.Until.Equal(until) && !begin.Before(c.begin))) {
			continue // a later group of the subject wins; on the same last day, the longer one
		}
		from := until.Add(-window)
		if from.Before(begin) {
			from = begin
		}
		t := mainTeacher(u, from, until)
		if t == 0 {
			t = mainTeacher(u, begin, until)
		}
		best[s] = cand{Credit{TeacherID: t, GroupID: u.ID, GroupName: strings.TrimSpace(u.Name), OfficeID: u.OfficeOrCompanyID,
			OfficeName: u.OfficeOrCompanyName, Until: until}, begin}
	}
	out := make(map[Subject]Credit, len(best))
	for s, c := range best {
		out[s] = c.credit
	}
	return out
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
