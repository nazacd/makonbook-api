package rating

import (
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// What the review of the weekly ratings found (docs/platform-spec.md, 29.12):
// each of these fined, or lost, something wrongly before.

// hollihop puts the schedule's days between two dates into HolliHop's lesson
// days, read by the sync after the last of them.
func (e weekEnv) hollihop(from, to string) {
	e.Helper()
	e.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids)
		SELECT s.group_id, d::date, 90, array_agg(s.id) FROM schedule_items s, generate_series($1::date, $2::date, '1 day') d
		WHERE s.weekdays & (1 << (extract(isodow FROM d)::int - 1)) <> 0 GROUP BY 1, 2
		ON CONFLICT DO NOTHING`, from, to)
	e.read(from, to, "2028-01-01")
}

// read says that the sync read HolliHop's lesson days of these dates at a moment.
func (e weekEnv) read(from, to, at string) {
	e.Helper()
	e.exec(`DO $$ BEGIN IF to_regclass('lesson_days_read') IS NOT NULL THEN
		INSERT INTO lesson_days_read (day, read_at) SELECT d::date, '` + at + `'::timestamptz FROM generate_series('` + from + `'::date, '` + to + `'::date, '1 day') d
		ON CONFLICT (day) DO UPDATE SET read_at = EXCLUDED.read_at; END IF; END $$`)
}

// week is the worker's rounds of a week: every morning, Sunday's last hours,
// Monday noon. Returns the fines.
func (e weekEnv) wholeWeek(monday string) int64 {
	e.Helper()
	m := day(monday)
	for i := range 7 {
		e.tick(at(m.AddDate(0, 0, i).Format(dayLayout), "18:00"))
	}
	e.tick(at(m.AddDate(0, 0, 6).Format(dayLayout), "23:55"))
	return e.tick(at(m.AddDate(0, 0, 7).Format(dayLayout), "12:00"))
}

// F1: the school is off for a week. HolliHop has no lesson that week, only
// around it.
func TestAWeekOffForTheSchool(t *testing.T) {
	e := newWeek(t)
	e.exec(`DELETE FROM lesson_days WHERE date BETWEEN '2027-01-04' AND '2027-01-10'`)
	e.hollihop("2026-12-21", "2027-01-03")
	e.hollihop("2027-01-11", "2027-01-24")
	if n := e.wholeWeek("2027-01-04"); n != 0 {
		t.Fatalf("fines of a week off: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM rating_reminders`); n != 0 {
		t.Fatalf("reminded in a week off: %d", n)
	}
	if n := e.wholeWeek("2027-01-11"); n != 5 {
		t.Fatalf("the week after: %d", n)
	}
}

// F1: the sync hasn't read the week, or not to its end: nobody is fined.
func TestAWeekNotRead(t *testing.T) {
	for name, change := range map[string]string{
		"never":            `DELETE FROM lesson_days_read; DELETE FROM lesson_days`,
		"until Saturday":   `UPDATE lesson_days_read SET read_at = '2027-01-09 10:00+05'`,
		"one day missing":  `DELETE FROM lesson_days_read WHERE day = '2027-01-06'`,
		"in Sunday's hour": `UPDATE lesson_days_read SET read_at = '2027-01-10 23:59+05'`,
	} {
		t.Run(name, func(t *testing.T) {
			e := newWeek(t)
			e.exec(change)
			if n := e.wholeWeek("2027-01-04"); n != 0 {
				t.Fatalf("fines: %d", n)
			}
			// A week the sync hasn't come to yet is no reason to worry.
			if aw, err := e.svc.AdminWeek(t.Context(), scope.Offices{All: true}, day("2027-03-15"), at("2027-01-11", "13:00")); err != nil || aw.NotCounted != nil || aw.Groups[0].NotCounted != nil {
				t.Errorf("a week far ahead: %+v %v", aw.NotCounted, err)
			}
			var told notes
			if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 1 ||
				!strings.Contains(told[0], "this week was not counted") || !strings.Contains(told[0], "HolliHop") || strings.Contains(told[0], " due") {
				t.Fatalf("the summary: %q %v", told, err)
			}
		})
	}
}

