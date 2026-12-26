package ownhomework

import (
	"context"
	"errors"
	"fmt"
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
	t.Parallel()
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
	if n := value[string](w, `SELECT busy_waits || ' ' || waiting FROM homework_imports`); n != "1 busy" {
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
	t.Parallel()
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
	problems, err := w.svc.OfficeProblems(t.Context())
	imports, more, err2 := w.svc.Imports(t.Context(), 0)
	if err != nil || err2 != nil || len(problems) != 1 || problems[0].Code != "ai_money" || problems[0].Message != "No credit is left." || len(imports) != 2 || more {
		t.Fatalf("the panel: %+v %+v %v %v", problems, imports, err, err2)
	}
	one := imports[1]
	if one.State != "waiting" || *one.Waiting != "ai_money" || one.NextTryAt == nil || one.Teacher != "Test Teacher" || one.Failures != 2 {
		t.Fatalf("an import: %+v", one)
	}
	failures, _, err := w.svc.Failures(t.Context(), one.ID, 0)
	if err != nil || len(failures) != 2 {
		t.Fatalf("its requests: %+v %v", failures, err)
	}
	if f := failures[0]; f.Step != "outline" || *f.Status != 400 || f.RequestID != "req_7" || f.Kind != "invalid_request_error" || f.Page != nil {
		t.Errorf("a request: %+v", f)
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
	problems, _ = w.svc.OfficeProblems(t.Context())
	if imports, _, _ = w.svc.Imports(t.Context(), 0); len(problems) != 0 || len(c.told) != 1 || imports[0].State != "read" {
		t.Errorf("over: %+v, %q", problems, c.told)
	}
}

func TestStorageDown(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
// office is told once, and sees it until that model answers.
func TestOneModelLess(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	c := &chat{}
	w.svc.WithAlerts(c, "")
	w.reader.fewer = &examtests.RequestError{Model: "model-a", Office: examtests.OfficeModel, Status: 404, Type: "not_found_error", Why: examtests.ErrOffice}
	there := func() string {
		problems, err := w.svc.OfficeProblems(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, p := range problems {
			out += p.Code + " " + p.Model
		}
		return out
	}
	for i := range 3 {
		_, set := w.upload(w.teacher, i+1, madeUp(1001+i, 7))
		w.work()
		if x := w.view(set["id"].(string)); x["state"] != "check" {
			t.Fatalf("read with the other: %v", x)
		}
		w.exec(`UPDATE homework_office_problems SET told_at = told_at - interval '7 hours', since = since - interval '7 hours'`)
		if p := there(); p != "ai_model model-a" || len(c.told) != 1 {
			t.Errorf("after %d: %q, told %d times", i+1, p, len(c.told))
		}
	}
	if !strings.Contains(c.told[0], "model-a can't be used") || strings.Contains(c.told[0], "the reading waits") {
		t.Errorf("told: %s", c.told[0])
	}
	a := &allowed{s: w.svc}
	a.answers(t.Context(), "model-b")
	if there() == "" {
		t.Error("over with another model's answer")
	}
	a.answers(t.Context(), "model-a")
	if p := there(); p != "" {
		t.Errorf("allowed again: %s", p)
	}
}

// Pauses for the office and for a busy provider are counted apart.
func TestBusyAfterTheOffice(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.svc.WithAlerts(&chat{}, "")
	none := &examtests.RequestError{Office: examtests.OfficeAccount, Status: 400, Why: examtests.ErrOffice}
	w.reader.away, w.reader.refused = "read", none
	set := w.imported()
	for range 10 {
		w.later()
	}
	w.reader.refused = nil // credit again, and the provider is busy
	w.later()
	if x := w.view(set); x["state"] != "reading" || obj(x["progress"])["waiting"] != "busy" {
		t.Fatalf("one 529: %v", x)
	}
	if n := value[int](w, `SELECT round(extract(epoch FROM wait_until - now()) / 60)::int FROM homework_imports`); n != 1 {
		t.Errorf("a first pause of %d minutes", n)
	}
	// Busy for almost two hours, one answer that can't be used, busy again.
	for range 6 {
		w.later()
	}
	w.reader.away, w.reader.lost, w.reader.pagesIn = "count", []int{1}, 2
	w.later()
	if n := value[int](w, `SELECT busy_waits FROM homework_imports`); n != 1 {
		t.Errorf("%d pauses counted after an answer", n)
	}
	w.reader.away = ""
	w.later()
	if x := w.view(set); x["state"] != "check" {
		t.Errorf("read: %v", x)
	}
}

// A page that couldn't be read never vanishes, whatever the count says of it.
func TestLostPageIsTold(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		page, questions, toCheck int
		note                     string
	}{
		{4, 10, 1, "Page 4 couldn't be read. Look at it and copy its questions in."},
		{2, 12, 3, "Page 2 couldn't be read. Look at it and copy its questions in. The PDF seems to have 12 questions, we read 9: 4, 5 and 6 are missing. Look at the pages and copy them in, or leave them out."},
		{1, 10, 1, "Page 1 couldn't be read. Look at it and copy its questions in."},
	} {
		w := newWorld(t)
		w.tools.pages = 4
		w.reader.sheet = sums(12)
		for i := range w.reader.sheet {
			w.reader.sheet[i].Page = 1 + i/3
		}
		w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 4, Questions: 12}}}
		w.reader.lost, w.reader.unlisted, w.reader.pagesIn = []int{c.page}, []int{c.page}, 4
		set := w.imported()
		x := w.view(set)
		if x["state"] != "check" || x["questions"] != float64(c.questions) || x["to_check"] != float64(c.toCheck) || x["note"] != c.note {
			t.Errorf("page %d: %v", c.page, x)
		}
		if n := w.told(); n != "Ready to check: Ratios 2 | "+c.note {
			t.Errorf("page %d, told: %s", c.page, n)
		}
		places := 0
		for i, q := range w.questions(set) {
			if q["page"] != float64(c.page) {
				continue
			}
			places++
			if i < 3*(c.page-1) || i >= 3*c.page {
				t.Errorf("page %d: its place is %d", c.page, i+1)
			}
			if why := obj(list(q["why"])[0])["text"].(string); c.toCheck == 1 && !strings.HasPrefix(why, fmt.Sprintf("Page %d couldn't be read.", c.page)) {
				t.Errorf("page %d: %s", c.page, why)
			}
		}
		if places != c.toCheck {
			t.Errorf("page %d has %d places", c.page, places)
		}
	}
}

