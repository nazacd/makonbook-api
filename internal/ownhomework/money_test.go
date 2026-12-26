package ownhomework

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/examtests"
)

// Importing is off until the office switches it on, like the reminders.
func TestOffAtFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.exec(`DELETE FROM homework_settings`)
	w.exec(`INSERT INTO homework_settings DEFAULT VALUES`)
	home := w.do(200, "GET", base, w.teacher, nil)
	if l := obj(home["import"]); l["on"] != false || l["why_off"] != "off" {
		t.Errorf("limits: %v", l)
	}
	w.refused(409, CodeImportOff, "POST", base+"/uploads", w.teacher, body{"key": key(1), "size": 10, "subject": "math"})
	if set, err := w.svc.Settings(t.Context()); err != nil || set.ImportOn || set.RemindersOn || set.MonthDollars != 50 {
		t.Errorf("settings: %+v %v", set, err)
	}
}

// An answer the PDF's own answers confirm isn't solved again and needs no
// look; the others are asked for once more, together, and what still differs
// goes to the teacher.
func TestKeyConfirms(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{Title: "Exercises", First: 1, Last: 2, Questions: 6}}, KeyFirst: 2, KeyLast: 2}
	w.reader.key = []examtests.KeyAnswer{{Module: 1, Label: "1.", Answer: "b"}, {Module: 1, Label: "2", Answer: "D"}, {Module: 1, Label: "3)", Answer: "x = 0.5"}, {Module: 1, Label: "5", Answer: "D"}}
	set := w.imported()
	if !slices.Equal(w.reader.solved, []string{"1 [1 2 3 4 5]", "2 [2 4 5]"}) { // 4 has no answer in the PDF
		t.Errorf("solved: %q", w.reader.solved)
	}
	var got []string
	for _, q := range w.questions(set) {
		s := fmt.Sprintf("%v %v %v:", q["number"], q["state"], obj(q)["answer"])
		for _, y := range list(q["why"]) {
			s += " " + obj(y)["code"].(string)
		}
		got = append(got, s)
	}
	want := []string{"1 ok B:", "2 to_check C: picture key_differs", "3 ok 1/2:", "4 ok x^2 - 9:", "5 to_check D: answers_differ", "6 to_check <nil>: unreadable"}
	if !slices.Equal(got, want) {
		t.Errorf("questions: %q", got)
	}
	// The answer the second gave comes with its own explanation.
	if q := w.questions(set)[4]; q["explanation"] != "Because of D." || q["skill"] != "Linear functions" {
		t.Errorf("explained: %v", q["explanation"])
	}
}

// The month's money: a file that would go over it isn't let in, and one that
// comes to the end of it stops, to go on later.
func TestMonthsMoney(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	month := func(d int) {
		t.Helper()
		if _, err := w.svc.SaveSettings(t.Context(), "CEO", SettingsChange{MonthDollars: &d}); err != nil {
			t.Fatal(err)
		}
	}
	spent := func(m int64) {
		w.exec(`INSERT INTO homework_imports (id, teacher_id, created_at, finished_at) VALUES (900, 11, now(), now()) ON CONFLICT DO NOTHING`)
		w.exec(`INSERT INTO homework_costs (import_id, month, step, cost_micro) VALUES (900, '2027-01-01', 'read', $1) ON CONFLICT (import_id, month, step) DO UPDATE SET cost_micro = $1`, m)
	}
	month(1)
	spent(750_000)
	l := obj(w.do(200, "GET", base, w.teacher, nil)["import"])
	if l["on"] != false || l["why_off"] != "month_limit" {
		t.Errorf("25 cents left: %v", l)
	}
	w.refused(429, CodeMonthLimit, "POST", base+"/uploads", w.teacher, body{"key": key(1), "size": 10, "subject": "math"})

	// 60 cents: one file of two pages waits with its 30; a second fits, a third doesn't.
	spent(390_000)
	_, one := w.upload(w.teacher, 1, madeUp(900, 1))
	if status, out := w.upload(w.other, 2, madeUp(901, 2)); status != 201 {
		t.Fatalf("a second: %d %v", status, out)
	}
	w.refused(429, CodeMonthLimit, "POST", base+"/uploads", w.other, body{"key": key(3), "size": 10, "subject": "math"})

	// The money goes faster than was thought: the reading stops before its next
	// request, and the second before its first, and both say so kindly.
	w.reader.onSolve = func() { spent(900_000) }
	w.work()
	x := w.do(200, "GET", base+"/sets/"+one["id"].(string), w.teacher, nil)
	if p := obj(x["progress"]); x["state"] != "reading" || p["waiting"] != "school" || !strings.Contains(p["text"].(string), "The school has to look at this") {
		t.Fatalf("waits: %v", x)
	}
	if n := value[string](w, `SELECT string_agg(code || ' ' || (told_at IS NOT NULL), ',') FROM homework_office_problems WHERE over_at IS NULL`); n != "month_limit true" {
		t.Errorf("the office: %s", n)
	}
	if n := value[int64](w, `SELECT sum(cost_micro)::bigint FROM homework_costs`); n > 1_100_000 {
		t.Errorf("spent %d", n)
	}

	// Next month it goes on from where it was, as that month's cost.
	w.now = w.now.AddDate(0, 1, 0)
	w.later()
	if x := w.do(200, "GET", base+"/sets/"+one["id"].(string), w.teacher, nil); x["state"] != "check" || x["questions"] != 6.0 {
		t.Fatalf("went on: %v", x)
	}
	if n := value[int](w, `SELECT count(DISTINCT month) FROM homework_costs WHERE import_id <> 900`); n != 2 {
		t.Errorf("%d months", n)
	}
	if n := value[int](w, `SELECT sum(requests) FROM homework_costs WHERE step = 'read' AND import_id = (SELECT min(id) FROM homework_imports WHERE id <> 900)`); n != 3 {
		t.Errorf("read %d times", n)
	}
}

