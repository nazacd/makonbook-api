package rating

import "testing"

// Who teaches a lesson is written down also before weekly ratings begin: the
// parents' page tells a substitute from a group's teacher by it (spec 12.7).
func TestTeachersWrittenBeforeTheSwitch(t *testing.T) {
	e := newWeek(t)
	e.exec(`UPDATE rating_settings SET weekly_from = NULL; DELETE FROM week_lesson_teachers`)
	e.tick(at("2027-01-04", "09:00"))
	if n := e.count(`SELECT count(*) FROM week_lesson_teachers WHERE day = '2027-01-04' AND cardinality(teacher_ids) > 0`); n == 0 {
		t.Error("nobody wrote down who taught")
	}
	if n := e.count(`SELECT count(*) FROM week_obligations`); n != 0 {
		t.Errorf("%d ratings are due before the switch", n)
	}
}