// F2: a teacher who comes onto the schedule after the week's lessons owes
// nothing for them, whoever goes; those who taught them do.
func TestATeacherWhoCameAfterTheLessons(t *testing.T) {
	for name, when := range map[string]time.Time{"on Saturday": at("2027-01-09", "10:00"), "on Sunday": at("2027-01-10", "23:55")} {
		t.Run(name, func(t *testing.T) {
			e := newWeek(t)
			e.exec(`UPDATE rating_groups SET required = false WHERE group_id = 8`)
			for _, d := range []string{"04", "06", "08"} {
				e.tick(at("2027-01-"+d, "11:00"))
			}
			e.exec(`UPDATE schedule_items SET teacher_ids = '{5}' WHERE group_id = 7`)
			e.tick(when)
			e.tick(at("2027-01-10", "23:58"))
			if n := e.tick(at("2027-01-11", "12:00")); n != 3 {
				t.Fatalf("fines: %d", n)
			}
			for teacher, want := range map[int32]int64{3: 15000, 5: 0} {
				if m, err := e.svc.Missed(t.Context(), teacher, day("2027-01-01")); err != nil || m.OpenUZS != want {
					t.Errorf("teacher %d owes %d, want %d (%v)", teacher, m.OpenUZS, want, err)
				}
			}
		})
	}
}

// F2: a colleague who leaves doesn't raise anybody's share.
func TestAColleagueWhoLeaves(t *testing.T) {
	e := newWeek(t)
	e.exec(`UPDATE rating_groups SET required = false WHERE group_id = 7`)
	for _, d := range []string{"05", "07"} {
		e.tick(at("2027-01-"+d, "14:30"))
	}
	e.exec(`UPDATE teachers SET deactivated_at = now(), fired = true WHERE id = 3`)
	e.tick(at("2027-01-10", "22:30"))
	if n := e.tick(at("2027-01-11", "12:00")); n != 2 {
		t.Fatalf("fines: %d", n)
	}
	if m, err := e.svc.Missed(t.Context(), 4, day("2027-01-01")); err != nil || m.OpenUZS != 5000 {
		t.Fatalf("teacher 4 owes %d, want half of two (5,000) %v", m.OpenUZS, err)
	}
	if rep, err := e.svc.AdminReport(t.Context(), scope.Offices{All: true}, day("2027-01-01")); err != nil || rep.Totals.OpenUZS != 5000 {
		t.Fatalf("to pay in all: %d %v", rep.Totals.OpenUZS, err)
	}
}

// F3: a week the platform was down in says so, with no numbers.
func TestAWeekNotCountedSaysSo(t *testing.T) {
	e := newWeek(t)
	e.tick(at("2027-01-04", "11:00"))
	e.save(3, 7, at("2027-01-04", "13:00"), all5(11, 4))
	if n := e.tick(at("2027-01-11", "12:00")); n != 0 {
		t.Fatalf("fines: %d", n)
	}
	var told notes
	if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 1 ||
		!strings.Contains(told[0], "this week was not counted") || strings.Contains(told[0], "given") {
		t.Fatalf("the summary: %q %v", told, err)
	}
}

// F4: fewer extra days count from the next week on.
func TestFewerExtraDays(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	e.exec(`UPDATE rating_settings SET edit_days = 3`)
	e.svc.forget()
	e.tick(at("2027-01-08", "18:00"))
	e.tick(at("2027-01-10", "23:55"))
	mon := at("2027-01-11", "13:00")
	setClock(e.svc, mon)
	e.tick(mon)
	cfg, err := e.svc.GetSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.EditDays = 0
	if _, err := e.svc.SaveSettings(ctx, "Aziz", cfg); err != nil {
		t.Fatal(err)
	}
	if n := e.tick(at("2027-01-11", "13:10")); n != 0 {
		t.Fatalf("fined at once: %d", n)
	}
	if r, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-04"), at("2027-01-13", "20:00"), nil, []WeekInput{all5(11, 4)}); err != nil || r.Results[0].Status != SaveSaved {
		t.Fatalf("until Wednesday, as the teacher read: %+v %v", r, err)
	}
	// This week, begun before the change, too; the next one closes on its Sunday.
	for week, want := range map[string]string{"2027-01-11": "2027-01-20", "2027-01-18": "2027-01-24"} {
		if tw, err := e.svc.TeacherWeek(ctx, 3, day(week), mon); err != nil || tw.ClosesOn != want {
			t.Errorf("%s closes on %s, want %s (%v)", week, tw.ClosesOn, want, err)
		}
	}
}

