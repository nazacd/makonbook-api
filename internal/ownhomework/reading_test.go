package ownhomework

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/examtests"
)

func (w *world) told() string {
	w.t.Helper()
	return value[string](w, `SELECT title || ' | ' || body FROM notifications WHERE person_kind = 'teacher' ORDER BY id DESC LIMIT 1`)
}

// The page's questions are counted again after they are read: what was
// overlooked is read once more.
func TestOverlookedIsReadAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 2, Questions: 8, FirstNumber: 1, LastNumber: 8}}} // it says 8 of 10
	w.reader.skips = map[string]int{"5": 1, "9": 1}
	set := w.imported()
	view := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
	if view["questions"] != 10.0 || view["state"] != "ready" || view["note"] != nil {
		t.Fatalf("the set: %v", view)
	}
	if !slices.Equal(w.reader.again, []string{"1 [5] 8", "2 [9] 8"}) && !slices.Equal(w.reader.again, []string{"2 [9] 8", "1 [5] 8"}) {
		t.Errorf("asked again: %q", w.reader.again)
	}
	for i, q := range w.questions(set) {
		if q["label"] != fmt.Sprint(i+1) || q["number"] != float64(i+1) {
			t.Errorf("out of order: %v is %v", q["number"], q["label"])
		}
	}
}

// What still isn't there is told, in the set and the notification, and has
// its place among the questions, so that nothing is given without it.
func TestMissingIsTold(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	w.reader.skips = map[string]int{"5": 9, "9": 9}
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 2, Questions: 8}}}
	set := w.imported()
	const note = "The PDF seems to have 10 questions, we read 8: 5 and 9 are missing. Look at the pages and copy them in, or leave them out."
	view := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
	if view["note"] != note || view["state"] != "check" || view["to_check"] != 2.0 {
		t.Fatalf("the set: %v", view)
	}
	if n := w.told(); n != "Ready to check: Ratios 2 | "+note {
		t.Errorf("told: %s", n)
	}
	qs := w.questions(set)
	five := qs[4]
	if len(qs) != 10 || five["label"] != "5" || five["page"] != 1.0 || five["state"] != "to_check" || obj(list(five["why"])[0])["text"] != "Question 5 couldn't be read. Copy it from the page, or leave it out." {
		t.Fatalf("its place: %v", five)
	}
	w.refused(409, CodeSetNotReady, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": set, "group_ids": []int{100}})
	if !slices.Equal(w.reader.solved, []string{"1 [1 2 3 4 6 7 8 10]", "2 [1 2 3 4 6 7 8 10]"}) {
		t.Errorf("solved: %q", w.reader.solved)
	}
	w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+five["id"].(string), w.teacher, body{"stem": "2 + 3?", "accepted": []string{"5"}})
	if x := w.tap(set, qs[8], body{"do": "leave_out"}); x["state"] != "ready" {
		t.Errorf("both dealt with: %v", x["state"])
	}
}

func TestShortNote(t *testing.T) {
	for want, got := range map[string]string{
		"7 questions, we read 6: 3b is missing. Look":                   shortNote(6, 7, []string{"3b"}),
		"9 questions, we read 6: 3 and 2 more are missing.":             shortNote(6, 9, []string{"3", "", ""}),
		"7 questions, we read 6. Look at the pages and copy the other":  shortNote(6, 7, []string{""}),
		"9 questions, we read 6. Look at the pages and copy the others": shortNote(6, 9, nil),
		"20 questions, we read 10: 1, 2, 3, 4, 5, 6, 7, 8 and 2 more":   shortNote(10, 20, []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}),
	} {
		if !strings.HasPrefix(got, "The PDF seems to have "+want) {
			t.Errorf("%s", got)
		}
	}
}

// The list of a page written another way than its questions were read: nothing
// is missing, nothing is refused, and nothing is paid for again.
func TestListedInAnotherWay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	for i := range 10 {
		w.reader.listed = append(w.reader.listed, examtests.Listed{Page: 1 + i/5, Label: fmt.Sprintf("Part I, No %d", i+1)}, examtests.Listed{Page: 1 + i/5, Label: ""})
	}
	w.reader.listed = slices.DeleteFunc(w.reader.listed, func(l examtests.Listed) bool { return l.Label == "" })
	set := w.imported()
	if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "ready" || x["questions"] != 10.0 || x["note"] != nil {
		t.Errorf("the set: %v", x)
	}
	if w.reader.reads != 2 {
		t.Errorf("%d readings of two pages", w.reader.reads)
	}
}

