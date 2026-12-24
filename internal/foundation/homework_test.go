package foundation

import (
	"context"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// fakeMako stands in for Mako on homework mistakes.
type fakeMako struct {
	off   bool
	calls atomic.Int32
	last  ExplainRequest
}

func (f *fakeMako) On() bool { return !f.off }

func (f *fakeMako) Explain(_ context.Context, r ExplainRequest) (Explanation, error) {
	f.calls.Add(1)
	f.last = r
	return Explanation{Text: "Add the two numbers: 4 + 4 = 8."}, nil
}

const hwPath = "/v1/me/foundation/lessons/l-1/homework"

// mistakeOf is the homework's mistake for an item.
func mistakeIn(r reply, item string) map[string]any {
	ms, _ := r.body["mistakes"].([]any)
	for _, x := range ms {
		if m := x.(map[string]any); m["item"] == item {
			return m
		}
	}
	return nil
}

// answerSimilar answers a similar problem: right, or wrong twice.
func (e *env) answerSimilar(token string, r reply, right bool) {
	e.t.Helper()
	a := r.body["attempt"].(map[string]any)
	item := a["items"].([]any)[0].(map[string]any)["item"].(map[string]any)["id"].(string)
	answer := "1"
	if right {
		answer = rightOf(item)
	}
	for range 2 {
		c := e.do(http.MethodPost, "/v1/me/foundation/attempts/"+a["id"].(string)+"/items/"+item+"/check", token, `{"parts":["`+answer+`"]}`)
		if c.status != http.StatusOK {
			e.t.Fatalf("check a similar problem: %d %s", c.status, c.raw)
		}
		if right {
			return
		}
	}
}

func rightOf(id string) string { return right(id) }

func similarItem(r reply) string {
	return r.body["attempt"].(map[string]any)["items"].([]any)[0].(map[string]any)["item"].(map[string]any)["id"].(string)
}

// The homework rule (spec 43.1): a mistake is revised (solution, Mako) and
// three similar problems are right, of the same set and difficulty, unseen,
// never named elsewhere; when they run out the wrong ones come again, then
// the mistake counts as done.
func TestHomeworkRule(t *testing.T) {
	p := fixture()
	hard := poolItem(p, 110) // lesson 1's set, but harder: never similar
	it := p.Items[hard]
	it.Difficulty = "hard"
	p.Items[hard] = it
	poolItem(p, 111) // a third easy one in the pool
	e, one := smallEnv(t, p)
	mako := &fakeMako{}
	e.svc.WithExplainer(mako)
	const get, post = http.MethodGet, http.MethodPost

	// Before any homework: nothing to revise, not done.
	r := e.do(get, hwPath, one, "")
	if pr := r.body["progress"].(map[string]any); r.status != http.StatusOK || pr["total"] != 1.0 || pr["done_in_app"] != false ||
		pr["mako_required"] != true || len(r.body["mistakes"].([]any)) != 0 {
		t.Fatalf("homework before: %d %s", r.status, r.raw)
	}
	// The core homework (B1-01-0004 = 8) wrong twice: a mistake.
	hw := e.start(one, KindHomeworkCore)
	for range 2 {
		e.do(post, "/v1/me/foundation/attempts/"+hw.body["id"].(string)+"/items/B1-01-0004/check", one, `{"parts":["9"]}`)
	}
	r = e.do(get, hwPath, one, "")
	m := mistakeIn(r, "B1-01-0004")
	if m == nil || m["revised"] != false || m["similar_right"] != 0.0 || m["similar_needed"] != 3.0 || !slices.Equal(strs(m["parts"]), []string{"9"}) {
		t.Fatalf("the mistake: %s", r.raw)
	}
	if pr := r.body["progress"].(map[string]any); pr["final"] != 1.0 || pr["mistakes"] != 1.0 || pr["done_in_app"] != false {
		t.Errorf("progress with a mistake: %v", pr)
	}
	if ans := r.body["items"].(map[string]any)["B1-01-0004"].(map[string]any)["answer"]; ans != `\(8\)` {
		t.Errorf("the mistake's answer: %v", ans)
	}
	// Not a mistake: 404; a similar problem can't start as a plain attempt.
	if r := e.do(post, hwPath+"/mistakes/B1-01-0005/solution", one, ""); r.status != http.StatusNotFound {
		t.Errorf("a solution of no mistake: %d", r.status)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"homework_similar","place":"l-1/B1-01-0004"}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a similar problem as an attempt: %d %s", r.status, r.raw)
	}

	// The solution: the exercise with its answer, the lesson's worked example
	// and "your turn" of its set (with the hint).
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/solution", one, "")
	worked, _ := r.body["worked"].([]any)
	if r.status != http.StatusOK || len(worked) != 2 || r.body["mistake"].(map[string]any)["solution_opened"] != true {
		t.Fatalf("the solution: %d %s", r.status, r.raw)
	}
	if w := worked[1].(map[string]any); w["kind"] != "try" || w["hint"] != "Count." {
		t.Errorf("the worked try: %v", w)
	}
	// Mako: grounded on the exercise, its answer, what was typed, the lesson.
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/mako", one, "")
	if r.status != http.StatusOK || r.body["explanation"] == "" || r.body["mistake"].(map[string]any)["revised"] != true {
		t.Fatalf("Mako: %d %s", r.status, r.raw)
	}
	if mako.last.Answer != `\(8\)` || mako.last.Grounding == "" || !slices.Equal(mako.last.Typed, []string{"9"}) || mako.last.Set != "Add." {
		t.Errorf("what Mako was told: %+v", mako.last)
	}

	// Similar problems: easy ones of the set from the free pool, never the
	// hard one, never a named exercise.
	pool := []string{"B1-01-0101", "B1-01-0102", "B1-01-0111"}
	var got []string
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, "")
	if r.status != http.StatusOK || r.body["attempt"] == nil {
		t.Fatalf("a similar problem: %d %s", r.status, r.raw)
	}
	first := similarItem(r)
	if again := e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, ""); similarItem(again) != first {
		t.Errorf("the open similar problem isn't given again: %s", again.raw)
	}
	e.answerSimilar(one, r, true)
	got = append(got, first)
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, "")
	second := similarItem(r)
	e.answerSimilar(one, r, false) // wrong twice
	got = append(got, second)
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, "")
	third := similarItem(r)
	e.answerSimilar(one, r, true)
	got = append(got, third)
	slices.Sort(got)
	if !slices.Equal(got, pool) {
		t.Errorf("the similar problems: %v, want %v", got, pool)
	}
	r = e.do(get, hwPath, one, "")
	if m := mistakeIn(r, "B1-01-0004"); m["similar_right"] != 2.0 || m["similar_tried"] != 3.0 || m["done"] != false {
		t.Errorf("two right of three: %v", m)
	}
	// The pool is used up: the one answered wrong comes again.
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, "")
	if similarItem(r) != second {
		t.Fatalf("offered again: %s, want %s", similarItem(r), second)
	}
	e.answerSimilar(one, r, true)
	r = e.do(get, hwPath, one, "")
	if pr := r.body["progress"].(map[string]any); pr["done_in_app"] != true || pr["similar_done"] != 1.0 || pr["revised"] != 1.0 {
		t.Errorf("done in the app: %s", r.raw)
	}
	if r := e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, ""); r.status != http.StatusConflict || r.body["error"].(map[string]any)["code"] != CodeSimilarDone {
		t.Errorf("a fourth similar problem: %d %s", r.status, r.raw)
	}
	// The map carries it too.
	if hp := lesson1(e, one)["progress"].(map[string]any)["homework"].(map[string]any); hp["done_in_app"] != true {
		t.Errorf("the map's homework: %v", hp)
	}
	// What the check sees: the lesson the group started, the student's homework.
	ch, err := e.svc.GroupHomework(e.ctx, 100, nil, time.Now().Add(time.Minute), []int32{1})
	if err != nil || ch == nil || len(ch.Lessons) != 1 || ch.Lessons[0].ID != "l-1" || !ch.Students[1][0].Homework.DoneInApp {
		t.Fatalf("the group's homework: %+v %v", ch, err)
	}
}