// F5: a phone's clock that jumped, times that can't be, and the same request
// again after somebody's newer rating.
func TestOddClocks(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	e.tick(at("2027-01-08", "18:00"))
	e.tick(at("2027-01-10", "23:55"))
	send := func(teacher int32, now, sent, saved time.Time, in WeekInput) WeekResult {
		t.Helper()
		in.SavedAt = &saved
		out, err := e.svc.SaveWeek(ctx, teacher, 8, day("2027-01-04"), now, &sent, []WeekInput{in})
		if err != nil {
			t.Fatal(err)
		}
		return out.Results[0]
	}
	// The year 1734: it counts from when it came.
	fri := at("2027-01-08", "19:00")
	if r := send(3, fri, fri, fri.AddDate(-293, 0, 0), all5(11, 4)); r.Status != SaveSaved || !r.Rating.GivenAt.Equal(fri) {
		t.Fatalf("made 293 years ago: %+v", r.Rating)
	}
	// Teacher 4 rates a little later; teacher 3's request comes once more, byte for byte.
	if r := send(4, fri.Add(10*time.Minute), fri.Add(10*time.Minute), fri.Add(10*time.Minute), all5(11, 2)); r.Status != SaveSaved {
		t.Fatalf("teacher 4's: %+v", r)
	}
	sent, saved := at("2027-01-08", "20:00"), at("2027-01-08", "19:59")
	if r := send(3, sent, sent, saved, all5(12, 5)); r.Status != SaveSaved {
		t.Fatalf("Bek: %+v", r)
	}
	send(4, at("2027-01-08", "20:30"), at("2027-01-08", "20:30"), at("2027-01-08", "20:30"), all5(12, 1))
	if r := send(3, at("2027-01-08", "21:00"), sent, saved, all5(12, 5)); r.Status != SaveOlder || r.Rating.Grade != 1 {
		t.Fatalf("the same again after a newer one: %+v %+v", r, r.Rating)
	}
	// Saved on Sunday at 22:00 by a clock a day ahead, which the network set right before it was sent on Monday: nobody can tell
	// when it was made, so it is taken.
	mon := at("2027-01-11", "08:00")
	if r := send(3, mon, mon, at("2027-01-11", "22:00"), all5(12, 3)); r.Status != SaveSaved || r.Rating.GivenAt.After(at("2027-01-11", "00:00")) {
		t.Fatalf("a clock that jumped: %+v", r)
	}
}

// S1: characters the database can't keep, or nobody can see.
func TestControlCharacters(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	mon := at("2027-01-04", "13:00")
	odd := all5(11, 4)
	comment := "Good\x00 week\x07,\nreally"
	odd.Comment = &comment
	out, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-04"), mon, nil, []WeekInput{odd, all5(12, 4)})
	if err != nil || out.Results[0].Status != SaveSaved || out.Results[0].Rating.Comment != "Good week,\nreally" || out.Results[1].Status != SaveSaved {
		t.Fatalf("a week's comment: %+v %v", out, err)
	}
	if _, err := e.svc.Save(ctx, 3, 7, day("2027-01-04"), day("2027-01-04"), []Input{{ClientID: 11, Scores: Scores{8, 8, 8, 8, 8}, Comment: comment}}); err != nil {
		t.Errorf("a lesson's comment: %v", err)
	}
	all := scope.Offices{All: true}
	if err := e.svc.SetException(ctx, all, "Aziz", 7, day("2027-01-08"), day("2027-01-04"), "cancelled", "Ho\x00liday"); err != nil {
		t.Errorf("a cancelled day's reason: %v", err)
	}
	e.exec(`INSERT INTO rating_obligations (id, group_id, student_client_id, lesson_date, teacher_ids) VALUES (1, 7, 11, '2026-12-28', '{3}'); INSERT INTO rating_penalties (id, obligation_id, amount_uzs) VALUES (1, 1, 5000)`)
	if err := e.svc.ReviewPenalty(ctx, all, "Aziz", 1, "waived", "I\x00ll"); err != nil {
		t.Errorf("a waived fine's note: %v", err)
	}
	if _, err := e.svc.Hidden(ctx, all, "al\x00i\xff"); err != nil {
		t.Errorf("a name looked for: %v", err)
	}
}

