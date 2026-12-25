package rating

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// What the review's second pass found (N1 to N6; N7 is the panel's).

var allOffices = scope.Offices{All: true}

func (e weekEnv) takeBack(now time.Time, office *int32) {
	e.Helper()
	if err := e.svc.UnmarkWeekOff(e.Context(), allOffices, "Lola", day("2027-01-04"), now, office, "It was the other branch"); err != nil {
		e.Fatal(err)
	}
}

func (e weekEnv) markOff(now time.Time, office *int32) {
	e.Helper()
	if err := e.svc.MarkWeekOff(e.Context(), allOffices, "Aziz", day("2027-01-04"), now, office, "Snow"); err != nil {
		e.Fatal(err)
	}
}

// days are the worker's evenings of the first week, Monday to Sunday 20:30.
func (e weekEnv) days() {
	e.Helper()
	for i := range 7 {
		e.tick(at(day("2027-01-04").AddDate(0, 0, i).Format(dayLayout), "20:30"))
	}
}

// N1, N2: a mark made after the week had closed, or taken back in good time, is
// as if it had never been: nothing is lost, and nothing is fined twice. (A mark
// that stood when the week closed: weeks_review3_test.go.)
func TestAMarkTakenBack(t *testing.T) {
	one := int32(1)
	for name, c := range map[string]struct {
		mark, back time.Time
		office     *int32
	}{
		"on Monday morning":         {at("2027-01-11", "09:00"), at("2027-01-11", "10:00"), nil},
		"at the last moment":        {at("2027-01-11", "00:00"), at("2027-01-11", "11:59"), nil},
		"a branch, on Monday":       {at("2027-01-11", "09:00"), at("2027-01-11", "11:00"), &one},
		"after the usual time":      {at("2027-01-11", "09:00"), at("2027-01-11", "15:00"), nil},
		"a branch, two days later":  {at("2027-01-11", "09:00"), at("2027-01-13", "15:00"), &one},
		"in the middle of the week": {at("2027-01-06", "12:00"), at("2027-01-08", "09:00"), nil},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWeek(t)
			var fines int64
			var told notes
			var step time.Duration
			from, to := at("2027-01-04", "07:00"), at("2027-01-14", "12:00")
			for now := from; now.Before(to); now = now.Add(step) {
				// Closer together on the Sunday evening.
				if step = 3 * time.Hour; now.After(at("2027-01-10", "18:59")) && now.Before(at("2027-01-11", "00:00")) {
					step = 20 * time.Minute
				}
				if !c.mark.IsZero() && !now.Before(c.mark) {
					e.markOff(c.mark, c.office)
					c.mark = time.Time{}
				}
				if c.mark.IsZero() && !c.back.IsZero() && !now.Before(c.back) {
					e.takeBack(c.back, c.office)
					c.back = time.Time{}
				}
				fines += e.tick(now)
				if _, err := e.svc.ReportWeeks(t.Context(), e.svc.today(now), &told, ""); err != nil {
					t.Fatal(err)
				}
			}
			if fines != 5 || len(told) == 0 || !strings.Contains(told[len(told)-1], "5 due, 0 given, 5 missed") {
				t.Fatalf("fines %d, told %q", fines, told)
			}
			if n := e.count(`SELECT count(*) FROM rating_penalties`); n != 5 {
				t.Fatalf("fines kept: %d", n)
			}
			aw, err := e.svc.AdminWeek(t.Context(), allOffices, day("2027-01-04"), to)
			if err != nil || aw.Due != 5 || aw.Missing != 5 || aw.Fines != 5 || aw.NotCounted != nil {
				t.Fatalf("the panel: %+v %v", aw, err)
			}
			// Who marked it, who took it back, and why: kept and shown.
			if l := aw.OffLog; len(aw.Off) != 0 || len(l) != 2 || l[0].Off || l[0].By != "Lola" || l[0].Reason != "It was the other branch" || !l[1].Off || l[1].By != "Aziz" || l[1].Reason != "Snow" || l[1].At.IsZero() {
				t.Fatalf("the log: %+v", l)
			}
		})
	}
}

