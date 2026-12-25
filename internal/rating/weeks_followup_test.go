package rating

import (
	"strings"
	"testing"
	"time"
)

// B1: what a mark as a week off, or its taking back, cost in fines is told to
// the managers: the branch, who did it, and how many students. No names of
// students or teachers, nor what somebody typed as the reason.
func TestWhatMarksCost(t *testing.T) {
	one := int32(1)
	for name, c := range map[string]struct {
		do   func(e weekEnv)
		want string
		log  []int // students beside each change, newest first
	}{
		"a branch, marked still": {
			func(e weekEnv) { e.markOff(at("2027-01-10", "20:40"), &one) },
			"2 due, 0 given, 2 missed (10,000 UZS in fines to review).\nNot counted: Novza, marked as a week off by Aziz. No fine for 2 students who weren't rated.",
			[]int{2},
		},
		"the school, marked still": {
			func(e weekEnv) { e.markOff(at("2027-01-11", "09:00"), nil) },
			"this week was not counted, and nobody is fined: the whole school was marked as a week off by Aziz. No fine for 2 students who weren't rated.",
			[]int{2},
		},
		"a branch, taken back too late": {
			func(e weekEnv) {
				e.markOff(at("2027-01-10", "20:40"), &one)
				e.takeBack(at("2027-01-11", "09:00"), &one)
			},
			"5 due, 1 given, 4 missed (10,000 UZS in fines to review).\nNo fine for 2 students in Novza: their teachers had been told that it was a week off. Marked by Aziz, taken back by Lola.",
			[]int{2, 2},
		},
		"the school, taken back too late": {
			func(e weekEnv) {
				e.markOff(at("2027-01-10", "20:40"), nil)
				e.takeBack(at("2027-01-10", "21:00"), nil)
			},
			"5 due, 1 given, 4 missed.\nNo fine for 2 students in the whole school: their teachers had been told that it was a week off. Marked by Aziz, taken back by Lola.",
			[]int{2, 2},
		},
		"taken back in time, and one that cost nothing": {
			func(e weekEnv) {
				e.markOff(at("2027-01-11", "09:00"), nil)
				e.takeBack(at("2027-01-11", "09:30"), nil)
			},
			"5 due, 1 given, 4 missed (20,000 UZS in fines to review).",
			[]int{0, 0},
		},
		"the school and a branch: once": {
			func(e weekEnv) {
				e.markOff(at("2027-01-10", "20:40"), &one)
				e.markOff(at("2027-01-10", "20:50"), nil)
			},
			"nobody is fined: the whole school was marked as a week off by Aziz. No fine for 1 student who wasn't rated.\nNot counted: Novza, marked as a week off by Aziz. No fine for 2 students who weren't rated.",
			[]int{1, 2},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newWeek(t)
			// Ali and Bek are in both groups. Dana is rated, and so is Ali in English.
			e.days()
			e.save(3, 7, at("2027-01-10", "20:30"), all5(13, 4))
			if strings.Contains(name, "once") {
				e.save(4, 8, at("2027-01-10", "20:30"), all5(11, 4))
			}
			c.do(e)
			e.tick(at("2027-01-10", "23:55"))
			e.tick(at("2027-01-11", "12:00"))
			var told notes
			if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 1 || !strings.HasSuffix(told[0], c.want) {
				t.Fatalf("told %q, want %q %v", told, c.want, err)
			}
			if strings.Contains(told[0], "Snow") || strings.Contains(told[0], "other branch") {
				t.Errorf("what somebody typed is in the chat: %q", told[0])
			}
			aw, err := e.svc.AdminWeek(t.Context(), allOffices, day("2027-01-04"), at("2027-01-11", "13:00"))
			if err != nil || len(aw.OffLog) != len(c.log) {
				t.Fatalf("the panel: %+v %v", aw.OffLog, err)
			}
			for i, l := range aw.OffLog {
				if l.Students != c.log[i] {
					t.Errorf("change %d: %d students, want %d", i, l.Students, c.log[i])
				}
			}
		})
	}
}

// B1: a week that wouldn't have been counted anyway cost nothing.
func TestAMarkThatCostNothing(t *testing.T) {
	e := newWeek(t)
	e.days()
	e.markOff(at("2027-01-10", "20:40"), nil)
	e.tick(at("2027-01-11", "12:00")) // the worker was down on Sunday evening
	var told notes
	if _, err := e.svc.ReportWeeks(t.Context(), day("2027-01-11"), &told, ""); err != nil || len(told) != 1 || strings.Contains(told[0], "No fine for") {
		t.Fatalf("told %q %v", told, err)
	}
}

// B2: only a teacher with students missing is asked to rate them.
func TestCountsAfterAllAsksOnlyWhoMustRate(t *testing.T) {
	e := newWeek(t)
	for i := range 4 {
		e.tick(at(day("2027-01-04").AddDate(0, 0, i).Format(dayLayout), "18:00"))
	}
	e.save(4, 8, at("2027-01-07", "18:00"), all5(11, 4), all5(12, 4)) // English is done; Math isn't
	body := func(teacher int32) (s string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT body FROM notifications WHERE person_kind = 'teacher' AND person_id = $1 AND title = 'This week counts after all' ORDER BY id DESC LIMIT 1`, teacher).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, c := range []struct {
		back      time.Time
		three     string
		fourPlain string
	}{
		{at("2027-01-08", "10:00"), "The week of 4 to 10 January is not a week off any more for English and Math. Please rate your students until Sunday, 23:59.", "The week of 4 to 10 January is not a week off any more for English."},
		{at("2027-01-10", "12:00"), "The week of 4 to 10 January is not a week off any more for English and Math. You can rate your students until Sunday, 23:59. Nobody is fined for this week.", "The week of 4 to 10 January is not a week off any more for English."},
	} {
		e.markOff(c.back.Add(-time.Hour), nil)
		e.takeBack(c.back, nil)
		if s := body(3); s != c.three {
			t.Errorf("teacher 3: %s", s)
		}
		if s := body(4); s != c.fourPlain {
			t.Errorf("teacher 4: %s", s)
		}
	}
}
