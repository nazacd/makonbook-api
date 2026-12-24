package foundation

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// fakeMarker follows docs/marking.md: a part equal to the check's answer is
// right, "form" is in the wrong form, "??" can't be read, anything else is
// wrong. While down is set it answers 500. Like the real marker it needs the
// book's answer with every mark (its form rules read it): a request without
// it, or whose answer isn't the check's (answer_corrected wins), is a 400.
func fakeMarker(t *testing.T, down *atomic.Bool, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if down.Load() {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		switch r.URL.Path {
		case "/mark":
			var req marker.Request
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			var sym struct{ Answer string }
			_ = json.Unmarshal(req.Sym, &sym)
			if req.Answer == "" || !strings.Contains(req.Answer, sym.Answer) {
				http.Error(w, "the book's answer is missing or not the check's", http.StatusBadRequest)
				return
			}
			var parts []marker.Part
			for _, p := range req.Parts {
				switch strings.TrimSpace(p) {
				case sym.Answer:
					parts = append(parts, marker.Part{Result: marker.Right, Read: p})
				case "form":
					parts = append(parts, marker.Part{Result: marker.Form, Read: p, Message: "Open all the brackets."})
				case "??":
					parts = append(parts, marker.Part{Result: marker.Unreadable, Message: "Check the brackets."})
				default:
					parts = append(parts, marker.Part{Result: marker.Wrong, Read: p})
				}
			}
			_ = json.NewEncoder(w).Encode(marker.Mark{Result: marker.Combine(parts), Parts: parts})
		case "/read":
			var req struct{ Kind, Text string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			_ = json.NewEncoder(w).Encode(map[string]string{"read": "R:" + req.Text})
		default:
			http.NotFound(w, r)
		}
	}))
}

type env struct {
	t     *testing.T
	ctx   context.Context
	pool  *pgxpool.Pool
	srv   *httptest.Server
	svc   *Service
	today time.Time
}

type reply struct {
	status int
	raw    string
	body   map[string]any
}