// A cost that can't be written down stops the reading, to be tried again; its
// questions aren't left to the teacher as if nobody could solve them.
func TestCostNotWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.exec(`ALTER TABLE homework_costs ADD CONSTRAINT broken CHECK (step <> 'solve')`)
	set := w.imported()
	if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "reading" || obj(x["progress"])["waiting"] != "busy" {
		t.Fatalf("waits: %v", x)
	}
	w.exec(`ALTER TABLE homework_costs DROP CONSTRAINT broken`)
	w.later()
	if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "check" || x["to_check"] != 3.0 {
		t.Errorf("went on: %v", x)
	}
}

// What the requests running now may cost at the most is held back: one that
// doesn't fit beside them waits for them, and alone it goes while there is
// money at all. So the limit is passed by one request at the most.
func TestHold(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.exec(`UPDATE homework_settings SET month_dollars = 1`)
	ctx := t.Context()
	if err := w.svc.hold(ctx, 600_000); err != nil {
		t.Fatal(err)
	}
	next := make(chan error)
	go func() { next <- w.svc.hold(ctx, 600_000) }()
	select {
	case err := <-next:
		t.Fatalf("both at once: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := w.svc.hold(ctx, 300_000); err != nil {
		t.Errorf("a small one beside it: %v", err)
	}
	w.svc.release(600_000)
	if err := <-next; err != nil {
		t.Errorf("afterwards: %v", err)
	}
	w.svc.release(600_000)
	w.svc.release(300_000)
	if err := w.svc.hold(ctx, 5_000_000); err != nil {
		t.Errorf("a large one alone: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := w.svc.hold(stopped, 600_000); err == nil {
		t.Error("held for a reading that was stopped")
	}
	w.svc.release(5_000_000)
	w.exec(`INSERT INTO homework_imports (id, teacher_id) VALUES (900, 10)`)
	w.exec(`INSERT INTO homework_costs (import_id, month, step, cost_micro) VALUES (900, '2027-01-01', 'read', 1000000)`)
	if err := w.svc.hold(ctx, 1); problemOf(err) != "month_limit" {
		t.Errorf("nothing left: %v", err)
	}
}

// Two readings at once whose answers run on to the end of their room: the
// month's limit is passed by one request at the most.
func TestMonthNeverFarPassed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.exec(`UPDATE homework_settings SET month_dollars = 2`)
	w.reader.room, w.reader.long = 16_000, true // $0.80 at the stand-in's price
	w.upload(w.teacher, 1, madeUp(1001, 7))
	w.upload(w.other, 2, madeUp(1002, 8))
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() { _, _ = w.svc.RunNext(t.Context()) })
	}
	both.Wait()
	w.work()
	if n := value[int64](w, `SELECT sum(cost_micro)::bigint FROM homework_costs`); n > 2_000_000+800_000 {
		t.Errorf("spent %d of 2000000", n)
	}
	if n := value[int](w, `SELECT count(*) FROM homework_imports WHERE waiting = 'month_limit'`); n == 0 {
		t.Error("none waits for money")
	}
}