// What the usual model gave nothing to use for isn't paid a second time after
// a pause.
func TestTriedIsKept(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.away = "read"
	w.reader.refused = &examtests.RequestError{Status: 529, Tried: true, Why: examtests.ErrAway}
	set := w.imported()
	if n := value[string](w, `SELECT data->>'tried' FROM homework_imports`); n != `["read/1/false"]` {
		t.Errorf("kept: %s", n)
	}
	w.reader.away = ""
	w.later()
	if x := w.view(set); x["state"] != "check" {
		t.Errorf("read: %v", x)
	}
}

// A deleted set's reading waits for nothing, and the panel's lists end.
func TestPanelLists(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.away = "read"
	set := w.imported()
	w.do(204, "DELETE", base+"/sets/"+set, w.teacher, nil)
	imports, _, err := w.svc.Imports(t.Context(), 0)
	if err != nil || imports[0].State != "deleted" || imports[0].NextTryAt != nil || imports[0].Waiting != nil {
		t.Fatalf("deleted: %+v %v", imports, err)
	}
	w.later()
	if n := value[int](w, `SELECT count(*) FROM homework_imports WHERE finished_at IS NULL`); n != 0 {
		t.Errorf("%d still wait", n)
	}
	w.exec(`INSERT INTO homework_imports (teacher_id) SELECT 10 FROM generate_series(1, 40)`)
	w.exec(`INSERT INTO homework_failures (import_id, step) SELECT (SELECT max(id) FROM homework_imports), 'read' FROM generate_series(1, 70)`)
	first, more, _ := w.svc.Imports(t.Context(), 0)
	rest, end, _ := w.svc.Imports(t.Context(), first[len(first)-1].ID)
	if len(first) != 30 || !more || len(rest) != 11 || end || first[0].Failures != 70 {
		t.Errorf("imports: %d %v, %d %v", len(first), more, len(rest), end)
	}
	got, from := 0, int64(0)
	for more = true; more; {
		var some []FailedRequest
		if some, more, err = w.svc.Failures(t.Context(), first[0].ID, from); err != nil || len(some) > 30 || len(some) == 0 {
			t.Fatalf("%d failures, %v", len(some), err)
		}
		got, from = got+len(some), some[len(some)-1].ID
	}
	if got != 70 {
		t.Errorf("%d failures in all", got)
	}
	if _, _, err := w.svc.Failures(t.Context(), 1<<40, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such import: %v", err)
	}
}

// Only the second model is busy: after a few pauses the reading goes on
// without it.
func TestSecondModelBusy(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.away, w.reader.secondOnly = "pictures", true
	set := w.imported()
	pauses := 1
	for ; w.view(set)["state"] == "reading" && pauses < 9; pauses++ {
		w.later()
	}
	if x := w.view(set); x["state"] != "check" || pauses != 1+secondPauses {
		t.Errorf("after %d pauses: %v", pauses-1, x)
	}
}