func (e *env) do(method, path, token, body string) reply {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(e.ctx, method, e.srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := e.srv.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return reply{resp.StatusCode, string(b), out}
}

func (e *env) login(name, password string, change bool) string {
	e.t.Helper()
	r := e.do(http.MethodPost, "/v1/auth/login", "", `{"login":"`+name+`","password":"`+password+`","device_id":"d"}`)
	token, _ := r.body["token"].(string)
	if token == "" {
		e.t.Fatalf("login %s failed: %s", name, r.raw)
	}
	if change {
		if r := e.do(http.MethodPost, "/v1/auth/password", token, `{"current_password":"`+password+`","new_password":"a-good-password"}`); r.status != http.StatusNoContent {
			e.t.Fatalf("password %s: %d %s", name, r.status, r.raw)
		}
	}
	return token
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

// itemsOf maps an attempt's items by id.
func itemsOf(r reply) map[string]map[string]any {
	out := map[string]map[string]any{}
	items, _ := r.body["items"].([]any)
	for _, x := range items {
		it, _ := x.(map[string]any)
		item, _ := it["item"].(map[string]any)
		id, _ := item["id"].(string)
		out[id] = it
	}
	return out
}

func stateOf(r reply, id string) map[string]any {
	s, _ := itemsOf(r)[id]["state"].(map[string]any)
	return s
}

func lessonState(r reply, unit, lesson int) (string, any) {
	units, _ := r.body["units"].([]any)
	l := units[unit].(map[string]any)["lessons"].([]any)[lesson].(map[string]any)
	return l["state"].(string), l["lock"]
}

func TestPractice(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	now := time.Now().In(tashkent)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	var down atomic.Bool
	var calls atomic.Int32
	fake := fakeMarker(t, &down, &calls)
	defer fake.Close()
	svc := NewService(pool).WithLocation(tashkent).WithMarker(marker.New(fake.URL, 100)).
		WithXP(gamification.NewService(pool, tashkent, nil).HookAwarded())
	if _, err := svc.Import(ctx, fixture(), ImportOptions{MinStatus: "final"}); err != nil {
		t.Fatal(err)
	}

	// A Foundation group (100) taught by teacher 10 with students 1 and 2;
	// teacher 11 teaches another subject's group (200); student 3 is in that
	// group only.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = people.Apply(ctx, tx, people.Snapshot{
		Today: today, StudentsComplete: true, Offices: []people.Office{{ID: 3, Name: "NOVZA"}},
		Groups: []people.Group{
			{ID: 100, Name: "Foundation Math 1", Discipline: "FOUNDATION MATH", LearningType: "GROUP", OfficeID: 3,
				Schedule: []people.ScheduleItem{{ID: 1, BeginTime: 14 * time.Hour, EndTime: 15 * time.Hour, Weekdays: 127, TeacherIDs: []int32{10}}}},
			{ID: 200, Name: "Pre SAT Math 1", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 3,
				Schedule: []people.ScheduleItem{{ID: 2, BeginTime: 16 * time.Hour, EndTime: 17 * time.Hour, Weekdays: 127, TeacherIDs: []int32{11}}}},
		},
		Teachers: []people.Teacher{{ID: 10, FirstName: "Ali", LastName: "Valiyev", PhoneRaw: "+998901000010"},
			{ID: 11, FirstName: "Bek", LastName: "Karimov", PhoneRaw: "+998901000011"}},
		Students: []people.Student{
			{ClientID: 1, FirstName: "S", LastName: "One", PhoneRaw: "+998902000001", StatusID: people.StatusStudying},
			{ClientID: 2, FirstName: "S", LastName: "Two", PhoneRaw: "+998902000002", StatusID: people.StatusStudying},
			{ClientID: 3, FirstName: "S", LastName: "Three", PhoneRaw: "+998902000003", StatusID: people.StatusStudying},
		},
		Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1, Weekdays: 127}, {GroupID: 100, StudentClientID: 2, Weekdays: 127},
			{GroupID: 200, StudentClientID: 3, Weekdays: 127}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	hash, _ := auth.NewHasher().Hash("a-good-password")
	free, err := people.CreateSelfStudent(ctx, pool, "Web", "Student", "+998935550010")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO credentials (person_kind, person_id, password_hash, password_changed_at)
		VALUES ('student', $1, $2, now())`, free, hash); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	authSvc := auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher())
	authHandler := auth.NewHandler(authSvc, tashkent, false)
	authHandler.Register(mux)
	NewHandler(svc, authHandler.Require, authHandler.RequireContent).Register(mux)
	srv := httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(slog.New(slog.NewTextHandler(io.Discard, nil)))))
	defer srv.Close()
	e := &env{t: t, ctx: ctx, pool: pool, srv: srv, svc: svc, today: today}
	one, two, other := e.login("+998902000001", "0001", true), e.login("+998902000002", "0002", true), e.login("+998902000003", "0003", true)
	teacher, stranger := e.login("+998901000010", "0010", true), e.login("+998901000011", "0011", true)
	registered := e.login("+998935550010", "a-good-password", false)
	const get, post, put = http.MethodGet, http.MethodPost, http.MethodPut

	// Lesson order. The group's teacher has started nothing: lesson 1 is
	// locked for its students until they do (spec 42.3).
	r := e.do(get, "/v1/me/foundation", one, "")
	if s, lock := lessonState(r, 0, 0); r.status != http.StatusOK || s != StateLocked || lock != LockNotStarted || r.body["group_lesson"] != nil {
		t.Fatalf("a group student's map before the first lesson: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/teacher/groups/100/foundation/flow/start", teacher, `{"place":"l-1"}`); r.status != http.StatusOK || r.body["current"] != "l-1" {
		t.Fatalf("start lesson 1: %d %s", r.status, r.raw)
	}
	// The group is learning lesson 1; a free account and a student without
	// a Foundation group go strictly in order; a free account stops at 3.
	r = e.do(get, "/v1/me/foundation", one, "")
	if s, lock := lessonState(r, 0, 1); r.status != http.StatusOK || s != StateLocked || lock != LockNotStarted || r.body["group_lesson"] != 1.0 || r.body["done_lessons"] != 0.0 {
		t.Fatalf("a group student's map: %d %s", r.status, r.raw)
	}
	if s, _ := lessonState(r, 0, 0); s != StateOpen {
		t.Errorf("lesson 1 is not open: %s", r.raw)
	}
	if test := r.body["tests"].([]any)[0].(map[string]any); test["time_limit_minutes"] != 5.0 || test["progress"] == nil {
		t.Errorf("a month test on the map: %v", test)
	}
	r = e.do(get, "/v1/me/foundation", registered, "")
	if s, lock := lessonState(r, 1, 1); s != StateLocked || lock != LockEnrolledOnly {
		t.Errorf("a free account's lesson 4: %s %v", s, lock)
	}
	if s, lock := lessonState(r, 0, 1); s != StateLocked || lock != LockPreviousLesson {
		t.Errorf("a free account's lesson 2: %s %v", s, lock)
	}
	r = e.do(get, "/v1/me/foundation", other, "")
	if s, _ := lessonState(r, 0, 1); s != StateLocked || r.body["group_lesson"] != nil {
		t.Errorf("a student without a Foundation group: %s", r.raw)
	}
	if r := e.do(get, "/v1/me/foundation/lessons/l-2", one, ""); r.status != http.StatusForbidden || !strings.Contains(r.raw, CodeLessonLocked) {
		t.Errorf("a locked lesson: %d %s", r.status, r.raw)
	}
	if r := e.do(get, "/v1/teacher/foundation/lessons/l-4", teacher, ""); r.status != http.StatusOK {
		t.Errorf("teachers open everything: %d", r.status)
	}

	// The live preview, through the marker.
	if r := e.do(post, "/v1/me/foundation/preview", one, `{"kind":"expression","text":"x^2"}`); r.status != http.StatusOK || r.body["read"] != "R:x^2" {
		t.Errorf("preview: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/preview", one, `{"kind":"self","text":"x"}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("preview of a self field: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/preview", one, `{"kind":"number","text":"`+strings.Repeat("1", 201)+`"}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a long preview: %d %s", r.status, r.raw)
	}

	// "Your turn": numbers are marked in Go (no call to the marker).
	before := calls.Load()
	for answer, want := range map[string]string{"4": marker.Right, "4,0": marker.Right, "8/2": marker.Form, "5": marker.Wrong, "4/1": marker.Form} {
		r := e.do(post, "/v1/me/foundation/lessons/l-1/items/B1-01-0002/check", one, `{"parts":["`+answer+`"]}`)
		if r.status != http.StatusOK || r.body["result"] != want {
			t.Errorf("your turn %q: %d %s", answer, r.status, r.raw)
		}
	}
	if calls.Load() != before {
		t.Errorf("the fast path called the marker")
	}
	if r := e.do(post, "/v1/me/foundation/lessons/l-1/items/B1-01-0003/check", one, `{"parts":["6"]}`); r.status != http.StatusNotFound {
		t.Errorf("your turn on class work: %d", r.status)
	}
	if r := e.do(post, "/v1/me/foundation/lessons/l-1/items/B1-01-0002/check", one, `{"parts":[" "]}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("an empty answer: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/lessons/l-4/items/B1-01-0018/check", registered, `{"parts":["36"]}`); r.status != http.StatusForbidden || !strings.Contains(r.raw, CodeEnrolledOnly) {
		t.Errorf("a free account past its lessons: %d %s", r.status, r.raw)
	}

	// Class work, at one's own pace, marked by the marker: a wrong form and
	// an unreadable answer use no try; two wrong answers end the item.
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"classwork","place":"l-1"}`)
	cw, _ := r.body["id"].(string)
	if r.status != http.StatusOK || r.body["own_pace"] != true || r.body["tries_per_item"] != 2.0 || stateOf(r, "B1-01-0003")["tries_left"] != 2.0 {
		t.Fatalf("start class work: %d %s", r.status, r.raw)
	}
	for _, leak := range []string{`"sym"`, `"fast"`, `"task"`, `"answer"`, "note B1"} {
		if strings.Contains(r.raw, leak) {
			t.Errorf("an attempt holds %s: %s", leak, r.raw)
		}
	}
	if it := itemsOf(r)["B1-01-0003"]["item"].(map[string]any); it["form"] != "expand" || it["input"] == nil {
		t.Errorf("an item without its form and input: %v", it)
	}
	if again := e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"classwork","place":"l-1"}`); again.body["id"] != cw {
		t.Errorf("a second start is not the open attempt: %s", again.raw)
	}
	check := func(token, attempt, item, answer string) reply {
		return e.do(post, "/v1/me/foundation/attempts/"+attempt+"/items/"+item+"/check", token, `{"parts":["`+answer+`"]}`)
	}
	if r := check(one, cw, "B1-01-0003", "form"); r.status != http.StatusOK || stateOf(r, "B1-01-0003")["tries"] != 0.0 || stateOf(r, "B1-01-0003")["result"] != marker.Form {
		t.Errorf("a wrong form: %d %s", r.status, r.raw)
	}
	if r := check(one, cw, "B1-01-0003", "??"); stateOf(r, "B1-01-0003")["result"] != marker.Unreadable || stateOf(r, "B1-01-0003")["tries"] != 0.0 {
		t.Errorf("unreadable: %s", r.raw)
	}
	down.Store(true)
	if r := check(one, cw, "B1-01-0003", "7"); r.status != http.StatusServiceUnavailable || !strings.Contains(r.raw, CodeMarkerUnavailable) {
		t.Errorf("the marker down: %d %s", r.status, r.raw)
	}
	down.Store(false)
	if r := check(one, cw, "B1-01-0003", "7"); stateOf(r, "B1-01-0003")["tries"] != 1.0 || stateOf(r, "B1-01-0003")["final"] != false ||
		strings.Contains(r.raw, `"answer"`) || r.body["xp_awarded"] != 0.0 {
		t.Errorf("one wrong answer: %s", r.raw)
	}
	// The XP the finishing check earned comes with it: the set's own
	// (15 + 0 right) and the quests it finished, all of what it added.
	xpTotal := func() float64 {
		var n int
		if err := pool.QueryRow(ctx, `SELECT coalesce(sum(amount), 0)::int FROM xp_events WHERE student_client_id = 1`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return float64(n)
	}
	xpBefore := xpTotal()
	r = check(one, cw, "B1-01-0003", "8")
	if got := r.body["xp_awarded"]; got != xpTotal()-xpBefore || got.(float64) < float64(gamification.AssessmentXP) {
		t.Errorf("xp_awarded %v, the ledger grew by %v", got, xpTotal()-xpBefore)
	}
	if again := e.do(get, "/v1/me/foundation/attempts/"+cw, one, ""); again.body["xp_awarded"] != 0.0 {
		t.Errorf("xp_awarded on a later read: %v", again.body["xp_awarded"])
	}
	if st := stateOf(r, "B1-01-0003"); st["final"] != true || st["tries"] != 2.0 || r.body["finished_at"] == nil ||
		itemsOf(r)["B1-01-0003"]["item"].(map[string]any)["answer"] != `\(6\)` {
		t.Errorf("two wrong answers: %s", r.raw)
	}
	if res, _ := r.body["result"].(map[string]any); res["correct"] != 0.0 || res["total"] != 1.0 {
		t.Errorf("class work's result: %v", r.body["result"])
	}
	if r := check(one, cw, "B1-01-0003", "6"); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeAttemptFinished) {
		t.Errorf("a check after the end: %d %s", r.status, r.raw)
	}
	if r := check(two, cw, "B1-01-0003", "6"); r.status != http.StatusNotFound {
		t.Errorf("another student's attempt: %d", r.status)
	}

	// Core homework (one item, right at once) and extra homework (an item
	// the student checks themselves, its answer shown from the start).
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"homework_core","place":"l-1"}`)
	if r := check(one, r.body["id"].(string), "B1-01-0004", "8"); r.body["finished_at"] == nil {
		t.Errorf("core homework: %s", r.raw)
	}
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"homework_extra","place":"l-1"}`)
	extra, _ := r.body["id"].(string)
	if itemsOf(r)["B1-01-0103"]["item"].(map[string]any)["answer"] != "Draw it." {
		t.Errorf("a self-checked item without its answer: %s", r.raw)
	}
	if r := check(one, extra, "B1-01-0103", "x"); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeSelfItem) {
		t.Errorf("checking a self item: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/attempts/"+extra+"/items/B1-01-0103/self", one, `{"right":true}`); r.status != http.StatusOK ||
		r.body["finished_at"] == nil || r.body["result"].(map[string]any)["total"] != 0.0 {
		t.Errorf("self check: %d %s", r.status, r.raw)
	}

	// The level check: answers saved as one goes, marked on submit; a
	// wrong one fails it (pass 80 % from the package).
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"level_check","place":"l-1"}`)
	lc1, _ := r.body["id"].(string)
	if r.body["own_pace"] != false || r.body["pass_percent"] != 80.0 || r.body["deadline_at"] != nil {
		t.Errorf("a level check: %s", r.raw)
	}
	if r := check(one, lc1, "B1-01-0005", "10"); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeNotOwnPace) {
		t.Errorf("checking a test's item: %d %s", r.status, r.raw)
	}
	if r := e.do(put, "/v1/me/foundation/attempts/"+lc1+"/answers", one, `{"answers":{"B1-01-0005":["9"]},"seconds":{"B1-01-0005":40}}`); r.status != http.StatusOK ||
		stateOf(r, "B1-01-0005")["seconds"] != 40.0 || strings.Contains(r.raw, `"answer"`) {
		t.Errorf("save answers: %d %s", r.status, r.raw)
	}
	if r := e.do(put, "/v1/me/foundation/attempts/"+lc1+"/answers", one, `{"answers":{"B1-01-0004":["8"]},"seconds":{"B1-01-0005":-1}}`); r.status != http.StatusUnprocessableEntity ||
		!strings.Contains(r.raw, "answers.B1-01-0004") || !strings.Contains(r.raw, "seconds.B1-01-0005") {
		t.Errorf("bad answers: %d %s", r.status, r.raw)
	}
	r = e.do(post, "/v1/me/foundation/attempts/"+lc1+"/submit", one, `{}`)
	if res, _ := r.body["result"].(map[string]any); r.status != http.StatusOK || res["passed"] != false || res["percent"] != 0.0 ||
		itemsOf(r)["B1-01-0005"]["item"].(map[string]any)["answer"] != `\(10\)` || stateOf(r, "B1-01-0005")["result"] != marker.Wrong {
		t.Fatalf("a failed level check: %d %s", r.status, r.raw)
	}
	if again := e.do(post, "/v1/me/foundation/attempts/"+lc1+"/submit", one, ``); again.status != http.StatusOK || again.body["finished_at"] != r.body["finished_at"] {
		t.Errorf("a second submit: %d %s", again.status, again.raw)
	}

	// A retake swaps the item for an unseen one of the same set and
	// difficulty (the lesson's pool); fail it again.
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"level_check","place":"l-1"}`)
	lc2, _ := r.body["id"].(string)
	items := r.body["items"].([]any)
	swapped := items[0].(map[string]any)["item"].(map[string]any)["id"].(string)
	if swapped != "B1-01-0101" && swapped != "B1-01-0102" {
		t.Fatalf("the retake's item: %s", swapped)
	}
	if r := e.do(post, "/v1/me/foundation/attempts/"+lc2+"/submit", one, `{"answers":{"`+swapped+`":[""]}}`); stateOf(r, swapped)["result"] != "blank" {
		t.Errorf("a blank answer: %s", r.raw)
	}
	// Extra practice: the same set, from the pool, not the item just failed.
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"extra_practice","place":"l-1"}`)
	if ids := itemsOf(r); r.status != http.StatusOK || len(ids) != 1 || ids[swapped] != nil {
		t.Errorf("extra practice: %d %s", r.status, r.raw)
	}
	// The third try: nothing unseen is left, so the level check's own item;
	// right this time. With core homework finished, lesson 1 is done.
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"level_check","place":"l-1"}`)
	lc3, _ := r.body["id"].(string)
	if itemsOf(r)["B1-01-0005"] == nil {
		t.Errorf("a retake with nothing to swap: %s", r.raw)
	}
	xpBefore = xpTotal()
	if r := e.do(post, "/v1/me/foundation/attempts/"+lc3+"/submit", one, `{"answers":{"B1-01-0005":["10"]}}`); r.body["result"].(map[string]any)["passed"] != true ||
		r.body["xp_awarded"] != xpTotal()-xpBefore || r.body["xp_awarded"].(float64) < float64(gamification.LevelCheckPass) {
		t.Errorf("a passed level check: %s", r.raw)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	if s, _ := lessonState(r, 0, 0); s != StateDone || r.body["done_lessons"] != 1.0 {
		t.Errorf("lesson 1 done: %s", r.raw)
	}
	if s, lock := lessonState(r, 0, 1); s != StateLocked || lock != LockNotStarted {
		t.Errorf("a group student's own done opens nothing: %s", r.raw)
	}
	// The teacher confirms lesson 1 done: lesson 2 opens early.
	if r := e.do(post, "/v1/teacher/groups/100/foundation/flow/done", teacher, `{"place":"l-1"}`); r.status != http.StatusOK || r.body["current"] != nil {
		t.Fatalf("lesson 1 done: %d %s", r.status, r.raw)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	if s, _ := lessonState(r, 0, 1); s != StateOpen {
		t.Errorf("lesson 2 opens after the group's lesson 1: %s", r.raw)
	}
	prog := r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)["progress"].(map[string]any)
	if lcp := prog["level_check"].(map[string]any); lcp["best"] != 100.0 || lcp["passed"] != true || lcp["tries"] != 3.0 ||
		prog["homework_core"].(map[string]any)["final"] != 1.0 || prog["practice"].(map[string]any)["classwork"].(map[string]any)["status"] != StatusDone {
		t.Errorf("lesson 1's progress: %v", prog)
	}
	r = e.do(get, "/v1/me/foundation/lessons/l-1", one, "")
	if att, _ := r.body["attempts"].([]any); r.body["state"] != StateDone || len(att) != 7 || r.body["progress"] == nil {
		t.Errorf("the lesson's attempts: %s", r.raw)
	}

	// The checkpoint follows lesson 2, which is open now: timed, marked on
	// submit; a submit after the time limit is marked and flagged late.
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"checkpoint","place":"u-1"}`)
	cp, _ := r.body["id"].(string)
	if r.status != http.StatusOK || r.body["time_limit_minutes"] != 5.0 || r.body["deadline_at"] == nil {
		t.Fatalf("a checkpoint: %d %s", r.status, r.raw)
	}
	e.exec(`UPDATE foundation_attempts SET deadline_at = now() - interval '1 minute' WHERE id = $1`, cp)
	if r := e.do(post, "/v1/me/foundation/attempts/"+cp+"/submit", one, `{"answers":{"B1-01-0011":["22"]}}`); r.body["late"] != true ||
		r.body["result"].(map[string]any)["passed"] != true {
		t.Errorf("a late checkpoint: %s", r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"month_test","place":"t-1"}`); r.status != http.StatusForbidden || !strings.Contains(r.raw, CodeLessonLocked) {
		t.Errorf("a month test after a locked lesson: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"essay","place":"l-1"}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("an unknown kind: %d", r.status)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", teacher, `{"kind":"classwork","place":"l-1"}`); r.status != http.StatusForbidden {
		t.Errorf("a teacher starts an attempt: %d", r.status)
	}

	// XP: each set once, the level check's pass once, the checkpoint.
	var keys []string
	rows, err := pool.Query(ctx, `SELECT key FROM xp_events WHERE student_client_id = 1 AND kind = 'foundation' ORDER BY key`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k string
		_ = rows.Scan(&k)
		keys = append(keys, k)
	}
	rows.Close()
	want := "foundation:checkpoint:u-1,foundation:classwork:l-1,foundation:homework_core:l-1,foundation:homework_extra:l-1," +
		"foundation:level_check:l-1,foundation:level_check_passed:l-1"
	if strings.Join(keys, ",") != want {
		t.Errorf("XP keys: %v", keys)
	}

	// The group's page. Teachers of the group see it; others don't.
	r = e.do(get, "/v1/teacher/groups/100/foundation", teacher, "")
	pos, _ := r.body["position"].(map[string]any)
	if r.status != http.StatusOK || pos["lesson"] != 2.0 || pos["place"] != nil || r.body["flow"].(map[string]any)["next"].(map[string]any)["start"] != "l-2" {
		t.Fatalf("the group: %d %s", r.status, r.raw)
	}
	students, _ := r.body["students"].([]any)
	if len(students) != 2 || students[0].(map[string]any)["done_lessons"] != 1.0 ||
		students[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)["level_check_best"] != 100.0 {
		t.Errorf("the progress table: %s", r.raw)
	}
	if r := e.do(get, "/v1/teacher/groups/100/foundation", stranger, ""); r.status != http.StatusForbidden {
		t.Errorf("another teacher: %d", r.status)
	}
	if r := e.do(get, "/v1/teacher/groups/200/foundation", stranger, ""); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeNotFoundationGroup) {
		t.Errorf("a group of another course: %d %s", r.status, r.raw)
	}
	if r := e.do(get, "/v1/teacher/groups/100/foundation", one, ""); r.status != http.StatusForbidden {
		t.Errorf("a student: %d", r.status)
	}
	// The one-tap position is retired.
	if r := e.do(put, "/v1/teacher/groups/100/foundation/position", teacher, `{"lesson":3}`); r.status != http.StatusGone || !strings.Contains(r.raw, CodePositionRetired) {
		t.Errorf("the old position: %d %s", r.status, r.raw)
	}
	if r := e.do(put, "/v1/teacher/groups/100/foundation/position", stranger, `{"lesson":2}`); r.status != http.StatusForbidden {
		t.Errorf("another teacher's old position: %d", r.status)
	}
	// Lessons 2 and 3 started and done: student two (nothing done) follows
	// the class to lesson 4, open early.
	for _, l := range []string{"l-2", "l-3"} {
		for _, step := range []string{"start", "done"} {
			if r := e.do(post, "/v1/teacher/groups/100/foundation/flow/"+step, teacher, `{"place":"`+l+`"}`); r.status != http.StatusOK {
				t.Fatalf("%s %s: %d %s", step, l, r.status, r.raw)
			}
		}
	}
	// Today: lesson 4 for the group (a lesson day today).
	e.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (100, $1, 60, '{1}')`, today)
	r = e.do(get, "/v1/teacher/foundation/today", teacher, "")
	if groups, _ := r.body["groups"].([]any); r.status != http.StatusOK || len(groups) != 1 ||
		groups[0].(map[string]any)["position"].(map[string]any)["lesson_id"] != "l-4" {
		t.Errorf("today: %d %s", r.status, r.raw)
	}
	if r := e.do(get, "/v1/teacher/foundation/today", stranger, ""); r.status != http.StatusOK || len(r.body["groups"].([]any)) != 0 {
		t.Errorf("today, with no Foundation group: %s", r.raw)
	}
	r = e.do(get, "/v1/me/foundation", two, "")
	if s, _ := lessonState(r, 1, 1); s != StateOpen || r.body["group_lesson"] != 3.0 {
		t.Errorf("following the class to lesson 4: %s", r.raw)
	}

	// A due date for lesson 2's core homework: the students are told; the
	// work started after it links it; the teacher sees who finished on time.
	due := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	r = e.do(post, "/v1/teacher/groups/100/foundation/due-dates", teacher, `{"kind":"homework_core","place":"l-2","due_at":"`+due+`"}`)
	dueID, _ := r.body["id"].(string)
	if r.status != http.StatusOK || r.body["title"] != "Lesson 2 homework: Lesson 2" || r.body["done"] != 0.0 {
		t.Fatalf("a due date: %d %s", r.status, r.raw)
	}
	e.do(post, "/v1/teacher/groups/100/foundation/due-dates", teacher, `{"kind":"homework_core","place":"l-2","due_at":"`+due+`"}`) // told once
	var told int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'assignment' AND title LIKE 'Due: Lesson 2%'`).Scan(&told); err != nil || told != 2 {
		t.Errorf("notifications: %d %v", told, err)
	}
	if r := e.do(post, "/v1/teacher/groups/100/foundation/due-dates", teacher, `{"kind":"classwork","place":"l-2","due_at":"2020-01-01T00:00:00Z"}`); r.status != http.StatusUnprocessableEntity ||
		!strings.Contains(r.raw, `"kind"`) || !strings.Contains(r.raw, `"due_at"`) {
		t.Errorf("a bad due date: %d %s", r.status, r.raw)
	}
	r = e.do(post, "/v1/me/foundation/attempts", two, `{"kind":"homework_core","place":"l-2"}`)
	if r.body["due_at"] == nil {
		t.Errorf("the attempt does not link its due date: %s", r.raw)
	}
	check(two, r.body["id"].(string), "B1-01-0009", "18")
	r = e.do(get, "/v1/teacher/groups/100/foundation", teacher, "")
	if d := r.body["due_dates"].([]any)[0].(map[string]any); d["done"] != 1.0 || d["on_time"] != 1.0 {
		t.Errorf("who finished by the due date: %v", d)
	}
	var onTime int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM xp_events WHERE student_client_id = 2 AND key = $1`, "foundation:on_time:"+dueID).Scan(&onTime)
	if onTime != 1 {
		t.Errorf("no XP for finishing on time")
	}
	if r := e.do(http.MethodDelete, "/v1/teacher/groups/100/foundation/due-dates/"+dueID, teacher, ""); r.status != http.StatusNoContent {
		t.Errorf("delete a due date: %d", r.status)
	}
	if r := e.do(http.MethodDelete, "/v1/teacher/groups/100/foundation/due-dates/"+dueID, teacher, ""); r.status != http.StatusNotFound {
		t.Errorf("delete it again: %d", r.status)
	}

	// A student's work for their teacher: attempts and every answer, read only.
	r = e.do(get, "/v1/teacher/groups/100/foundation/students/1", teacher, "")
	answers, _ := r.body["answers"].([]any)
	if r.status != http.StatusOK || len(r.body["attempts"].([]any)) != 8 || len(answers) < 10 ||
		r.body["items"].(map[string]any)["B1-01-0003"].(map[string]any)["answer"] != `\(6\)` || strings.Contains(r.raw, `"sym"`) {
		t.Errorf("a student's work: %d %s", r.status, r.raw)
	}
	kinds := map[string]bool{}
	for _, a := range answers {
		kinds[a.(map[string]any)["kind"].(string)] = true
	}
	if !kinds["try"] || !kinds["self"] || !kinds[KindLevelCheck] {
		t.Errorf("the answer log's kinds: %v", kinds)
	}
	if r := e.do(get, "/v1/teacher/groups/100/foundation/students/3", teacher, ""); r.status != http.StatusNotFound {
		t.Errorf("a student of another group: %d", r.status)
	}

	// A package made before marking imports, but its practice can't start.
	old := fixture()
	old.Hash = strings.Repeat("3", 64)
	for id, it := range old.Items {
		it.Form, it.Input, it.Fast = "", nil, nil
		old.Items[id] = it
	}
	if _, err := svc.Import(ctx, old, ImportOptions{MinStatus: "final"}); err != nil {
		t.Fatal(err)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", two, `{"kind":"classwork","place":"l-1"}`); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeNotMarkable) {
		t.Errorf("practice without inputs: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/lessons/l-1/items/B1-01-0002/check", two, `{"parts":["4"]}`); r.status != http.StatusConflict {
		t.Errorf("your turn without inputs: %d %s", r.status, r.raw)
	}
	// Student one's open work goes on in the version it started in.
	if r := e.do(get, "/v1/me/foundation", one, ""); r.status != http.StatusOK || r.body["done_lessons"] != 1.0 {
		t.Errorf("progress across versions: %s", r.raw)
	}
}

func TestFast(t *testing.T) {
	for _, c := range []struct {
		want, text, result string
		ok                 bool
	}{
		{"-3/4", "-3/4", marker.Right, true},
		{"-3/4", "−0.75", marker.Right, true},
		{"-3/4", "-0,75", marker.Right, true},
		{"-3/4", "-6/8", marker.Form, true},
		{"2", "4/2", marker.Form, true},
		{"2", "2/1", marker.Form, true},
		{"0", "0/5", marker.Form, true},
		{"1/3", "0.333", marker.Wrong, true},
		{"5", " 5 ", marker.Right, true},
		{"5", "6", marker.Wrong, true},
		{"5", "5.", "", false}, // the marker can't read it: never the fast way
		{"5", ".5", "", false},
		{"5", "+5", "", false},
		{"5", "5.0", marker.Right, true},
		{"5", "2 1/2", "", false},    // a mixed number: the marker
		{"5", "sqrt(25)", "", false}, // a root: the marker
		{"5", "0.(3)", "", false},
		{"5", "1,5,6", "", false},
		{"5", "2.5/0.5", "", false},
		{"x", "5", "", false},
	} {
		p, ok := fastPart(c.want, c.text)
		if ok != c.ok || p.Result != c.result {
			t.Errorf("fastPart(%q, %q) = %+v %v", c.want, c.text, p, ok)
		}
	}
	if p, _ := fastPart("-3/4", "-3/4"); p.Read != `-\frac{3}{4}` {
		t.Errorf("read: %q", p.Read)
	}
	half := "1/2"
	it := markItem{ItemStudent: ItemStudent{Form: FormValue, Input: &Input{Parts: []InputPart{{Kind: "number"}, {Kind: "number"}}}}, fast: []*string{&half, nil}}
	if _, ok := fastMark(it, []string{"1/2", "3"}); ok {
		t.Error("a part without a fast value went the fast way")
	}
	it.fast = []*string{&half, &half}
	if m, ok := fastMark(it, []string{"1/2", "0.4"}); !ok || m.Result != marker.Wrong || !m.Fast {
		t.Errorf("two parts: %+v %v", m, ok)
	}
	it.Form = "free"
	if _, ok := fastMark(it, []string{"1/2", "1/2"}); ok {
		t.Error("another form went the fast way")
	}
	if TimeLimit(1) != 5*time.Minute || TimeLimit(6) != 20*time.Minute || TimeLimit(10) != 30*time.Minute {
		t.Errorf("time limits: %v %v %v", TimeLimit(1), TimeLimit(6), TimeLimit(10))
	}
}