// Numbers the sheet leaves out are told, and make no empty places.
func TestSkippedNumbers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = slices.DeleteFunc(sums(10), func(q examtests.ReadQuestion) bool { return q.Label == "3" || q.Label == "6" })
	set := w.imported()
	x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
	if x["state"] != "ready" || x["questions"] != 8.0 || x["note"] != "The PDF seems to have no questions 3 and 6." {
		t.Errorf("the set: %v", x)
	}
	if n := w.told(); n != "Ready to give: Ratios 2 | 8 questions, all answered." {
		t.Errorf("told: %s", n)
	}
}

// A PDF that was read to its end and can't be used isn't read, and paid, again.
func TestUnclearIsNotReadAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(4)
	for i := range w.reader.sheet {
		w.reader.sheet[i].Stem, w.reader.sheet[i].Unclear = "", "Dark."
	}
	set := w.imported()
	if p := obj(w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)["problem"]); p["code"] != "unclear" || p["can_retry"] != false {
		t.Errorf("unclear: %v", p)
	}
	w.refused(409, CodeSetState, "POST", base+"/sets/"+set+"/retry", w.teacher, nil)
}

// Whether the order of a list counts is decided when it is read, shown, asked
// where it isn't sure, and changed with one call, for finished work too.
func TestListOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	q := func(label, stem string) examtests.ReadQuestion {
		return examtests.ReadQuestion{Label: label, Type: "grid_in", Stem: stem, Page: 1}
	}
	w.reader.sheet = []examtests.ReadQuestion{q("1", "Solve the equation. (LIST no)"), q("2", "Write them in ascending order. (LIST yes)"), q("3", "Which come first? (LIST yes)"), q("4", "What is half of 1?")}
	set := w.imported()
	qs := w.questions(set)
	var got []any
	for _, x := range qs {
		got = append(got, x["list_order"], x["state"])
	}
	if !slices.Equal(got, []any{"any", "ok", "ordered", "ok", "ordered", "to_check", nil, "ok"}) {
		t.Fatalf("orders: %v", got)
	}
	three := qs[2]
	if y := obj(list(three["why"])[0]); y["code"] != "list_order" || !strings.Contains(obj(three["counts"])["note"].(string), "in this order only") {
		t.Errorf("asked: %v %v", y, three["counts"])
	}
	w.tap(set, three, body{"do": "ok"})
	id := three["id"].(string)
	work := w.start(w.s1, w.given(set, 1))
	done := w.do(200, "POST", "/v1/me/assessments/"+work+"/submit", w.s1, body{"answers": body{id: "3; 1; 2"}})
	if item(done, id)["correct"] != false {
		t.Errorf("another order counts: %v", item(done, id))
	}
	out := w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, body{"list_order": "any"})
	if out["marked_again"] != 1.0 || obj(out["question"])["list_order"] != "any" {
		t.Errorf("changed: %v", out)
	}
	if i := item(w.do(200, "GET", "/v1/me/assessments/"+work, w.s1, nil), id); i["correct"] != true {
		t.Errorf("marked again: %v", i)
	}
	w.refused(422, CodeInvalid, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, body{"list_order": "some"})

	// Another answer of the same kind keeps what the teacher chose; of another
	// kind, or where only the reading had decided, the order is worked out again.
	change := func(id string, in body) any {
		t.Helper()
		return obj(w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, in)["question"])["list_order"]
	}
	if o := change(id, body{"accepted": []string{"1; 2; 4"}}); o != "any" {
		t.Errorf("the teacher's choice: %v", o)
	}
	if o := change(id, body{"accepted": []string{"x = 1; y = 2"}}); o != "named" {
		t.Errorf("names: %v", o)
	}
	if o := change(id, body{"accepted": []string{"1; 2; 3"}}); o != "ordered" { // as it was read
		t.Errorf("worked out again: %v", o)
	}
	if o := change(qs[0]["id"].(string), body{"accepted": []string{"5"}}); o != nil {
		t.Errorf("one value: %v", o)
	}
	if o := change(id, body{"accepted": []string{"3; 4"}, "list_order": "any"}); o != "any" {
		t.Errorf("both at once: %v", o)
	}
}

// Pages the first look left out are looked at too.
func TestPagesLeftOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 1, Questions: 5}}}
	w.reader.elsewhere = []examtests.Listed{{Page: 1, Label: "6"}} // of the one page left out
	set := w.imported()
	if qs := w.questions(set); len(qs) != 10 || qs[9]["label"] != "10" {
		t.Errorf("%d questions", len(qs))
	}
}

