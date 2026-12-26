package ownhomework

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/platform/pdfpages"
	"github.com/nazacd/makonbook-api/internal/practice"
)

func TestUpload(t *testing.T) {
	w := newWorld(t)
	home := w.do(200, "GET", base, w.teacher, nil)
	if l := obj(home["import"]); l["on"] != true || l["max_bytes"] != 20.0*(1<<20) || l["max_pages"] != 40.0 || l["left_today"] != 5.0 {
		t.Fatalf("limits: %v", l)
	}
	// Who may.
	w.refused(403, "forbidden", "GET", base, w.s1, nil)
	w.refused(403, "forbidden", "GET", base, w.support, nil)

	file := madeUp(PartSize*2+100, 1)
	start := body{"key": key(1), "size": len(file), "name": `C:\Work\Ratios 2.pdf`, "subject": "math"}
	w.refused(422, CodeInvalid, "POST", base+"/uploads", w.teacher, body{"key": "x", "size": 1, "subject": "math"})
	w.refused(422, CodeInvalid, "POST", base+"/uploads", w.teacher, body{"key": key(9), "size": 21 << 20, "subject": "math"})
	w.refused(422, CodeInvalid, "POST", base+"/uploads", w.teacher, body{"key": key(9), "size": 10, "subject": "art"})
	up := w.do(200, "POST", base+"/uploads", w.teacher, start)
	if up["parts"] != 3.0 || up["part_size"] != float64(PartSize) || len(list(up["have"])) != 0 || up["set"] != nil {
		t.Fatalf("started: %v", up)
	}
	part := func(n string, b []byte) (int, body) {
		return w.raw("PUT", base+"/uploads/"+key(1)+"/parts/"+n, w.teacher, b)
	}
	if status, _ := part("2", file[PartSize*2:]); status != 200 {
		t.Fatal("the last part first")
	}
	if status, _ := part("0", file[:100]); status != 422 {
		t.Fatal("a short part is taken")
	}
	if status, _ := part("3", file[:PartSize]); status != 422 {
		t.Fatal("a part past the end is taken")
	}
	if status, _ := part("0", append(slices.Clone(file[:PartSize]), 1)); status != 413 {
		t.Fatal("a part too long is taken")
	}
	e := w.refused(409, CodePartsMissing, "POST", base+"/uploads/"+key(1)+"/finish", w.teacher, nil)
	if m := list(e["missing"]); len(m) != 2 || m[0] != 0.0 {
		t.Fatalf("missing: %v", e)
	}
	// The app was closed: the same call says what is here.
	if up = w.do(200, "POST", base+"/uploads", w.teacher, start); len(list(up["have"])) != 1 {
		t.Fatalf("again: %v", up)
	}
	// Another teacher's key is another upload.
	w.refused(404, "not_found", "PUT", base+"/uploads/"+key(1)+"/parts/0", w.other, file[:PartSize])
	part("0", file[:PartSize])
	part("1", file[PartSize:PartSize*2])
	part("1", file[PartSize:PartSize*2])

	// Finished from two taps at once: one set.
	var wg sync.WaitGroup
	got := make([]body, 4)
	for i := range got {
		wg.Go(func() { _, got[i] = w.raw("POST", base+"/uploads/"+key(1)+"/finish", w.teacher, nil) })
	}
	wg.Wait()
	for _, g := range got {
		if g["id"] == nil || g["id"] != got[0]["id"] || g["state"] != "reading" || g["title"] != "Ratios 2" {
			t.Fatalf("finished: %v", got)
		}
	}
	if n := value[int](w, `SELECT count(*) FROM homework_sets`); n != 1 {
		t.Fatalf("%d sets", n)
	}
	if n := value[int](w, `SELECT count(*) FROM homework_upload_parts`); n != 0 {
		t.Error("the parts stay")
	}
	id := got[0]["id"].(string)
	if stored := w.store.objs[setPrefix+id+"/original.pdf"]; !bytes.Equal(stored, file) {
		t.Fatalf("stored %d bytes", len(stored))
	}
	if up = w.do(200, "POST", base+"/uploads", w.teacher, start); obj(up["set"])["id"] != id || len(list(up["have"])) != 3 {
		t.Fatalf("after: %v", up)
	}

	// The same file again is offered the set made before; another teacher's
	// is their own.
	status, out := w.upload(w.teacher, 2, file)
	if e := obj(out["error"]); status != 409 || e["code"] != CodeSameFile || obj(e["set"])["id"] != id {
		t.Fatalf("the same file: %d %v", status, out)
	}
	if out := w.do(201, "POST", base+"/uploads/"+key(2)+"/finish", w.teacher, body{"again": true}); out["id"] == id {
		t.Fatal("read again into the same set")
	}
	if status, _ := w.upload(w.other, 1, file); status != 201 {
		t.Fatalf("another teacher's: %d", status)
	}
	// Not a PDF.
	if status, out := w.upload(w.teacher, 3, bytes.Repeat([]byte("x"), 50)); status != 422 {
		t.Fatalf("not a PDF: %d %v", status, out)
	}

	// Five a day; the school's ceiling.
	w.exec(`UPDATE homework_imports SET created_at = $1`, w.now) // the database has its own clock
	w.exec(`INSERT INTO homework_imports (teacher_id, created_at) SELECT 10, $1 FROM generate_series(1, 3)`, w.now.Add(-time.Hour))
	w.refused(429, CodeDayLimit, "POST", base+"/uploads", w.teacher, body{"key": key(5), "size": 10, "subject": "math"})
	if l := obj(w.do(200, "GET", base, w.teacher, nil)["import"]); l["on"] != false || l["why_off"] != "day_limit" || l["left_today"] != 0.0 {
		t.Errorf("limits: %v", l)
	}
	w.exec(`UPDATE homework_imports SET created_at = created_at - interval '1 day'`)
	w.do(200, "POST", base+"/uploads", w.teacher, body{"key": key(5), "size": 10, "subject": "math"})
	w.exec(`UPDATE homework_settings SET month_dollars = 0`)
	w.refused(429, CodeMonthLimit, "POST", base+"/uploads", w.other, body{"key": key(5), "size": 10, "subject": "math"})
	w.exec(`UPDATE homework_settings SET month_dollars = 50, import_on = false`)
	w.refused(409, CodeImportOff, "POST", base+"/uploads", w.other, body{"key": key(5), "size": 10, "subject": "math"})

	// What was never finished goes.
	w.exec(`UPDATE homework_uploads SET created_at = $1::timestamptz - interval '25 hours'`, w.now)
	if n, err := w.svc.CleanUploads(t.Context()); err != nil || n != 2 { // keys 3 and 5
		t.Errorf("cleaned %d %v", n, err)
	}
}