// G1: an enrollment renewed inside the week is one stay: the sync keeps only
// the new row, with the day the stay began.
func TestRenewedInTheWeek(t *testing.T) {
	e := newWeek(t)
	e.exec(`UPDATE enrollments SET begin_date = '2027-01-07', joined = '2026-10-01' WHERE group_id = 7 AND student_client_id = 13`)
	e.attend(7, "2027-01-04", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "present/scan"})
	e.attend(7, "2027-01-06", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "present/scan"})
	e.attend(7, "2027-01-08", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "absent"})
	sh, err := e.svc.WeekSheet(t.Context(), 3, 7, day("2027-01-04"), at("2027-01-08", "13:00"))
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sh.Students {
		if st.ClientID != 13 {
			continue
		}
		if !st.Due || len(st.Attendance) != 3 || st.WeekSuggestion.Attendance.Score != 3 {
			t.Fatalf("Dana: due %v (%v), %+v", st.Due, st.NotDue, st.WeekSuggestion.Attendance)
		}
	}
	// Renewed from the next Monday: still in the group on this Sunday.
	e.tick(at("2027-01-10", "20:00"))
	e.tick(at("2027-01-10", "23:55"))
	e.exec(`UPDATE enrollments SET begin_date = '2027-01-11', joined = '2026-10-01' WHERE group_id = 7`)
	if n := e.tick(at("2027-01-11", "12:00")); n != 5 {
		t.Fatalf("fines after a renewal: %d", n)
	}
}

func setClock(s *Service, now time.Time) { s.now = func() time.Time { return now } }

