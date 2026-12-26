package ownhomework

import (
	"strings"
	"sync"
	"testing"
	"time"
)

// given gives a set to group 100 and says the assignment's id.
func (w *world) given(set string, n int) string {
	w.t.Helper()
	r := obj(list(w.do(200, "POST", base+"/give", w.teacher, body{"key": key(n), "set_id": set, "group_ids": []int{100}})["results"])[0])
	if r["status"] != "given" {
		w.t.Fatalf("give: %v", r)
	}
	return r["assignment_id"].(string)
}

func (w *world) start(token, assignment string) string {
	w.t.Helper()
	return w.do(200, "POST", "/v1/me/assignments/"+assignment+"/start", token, nil)["id"].(string)
}

// item is a question's line in a student's result.
func item(work body, question string) body {
	for _, i := range list(obj(work["result"])["items"]) {
		if obj(i)["question_id"] == question {
			return obj(i)
		}
	}
	return nil
}

// The question typed back is equal to the answer, but isn't one: the student
// is told so, kindly. When the teacher takes it all the same, it is right.
func TestNotWorkedOut(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set := w.ready()
	four := w.questions(set)[3]
	id := four["id"].(string)
	if c := obj(four["counts"]); !strings.Contains(c["note"].(string), "with the brackets opened") || list(c["examples"])[0] != "x^2 - 9" {
		t.Errorf("the teacher isn't told: %v", c)
	}
	work := w.start(w.s1, w.given(set, 1))
	done := w.do(200, "POST", "/v1/me/assessments/"+work+"/submit", w.s1, body{"answers": body{id: "(x+3)(x-3)"}})
	if i := item(done, id); i["correct"] != false || i["note"] != "Your answer has the right value, but it isn't finished. Open all the brackets." {
		t.Fatalf("typed back: %v", i)
	}
	out := w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, body{"accepted": []string{"x^2 - 9", "(x+3)(x-3)"}})
	if out["marked_again"] != 1.0 {
		t.Errorf("marked again: %v", out["marked_again"])
	}
	if i := item(w.do(200, "GET", "/v1/me/assessments/"+work, w.s1, nil), id); i["correct"] != true || i["note"] != nil {
		t.Errorf("taken after all: %v", i)
	}
}

// A correction saved while somebody hands in: the work is marked by the new
// answer, whichever comes first.
func TestCorrectedWhileHandedIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set := w.ready()
	id := w.questions(set)[2]["id"].(string)
	work := w.start(w.s1, w.given(set, 1))
	submit := func(token, work string) body {
		return w.do(200, "POST", "/v1/me/assessments/"+work+"/submit", token, body{"answers": body{id: "7"}})
	}

	// The correction is written, but not saved yet, when the work comes in.
	tx, err := w.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `UPDATE homework_set_questions SET accepted = '{7}', version = version + 1 WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan body, 1)
	go func() { done <- submit(w.s1, work) }()
	select {
	case r := <-done:
		_ = tx.Rollback(t.Context())
		t.Fatalf("handed in without waiting for the correction: %v", item(r, id))
	case <-time.After(400 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if i := item(<-done, id); i["correct"] != true || i["correct_answer"] != "7" {
		t.Fatalf("marked by the old answer: %v", i)
	}

	// And at the same moment, again and again.
	for n := range 12 {
		w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, body{"accepted": []string{"1/2"}})
		as := w.given(set, 10+n)
		one, two := w.start(w.s1, as), w.start(w.s2, as)
		var wg sync.WaitGroup
		wg.Go(func() { submit(w.s1, one) })
		wg.Go(func() { submit(w.s2, two) })
		wg.Go(func() {
			time.Sleep(time.Duration(n) * time.Millisecond)
			w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, body{"accepted": []string{"7"}})
		})
		wg.Wait()
		for token, work := range map[string]string{w.s1: one, w.s2: two} {
			if i := item(w.do(200, "GET", "/v1/me/assessments/"+work, token, nil), id); i["correct"] != true {
				t.Fatalf("round %d: a mark by the old answer stays: %v", n, i)
			}
		}
	}
}

// An answer students are marked by can't be taken away from a question they
// already have.
func TestGivenKeepsAnAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set := w.ready()
	id := w.questions(set)[2]["id"].(string)
	path := base + "/sets/" + set + "/questions/" + id
	w.do(200, "PATCH", path, w.teacher, body{"accepted": []string{}})
	w.do(200, "PATCH", path, w.teacher, body{"accepted": []string{"1/2"}})
	w.given(set, 1)
	e := w.refused(422, CodeInvalid, "PATCH", path, w.teacher, body{"accepted": []string{}})
	if !strings.Contains(e["message"].(string), "Students already have this question") {
		t.Errorf("told: %v", e)
	}
	w.do(200, "PATCH", path, w.teacher, body{"accepted": []string{"0.5"}})
}