func TestImportAndCheck(t *testing.T) {
	w := newWorld(t)
	set := w.imported()
	view := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)
	if view["state"] != "check" || view["questions"] != 6.0 || view["to_check"] != 3.0 || view["pictures"] != 1.0 || obj(view["file"])["pages"] != 2.0 {
		t.Fatalf("the set: %v", view)
	}
	if n := value[string](w, `SELECT title || '|' || body || '|' || link || '|' || category FROM notifications WHERE person_kind = 'teacher' AND person_id = 10`); n !=
		"Ready to check: Ratios 2|6 questions, 3 to look at.|/homework?set="+set+"|teaching" {
		t.Errorf("told: %s", n)
	}
	// What it cost, step by step; one request for the solutions and one for
	// the second answers (nothing in the PDF confirms the first).
	if n := value[string](w, `SELECT string_agg(concat_ws(' ', step, requests, tokens_in + tokens_out, cost_micro), ', ' ORDER BY step) FROM homework_costs WHERE month = '2027-01-01'`); n !=
		"again 1 3000 40000, outline 1 1100 3000, pictures 2 3160 24000, read 2 4600 60000, solve 1 3000 40000" {
		t.Errorf("costs: %s", n)
	}
	if !slices.Equal(w.reader.solved, []string{"1 [1 2 3 4 5]", "2 [1 2 3 4 5]"}) {
		t.Errorf("solved: %q", w.reader.solved)
	}
	// Nothing of it is anybody else's.
	for _, path := range []string{"", "/questions", "/check", "/file", "/pages/1", "/preview"} {
		w.refused(404, "not_found", "GET", base+"/sets/"+set+path, w.other, nil)
	}
	w.refused(403, "forbidden", "GET", base+"/sets/"+set, w.s1, nil)
	if l := w.do(200, "GET", base+"/sets", w.other, nil); l["total"] != 0.0 {
		t.Errorf("another teacher's list: %v", l)
	}

	// The pages and the file, by links that expire.
	page := w.do(200, "GET", base+"/sets/"+set+"/pages/2", w.teacher, nil)
	if img := obj(page["image"]); !strings.Contains(img["url"].(string), "for=") || img["width"] != 1100.0 || page["pages"] != 2.0 {
		t.Errorf("page: %v", page)
	}
	w.refused(404, "not_found", "GET", base+"/sets/"+set+"/pages/3", w.teacher, nil)
	if f := w.do(200, "GET", base+"/sets/"+set+"/file", w.teacher, nil); !strings.HasSuffix(f["url"].(string), "for=15m0s") || f["name"] != "Ratios 2.pdf" {
		t.Errorf("file: %v", f)
	}

	// One at a time: the picture, then the answers that differ, then the unread one.
	c := w.do(200, "GET", base+"/sets/"+set+"/check", w.teacher, nil)
	q := obj(c["question"])
	why := func(q body) string { return obj(list(q["why"])[0])["code"].(string) }
	if c["left"] != 3.0 || c["done"] != 0.0 || q["number"] != 2.0 || why(q) != "picture" || q["answer"] != "C" || obj(q["cut"])["width"] == nil {
		t.Fatalf("first: %v", c)
	}
	fig := obj(list(q["figures"])[0])["key"].(string)
	if !strings.Contains(q["stem"].(string), "![A line](r2:"+fig+")") || obj(obj(c["images"])[fig])["url"] == nil || !strings.HasPrefix(fig, practice.OwnFigures) {
		t.Fatalf("the picture: %v", c)
	}
	if out := w.tap(set, q, body{"do": "ok"}); obj(out["checked"])["state"] != "ok" || obj(out["question"])["number"] != 5.0 || out["left"] != 2.0 {
		t.Fatalf("ok: %v", out)
	}
	five := w.questions(set)[4]
	if why(five) != "answers_differ" || obj(list(five["why"])[0])["text"] != "Two solutions gave different answers: A and D." && obj(list(five["why"])[0])["text"] != "Two solutions gave different answers: D and A." {
		t.Errorf("why: %v", five["why"])
	}
	if s := list(five["suggestions"]); len(s) != 2 {
		t.Errorf("suggestions: %v", s)
	}
	out := w.tap(set, five, body{"do": "answer", "answer": "d"})
	if x := obj(out["checked"]); x["answer"] != "D" || x["explanation"] != "Because of D." || obj(out["question"])["number"] != 6.0 {
		t.Fatalf("answer: %v", out)
	}
	six := w.questions(set)[5]
	if why(six) != "unreadable" || obj(list(six["why"])[0])["text"] != "The scan is dark here." || len(list(six["why"])) != 1 {
		t.Errorf("unread: %v", six["why"])
	}
	p := base + "/sets/" + set + "/questions/" + six["id"].(string)
	w.refused(422, CodeInvalid, "POST", p+"/check", w.teacher, body{"do": "ok"})
	w.refused(422, CodeInvalid, "POST", p+"/check", w.teacher, body{"do": "answer", "answer": "A"})
	w.refused(422, CodeInvalid, "POST", p+"/check", w.teacher, body{"do": "dance"})
	w.refused(404, "not_found", "POST", base+"/sets/"+set+"/questions/"+key(4)+"/check", w.teacher, body{"do": "ok"})
	if out = w.tap(set, six, body{"do": "leave_out"}); out["state"] != "ready" || out["question"] != nil || out["left"] != 0.0 {
		t.Fatalf("left out: %v", out)
	}
	if out = w.tap(set, six, body{"do": "undo"}); out["state"] != "check" || out["left"] != 1.0 {
		t.Fatalf("undone: %v", out)
	}
	// Written in by hand: checked by that.
	if x := w.do(200, "PATCH", p, w.teacher, body{"stem": "What is 3 + 3?", "choices": body{"A": "6", "B": "7"}}); obj(x["question"])["state"] != "to_check" {
		t.Fatalf("no answer yet: %v", x["question"])
	}
	x := w.do(200, "PATCH", p, w.teacher, body{"correct": "a"})
	if obj(x["question"])["state"] != "ok" || obj(x["set"])["state"] != "ready" || obj(x["question"])["edited"] != true {
		t.Fatalf("written in: %v", x)
	}

	// What students would get has no answers.
	pre := w.do(200, "GET", base+"/sets/"+set+"/preview", w.teacher, nil)
	qs := list(pre["questions"])
	if len(qs) != 6 || obj(qs[3])["answer_kind"] != "expression" || obj(qs[2])["answer_kind"] != "number" || obj(qs[0])["correct"] != nil || obj(qs[0])["own"] != true {
		t.Fatalf("preview: %v", pre)
	}
	// The questions asked for on the pages: each whole question and the figure.
	if n := len(w.reader.asked); n != 7 {
		t.Errorf("%d places asked for", n)
	}
	if n := value[int](w, `SELECT count(*) FROM homework_set_questions WHERE cut IS NULL`); n != 1 { // question 3 wasn't found
		t.Errorf("%d without a picture", n)
	}
}

