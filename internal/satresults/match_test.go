package satresults

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// HolliHop's weekdays.
const (
	mon, tue, wed, thu, fri, sat = 1, 2, 4, 8, 16, 32
)

func d(s string) time.Time { return day(s) }

// school is a made-up branch: a math group whose teacher had a cover, an
// English group whose teacher changed, and a group with no subject in its
// name whose teacher's other groups say math.
func school() *Groups {
	return NewGroups([]hollihop.EdUnit{
		{ID: 1, Name: "MR SANJAR ADV MATH 15:30", OfficeOrCompanyID: 3, OfficeOrCompanyName: "NOVZA", ScheduleItems: []hollihop.ScheduleItem{
			{BeginDate: "2025-12-01", EndDate: "2026-03-06", Weekdays: mon | wed | fri, TeacherIDs: []int32{10}},
			{BeginDate: "2026-03-07", EndDate: "2026-03-07", Weekdays: sat, TeacherIDs: []int32{11}}, // a cover
			{BeginDate: "2026-03-08", EndDate: "2026-06-30", Weekdays: mon | wed | fri, TeacherIDs: []int32{10}},
		}},
		{ID: 2, Name: "MR LAZIZ ADV ENGLISH 17:00", OfficeOrCompanyID: 3, OfficeOrCompanyName: "NOVZA", ScheduleItems: []hollihop.ScheduleItem{
			{BeginDate: "2025-09-01", EndDate: "2026-01-31", Weekdays: tue | thu | sat, TeacherIDs: []int32{20}},
			{BeginDate: "2026-02-01", EndDate: "2026-06-30", Weekdays: tue | thu | sat, TeacherIDs: []int32{21}},
		}},
		{ID: 3, Name: "MR SANJAR PRE 18:30", Discipline: "SAT ENG", OfficeOrCompanyID: 1, OfficeOrCompanyName: "DRUJBA", ScheduleItems: []hollihop.ScheduleItem{
			{BeginDate: "2025-09-01", EndDate: "2026-06-30", Weekdays: tue | thu, TeacherIDs: []int32{10}},
		}},
		{ID: 4, Name: "MR SANJAR MATH MWF 17:00", ScheduleItems: []hollihop.ScheduleItem{{BeginDate: "2025-01-01", EndDate: "2025-06-30", Weekdays: mon, TeacherIDs: []int32{10}}}},
		{ID: 5, Name: "MR SANJAR MATH TTS 17:00", ScheduleItems: []hollihop.ScheduleItem{{BeginDate: "2025-01-01", EndDate: "2025-06-30", Weekdays: tue, TeacherIDs: []int32{10}}}},
	})
}

func in(group int32, begin, end string) hollihop.EdUnitStudent {
	return hollihop.EdUnitStudent{EdUnitID: group, StudentClientID: 1, BeginDate: begin, EndDate: end}
}

func TestAttribute(t *testing.T) {
	g := school()
	test := d("2026-03-14")
	got := g.Attribute([]hollihop.EdUnitStudent{in(1, "2025-12-01", ""), in(2, "2025-10-01", "")}, test)
	if c := got[Math]; c.TeacherID != 10 || c.GroupID != 1 || c.OfficeName != "NOVZA" || !c.Until.Equal(test) {
		t.Errorf("math, a cover doesn't win: %+v", c)
	}
	if c := got[English]; c.TeacherID != 21 {
		t.Errorf("english, the teacher of the last two months: %+v", c)
	}

	// Left the English group in December: still its teacher's, however long ago.
	got = g.Attribute([]hollihop.EdUnitStudent{in(2, "2025-10-01", "2025-12-01")}, test)
	if c := got[English]; c.TeacherID != 20 || !c.Until.Equal(d("2025-12-01")) || len(got) != 1 {
		t.Errorf("left before: %+v", got)
	}

	// A group with no subject in its name: the teacher's usual subject (math)
	// beats HolliHop's discipline.
	got = g.Attribute([]hollihop.EdUnitStudent{in(3, "2025-10-01", "")}, test)
	if c, ok := got[Math]; !ok || c.GroupID != 3 {
		t.Errorf("usual subject: %+v", got)
	}

	// Joined after the test: nothing.
	if got := g.Attribute([]hollihop.EdUnitStudent{in(1, "2026-04-01", "")}, test); len(got) != 0 {
		t.Errorf("joined after: %+v", got)
	}
	if Studied([]hollihop.EdUnitStudent{in(1, "2026-04-01", "")}, test) || !Studied([]hollihop.EdUnitStudent{in(1, "2026-03-14", "")}, test) {
		t.Error("studied: the test day itself counts, a later start doesn't")
	}
}

