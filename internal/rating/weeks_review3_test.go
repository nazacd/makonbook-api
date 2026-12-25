package rating

import (
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// What the review's third pass found (T1, T2).

// T1: nobody is fined for a week they were told is off. What counts is
// whether the mark stood when the week closed, or in its last day.
func TestNobodyIsFinedForAWeekTheyWereToldIsOff(t *testing.T) {
	one := int32(1)
	for name, c := range map[string]struct {
		mark, back string
		office     *int32
		fines      int64
		notices    int // that the week counts after all
	}{
		"marked on Wednesday, back on Monday 11:59":    {"2027-01-06 12:00", "2027-01-11 11:59", nil, 0, 0},
		"back a week later":                            {"2027-01-06 12:00", "2027-01-18 11:59", nil, 0, 0},
		"marked on Sunday 21:20, back on Monday":       {"2027-01-10 21:20", "2027-01-11 09:00", nil, 0, 0},
		"a branch, back after it was counted":          {"2027-01-06 12:00", "2027-01-12 15:00", &one, 2, 0}, // the other branch's
		"back with less than a day left":               {"2027-01-06 12:00", "2027-01-10 00:01", nil, 0, 2},
		"marked and back on Sunday evening":            {"2027-01-10 21:20", "2027-01-10 21:50", nil, 0, 2},
		"back with a day left":                         {"2027-01-06 12:00", "2027-01-09 23:59", nil, 5, 2},
		"back the next morning":                        {"2027-01-06 12:00", "2027-01-07 09:00", &one, 5, 1},
		"back before the week begins":                  {"2027-01-02 12:00", "2027-01-03 09:00", nil, 5, 0},
		"marked after it closed":                       {"2027-01-11 09:00", "2027-01-11 11:59", nil, 5, 0},
		"marked after it closed, back after the count": {"2027-01-11 09:00", "2027-01-13 15:00", nil, 5, 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newWeek(t)
			when := func(s string) time.Time { return at(s[:10], s[11:]) }
			mark, back := when(c.mark), when(c.back)
			var told notes
			marked, taken := false, false
			var step time.Duration
			for now := at("2027-01-02", "07:00"); now.Before(at("2027-01-19", "12:00")); now = now.Add(step) {
				if step = 4 * time.Hour; now.After(at("2027-01-10", "18:59")) && now.Before(at("2027-01-11", "00:00")) {
					step = 30 * time.Minute
				}
				if !marked && !now.Before(mark) {
					e.markOff(mark, c.office)
					marked = true
				}
				if !taken && !now.Before(back) {
					e.takeBack(back, c.office)
					taken = true
				}
				// The first week's fines only.
				if e.tick(now); now.Before(at("2027-01-18", "11:59")) || c.back > "2027-01-18" {
					if _, err := e.svc.ReportWeeks(t.Context(), e.svc.today(now), &told, ""); err != nil {
						t.Fatal(err)
					}
				}
			}
			fines := int64(e.count(`SELECT count(*) FROM rating_penalties p JOIN week_obligations o ON o.id = p.week_obligation_id WHERE o.week = '2027-01-04'`))
			if fines != c.fines {
				t.Fatalf("fines: %d, want %d; told %q", fines, c.fines, told)
			}
			if n := e.count(`SELECT count(*) FROM notifications WHERE person_kind = 'teacher' AND title = 'This week counts after all'`); n != c.notices {
				t.Fatalf("notices: %d, want %d", n, c.notices)
			}
			// Counted for the figures all the same.
			aw, err := e.svc.AdminWeek(t.Context(), allOffices, day("2027-01-04"), at("2027-01-19", "13:00"))
			if err != nil || aw.Due != 5 || aw.Missing != 5 || int64(aw.Fines) != c.fines || aw.OpenUZS != 5000*c.fines || aw.NotCounted != nil {
				t.Fatalf("the panel: %+v %v", aw, err)
			}
			for _, g := range aw.Groups {
				if g.NoFines != (c.fines == 0 || (c.fines == 2 && g.ID == 7)) {
					t.Errorf("%s: no fines %v", g.Name, g.NoFines)
				}
			}
			var all string
			for _, s := range told {
				if strings.Contains(s, "4 to 10 January") {
					all = s
				}
			}
			if !strings.Contains(all, "5 due, 0 given, 5 missed") || strings.Contains(all, "had been told that it was a week off") != (c.fines < 5) {
				t.Fatalf("the summary: %q", all)
			}
		})
	}
}