func TestImportFails(t *testing.T) {
	w := newWorld(t)
	upload := func(n int) string {
		_, set := w.upload(w.teacher, n, madeUp(1000+n, 7))
		w.work()
		return set["id"].(string)
	}
	problem := func(set string) body {
		return obj(w.do(200, "GET", base+"/sets/"+set, w.teacher, nil)["problem"])
	}
	w.exec(`UPDATE homework_settings SET per_day = 50`)
	w.reader.outline = &examtests.Outline{}
	book := upload(1)
	if p := problem(book); p["code"] != "no_questions" || p["can_retry"] != false || p["what_to_do"] == "" {
		t.Errorf("a book: %v", p)
	}
	w.refused(409, CodeSetState, "POST", base+"/sets/"+book+"/retry", w.teacher, nil)
	w.refused(409, CodeSetNotReady, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": book, "group_ids": []int{100}})
	// The same file isn't held to the set that failed.
	if status, _ := w.upload(w.teacher, 11, madeUp(1001, 7)); status != 201 {
		t.Errorf("a failed file again: %d", status)
	}
	w.work()
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 2, Questions: 300}}}
	if p := problem(upload(2)); p["code"] != "too_many_questions" {
		t.Errorf("a book of exercises: %v", p)
	}
	w.reader.outline = nil
	w.tools.err = pdfpages.ErrBadPDF
	if p := problem(upload(3)); p["code"] != "unreadable" {
		t.Errorf("damaged: %v", p)
	}
	w.tools.err, w.tools.pages = nil, 41
	if p := problem(upload(4)); p["code"] != "too_many_pages" {
		t.Errorf("too long: %v", p)
	}
	w.tools.pages = 2

	// It stops while reading: told, and tried again from where it was.
	w.reader.fail = "read"
	set := upload(5)
	if p := problem(set); p["code"] != "stopped" || p["can_retry"] != true {
		t.Fatalf("stopped: %v", p)
	}
	if n := value[int](w, `SELECT count(*) FROM notifications WHERE title = 'Couldn''t read Ratios 2'`); n != 6 {
		t.Errorf("%d told", n)
	}
	if x := w.do(200, "POST", base+"/sets/"+set+"/retry", w.teacher, nil); x["state"] != "reading" || obj(x["progress"])["percent"] == nil {
		t.Fatalf("again: %v", x)
	}
	w.work()
	if x := w.do(200, "GET", base+"/sets/"+set, w.teacher, nil); x["state"] != "check" || x["questions"] != 6.0 {
		t.Fatalf("read: %v", x)
	}
	// Fewer than the PDF seems to have, but most of them.
	w.reader.outline = &examtests.Outline{Modules: []examtests.OutlineModule{{First: 1, Last: 2, Questions: 8}}}
	short := upload(6)
	if x := w.do(200, "GET", base+"/sets/"+short, w.teacher, nil); x["note"] == nil || !strings.Contains(x["note"].(string), "We read 6 questions; the PDF seems to have 8.") {
		t.Errorf("short: %v", x)
	}
	// A set deleted while it waits is nobody's work; its files go.
	_, gone := w.upload(w.teacher, 7, madeUp(1007, 7))
	w.do(204, "DELETE", base+"/sets/"+gone["id"].(string), w.teacher, nil)
	w.work()
	if left := w.store.under(setPrefix + gone["id"].(string)); len(left) != 0 {
		t.Errorf("left: %v", left)
	}
	if n := value[int](w, `SELECT count(*) FROM homework_imports`); n != 8 {
		t.Errorf("%d imports counted", n)
	}
}