// N2: before the mark is taken back the panel knows what will happen.
func TestWhatTakingBackWillDo(t *testing.T) {
	e := newWeek(t)
	one := int32(1)
	e.days()
	e.save(3, 7, at("2027-01-10", "20:30"), all5(11, 4))
	e.markOff(at("2027-01-10", "20:40"), nil)
	e.tick(at("2027-01-10", "20:50"))
	if n := e.count(`SELECT count(*) FROM notifications WHERE person_kind = 'teacher'`); n != 0 {
		t.Fatal("reminded")
	}
	if n, err := e.svc.RemindWeeks(t.Context(), at("2027-01-10", "21:31")); err != nil || n != 0 {
		t.Fatalf("reminded in a week off: %d %v", n, err)
	}
	e.tick(at("2027-01-10", "23:55"))
	look := func(now time.Time, off, missing int, can bool) {
		t.Helper()
		aw, err := e.svc.AdminWeek(t.Context(), allOffices, day("2027-01-04"), now)
		if err != nil || len(aw.Off) != off || aw.Off[0].Missing != missing || aw.Off[0].CanTakeBack != can || aw.NotCounted == nil || aw.Missing != 0 {
			t.Fatalf("%s: %+v %+v %v", now, aw.Off, aw.NotCounted, err)
		}
	}
	look(at("2027-01-10", "22:00"), 1, 4, true)
	e.exec(`DELETE FROM rating_weeks_off; DELETE FROM rating_weeks_off_log`) // from here on: marked only on Monday
	e.markOff(at("2027-01-11", "08:00"), nil)
	look(at("2027-01-11", "09:00"), 1, 4, true)
	// Marked for the branch as well: taking one of the two back counts nothing that the other still covers.
	e.markOff(at("2027-01-11", "09:30"), &one)
	look(at("2027-01-11", "09:31"), 2, 2, true)
	if n := e.tick(at("2027-01-11", "12:00")); n != 0 {
		t.Fatalf("fines: %d", n)
	}
	look(at("2027-01-12", "09:00"), 2, 2, true)
	look(at("2027-01-18", "12:00"), 2, 2, false)              // a week later it stays
	e.exec(`UPDATE rating_weeks SET last_run = '2027-01-09'`) // had the platform been down, it wouldn't count all the same
	if aw, err := e.svc.AdminWeek(t.Context(), allOffices, day("2027-01-04"), at("2027-01-12", "09:00")); err != nil || aw.Off[0].Missing != 0 || aw.Off[0].Otherwise == nil || *aw.Off[0].Otherwise != SkipWorker {
		t.Fatalf("not counted otherwise: %+v %v", aw.Off, err)
	}
	e.exec(`UPDATE rating_weeks SET last_run = '2027-01-10 23:55+05'`)
	if err := e.svc.UnmarkWeekOff(t.Context(), allOffices, "Lola", day("2027-01-04"), at("2027-01-18", "12:00"), nil, "x"); err != ErrClosed { //nolint:errorlint // the plain error
		t.Fatalf("a week later: %v", err)
	}
	var bad *InputError
	if err := e.svc.UnmarkWeekOff(t.Context(), allOffices, "Lola", day("2027-01-04"), at("2027-01-12", "12:00"), nil, " "); !errors.As(err, &bad) {
		t.Fatalf("without a reason: %v", err)
	}
	e.takeBack(at("2027-01-12", "12:00"), nil)
	if n := e.tick(at("2027-01-12", "12:10")); n != 2 {
		t.Fatalf("the other branch's fines: %d", n)
	}
}

// N3: the fine is the teacher's with the most lessons of the week.
func TestWhoHadTheMostLessons(t *testing.T) {
	e := newWeek(t)
	e.exec(`UPDATE rating_groups SET required = false WHERE group_id = 8`)
	e.exec(`UPDATE week_lesson_teachers SET teacher_ids = '{5}' WHERE group_id = 7 AND day = '2027-01-06'`) // a stand-in on Wednesday
	e.days()
	e.tick(at("2027-01-10", "23:55"))
	if n := e.tick(at("2027-01-11", "12:00")); n != 3 {
		t.Fatalf("fines: %d", n)
	}
	for teacher, want := range map[int32]int64{3: 15000, 5: 0} {
		if m, err := e.svc.Missed(t.Context(), teacher, day("2027-01-01")); err != nil || m.OpenUZS != want {
			t.Errorf("teacher %d owes %d, want %d (%v)", teacher, m.OpenUZS, want, err)
		}
	}
}

