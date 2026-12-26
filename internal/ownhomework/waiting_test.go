package ownhomework

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/examtests"
)

// chat is the office's.
type chat struct {
	told []string
	down bool
}

func (c *chat) Notify(_ context.Context, msg string) error {
	if c.down {
		return errors.New("telegram: status 502")
	}
	c.told = append(c.told, msg)
	return nil
}

func (w *world) view(set string) body {
	w.t.Helper()
	return w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
}

// Nobody answers for two hours: only then has the teacher to do something.
func TestAwayForLong(t *testing.T) {
	w := newWorld(t)
	w.reader.away = "read"
	set := w.imported()
	total := 0
	for i := range 8 {
		x := w.view(set)
		if x["state"] != "reading" || obj(x["progress"])["waiting"] != "busy" {
			t.Fatalf("pause %d: %v", i+1, x)
		}
		total += value[int](w, `SELECT round(extract(epoch FROM wait_until - now()) / 60)::int FROM homework_imports`)
		w.later()
	}
	if total != 113 {
		t.Errorf("%d minutes of pauses", total)
	}
	if p := obj(w.view(set)["problem"]); p["code"] != "stopped" || p["can_retry"] != true {
		t.Fatalf("after two hours: %v", p)
	}
	if n := value[int](w, `SELECT count(*) FROM notifications`); n != 1 {
		t.Errorf("%d told", n)
	}
	// One answer in between, and the pauses begin again.
	w.do(200, "POST", base+"/sets/"+set+"/retry", w.teacher, nil)
	w.reader.away, w.reader.awayAfter = "read", 1
	w.work()
	w.reader.awayAfter = 1
	w.later()
	if n := value[string](w, `SELECT waits || ' ' || waiting FROM homework_imports`); n != "1 busy" {
		t.Errorf("paused: %s", n)
	}
	w.reader.away = ""
	w.later()
	if x := w.view(set); x["state"] != "check" || x["questions"] != 6.0 {
		t.Errorf("read: %v", x)
	}
}

// What only the office can solve: one message to the chat for everybody's
// readings, a line in the panel, and the teacher has nothing to do.
func TestOfficeProblem(t *testing.T) {
	w := newWorld(t)
	c := &chat{down: true}
	w.svc.WithAlerts(c, "https://panel.example")
	w.reader.away = "outline"
	w.reader.refused = &examtests.RequestError{Model: "stand-in", Office: examtests.OfficeMoney, Status: 400, Type: "invalid_request_error", RequestID: "req_7", Message: "No credit is left.", Why: examtests.ErrOffice}
	set := w.imported()
	c.down = false // the chat was down too: told the next time
	_, other := w.upload(w.other, 2, madeUp(901, 2))
	w.work()
	w.later()
	x := w.view(set)
	if p := obj(x["progress"]); x["state"] != "reading" || p["waiting"] != "school" || !strings.HasPrefix(p["text"].(string), "The school has to look at this") {
		t.Fatalf("the teacher: %v", x)
	}
	if len(c.told) != 1 || !strings.Contains(c.told[0], "No credit is left.") || !strings.Contains(c.told[0], "https://panel.example/homework/imports") {
		t.Fatalf("the chat: %q", c.told)
	}
	problems, imports, err := w.svc.Imports(t.Context())
	if err != nil || len(problems) != 1 || problems[0].Code != "ai_money" || problems[0].Message != "No credit is left." || len(imports) != 2 {
		t.Fatalf("the panel: %+v %+v %v", problems, imports, err)
	}
	one := imports[1]
	if one.State != "waiting" || *one.Waiting != "ai_money" || one.NextTryAt == nil || one.Teacher != "Test Teacher" || len(one.Failures) != 2 {
		t.Fatalf("an import: %+v", one)
	}
	if f := one.Failures[0]; f.Step != "outline" || *f.Status != 400 || f.RequestID != "req_7" || f.Kind != "invalid_request_error" || f.Page != nil {
		t.Errorf("its request: %+v", f)
	}

	// Credit again: the first that is answered wakes the others.
	w.reader.away, w.reader.refused = "", nil
	w.exec(`UPDATE homework_imports SET wait_until = now() WHERE id = (SELECT min(id) FROM homework_imports)`)
	w.work()
	if x := w.view(set); x["state"] != "check" {
		t.Errorf("went on: %v", x)
	}
	if x := w.do(200, "GET", base+"/sets/"+other["id"].(string), w.other, nil); x["state"] != "check" {
		t.Errorf("the other: %v", x)
	}
	if problems, imports, _ = w.svc.Imports(t.Context()); len(problems) != 0 || len(c.told) != 1 || imports[0].State != "read" {
		t.Errorf("over: %+v, %q", problems, c.told)
	}
}