// A question read twice is there once, a picture named only in the text has
// its place, an answer too long to type isn't cut, and 120 is the most
// whatever the first look says.
func TestReadCarelessly(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	q := func(label, stem string) examtests.ReadQuestion {
		return examtests.ReadQuestion{Label: label, Type: "grid_in", Stem: stem, Page: 1}
	}
	w.reader.sheet = []examtests.ReadQuestion{q("1", "What is half of 1?"), q("1", "What is  half of 1?"), q("2", "See ![A plan](fig:the plan) here. What is half of 1?"), q("3", "Say it at length.")}
	set := w.imported()
	qs := w.questions(set)
	if len(qs) != 3 {
		t.Fatalf("%d questions: %v", len(qs), qs)
	}
	if len(list(qs[1]["figures"])) != 1 || !strings.Contains(qs[1]["stem"].(string), "![A plan](r2:homework-sets/") || obj(list(qs[1]["why"])[0])["code"] != "picture" {
		t.Errorf("the picture: %v", qs[1])
	}
	if qs[2]["answer"] != nil || obj(list(qs[2]["why"])[0])["code"] != "not_solved" {
		t.Errorf("a long answer: %v", qs[2])
	}

	w.reader.sheet = sums(130)
	_, many := w.upload(w.teacher, 2, madeUp(2000, 3))
	w.work()
	if p := obj(w.do(200, "GET", base+"/sets/"+many["id"].(string), w.teacher, nil)["problem"]); p["code"] != "too_many_questions" {
		t.Errorf("130: %v", p)
	}
}

// The provider goes away in the middle: the reading stops, says so, and goes
// on from there. Nothing is asked for, or paid, twice.
func TestProviderAway(t *testing.T) {
	t.Parallel()
	for _, step := range []string{"outline", "read", "count", "pictures", "solve"} {
		t.Run(step, func(t *testing.T) {
			w := newWorld(t)
			w.reader.sheet = sums(24)
			w.reader.skips = map[string]int{"5": 1}
			w.reader.away = step
			if step == "solve" {
				// The first of three requests is answered.
				w.reader.onSolve = nil
				w.reader.awayAfter = 1
			}
			set := w.imported()
			view := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
			if p := obj(view["progress"]); view["state"] != "reading" || p["waiting"] != "busy" || !strings.Contains(p["text"].(string), "longer than usual") {
				t.Fatalf("waits: %v", view)
			}
			if n := value[int](w, `SELECT count(*) FROM notifications`); n != 0 {
				t.Errorf("%d told while it waits", n)
			}
			w.work() // nothing before its time
			if n := value[int](w, `SELECT busy_waits FROM homework_imports`); n != 1 {
				t.Errorf("%d pauses", n)
			}
			w.reader.away = ""
			w.later()
			if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "ready" || x["questions"] != 24.0 {
				t.Fatalf("went on: %v", x)
			}
			// Two pages and one asked again, one count, 24 questions twice.
			if n := value[string](w, `SELECT string_agg(concat_ws(' ', step, cost_micro), ', ' ORDER BY step) FROM homework_costs`); n !=
				"again 192000, count 5000, outline 3000, pictures 48000, read 90000, solve 192000" {
				t.Errorf("paid: %s", n)
			}
			if n := value[int](w, `SELECT count(*) FROM homework_imports`); n != 1 {
				t.Errorf("%d imports", n)
			}
		})
	}
}

// Places the AI gives nothing to use for are asked for once more, half as many
// at once, and then done without: the page itself is there to look at.
func TestPlacesNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(20) // ten questions on each page
	w.reader.sheet[2] = examtests.ReadQuestion{Label: "3", Type: "mcq", Stem: "The line is shown.\n\n![A line](fig:line)\n\nWhat is its slope?", Choices: four("1", "2", "3", "4"), Page: 1,
		Figures: []examtests.ReadFigure{{Name: "line", Alt: "A line", Page: 1}}}
	w.reader.unplaced = 1000
	set := w.imported()
	view := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
	if view["state"] != "check" || view["questions"] != 20.0 || view["to_check"] != 1.0 {
		t.Fatalf("the set: %v", view)
	}
	qs := w.questions(set)
	if why := obj(list(qs[2]["why"])[0])["text"]; why != "A picture couldn't be cut out of the page. Add it, or leave the question out." {
		t.Errorf("why: %v", why)
	}
	for _, q := range qs {
		if q["cut"] != nil || q["page"] == nil || (q["answer"] == nil) != (q["label"] == "3") {
			t.Errorf("question %v: cut %v, page %v, answer %v", q["number"], q["cut"], q["page"], q["answer"])
		}
	}
	if img := obj(w.do(200, "GET", base+"/sets/"+set+"/pages/1", w.teacher, nil)["image"]); img["url"] == nil {
		t.Error("the page isn't there")
	}
	// 11 and 10 things: 6 and 5, 6 and 4, each again in halves.
	slices.Sort(w.reader.places)
	if !slices.Equal(w.reader.places, []int{2, 2, 2, 3, 3, 3, 3, 3, 4, 5, 6, 6}) {
		t.Errorf("asked: %v", w.reader.places)
	}
}

