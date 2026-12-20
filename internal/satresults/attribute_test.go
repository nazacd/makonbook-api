package satresults

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
)

// handover is an English group whose teacher changed on the day given:
// teacher 20 before it, 21 from it, with a one-day cover by 22 in between.
func handover(change string) *Groups {
	c := d(change)
	return NewGroups([]hollihop.EdUnit{
		{ID: 7, Name: "ADV ENGLISH 17:00", OfficeOrCompanyID: 3, OfficeOrCompanyName: "NOVZA", ScheduleItems: []hollihop.ScheduleItem{
			{BeginDate: "2025-09-01", EndDate: c.AddDate(0, 0, -1).Format(time.DateOnly), Weekdays: tue | thu | sat, TeacherIDs: []int32{20}},
			{BeginDate: c.Format(time.DateOnly), EndDate: "2026-06-30", Weekdays: tue | thu | sat, TeacherIDs: []int32{21}},
			{BeginDate: "2025-11-20", EndDate: "2025-11-20", Weekdays: thu, TeacherIDs: []int32{22}}, // a cover
		}},
		{ID: 8, Name: "INTRO ENGLISH 9:00", OfficeOrCompanyID: 5, OfficeOrCompanyName: "MINOR", ScheduleItems: []hollihop.ScheduleItem{
			{BeginDate: "2025-01-01", EndDate: "2026-06-30", Weekdays: mon | wed, TeacherIDs: []int32{30}},
		}},
	})
}

func TestLastTeacherOverAMonth(t *testing.T) {
	test := d("2026-03-14")
	student := []hollihop.EdUnitStudent{in(7, "2025-09-01", "")}

	// Five months, then five weeks: the second teacher, who taught last.
	got := handover("2026-02-07").Attribute(student, test)[English]
	if got.TeacherID != 21 || got.Facts.TaughtDays <= monthDays || !got.Facts.StudiedUntil.Equal(test) {
		t.Errorf("five weeks: %+v %+v", got, got.Facts)
	}
	// Five months, then three weeks: the teacher before.
	got = handover("2026-02-21").Attribute(student, test)[English]
	if got.TeacherID != 20 || got.Facts.TaughtDays < 150 {
		t.Errorf("three weeks: %+v %+v", got, got.Facts)
	}
	if ok, why := earns(test, got.Facts.StudiedUntil, got.Facts.TaughtDays); !ok {
		t.Errorf("the teacher before earns: %s", why)
	}

	// A cover of a day never wins, whatever its date.
	for _, c := range handover("2026-02-07").stints(student, test)[English].teachers {
		if c.teacher == 22 && c.days() != 1 {
			t.Errorf("a cover is a day: %d", c.days())
		}
	}

	// Only three weeks in all: the last teacher, who earns nothing.
	short := []hollihop.EdUnitStudent{in(7, "2026-02-21", "")}
	got = handover("2026-02-07").Attribute(short, test)[English]
	if got.TeacherID != 21 || got.Facts.TaughtDays > monthDays {
		t.Errorf("three weeks in all: %+v %+v", got, got.Facts)
	}
	if ok, why := earns(test, got.Facts.StudiedUntil, got.Facts.TaughtDays); ok || why != "taught them 3 weeks only" {
		t.Errorf("three weeks earns nothing: %v %q", ok, why)
	}

	// Moved to another group three weeks before the test: the teacher of the
	// group before, who taught over a month, in that group's place.
	moved := []hollihop.EdUnitStudent{in(8, "2025-09-01", "2026-02-20"), in(7, "2026-02-21", "")}
	got = handover("2026-02-07").Attribute(moved, test)[English]
	if got.TeacherID != 30 || got.GroupID != 8 || got.OfficeName != "MINOR" || !got.Until.Equal(d("2026-02-20")) || !got.Facts.StudiedUntil.Equal(test) {
		t.Errorf("moved: %+v %+v", got, got.Facts)
	}
}

func TestEarnsTwoMonths(t *testing.T) {
	left := d("2025-12-10")
	if ok, _ := earns(d("2026-02-10"), left, 120); !ok {
		t.Error("two months to the day earns")
	}
	if ok, why := earns(d("2026-02-11"), left, 120); ok || why != "left the group 2 months before the test" {
		t.Errorf("a day more doesn't: %v %q", ok, why)
	}
	if ok, _ := earns(d("2026-03-10"), left, 120); ok {
		t.Error("three months after doesn't earn any more")
	}
	if ok, _ := earns(d("2026-09-01"), time.Time{}, 0); !ok {
		t.Error("what HolliHop doesn't say earns")
	}

	// Left the subject's group long ago: still its teacher's, with nothing earned.
	student := []hollihop.EdUnitStudent{in(7, "2025-09-01", "2025-12-01")}
	test := d("2026-05-02")
	got := handover("2026-02-07").Attribute(student, test)[English]
	if got.TeacherID != 20 || !got.Facts.StudiedUntil.Equal(d("2025-12-01")) {
		t.Errorf("left long ago: %+v %+v", got, got.Facts)
	}
	if ok, why := earns(test, got.Facts.StudiedUntil, got.Facts.TaughtDays); ok || why != "left the group 5 months before the test" {
		t.Errorf("left five months before: %v %q", ok, why)
	}

	// Facts of any teacher: one with no lessons with the student knows only
	// when the student left.
	f := handover("2026-02-07").Facts(student, 99, English, test)
	if f.TaughtDays != 0 || !f.StudiedUntil.Equal(d("2025-12-01")) {
		t.Errorf("facts of a stranger: %+v", f)
	}
	if f := handover("2026-02-07").Facts(student, 20, Math, test); !f.StudiedUntil.IsZero() {
		t.Errorf("no math groups: %+v", f)
	}
}