func TestTaught(t *testing.T) {
	g := school()
	if c := g.Taught(10, Math, d("2026-03-14")); c.GroupID != 1 && c.GroupID != 3 {
		t.Errorf("teacher 10's math group: %+v", c)
	}
	if c := g.Taught(21, English, d("2026-03-14")); c.GroupID != 2 {
		t.Errorf("teacher 21's english group: %+v", c)
	}
	if c := g.Taught(99, Math, d("2026-03-14")); c.TeacherID != 99 || c.GroupID != 0 {
		t.Errorf("a teacher with no group: %+v", c)
	}
}

func cand(id int32, score float64, enr ...hollihop.EdUnitStudent) Candidate {
	return Candidate{Found: Found{Person: Person{ID: id, Name: "student"}, Likeness: Likeness{Score: score, Weakest: score}}, Enrollments: enr}
}

func TestDecide(t *testing.T) {
	g := school()
	test := d("2026-03-14")
	math1 := in(1, "2025-12-01", "")
	eng2 := in(2, "2025-10-01", "")
	for _, c := range []struct {
		name   string
		cands  []Candidate
		sender int32
		want   Outcome
		who    int32
	}{
		{"one student", []Candidate{cand(1, 1, math1)}, 0, Matched, 1},
		{"nobody", nil, 0, Unknown, 0},
		{"joined later", []Candidate{cand(1, 0.97, in(1, "2026-04-01", ""))}, 0, Later, 0},
		{"only partly alike", []Candidate{cand(1, 0.85, math1)}, 0, Unclear, 0},
		{"not alike enough", []Candidate{cand(1, 0.75, math1)}, 0, Unknown, 0},
		{"a closer name joined later", []Candidate{cand(2, 0.98, in(1, "2026-04-01", "")), cand(1, 0.85, math1)}, 0, Later, 0},
		{"two records, the same teachers", []Candidate{cand(1, 1, math1), cand(2, 1, math1)}, 0, Matched, 1},
		{"namesakes, the sender's", []Candidate{cand(1, 1, math1), cand(2, 1, eng2)}, 21, Matched, 2},
		{"namesakes, one studying", []Candidate{cand(1, 1, math1), cand(2, 1, in(2, "2024-01-01", "2024-06-01"))}, 0, Matched, 1},
		{"namesakes", []Candidate{cand(1, 1, math1), cand(2, 1, eng2)}, 0, Unclear, 0},
	} {
		got := g.Decide(c.cands, test, c.sender, nil)
		if got.Outcome != c.want || (c.who != 0 && (got.Student == nil || got.Student.ID != c.who)) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// An online student's credit: the teacher's online group of the subject
// when there is one, else the online branch with no group.
func TestOnlineCredit(t *testing.T) {
	g := NewGroups(append(school().units(), hollihop.EdUnit{ID: 6, Name: "ONLINE MATH 20:00", OfficeOrCompanyID: 2, OfficeOrCompanyName: "ONLINE",
		ScheduleItems: []hollihop.ScheduleItem{{BeginDate: "2026-01-01", EndDate: "2026-06-30", Weekdays: mon | tue | wed | thu | fri | sat, TeacherIDs: []int32{30}}}}))
	test := d("2026-03-14")
	if c := g.Online(30, Math, test, 0, ""); c.GroupID != 6 || c.OfficeID != 2 || c.OfficeName != "ONLINE" {
		t.Errorf("online group: %+v", c)
	}
	if c := g.Online(10, Math, test, 0, ""); c.TeacherID != 10 || c.GroupID != 0 || c.OfficeID != 2 || c.OfficeName != "ONLINE" {
		t.Errorf("a branch teacher's online student: %+v", c)
	}
	// The office placed in the Online department wins over HolliHop's name.
	if c := g.Online(30, Math, test, 9, "Online 2"); c.GroupID != 0 || c.OfficeID != 9 || c.OfficeName != "Online 2" {
		t.Errorf("the placed online office: %+v", c)
	}
}