// One request that can't be used costs nothing but itself.
func TestPlacesFoundAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	w.reader.unplaced = 1
	set := w.imported()
	for _, q := range w.questions(set) {
		if (q["cut"] == nil) != (q["label"] == "3") { // the stand-in never finds that one
			t.Errorf("question %v: cut %v", q["number"], q["cut"])
		}
	}
}

// A set that stopped at the pictures goes on from there: nothing before them
// is paid for again.
func TestStoppedAtPictures(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	w.reader.away = "pictures"
	set := w.imported()
	// As the version before left it: this error ended the reading then.
	w.exec(`UPDATE homework_imports SET error = 'claude''s answer had the wrong shape', finished_at = now(), waiting = NULL, busy_waits = 0, wait_until = NULL`)
	w.exec(`UPDATE homework_sets SET state = 'failed', problem = 'stopped'`)
	if n := value[string](w, `SELECT string_agg(k, ' ' ORDER BY k) FROM homework_imports, jsonb_object_keys(data) k`); n != "checked got key_read left_out outline read seen" {
		t.Errorf("kept: %s", n)
	}
	w.reader.away, w.reader.unplaced = "", 1000
	paid := value[int](w, `SELECT sum(cost_micro) FROM homework_costs`)
	w.do(200, "POST", base+"/sets/"+set+"/retry", w.teacher, nil)
	w.work()
	if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "ready" || x["questions"] != 10.0 {
		t.Fatalf("went on: %v", x)
	}
	if n := value[int](w, `SELECT sum(cost_micro) FROM homework_costs WHERE step NOT IN ('pictures', 'solve', 'again')`); n != paid || w.reader.reads != 2 {
		t.Errorf("the reading was paid again: %d, then %d; %d readings", paid, n, w.reader.reads)
	}
}

// Without the PDF's answers, and without solutions, the set is read all the
// same.
func TestKeyAndSolutionsUnusable(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.reader.sheet = sums(10)
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 2, Questions: 10}}, KeyFirst: 2, KeyLast: 2}
	w.reader.noKey, w.reader.unsolved = true, true
	set := w.imported()
	if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "check" || x["questions"] != 10.0 || x["to_check"] != 10.0 {
		t.Fatalf("the set: %v", x)
	}
}

// "Finish" opens no PDF: whatever is in a file, it answers at once, and the
// file is the worker's.
func TestFinishOpensNothing(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE homework_settings SET per_day = 50`)
	for i, file := range [][]byte{
		loopPDF(), []byte("%PDF-1.4 nothing more"), bytes.Join([][]byte{[]byte("%PDF-1.7\n"), bytes.Repeat([]byte("<<"), 50_000)}, nil),
		bytes.Join([][]byte{[]byte("%PDF-1.7\n"), bytes.Repeat([]byte("/Type /Page /Page"), 500_000)}, nil), []byte("%PDF-1.4\nstartxref\n99999999999999\n%%EOF"),
	} {
		began := time.Now()
		status, set := w.upload(w.teacher, i, file)
		if took := time.Since(began); status != 201 || took > 5*time.Second {
			t.Errorf("file %d: %d %v after %s", i, status, set, took)
		}
		if set["file"] == nil || obj(set["file"])["pages"] != nil {
			t.Errorf("file %d: its pages aren't known yet: %v", i, set["file"])
		}
	}
}

// loopPDF is a PDF whose cross-reference table goes on in itself.
func loopPDF() []byte {
	head := "%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n2 0 obj\n<< /Type /Pages /Count 1 /Kids [3 0 R] >>\nendobj\n3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>\nendobj\n"
	at := func(n int) int { return strings.Index(head, fmt.Sprintf("%d 0 obj", n)) }
	return fmt.Appendf(nil, "%sxref\n0 4\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \ntrailer\n<< /Size 4 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF", head, at(1), at(2), at(3), len(head), len(head))
}

func TestPagesGuess(t *testing.T) {
	if n := pagesGuess(twoPages()); n != 2 {
		t.Errorf("two pages: %d", n)
	}
	if n := pagesGuess(bytes.Repeat([]byte("/Type/Page "), 1000)); n != maxGuess {
		t.Errorf("a thousand: %d", n)
	}
	if n := pagesGuess([]byte("%PDF-1.5 /Pages /PageMode /Type /PageLabel /Page")); n != 0 {
		t.Errorf("none: %d", n)
	}
}