// T1: before the button is pressed the panel knows whether taking it back
// fines anybody, and the notice says what the teachers can count on.
func TestTheWordsOfTakingBack(t *testing.T) {
	e := newWeek(t)
	for i := range 3 {
		e.tick(at(day("2027-01-04").AddDate(0, 0, i).Format(dayLayout), "18:00"))
	}
	e.markOff(at("2027-01-06", "18:30"), nil)
	look := func(now time.Time, noFines bool, fined int) {
		t.Helper()
		aw, err := e.svc.AdminWeek(t.Context(), allOffices, day("2027-01-04"), now)
		if err != nil || len(aw.Off) != 1 || aw.Off[0].NoFines != noFines || aw.Off[0].Fined != fined || aw.Off[0].Missing != 5 {
			t.Fatalf("%s: %+v %v", now, aw.Off, err)
		}
	}
	look(at("2027-01-07", "09:00"), false, 5)
	look(at("2027-01-10", "00:00"), false, 5) // exactly a day
	look(at("2027-01-10", "00:01"), true, 0)
	e.tick(at("2027-01-10", "23:55"))
	look(at("2027-01-11", "09:00"), true, 0)
	body := func() (s string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT body FROM notifications WHERE person_kind = 'teacher' AND person_id = 3 AND title = 'This week counts after all' ORDER BY id DESC LIMIT 1`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	pays := func(now time.Time) bool {
		t.Helper()
		tw, err := e.svc.TeacherWeek(t.Context(), 3, day("2027-01-04"), now)
		if err != nil {
			t.Fatal(err)
		}
		return tw.Groups[1].Pays // Math
	}
	e.takeBack(at("2027-01-07", "09:00"), nil)
	if s := body(); s != "The week of 4 to 10 January is not a week off any more for English and Math. Please rate your students until Sunday, 23:59." {
		t.Fatalf("the notice: %s", s)
	}
	if !pays(at("2027-01-07", "10:00")) {
		t.Fatal("with days left the main teacher pays")
	}
	e.markOff(at("2027-01-08", "09:00"), nil)
	e.takeBack(at("2027-01-10", "12:00"), nil)
	if s := body(); s != "The week of 4 to 10 January is not a week off any more for English and Math. You can rate your students until Sunday, 23:59. Nobody is fined for this week." {
		t.Fatalf("the notice: %s", s)
	}
	if pays(at("2027-01-10", "13:00")) {
		t.Fatal("nobody pays for that week")
	}
}

// T2: a worker that comes in late doesn't close a week whose rows were opened
// again in the meantime.
func TestAWeekClosesOnlyWithNothingOpen(t *testing.T) {
	e := newWeek(t)
	one := int32(1)
	e.days()
	e.tick(at("2027-01-10", "23:55"))
	e.markOff(at("2027-01-11", "09:00"), &one)
	if n := e.tick(at("2027-01-11", "12:00")); n != 2 {
		t.Fatalf("the other branch: %d", n)
	}
	e.takeBack(at("2027-01-11", "12:01"), &one)
	// Another worker, which had begun before the mark was taken back, ends its round.
	if err := ratingdb.New(e.pool).WeekSettled(t.Context(), date(day("2027-01-04"))); err != nil {
		t.Fatal(err)
	}
	if n := e.tick(at("2027-01-11", "12:10")); n != 3 {
		t.Fatalf("the branch taken back: %d", n)
	}
}