func TestGiveAndResults(t *testing.T) {
	w := newWorld(t)
	set := w.imported()
	e := w.refused(409, CodeSetNotReady, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": set, "group_ids": []int{100}})
	if e["to_check"] != 3.0 {
		t.Errorf("to check: %v", e)
	}
	qs := w.questions(set)
	// Some of the questions, all of them checked, can be given.
	some := w.do(200, "POST", base+"/give", w.teacher, body{"key": key(2), "set_id": set, "group_ids": []int{101}, "question_ids": []any{qs[3]["id"], qs[0]["id"]}, "title": "Two of them"})
	if r := obj(list(some["results"])[0]); r["status"] != "given" {
		t.Fatalf("some: %v", some)
	}
	w.refused(422, CodeInvalid, "POST", base+"/give", w.teacher, body{"key": key(3), "set_id": set, "group_ids": []int{101}, "question_ids": []any{key(9)}})
	w.tap(set, qs[1], body{"do": "ok"})
	w.tap(set, qs[4], body{"do": "answer", "answer": "A"})
	w.tap(set, qs[5], body{"do": "leave_out"})

	home := w.do(200, "GET", base+"?set_id="+set+"&group_id=101", w.teacher, nil)
	groups := list(home["groups"])
	if len(groups) != 3 || obj(groups[0])["id"] != 101.0 || obj(groups[0])["had_set_at"] == nil || obj(groups[1])["id"] != 100.0 || obj(groups[1])["needs"] != true ||
		obj(groups[1])["had_set_at"] != nil || obj(obj(groups[1])["give"])["due_at"] != "2027-01-13T09:00:00Z" || obj(groups[1])["subject"] != "math" ||
		obj(obj(groups[2])["lesson"])["homework"] != "not_asked" || obj(groups[2])["needs"] != false {
		t.Fatalf("groups: %v", groups)
	}
	if s := list(home["sets"]); len(s) != 1 || obj(s[0])["state"] != "ready" {
		t.Errorf("sets: %v", s)
	}

	// Three groups at once, one of them not theirs; the same tap twice.
	give := body{"key": key(4), "set_id": set, "group_ids": []int{100, 101, 102}}
	var wg sync.WaitGroup
	got := make([]body, 3)
	for i := range got {
		wg.Go(func() { _, got[i] = w.raw("POST", base+"/give", w.teacher, give) })
	}
	wg.Wait()
	var ids []string
	for _, g := range got {
		r := list(g["results"])
		if len(r) != 3 || obj(r[0])["status"] != "given" || obj(r[0])["due_at"] != "2027-01-13T09:00:00Z" || obj(r[1])["had_before_at"] == nil || obj(r[2])["code"] != "forbidden" {
			t.Fatalf("given: %v", g)
		}
		ids = append(ids, obj(r[0])["assignment_id"].(string))
	}
	if ids[0] != ids[1] || ids[0] != ids[2] || value[int](w, `SELECT count(*) FROM assignments`) != 3 {
		t.Fatalf("given twice: %v", ids)
	}
	if n := value[int](w, `SELECT count(*) FROM notifications WHERE person_kind = 'student' AND title = 'New homework: Ratios 2'`); n != 3 {
		t.Errorf("%d students told", n)
	}
	id := ids[0]
	a := w.do(200, "GET", "/v1/teacher/assignments/"+id, w.teacher, nil)
	if a["set_id"] != set || len(list(a["items"])) != 5 || a["title"] != "Ratios 2" || obj(list(a["items"])[0])["own"] != true {
		t.Fatalf("the assignment: %v", a)
	}
	w.refused(409, CodeSetUsed, "DELETE", base+"/sets/"+set, w.teacher, nil)

	// Two students take it as any homework. x^2 - 9 is marked as maths.
	take := func(token, four, five string) body {
		as := w.do(200, "POST", "/v1/me/assignments/"+id+"/start", token, nil)
		q := list(as["questions"])
		if len(q) != 5 || obj(q[1])["stem"] == "" || obj(q[0])["correct"] != nil || obj(q[3])["answer_kind"] != "expression" || len(obj(as["images"])) != 1 {
			t.Fatalf("started: %v", as)
		}
		answers := body{obj(q[0])["id"].(string): "B", obj(q[1])["id"].(string): "C", obj(q[2])["id"].(string): "0,5", obj(q[3])["id"].(string): four, obj(q[4])["id"].(string): five}
		return w.do(200, "POST", "/v1/me/assessments/"+as["id"].(string)+"/submit", token, body{"answers": answers})
	}
	one := take(w.s1, "(x+3)(x-3)", "D")
	if r := obj(one["result"]); r["correct"] != 4.0 || r["percent"] != 80.0 || obj(list(r["items"])[3])["correct"] != true || obj(list(r["items"])[2])["correct"] != true {
		t.Fatalf("one: %v", r)
	}
	// The marker is down: the answers are kept, and handed in again later.
	w.down = true
	as := w.do(200, "POST", "/v1/me/assignments/"+id+"/start", w.s2, nil)
	four := obj(list(as["questions"])[3])["id"].(string)
	w.refused(503, "marker_unavailable", "POST", "/v1/me/assessments/"+as["id"].(string)+"/submit", w.s2, body{"answers": body{four: "(x-3)(x+3)"}})
	if x := w.do(200, "GET", "/v1/me/assessments/"+as["id"].(string), w.s2, nil); x["finished_at"] != nil || obj(x["answers"])[four] != "(x-3)(x+3)" {
		t.Fatalf("kept: %v", x)
	}
	w.down = false
	two := take(w.s2, "x + 9", "A")
	if r := obj(two["result"]); r["correct"] != 4.0 {
		t.Fatalf("two: %v", r)
	}
	res := w.do(200, "GET", "/v1/teacher/assignments/"+id+"/results", w.teacher, nil)
	five := obj(list(res["questions"])[4])
	if five["correct"] != 1.0 || obj(list(res["questions"])[3])["correct"] != 1.0 || obj(obj(res["assignment"])["summary"])["average_percent"] != 80.0 {
		t.Fatalf("results: %v", res)
	}

	// The answer was D after all: what was handed in is marked again.
	out := w.tap(set, qs[4], body{"do": "answer", "answer": "D"})
	if out["marked_again"] != 2.0 {
		t.Fatalf("marked again: %v", out)
	}
	res = w.do(200, "GET", "/v1/teacher/assignments/"+id+"/results", w.teacher, nil)
	percents := map[any]any{}
	for _, s := range list(res["students"]) {
		percents[obj(s)["client_id"]] = obj(s)["percent"]
	}
	if percents[1.0] != 100.0 || percents[2.0] != 60.0 {
		t.Fatalf("percents: %v", percents)
	}
	if x := w.do(200, "GET", "/v1/me/assessments/"+one["id"].(string), w.s1, nil); obj(x["result"])["percent"] != 100.0 || obj(list(obj(x["result"])["items"])[4])["correct_answer"] != "D" {
		t.Fatalf("the student sees: %v", x["result"])
	}
	// Left out later, a question stays in the homework already given.
	w.tap(set, qs[0], body{"do": "leave_out"})
	if a = w.do(200, "GET", "/v1/teacher/assignments/"+id, w.teacher, nil); len(list(a["items"])) != 5 {
		t.Errorf("the homework lost a question: %v", a["items"])
	}

	// The list has the last used first: this older set, given since.
	w.exec(`INSERT INTO homework_sets (teacher_id, title, subject, state, file_sha, created_at) VALUES (10, 'Newer', 'math', 'read', '', now() - interval '1 minute')`)
	w.exec(`UPDATE homework_sets SET created_at = now() - interval '1 day' WHERE id = $1`, set)
	if l := list(w.do(200, "GET", base+"/sets", w.teacher, nil)["sets"]); len(l) != 2 || obj(l[0])["id"] != set {
		t.Errorf("last used first: %v", l)
	}

	// "The same as last time": from the assignment, without what is left out.
	last := obj(obj(list(w.do(200, "GET", base+"?group_id=100", w.teacher, nil)["groups"])[0])["last_given"])
	if last["assignment_id"] != id || last["set_id"] != set {
		t.Fatalf("last given: %v", last)
	}
	again := obj(list(w.do(200, "POST", base+"/give", w.teacher, body{"key": key(6), "assignment_id": id, "group_ids": []int{100}})["results"])[0])
	if again["status"] != "given" || again["had_before_at"] == nil {
		t.Fatalf("again: %v", again)
	}
	if n := value[int](w, `SELECT cardinality(question_ids) FROM assignments WHERE id = $1`, again["assignment_id"]); n != 4 {
		t.Errorf("%d questions again", n)
	}
	// A colleague of the same group sees the homework, but the set isn't theirs to give.
	w.do(200, "GET", "/v1/teacher/assignments/"+id, w.other, nil)
	w.refused(403, "forbidden", "POST", base+"/give", w.other, body{"key": key(7), "assignment_id": id, "group_ids": []int{102}})
	w.refused(404, "not_found", "POST", base+"/give", w.other, body{"key": key(7), "set_id": set, "group_ids": []int{102}})

	// Dates: a deadline before it opens is refused for that group alone.
	r := list(w.do(200, "POST", base+"/give", w.teacher, body{"key": key(8), "set_id": set, "groups": []body{
		{"id": 100, "due_at": "2020-01-01T00:00:00Z"}, {"id": 101, "opens_at": "2027-01-14T00:00:00Z"}}})["results"])
	if obj(r[0])["code"] != "invalid_assignment" || obj(r[1])["due_at"] != "2027-01-18T09:00:00Z" {
		t.Errorf("dates: %v", r)
	}
}

// A teacher's questions never turn up where the bank's do.
func TestApartFromTheBank(t *testing.T) {
	w := newWorld(t)
	set := w.ready()
	w.do(200, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": set, "group_ids": []int{100}})
	id := w.questions(set)[0]["id"].(string)
	as := value[string](w, `SELECT id::text FROM assignments`)
	started := w.do(200, "POST", "/v1/me/assignments/"+as+"/start", w.s1, nil)
	w.do(200, "POST", "/v1/me/assessments/"+started["id"].(string)+"/submit", w.s1, body{"answers": body{id: "B"}})

	for _, table := range []string{"questions", "question_answers", "question_versions"} {
		if n := value[int](w, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%d rows in %s", n, table)
		}
	}
	if l := w.do(200, "GET", "/v1/teacher/questions?subject=math", w.teacher, nil); l["total"] != 0.0 {
		t.Errorf("the bank lists it: %v", l)
	}
	w.refused(422, "invalid_assignment", "POST", "/v1/teacher/assignments/draw", w.other, body{"subject": "math", "question_ids": []string{id}})
	w.refused(422, "invalid_assignment", "POST", "/v1/teacher/assignments", w.other, body{"group_id": 102, "kind": "homework", "subject": "math",
		"due_at": time.Now().Add(48 * time.Hour), "question_ids": []string{id}})
	w.refused(409, "no_questions", "POST", "/v1/teacher/assignments/draw", w.teacher, body{"subject": "math", "skills": []string{"Linear functions"}, "mix": body{"easy": 1}})
	w.do(404, "PUT", "/v1/me/practice/saved/"+id, w.s1, nil)
	if status, out := w.raw("POST", "/v1/me/practice/sets", w.s1, body{"subject": "math", "mode": "own_pace", "question_ids": []string{id}}); status < 400 {
		t.Errorf("a practice set of it: %v", out)
	}
	// The bank's own reading of an id doesn't know it either.
	if qs, err := practice.NewService(w.pool, nil).WithOwn(Bank{S: w.svc}).BankQuestions(t.Context(), []string{id}); err != nil || len(qs) != 0 {
		t.Errorf("BankQuestions: %v %v", qs, err)
	}
}

func TestEditing(t *testing.T) {
	w := newWorld(t)
	set := w.imported()
	two := w.questions(set)[1]
	p := base + "/sets/" + set + "/questions/" + two["id"].(string)
	fig := obj(list(two["figures"])[0])["key"].(string)
	for name, in := range map[string]body{
		"no text": {"stem": " "}, "open maths": {"stem": `\(x`}, "a gap": {"choices": body{"A": "1", "C": "2"}}, "a fifth": {"choices": body{"A": "1", "B": "2", "E": "2"}},
		"not a choice": {"correct": "E"}, "a stranger's picture": {"figures": []body{{"key": "homework-sets/x/fig.png"}}}, "a script": {"stem": "<script>x</script>"},
		"level": {"difficulty": "awful"}, "type": {"type": "essay"}, "a picture by address": {"stem": "![x](r2:homework-sets/other.png)"},
	} {
		if status, out := w.raw("PATCH", p, w.teacher, in); status != 422 {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}
	x := obj(w.do(200, "PATCH", p, w.teacher, body{"stem": "Look.\n\n![A line](r2:" + fig + ")\n\nSlope?", "explanation": "Rise over run."})["question"])
	if x["stem"] != "Look.\n\n![A line](r2:"+fig+")\n\nSlope?" || x["state"] != "ok" || x["correct"] != "C" {
		t.Fatalf("changed: %v", x)
	}
	if s := value[string](w, `SELECT stem FROM homework_set_questions WHERE id = $1`, two["id"]); !strings.Contains(s, "(fig:line)") {
		t.Errorf("kept as %q", s)
	}

	// Its picture: another one, one cut out of the page, none.
	var photo bytes.Buffer
	_ = png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 2000, 1000)))
	y := w.do(200, "PUT", p+"/figures?key="+fig, w.teacher, photo.Bytes())
	next := obj(list(obj(y["question"])["figures"])[0])["key"].(string)
	if img := obj(obj(y["images"])[next]); next == fig || img["width"] != 1400.0 || img["height"] != 700.0 || !strings.Contains(obj(y["question"])["stem"].(string), next) {
		t.Fatalf("another picture: %v", y)
	}
	w.refused(404, "not_found", "PUT", p+"/figures?key="+fig, w.teacher, photo.Bytes())
	w.refused(422, CodeInvalid, "PUT", p+"/figures?key="+next, w.teacher, []byte("GIF89a"))
	if status, _ := w.raw("PUT", p+"/figures", w.teacher, bytes.Repeat([]byte{1}, MaxPicture+1)); status != 413 {
		t.Errorf("a huge picture: %d", status)
	}
	y = w.do(200, "POST", p+"/figures/crop", w.teacher, body{"key": next, "page": 1, "x0": 0.1, "y0": 0.1, "x1": 0.6, "y1": 0.3})
	cut := obj(list(obj(y["question"])["figures"])[0])["key"].(string)
	if img := obj(obj(y["images"])[cut]); img["width"] != 550.0 {
		t.Fatalf("cut out: %v", y["images"])
	}
	w.refused(422, CodeInvalid, "POST", p+"/figures/crop", w.teacher, body{"page": 1, "x0": 0.6, "y0": 0.1, "x1": 0.6, "y1": 0.3})
	w.refused(404, "not_found", "POST", p+"/figures/crop", w.teacher, body{"page": 9, "x0": 0, "y0": 0, "x1": 1, "y1": 1})
	y = w.do(200, "PATCH", p, w.teacher, body{"figures": []body{}})
	if s := obj(y["question"])["stem"]; s != "Look.\n\n\n\nSlope?" || len(list(obj(y["question"])["figures"])) != 0 {
		t.Fatalf("no picture: %q", s)
	}
	y = w.do(200, "PUT", p+"/figures", w.teacher, photo.Bytes())
	if !strings.Contains(obj(y["question"])["stem"].(string), "![Picture](r2:homework-sets/") {
		t.Fatalf("a new picture: %v", y)
	}

	// A question more, put after the first.
	add := w.do(201, "POST", base+"/sets/"+set+"/questions", w.teacher, body{"after": 1, "stem": "2; -2?", "accepted": []string{"2; -2", ""}})
	if q := obj(add["question"]); q["number"] != 2.0 || q["state"] != "ok" || q["answer_kind"] != "list" {
		t.Fatalf("added: %v", q)
	}
	if qs := w.questions(set); len(qs) != 7 || qs[2]["id"] != two["id"] {
		t.Fatalf("order: %v", qs)
	}
	if q := obj(w.do(201, "POST", base+"/sets/"+set+"/questions", w.teacher, body{"stem": "Later?"})["question"]); q["number"] != 8.0 || q["state"] != "to_check" ||
		obj(list(q["why"])[0])["code"] != "no_answer" {
		t.Fatalf("no answer yet: %v", q)
	}
	w.refused(422, CodeInvalid, "POST", base+"/sets/"+set+"/questions", w.teacher, body{"stem": ""})

	// The list: a name, a search, the archive.
	w.do(200, "PATCH", base+"/sets/"+set, w.teacher, body{"title": "100% ratios"})
	w.refused(422, CodeInvalid, "PATCH", base+"/sets/"+set, w.teacher, body{"title": ""})
	for q, n := range map[string]float64{"100%25": 1, "RATIOS": 1, "_": 0, "%25": 1, "x": 0} {
		if l := w.do(200, "GET", base+"/sets?q="+q, w.teacher, nil); l["total"] != n {
			t.Errorf("search %q: %v", q, l["total"])
		}
	}
	w.do(200, "PATCH", base+"/sets/"+set, w.teacher, body{"archived": true})
	if l := w.do(200, "GET", base+"/sets", w.teacher, nil); l["total"] != 0.0 {
		t.Errorf("archived: %v", l)
	}
	if l := w.do(200, "GET", base+"/sets?archived=true&limit=1&offset=0", w.teacher, nil); len(list(l["sets"])) != 1 {
		t.Errorf("the archive: %v", l)
	}
	// Deleted with every file it ever had.
	w.do(204, "DELETE", base+"/sets/"+set, w.teacher, nil)
	if left := w.store.under(setPrefix); len(left) != 0 {
		t.Errorf("left in the bucket: %v", left)
	}
}

