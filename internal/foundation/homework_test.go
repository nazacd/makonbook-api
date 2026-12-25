package foundation

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/permissions"
)

// fakeMako stands in for Mako on homework mistakes.
type fakeMako struct {
	off   bool
	err   error
	next  *time.Time
	calls atomic.Int32
	last  ExplainRequest
}

func (f *fakeMako) On() bool { return !f.off }

func (f *fakeMako) NextAt(context.Context, int32) (*time.Time, error) { return f.next, nil }

func (f *fakeMako) Explain(_ context.Context, r ExplainRequest) (Explanation, error) {
	f.calls.Add(1)
	f.last = r
	if f.err != nil {
		return Explanation{}, f.err
	}
	return Explanation{Text: "Add the two numbers: 4 + 4 = 8."}, nil
}

const hwPath = "/v1/me/foundation/lessons/l-1/homework"

// mistakeIn is the homework's mistake B1-01-0004.
func mistakeIn(r reply) map[string]any {
	ms, _ := r.body["mistakes"].([]any)
	for _, x := range ms {
		if m := x.(map[string]any); m["item"] == "B1-01-0004" {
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
// three similar problems are right, of the same set, unseen,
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
	m := mistakeIn(r)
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
	if w := worked[0].(map[string]any); w["kind"] != "example" || fmt.Sprint(w["solution"]) != `[map[do:Add the numbers. math:\(2\) why:One and one.]]` {
		t.Errorf("the worked example: %v", w)
	}
	if w := worked[1].(map[string]any); w["kind"] != "try" || w["hint"] != "Count." {
		t.Errorf("the worked try: %v", w)
	}
	// Mako: grounded on the exercise, its answer, what was typed, the lesson.
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/mako", one, "")
	if r.status != http.StatusOK || r.body["explanation"] == "" || r.body["mistake"].(map[string]any)["revised"] != true {
		t.Fatalf("Mako: %d %s", r.status, r.raw)
	}
	if mako.last.Answer != `\(8\)` || !strings.Contains(mako.last.Grounding, "One and one.") || !slices.Equal(mako.last.Typed, []string{"9"}) || mako.last.Set != "Add." {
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
	if m := mistakeIn(r); m["similar_right"] != 2.0 || m["similar_tried"] != 3.0 || m["done"] != false {
		t.Errorf("two right of three: %v", m)
	}
	// The pool is used up: the one answered wrong comes again.
	r = e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, "")
	if similarItem(r) != second {
		t.Fatalf("offered again: %s, want %s", similarItem(r), second)
	}
	e.answerSimilar(one, r, true)
	r = e.do(get, hwPath, one, "")
	if pr := r.body["progress"].(map[string]any); pr["done_in_app"] != true || pr["similar_done"] != 1.0 || pr["revised"] != 1.0 || pr["done"] != 1.0 {
		t.Errorf("done in the app: %s", r.raw)
	}
	if r := e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, ""); r.status != http.StatusConflict || r.body["error"].(map[string]any)["code"] != CodeSimilarDone {
		t.Errorf("a fourth similar problem: %d %s", r.status, r.raw)
	}
	// The map carries it too.
	if hp := lesson1(e, one)["progress"].(map[string]any)["homework"].(map[string]any); hp["done_in_app"] != true {
		t.Errorf("the map's homework: %v", hp)
	}
	e.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (100, '` + e.svc.today().Format(time.DateOnly) + `', 90, '{}') ON CONFLICT DO NOTHING`)
	// What the check sees: the lesson the group started, the student's homework.
	ch, err := e.svc.GroupHomework(e.ctx, 100, nil, e.svc.today().AddDate(0, 0, 1), []CheckStudent{{ID: 1}})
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

// wrongCore starts the core homework (B1-01-0004 = 8) and gets it wrong twice.
func (e *env) wrongCore(token string) {
	e.t.Helper()
	hw := e.start(token, KindHomeworkCore)
	for range 2 {
		if c := e.do(http.MethodPost, "/v1/me/foundation/attempts/"+hw.body["id"].(string)+"/items/B1-01-0004/check", token, `{"parts":["9"]}`); c.status != http.StatusOK {
			e.t.Fatalf("a wrong answer: %d %s", c.status, c.raw)
		}
	}
}

// Mako out of reach, or the school's day used up, never blocks a homework:
// asking counts, and the solution is the revision (review M5). The student's
// own limit doesn't count, and says when they can go on. What went wrong at
// the provider is never told (L5).
func TestMakoCannotAnswer(t *testing.T) {
	const get, post = http.MethodGet, http.MethodPost
	for _, c := range []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: provider status 500, secret detail", ErrTutorUnavailable), CodeTutorUnavailable},
		{ErrTutorBusy, CodeTutorBusy},
	} {
		e, one := smallEnv(t, fixture())
		mako := &fakeMako{err: c.err}
		e.svc.WithExplainer(mako)
		e.wrongCore(one)
		r := e.do(post, hwPath+"/mistakes/B1-01-0004/mako", one, "")
		m, _ := r.body["mistake"].(map[string]any)
		if r.status != http.StatusOK || r.body["explanation"] != nil || r.body["thread_id"] != nil || r.body["unavailable"] != c.code ||
			m["asked"] != true || m["explained"] != false || m["revised"] != false {
			t.Fatalf("%s: %d %s", c.code, r.status, r.raw)
		}
		if strings.Contains(r.raw, "secret detail") {
			t.Errorf("the provider's error is told: %s", r.raw)
		}
		e.do(post, hwPath+"/mistakes/B1-01-0004/solution", one, "")
		if m := mistakeIn(e.do(get, hwPath, one, "")); m["revised"] != true {
			t.Errorf("%s: the solution isn't the revision: %v", c.code, m)
		}
		// Asked again once he answers: his explanation.
		mako.err = nil
		if r := e.do(post, hwPath+"/mistakes/B1-01-0004/mako", one, ""); r.body["explanation"] == nil || r.body["unavailable"] != nil ||
			r.body["mistake"].(map[string]any)["explained"] != true {
			t.Errorf("asked again: %s", r.raw)
		}
	}

	e, one := smallEnv(t, fixture())
	next := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	mako := &fakeMako{err: &TutorLimitError{Next: next}}
	e.svc.WithExplainer(mako)
	e.wrongCore(one)
	if r := e.do(get, hwPath, one, ""); !strings.Contains(r.raw, `"mako_next_at":null`) {
		t.Errorf("not at the limit: %v", r.body["mako_next_at"])
	}
	mako.next = &next
	if r := e.do(get, hwPath, one, ""); r.body["mako_next_at"] != "2030-01-02T00:00:00Z" {
		t.Errorf("at the limit: %v", r.body["mako_next_at"])
	}
	r := e.do(post, hwPath+"/mistakes/B1-01-0004/mako", one, "")
	er, _ := r.body["error"].(map[string]any)
	if r.status != http.StatusTooManyRequests || er["code"] != CodeTutorLimit || er["next_at"] != "2030-01-02T00:00:00Z" {
		t.Errorf("the student's limit: %d %s", r.status, r.raw)
	}
	e.do(post, hwPath+"/mistakes/B1-01-0004/solution", one, "")
	if m := mistakeIn(e.do(get, hwPath, one, "")); m["asked"] != false || m["revised"] != false {
		t.Errorf("the student's limit counted as asked: %v", m)
	}
}

// Someone who doesn't let the AI read what they write (spec 44.1) revises by
// the solution alone, and what is done so stays done when they let it again.
func TestHomeworkWithoutTheAI(t *testing.T) {
	const get, post = http.MethodGet, http.MethodPost
	e, one := smallEnv(t, fixture())
	mako := &fakeMako{}
	e.svc.WithExplainer(mako)
	e.wrongCore(one)
	e.do(post, hwPath+"/mistakes/B1-01-0004/solution", one, "")
	if m := mistakeIn(e.do(get, hwPath, one, "")); m["revised"] != false {
		t.Fatalf("revised without Mako: %v", m)
	}
	var student int32
	if err := e.pool.QueryRow(t.Context(), `SELECT DISTINCT student_client_id FROM foundation_attempts`).Scan(&student); err != nil {
		t.Fatal(err)
	}
	if err := permissions.SetAI(t.Context(), e.pool, "student", student, false); err != nil {
		t.Fatal(err)
	}
	r := e.do(get, hwPath, one, "")
	if m, pr := mistakeIn(r), r.body["progress"].(map[string]any); m["revised"] != true || m["asked"] != false || pr["mako_required"] != false || pr["revised"] != 1.0 {
		t.Errorf("after a no: %s", r.raw)
	}
	// The no gone, whichever way: it stays revised, though Mako is needed for
	// the next one.
	for _, gone := range []string{`UPDATE person_permissions SET allowed = true`, `DELETE FROM person_permissions`} {
		for _, sql := range []string{`UPDATE foundation_revisions SET asked_at = NULL`, `INSERT INTO person_permissions (person_kind, person_id, what, allowed)
			SELECT DISTINCT 'student', student_client_id, 'ai', false FROM foundation_attempts ON CONFLICT (person_kind, person_id, what) DO UPDATE SET allowed = false`, gone} {
			if _, err := e.pool.Exec(t.Context(), sql); err != nil {
				t.Fatal(err)
			}
		}
		r = e.do(get, hwPath, one, "")
		if m, pr := mistakeIn(r), r.body["progress"].(map[string]any); m["revised"] != true || pr["mako_required"] != true {
			t.Errorf("after %s: %s", gone, r.raw)
		}
	}
}

// Asked all the same (an old app), it is their answer that comes back, and
// the mistake isn't "asked".
func TestMakoRefusedByTheStudent(t *testing.T) {
	e, one := smallEnv(t, fixture())
	e.svc.WithExplainer(&fakeMako{err: permissions.ErrAIRefused})
	e.wrongCore(one)
	r := e.do(http.MethodPost, hwPath+"/mistakes/B1-01-0004/mako", one, "")
	if er, _ := r.body["error"].(map[string]any); r.status != http.StatusForbidden || er["code"] != permissions.CodeAINotAllowed {
		t.Errorf("%d %s", r.status, r.raw)
	}
	if m := mistakeIn(e.do(http.MethodGet, hwPath, one, "")); m["asked"] != false {
		t.Errorf("counted as asked: %v", m)
	}
}

// The Mako endpoint without Mako tells the fixed text only (L5).
func TestTutorUnavailableText(t *testing.T) {
	e, one := smallEnv(t, fixture())
	e.wrongCore(one)
	r := e.do(http.MethodPost, hwPath+"/mistakes/B1-01-0004/mako", one, "")
	if msg := r.body["error"].(map[string]any)["message"]; r.status != http.StatusServiceUnavailable || msg != ErrTutorUnavailable.Error() {
		t.Errorf("%d %s", r.status, r.raw)
	}
}

// chooseSimilar (review M6): same difficulty first, then easier ones (the
// nearest first, never harder), then the ones answered wrong under any
// mistake of the set, then none.
func TestChooseSimilar(t *testing.T) {
	item := func(id, difficulty string) markItem {
		return markItem{ItemStudent: ItemStudent{ID: id, Set: "S1", Difficulty: difficulty, Form: "value",
			Input: &Input{Parts: []InputPart{{Kind: "number"}}}}}
	}
	mistake := item("m", "hard")
	items := map[string]markItem{"h1": item("h1", "hard"), "m1": item("m1", "medium"), "e1": item("e1", "easy")}
	n := 0
	try := func(st *standing, place, id, result string) {
		n++
		a := attempt{items: map[string]*itemState{id: {Result: result}}}
		a.Kind, a.Place, a.ItemIds = KindHomeworkSimilar, place, []string{id}
		a.StartedAt.Time, a.StartedAt.Valid = time.Unix(int64(n), 0), true
		if result != "" {
			a.FinishedAt = a.StartedAt
		}
		st.attempts = append(st.attempts, a)
		st.similar[place] = append(st.similar[place], a)
	}
	pick := func(st *standing, m markItem) string {
		t.Helper()
		id, err := st.chooseSimilar(m, items)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	st := &standing{similar: map[string][]attempt{}}
	for _, want := range []string{"h1", "m1", "e1"} {
		if got := pick(st, mistake); got != want {
			t.Fatalf("picked %q, want %q", got, want)
		}
		try(st, "l-1/m", want, "wrong")
	}
	// All wrong: the one tried longest ago, also under another mistake.
	if got := pick(st, mistake); got != "h1" {
		t.Errorf("answered wrong before: %q", got)
	}
	if got := pick(st, item("other", "medium")); got != "m1" {
		t.Errorf("another mistake of the set, medium: %q (never the hard one)", got)
	}
	// Right since: not again; open elsewhere: finish it first.
	try(st, "l-1/other", "h1", "right")
	try(st, "l-1/other", "m1", "right")
	try(st, "l-1/other", "e1", "")
	var open *SimilarOpenError
	if _, err := st.chooseSimilar(mistake, items); !errors.As(err, &open) || open.Place != "l-1/other" {
		t.Errorf("the last one is open elsewhere: %v", err)
	}
	last := len(st.similar["l-1/other"]) - 1
	a := st.similar["l-1/other"][last]
	a.FinishedAt, a.items = a.StartedAt, map[string]*itemState{"e1": {Result: "right"}}
	st.similar["l-1/other"][last], st.attempts[len(st.attempts)-1] = a, a
	if got := pick(st, mistake); got != "" {
		t.Errorf("all right: %q, want none", got)
	}
}

// The exhausted mistakes and how many were right are in the progress the
// teacher and the support teacher see (M6).
func TestExhaustedShown(t *testing.T) {
	p := fixture()
	p.Lessons[0].Practice.HomeworkExtra = []string{"B1-01-0102", "B1-01-0103"} // one free exercise left: 0101
	e, one := smallEnv(t, p)
	const get, post = http.MethodGet, http.MethodPost
	e.wrongCore(one)
	e.answerSimilar(one, e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, ""), true)
	if r := e.do(post, hwPath+"/mistakes/B1-01-0004/similar", one, ""); r.body["mistake"].(map[string]any)["exhausted"] != true {
		t.Fatalf("exhausted: %s", r.raw)
	}
	pr := e.do(get, hwPath, one, "").body["progress"].(map[string]any)
	if !slices.Equal(strs(pr["exhausted"]), []string{"B1-01-0004"}) || pr["similar_right"].(map[string]any)["B1-01-0004"] != 1.0 {
		t.Errorf("progress: %v", pr)
	}
}

// What a check covers (review H2), by the school's days: a lesson started
// before, during or after the lesson's time is that day's, so its homework
// is checked at the next lesson, once; a student who joined later has none
// of the homework given before.
func TestGroupHomeworkWindow(t *testing.T) {
	e, _ := smallEnv(t, fixture())
	loc := e.svc.loc
	d1 := e.svc.today().AddDate(0, 0, -7)
	d2, d3 := d1.AddDate(0, 0, 2), d1.AddDate(0, 0, 4)
	at := func(d time.Time, h, m int) time.Time { return time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc) }
	lessons := func(from *time.Time, day time.Time, students ...CheckStudent) (string, *CheckHomework) {
		t.Helper()
		ch, err := e.svc.GroupHomework(e.ctx, 100, from, day, students)
		if err != nil {
			t.Fatal(err)
		}
		if ch == nil {
			return "", nil
		}
		var ids []string
		for _, l := range ch.Lessons {
			ids = append(ids, l.ID)
		}
		return strings.Join(ids, " "), ch
	}
	for _, d := range []time.Time{d1, d2, d3} {
		e.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (100, '` + d.Format(time.DateOnly) + `', 90, '{}') ON CONFLICT DO NOTHING`)
	}
	joined := d2
	if _, _, err := e.svc.SeedFlows(e.ctx); err != nil {
		t.Fatal(err)
	}
	for name, start := range map[string][2]int{"before": {13, 50}, "during": {14, 5}, "after": {20, 0}} {
		e.exec(`DELETE FROM foundation_flow_actions WHERE group_id = 100`)
		for i, d := range []time.Time{d1, d2} {
			if _, err := e.svc.pool.Exec(e.ctx, `INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, created_at)
				SELECT 100, course, 'start', $1, 10, $2 FROM foundation_group_flows WHERE group_id = 100`, fmt.Sprintf("l-%d", i+1), at(d, start[0], start[1])); err != nil {
				t.Fatal(err)
			}
		}
		// Checks at 14:00 on d1 (nothing given yet), d2 and d3.
		if got, _ := lessons(nil, d1); got != "" {
			t.Errorf("%s: the first day covers %q", name, got)
		}
		if got, _ := lessons(&d1, d2); got != "l-1" {
			t.Errorf("%s: the second day covers %q, want l-1", name, got)
		}
		got, ch := lessons(&d2, d3, CheckStudent{ID: 1})
		if got != "l-2" || len(ch.Students[1]) != 1 {
			t.Errorf("%s: the third day covers %q, want l-2", name, got)
		}
		// One check missed: the next covers both lessons; who joined on d2
		// has the second only.
		got, ch = lessons(&d1, d3, CheckStudent{ID: 1}, CheckStudent{ID: 2, Joined: &joined})
		if got != "l-1 l-2" || len(ch.Students[1]) != 2 || len(ch.Students[2]) != 1 || ch.Students[2][0].Lesson != "l-2" {
			t.Errorf("%s: after a missed check: %q %+v", name, got, ch.Students)
		}
	}
}