// With no similar problem left at all (no pool, nothing answered wrong) the
// mistake counts as done once revised; without Mako, the solution is the
// revision.
func TestHomeworkExhausted(t *testing.T) {
	p := fixture()
	p.Lessons[0].Practice.HomeworkExtra = []string{"B1-01-0101", "B1-01-0102", "B1-01-0103"} // the whole pool named
	e, one := smallEnv(t, p)
	const get, post = http.MethodGet, http.MethodPost
	hw := e.start(one, KindHomeworkCore)
	for range 2 {
		e.do(post, "/v1/me/foundation/attempts/"+hw.body["id"].(string)+"/items/B1-01-0004/check", one, `{"parts":["9"]}`)
	}
	if r := e.do(post, hwPath+"/mistakes/B1-01-0004/mako", one, ""); r.status != http.StatusServiceUnavailable {
		t.Errorf("Mako without Mako: %d %s", r.status, r.raw)
	}
	r := e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, "")
	m := r.body["mistake"].(map[string]any)
	if r.status != http.StatusOK || r.body["attempt"] != nil || m["exhausted"] != true || m["done"] != false {
		t.Fatalf("nothing similar: %d %s", r.status, r.raw)
	}
	e.do(post, hwPath+"/mistakes/B1-01-0004/solution", one, "")
	r = e.do(get, hwPath, one, "")
	if pr := r.body["progress"].(map[string]any); pr["done_in_app"] != true || pr["mako_required"] != false {
		t.Errorf("exhausted and revised: %s", r.raw)
	}
}