func TestAnswers(t *testing.T) {
	for a, want := range map[string]string{
		"12": "number", "-0.5": "number", "0,5": "number", "3/4": "number", "x = 5": "number", "1 000": "number", "2 1/3": "number", "|x|": "expression",
		"x^2 - 9": "expression", "2sqrt(3)": "expression", "2√3": "expression", "5a": "expression", "x": "expression", "3pi": "expression", "a = 2b": "equation",
		"y = 2x + 3": "equation", "2; -3": "list", "x = 2; x = -3": "list", "no solution": "text", "Paris": "text", "x > 3": "text", "went": "text",
		"yes; no": "text", "25%": "text", "10:30": "text", "well-known": "text", "log_2(8)": "text",
	} {
		if got := kindOf([]string{a}); got != want {
			t.Errorf("%q is %s, want %s", a, got, want)
		}
	}
	if got := kindOf([]string{"0.5", "sqrt(2)/2"}); got != "expression" {
		t.Errorf("mixed: %s", got)
	}
	down := false
	s := &Service{marker: fakeMarker(t, &down)}
	grade := func(accepted []string, given string) (bool, error) {
		return s.Grade(t.Context(), practice.PackageQuestion{Type: "grid_in", Accepted: accepted, Own: true}, given)
	}
	for _, c := range []struct {
		accepted, given string
		want            bool
	}{
		{"0.5", "0,5", true}, {"1/2", ".5", true}, {"5", "x = 5", true}, {"x=5", "5", true}, {"-3", "−3", true}, {"3", "4", false},
		{"x^2 - 9", "x^2-9", true}, {"x^2-9", "(x+3)(x-3)", true}, {"x^2-9", "x^2+9", false}, {"y = 2x + 3", "2x - y + 3 = 0", true}, {"y = 2x+3", "y = 3x", false},
		{"2; -3", "-3; 2", true}, {"2; -3", "x = 2, x = -3", true}, {"2; -3", "2 or -3", true}, {"2; -3", "2", false}, {"2; 2", "2; 3", false}, {"2; -3", "2; -3; 4", false},
		{"Paris", " paris. ", true}, {"the sun", "Sun", true}, {"went", "gone", false}, {"x > 3", "x>3", true}, {"no solution", "No solution", true},
		{"2 1/3", "7/3", true}, {"2 1/3", "21/3", false}, {"21/3", "2 1/3", false}, {"-1 1/2", "-1.5", true}, {"12500", "12 500", true}, {"12", "1 2", false},
		{"log(8)", "log (8)", true}, {"x^2-9", "", false}, {"x^2-9", "I don't know", false},
	} {
		if got, err := grade([]string{c.accepted}, c.given); err != nil || got != c.want {
			t.Errorf("%q for %q: %v %v", c.given, c.accepted, got, err)
		}
	}
	down = true
	if _, err := grade([]string{"x^2-9"}, "(x+3)(x-3)"); !errors.Is(err, practice.ErrMarkerUnavailable) {
		t.Errorf("the marker is down: %v", err)
	}
	if right, err := grade([]string{"x^2-9"}, "x^2 - 9"); err != nil || !right {
		t.Errorf("no marker needed: %v %v", right, err)
	}
	s.marker = nil // none on the server
	if right, err := grade([]string{"x^2-9"}, "(x+3)(x-3)"); err != nil || right {
		t.Errorf("no marker: %v %v", right, err)
	}
}