// Start pressed on a day without a lesson belongs to the next lesson day:
// nobody is asked for homework not taught yet, and each lesson falls in one
// check (review N1).
func TestGroupHomeworkFreeDay(t *testing.T) {
	e, _ := smallEnv(t, fixture())
	if _, _, err := e.svc.SeedFlows(e.ctx); err != nil {
		t.Fatal(err)
	}
	// Lessons on days 0, 2, 4 and 6 of the last week.
	first := e.svc.today().AddDate(0, 0, -7)
	day := func(n int) time.Time { return first.AddDate(0, 0, n) }
	e.exec(`DELETE FROM lesson_days WHERE group_id = 100`)
	lesson := func(n int) {
		e.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (100, '` + day(n).Format(time.DateOnly) + `', 90, '{}')`)
	}
	for n := 0; n <= 6; n += 2 {
		lesson(n)
	}
	start := func(id string, n int) {
		t.Helper()
		d := day(n)
		if _, err := e.svc.pool.Exec(e.ctx, `INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, created_at)
			SELECT 100, course, 'start', $1, 10, $2 FROM foundation_group_flows WHERE group_id = 100`, id, time.Date(d.Year(), d.Month(), d.Day(), 20, 0, 0, 0, e.svc.loc)); err != nil {
			t.Fatal(err)
		}
	}
	asked := func(from, on int) string {
		t.Helper()
		var f *time.Time
		if from >= 0 {
			d := day(from)
			f = &d
		}
		ch, err := e.svc.GroupHomework(e.ctx, 100, f, day(on), []CheckStudent{{ID: 1}})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, l := range ch.Lessons {
			ids = append(ids, l.ID)
		}
		return strings.Join(ids, " ")
	}
	e.exec(`DELETE FROM foundation_flow_actions WHERE group_id = 100`)
	start("l-1", 0)
	start("l-2", 1) // the evening before day 2's lesson, or late for day 0's
	if got := asked(-1, 2); got != "l-1" {
		t.Errorf("the first check asks for %q, want l-1 (l-2 isn't taught yet)", got)
	}
	if got := asked(0, 2); got != "l-1" {
		t.Errorf("day 2 asks for %q, want l-1", got)
	}
	if got := asked(2, 4); got != "l-2" {
		t.Errorf("day 4 asks for %q, want l-2", got)
	}
	if got := asked(4, 6); got != "" {
		t.Errorf("day 6 asks for %q again", got)
	}
	// Day 2's lesson is cancelled before it: l-2 waits for day 4's.
	e.exec(`DELETE FROM lesson_days WHERE group_id = 100 AND date = '` + day(2).Format(time.DateOnly) + `'`)
	if got := asked(0, 4); got != "l-1" {
		t.Errorf("after the cancelled lesson, day 4 asks for %q, want l-1", got)
	}
	if got := asked(4, 6); got != "l-2" {
		t.Errorf("after the cancelled lesson, day 6 asks for %q, want l-2", got)
	}
	// Cancelled in HolliHop afterwards, but its attendance was taken: it was.
	e.exec(`INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at) VALUES (100, '` + day(2).Format(time.DateOnly) + `', 10, '\x00', now(), now())`)
	if got := asked(2, 4); got != "l-2" {
		t.Errorf("a lesson that was held: day 4 asks for %q, want l-2", got)
	}
}