func TestStorageDown(t *testing.T) {
	w := newWorld(t)
	c := &chat{}
	w.svc.WithAlerts(c, "")
	_, s := w.upload(w.teacher, 1, madeUp(1001, 7))
	set := s["id"].(string)
	w.store.down = true
	w.work()
	w.later()
	if x := obj(w.view(set)["progress"]); x["waiting"] != "busy" || len(c.told) != 0 {
		t.Errorf("a moment: %v %q", x, c.told)
	}
	w.later()
	if x := obj(w.view(set)["progress"]); x["waiting"] != "school" || len(c.told) != 1 {
		t.Errorf("for longer: %v %q", x, c.told)
	}
	w.store.down = false
	w.later()
	if x := w.view(set); x["state"] != "check" || value[int](w, `SELECT count(*) FROM homework_office_problems WHERE over_at IS NULL`) != 0 {
		t.Errorf("read: %v", x)
	}
}

// More money for the month: those that wait for it go on at once.
func TestMonthRaised(t *testing.T) {
	w := newWorld(t)
	_, s := w.upload(w.teacher, 1, madeUp(1001, 7))
	w.exec(`UPDATE homework_settings SET month_dollars = 0`)
	w.work()
	if n := value[string](w, `SELECT waiting FROM homework_imports`); n != "month_limit" {
		t.Fatalf("waits for %s", n)
	}
	d := 20
	if _, err := w.svc.SaveSettings(t.Context(), "CEO", SettingsChange{MonthDollars: &d}); err != nil {
		t.Fatal(err)
	}
	w.work()
	if x := w.view(s["id"].(string)); x["state"] != "check" {
		t.Errorf("read: %v", x)
	}
}

// Nothing the AI gives can be used at the outline, one page, and the count:
// the other pages are read, and that one has a place for the teacher.
func TestPageLost(t *testing.T) {
	for _, uncounted := range []bool{false, true} {
		w := newWorld(t)
		w.tools.pages = 4
		w.reader.sheet = sums(12)
		for i := range w.reader.sheet {
			w.reader.sheet[i].Page = 1 + i/3
		}
		w.reader.noParts, w.reader.lost, w.reader.pagesIn, w.reader.uncounted = true, []int{2}, 4, uncounted
		set := w.imported()
		x := w.view(set)
		want, lost := 12.0, 3.0 // the count saw what is on it
		if x["state"] != "check" || x["questions"] != want || x["to_check"] != lost {
			t.Fatalf("uncounted %v: %v", uncounted, x)
		}
		qs := w.questions(set)
		if qs[3]["label"] != "4" || qs[3]["page"] != 2.0 || qs[3]["state"] != "to_check" {
			t.Errorf("uncounted %v: its place: %v", uncounted, qs[3])
		}
		if !slices.Equal(w.reader.looks, []string{"2 all", "2 alone", "2 picture"}) {
			t.Errorf("looked: %q", w.reader.looks)
		}
	}
}

// Not one page can be read: nobody is given an empty set, and trying again
// asks for all of it.
func TestAllPagesLost(t *testing.T) {
	w := newWorld(t)
	w.reader.lost, w.reader.pagesIn = []int{1, 2}, 2
	set := w.imported()
	if p := obj(w.view(set)["problem"]); p["code"] != "stopped" || p["can_retry"] != true {
		t.Fatalf("stopped: %v", p)
	}
	w.reader.lost = nil
	w.do(200, "POST", base+"/sets/"+set+"/retry", w.teacher, nil)
	w.work()
	if x := w.view(set); x["state"] != "check" || x["questions"] != 6.0 {
		t.Errorf("read: %v", x)
	}
}

// One PDF costs at most twice what it was let in by, all its tries together.
func TestCeiling(t *testing.T) {
	w := newWorld(t)
	w.reader.sheet = sums(100)
	w.reader.unsolved = true
	// (The stand-in counts as the dearest model, five times the usual one.) Each
	// request for solutions costs much more than was thought.
	w.reader.onSolve = nil
	w.reader.dear = 3_000_000
	set := w.imported()
	x := w.view(set)
	if x["state"] != "check" || x["questions"] != 100.0 {
		t.Fatalf("read: %v", x)
	}
	if n := value[int64](w, `SELECT sum(cost_micro)::bigint FROM homework_costs`); n > 5*pdfMost(2, 100)+3*3_000_000 || n < 5*pdfMost(2, 100)/2 {
		t.Errorf("cost %d of %d", n, 5*pdfMost(2, 100))
	}
	if n := value[int](w, `SELECT count(*) FROM homework_failures WHERE kind = 'ceiling'`); n != 1 {
		t.Errorf("the ceiling told %d times", n)
	}
}

// A model the account may not use, while the other one does the work: the
// office is told, and the reading goes on.
func TestOneModelLess(t *testing.T) {
	w := newWorld(t)
	c := &chat{}
	w.svc.WithAlerts(c, "")
	a := &allowed{Reader: w.reader, s: w.svc}
	w.exec(`INSERT INTO homework_imports (id, teacher_id) VALUES (900, 10)`)
	a.job = 900
	for range 2 {
		a.failed(t.Context(), "outline", &examtests.RequestError{Model: "m", Office: examtests.OfficeModel, Status: 404, Why: examtests.ErrOffice}, true)
	}
	if len(c.told) != 1 || value[int](w, `SELECT count(*) FROM homework_failures`) != 2 {
		t.Errorf("told: %q", c.told)
	}
}