// F1: the office marks a week as off, for a branch or the school, up to its
// settling: also on Monday morning for the week just past.
func TestMarkingAWeekOff(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	all, novza := scope.Offices{All: true}, scope.Offices{IDs: []int32{1}}
	one, two := int32(1), int32(2)
	week := day("2027-01-06")
	for i := range 7 {
		e.tick(at(day("2027-01-04").AddDate(0, 0, i).Format(dayLayout), "21:30"))
	}
	mon := at("2027-01-11", "09:00")
	e.tick(mon)
	for name, c := range map[string]struct {
		sc     scope.Offices
		office *int32
		want   error
	}{"the school, by a branch's admin": {novza, nil, ErrNotFound}, "another branch": {novza, &two, ErrNotFound}} {
		if err := e.svc.MarkWeekOff(ctx, c.sc, "Aziz", week, mon, c.office, ""); err == nil || err != c.want { //nolint:errorlint // the plain error
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.svc.MarkWeekOff(ctx, all, "Aziz", day("2027-01-02"), mon, nil, ""); err != ErrWeeklyOff { //nolint:errorlint // the plain error
		t.Errorf("before the switch: %v", err)
	}
	// Marked for the school, taken back (what was due doesn't come back: the week has closed), and for Novza alone.
	if err := e.svc.MarkWeekOff(ctx, novza, "Aziz", week, mon, &one, " Power\x00 cut "); err != nil {
		t.Fatal(err)
	}
	aw, err := e.svc.AdminWeek(ctx, all, week, mon)
	if err != nil || !aw.CanMarkOff || len(aw.Off) != 1 || *aw.Off[0].OfficeID != 1 || aw.Off[0].Reason != "Power cut" || aw.Off[0].By != "Aziz" || aw.NotCounted != nil ||
		*aw.Groups[1].NotCounted != SkipWeekOff || aw.Groups[1].Due != 0 || len(aw.Groups[1].MissingStudents) != 0 || aw.Groups[0].Missing != 2 || aw.Missing != 2 {
		t.Fatalf("the panel: %+v %v", aw, err)
	}
	if n := e.tick(at("2027-01-11", "12:00")); n != 2 {
		t.Fatalf("Chilonzor's fines only: %d", n)
	}
	var told notes
	if _, err := e.svc.ReportWeeks(ctx, day("2027-01-11"), &told, ""); err != nil || len(told) != 1 ||
		told[0] != "Weekly ratings, 4 to 10 January 2027: 2 due, 0 given, 2 missed (10,000 UZS in fines to review).\nNot counted: Novza, marked as a week off (Power cut)." {
		t.Fatalf("the summary: %q %v", told, err)
	}
	// Settled: no mark, and none taken back.
	if err := e.svc.MarkWeekOff(ctx, all, "Aziz", week, at("2027-01-11", "12:01"), nil, ""); err != ErrClosed { //nolint:errorlint // the plain error
		t.Errorf("after it was settled: %v", err)
	}
	if err := e.svc.UnmarkWeekOff(ctx, all, week, at("2027-01-11", "12:01"), &one); err != ErrClosed { //nolint:errorlint // the plain error
		t.Errorf("taking it back after: %v", err)
	}
	// The next week, for the whole school and ahead: nothing is due, no reminder; taken back in time it is due again.
	next := day("2027-01-11")
	if err := e.svc.MarkWeekOff(ctx, all, "Aziz", next, mon, nil, "Holiday"); err != nil {
		t.Fatal(err)
	}
	e.tick(at("2027-01-12", "15:00"))
	if d := e.due("2027-01-11"); d != "" {
		t.Fatalf("due in a week off: %s", d)
	}
	if err := e.svc.UnmarkWeekOff(ctx, all, next, at("2027-01-13", "10:00"), nil); err != nil {
		t.Fatal(err)
	}
	e.tick(at("2027-01-13", "15:00"))
	if d := e.due("2027-01-11"); d != "7/11 7/12 7/13 8/11 8/12" {
		t.Fatalf("taken back: %s", d)
	}
	if err := e.svc.MarkWeekOff(ctx, all, "Aziz", next, at("2027-01-17", "23:58"), nil, "Holiday"); err != nil {
		t.Fatal(err)
	}
	if n := e.wholeWeek("2027-01-11"); n != 0 {
		t.Fatalf("fines of a week off: %d", n)
	}
	told = nil
	if _, err := e.svc.ReportWeeks(ctx, day("2027-01-18"), &told, "https://admin.example"); err != nil || len(told) != 1 ||
		told[0] != "Weekly ratings, 11 to 17 January 2027: this week was not counted, and nobody is fined: the office marked it as a week off (Holiday).\nhttps://admin.example/rating/weeks?week=2027-01-11" {
		t.Fatalf("the summary of a week off: %q %v", told, err)
	}
	// The panel: the week without figures, in its month's report too.
	aw, err = e.svc.AdminWeek(ctx, all, next, at("2027-01-18", "13:00"))
	if err != nil || aw.NotCounted == nil || aw.NotCounted.Reason != SkipWeekOff || aw.NotCounted.Note != "Holiday" || aw.Due != 0 || aw.Missing != 0 || aw.CanMarkOff {
		t.Fatalf("the panel after: %+v %v", aw, err)
	}
	rep, err := e.svc.AdminReport(ctx, all, day("2027-01-01"))
	if err != nil || len(rep.Weeks) != 2 || rep.Weeks[0].NotCounted == nil || rep.Weeks[0].Expected != 0 || rep.Weeks[1].NotCounted != nil || rep.Totals.Expected != 2 {
		t.Fatalf("the month: %+v %v", rep.Weeks, err)
	}
}

// F2: nobody wrote down who taught one of the lessons (the worker was down
// that day): the group isn't counted. A group where nobody is missing is.
func TestALessonNobodyWroteDown(t *testing.T) {
	e := newWeek(t)
	e.exec(`DELETE FROM week_lesson_teachers WHERE day IN ('2027-01-05', '2027-01-06')`)
	for _, d := range []string{"04", "07", "08", "10"} {
		e.tick(at("2027-01-"+d, "18:00"))
	}
	e.save(4, 8, at("2027-01-10", "18:00"), all5(11, 4), all5(12, 4))
	e.tick(at("2027-01-10", "23:55"))
	if n := e.tick(at("2027-01-11", "12:00")); n != 0 {
		t.Fatalf("fines: %d", n)
	}
	var told notes
	if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 1 ||
		told[0] != "Weekly ratings, 4 to 10 January 2027: 2 due, 2 given, 0 missed.\nNot counted: 1 group, because it isn't known who taught one of the lessons." {
		t.Fatalf("the summary: %q %v", told, err)
	}
	aw, err := e.svc.AdminWeek(t.Context(), scope.Offices{All: true}, day("2027-01-04"), at("2027-01-11", "13:00"))
	if err != nil || *aw.Groups[1].NotCounted != SkipTeachers || aw.Groups[1].Due != 0 || aw.Groups[0].NotCounted != nil || aw.Due != 2 {
		t.Fatalf("the panel: %+v %v", aw, err)
	}
}

// F2: the teacher of a day is the one the schedule had until the lesson
// ended: a stand-in put in that morning counts, a change that evening doesn't.
func TestTheTeacherOfTheDay(t *testing.T) {
	e := newWeek(t)
	e.exec(`DELETE FROM week_lesson_teachers`)
	who := func(d string) (s string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT teacher_ids::text FROM week_lesson_teachers WHERE group_id = 7 AND day = $1`, d).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	e.tick(at("2027-01-06", "08:00"))
	e.exec(`UPDATE schedule_items SET teacher_ids = '{5}' WHERE id = 1`)
	e.tick(at("2027-01-06", "09:00"))
	if s := who("2027-01-06"); s != "{5}" {
		t.Fatalf("a stand-in: %s", s)
	}
	e.exec(`UPDATE schedule_items SET teacher_ids = '{3}' WHERE id = 1`)
	e.tick(at("2027-01-06", "12:00")) // the lesson ends at 12
	e.tick(at("2027-01-07", "09:00"))
	if s := who("2027-01-06"); s != "{5}" {
		t.Fatalf("changed after the lesson: %s", s)
	}
	if n := e.count(`SELECT count(*) FROM week_lesson_teachers WHERE day = '2027-01-07' AND group_id = 7`); n != 0 {
		t.Fatal("a day without a lesson")
	}
}

// F5: without the phone's times, the same rating of a teacher within some
// minutes is the request again; a teacher may still go back to a first score.
func TestTheSameRequestWithoutTimes(t *testing.T) {
	e := newWeek(t)
	fri := at("2027-01-08", "19:00")
	put := func(teacher int32, after time.Duration, v float64) WeekResult {
		t.Helper()
		return e.save(teacher, 8, fri.Add(after), all5(11, v)).Results[0]
	}
	put(3, 0, 4)
	put(4, time.Minute, 2)
	if r := put(3, 2*time.Minute, 4); r.Status != SaveOlder || r.Rating.Grade != 2 {
		t.Fatalf("sent again: %+v %+v", r, r.Rating)
	}
	if r := put(3, 30*time.Minute, 4); r.Status != SaveSaved || r.Rating.Grade != 4 {
		t.Fatalf("half an hour later it is a new one: %+v", r)
	}
	put(3, 31*time.Minute, 5)
	if r := put(3, 32*time.Minute, 4); r.Status != SaveSaved || r.Rating.Grade != 4 {
		t.Fatalf("back to one's own first score: %+v", r)
	}
	// One taken back doesn't come again with an old request.
	sent, saved := fri.Add(time.Hour), fri.Add(time.Hour)
	in := all5(12, 3)
	in.SavedAt = &saved
	send := func(now time.Time) WeekResult {
		t.Helper()
		out, err := e.svc.SaveWeek(t.Context(), 3, 8, day("2027-01-04"), now, &sent, []WeekInput{in})
		if err != nil {
			t.Fatal(err)
		}
		return out.Results[0]
	}
	send(sent)
	if err := e.svc.RemoveWeek(t.Context(), 3, 8, day("2027-01-04"), sent.Add(time.Minute), 12); err != nil {
		t.Fatal(err)
	}
	if r := send(sent.Add(2 * time.Minute)); r.Status != SaveOlder || r.Rating != nil {
		t.Fatalf("after it was taken back: %+v", r)
	}
	// A request answered too late for the phone, sent again when the week is long settled: it was saved.
	in = all5(12, 5)
	late := fri.Add(2 * time.Hour)
	in.SavedAt, sent = &late, late
	send(late)
	if r := send(at("2027-01-12", "12:00")); r.Status != SaveSaved || r.Rating.Grade != 5 {
		t.Fatalf("sent again after the week was settled: %+v", r)
	}
}

// F2: a lesson HolliHop names no teacher for isn't put on the other one.
func TestALessonWithNoTeacher(t *testing.T) {
	e := newWeek(t)
	e.exec(`DELETE FROM week_lesson_teachers; UPDATE schedule_items SET teacher_ids = '{}' WHERE id = 2; UPDATE rating_groups SET required = false WHERE group_id = 7`)
	if n := e.wholeWeek("2027-01-04"); n != 0 {
		t.Fatalf("fines: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM week_obligations WHERE not_counted = 'teachers_unknown'`); n != 2 {
		t.Fatalf("not counted: %d", n)
	}
}