// N4: a sync that comes back on Monday afternoon: the week waits for it, a
// day at most.
func TestWaitingForTheSync(t *testing.T) {
	for name, c := range map[string]struct {
		back string // when the sync is back, on Monday; "": never
		want int64
	}{"back at 15:00": {"15:00", 5}, "never": {"", 0}} {
		t.Run(name, func(t *testing.T) {
			e := newWeek(t)
			e.read("2027-01-04", "2027-01-24", "2027-01-10 22:50+05")
			e.days()
			e.tick(at("2027-01-10", "23:55"))
			if n := e.tick(at("2027-01-11", "12:00")); n != 0 {
				t.Fatalf("fined unread: %d", n)
			}
			var told notes
			if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 0 {
				t.Fatalf("decided at once: %q %v", told, err)
			}
			if r, err := e.svc.SaveWeek(t.Context(), 3, 7, day("2027-01-04"), at("2027-01-11", "13:00"), nil, []WeekInput{all5(11, 4)}); err != nil || r.Results[0].Status != SaveRefused {
				t.Fatalf("rated while waiting: %+v %v", r, err)
			}
			if c.back != "" {
				e.read("2027-01-04", "2027-01-24", "2027-01-11 "+c.back+"+05")
			}
			n := e.tick(at("2027-01-11", "15:10")) + e.tick(at("2027-01-12", "11:50")) + e.tick(at("2027-01-12", "12:00"))
			if n != c.want {
				t.Fatalf("fines: %d, want %d", n, c.want)
			}
			if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-12"), &told, ""); err != nil || len(told) != 1 || strings.Contains(told[0], "not counted") != (c.want == 0) {
				t.Fatalf("the summary: %q %v", told, err)
			}
		})
	}
}

// N5: a lesson HolliHop names no teacher for doesn't take the group out: the
// others had one. The summary names the groups that aren't counted.
func TestASlotWithNoTeacher(t *testing.T) {
	e := newWeek(t)
	e.exec(`DELETE FROM week_lesson_teachers; UPDATE schedule_items SET teacher_ids = '{}' WHERE id = 2;
		INSERT INTO groups (id, name, discipline, level, learning_type, office_id) SELECT 20 + i, 'Night ' || lpad(i::text, 2, '0'), 'SAT', '', 'GROUP', 1 FROM generate_series(1, 12) i;
		INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) SELECT 20 + i, 20 + i, '20:45', '22:00', 5, '', '{5}' FROM generate_series(1, 12) i;
		INSERT INTO enrollments (group_id, student_client_id, weekdays) SELECT 20 + i, 11, 0 FROM generate_series(1, 12) i;
		INSERT INTO rating_groups (group_id, required, updated_by, updated_at) SELECT 20 + i, true, 'Aziz', '2026-12-01' FROM generate_series(1, 12) i`)
	e.hollihop("2027-01-04", "2027-01-24")
	e.days()
	e.exec(`DELETE FROM week_lesson_teachers WHERE group_id > 20 AND day = '2027-01-06'`) // the worker was down that evening
	e.tick(at("2027-01-10", "23:55"))
	if n := e.tick(at("2027-01-11", "12:00")); n != 5 {
		t.Fatalf("fines: %d", n)
	}
	if m, err := e.svc.Missed(t.Context(), 4, day("2027-01-01")); err != nil || m.OpenUZS != 10000 {
		t.Fatalf("the other lesson's teacher owes %d %v", m.OpenUZS, err)
	}
	var told notes
	if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 1 ||
		!strings.HasSuffix(told[0], "\nNot counted, because it isn't known who taught one of the lessons: Night 01, Night 02, Night 03, Night 04, Night 05, Night 06, Night 07, Night 08, Night 09, Night 10 and 2 more.") {
		t.Fatalf("the summary: %q %v", told, err)
	}
}

// N6: without the phone's times a rating counts from when it came: a teacher
// can put their own scores back at once after a colleague changed them.
func TestPuttingOnesOwnBack(t *testing.T) {
	e := newWeek(t)
	fri := at("2027-01-08", "19:00")
	e.save(3, 8, fri, all5(11, 4))
	e.save(4, 8, fri.Add(time.Minute), all5(11, 2))
	if r := e.save(3, 8, fri.Add(2*time.Minute), all5(11, 4)).Results[0]; r.Status != SaveSaved || r.Rating.Grade != 4 {
		t.Fatalf("their own again: %+v %+v", r, r.Rating)
	}
}
