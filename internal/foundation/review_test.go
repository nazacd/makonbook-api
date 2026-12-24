package foundation

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// smallEnv is the course p with one Foundation group (100: teacher 10,
// student 1, learning lesson 1) and the fake marker; it returns the
// student's token.
func smallEnv(t *testing.T, p *Package) (*env, string) {
	t.Helper()
	pool := testdb.New(t)
	ctx := t.Context()
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	now := time.Now().In(tashkent)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var down atomic.Bool
	var calls atomic.Int32
	fake := fakeMarker(t, &down, &calls)
	t.Cleanup(fake.Close)
	svc := NewService(pool).WithLocation(tashkent).WithMarker(marker.New(fake.URL, 100))
	if _, err := svc.Import(ctx, p, ImportOptions{MinStatus: "final"}); err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err = people.Apply(ctx, tx, people.Snapshot{
		Today: today, StudentsComplete: true, Offices: []people.Office{{ID: 3, Name: "NOVZA"}},
		Groups: []people.Group{{ID: 100, Name: "Foundation Math 1", Discipline: "FOUNDATION MATH", LearningType: "GROUP", OfficeID: 3,
			// Begun before the lesson flow: seeded from the old count (lesson 1 learning).
			Schedule: []people.ScheduleItem{{ID: 1, BeginDate: today.AddDate(0, 0, -30), BeginTime: 14 * time.Hour, EndTime: 15 * time.Hour, Weekdays: 127, TeacherIDs: []int32{10}}}}},
		Teachers:    []people.Teacher{{ID: 10, FirstName: "Ali", LastName: "Valiyev", PhoneRaw: "+998901000010"}},
		Students:    []people.Student{{ClientID: 1, FirstName: "S", LastName: "One", PhoneRaw: "+998902000001", StatusID: people.StatusStudying}},
		Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1, Weekdays: 127}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	authHandler := auth.NewHandler(auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher()), tashkent, false)
	authHandler.Register(mux)
	NewHandler(svc, authHandler.Require, authHandler.RequireContent).Register(mux)
	srv := httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(slog.New(slog.NewTextHandler(io.Discard, nil)))))
	t.Cleanup(srv.Close)
	e := &env{t: t, ctx: ctx, pool: pool, srv: srv, svc: svc, today: today}
	return e, e.login("+998902000001", "0001", true)
}

// start starts (or resumes) a practice of lesson 1.
func (e *env) start(token, kind string) reply {
	e.t.Helper()
	r := e.do(http.MethodPost, "/v1/me/foundation/attempts", token, `{"kind":"`+kind+`","place":"l-1"}`)
	if r.status != http.StatusOK {
		e.t.Fatalf("start %s: %d %s", kind, r.status, r.raw)
	}
	return r
}

func ids(r reply) []string {
	var out []string
	for id := range itemsOf(r) {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// failLevelCheck takes lesson 1's level check and gets it wrong.
func (e *env) failLevelCheck(token string) {
	e.t.Helper()
	r := e.start(token, KindLevelCheck)
	if r := e.do(http.MethodPost, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/submit", token, `{"answers":{"B1-01-0005":["1"]}}`); r.status != http.StatusOK {
		e.t.Fatalf("submit: %d %s", r.status, r.raw)
	}
}

// Retakes never draw an exercise of extra homework (whose answers its own
// pace shows): with the pool all in extra homework, the retake keeps its item.
func TestRetakeNotFromExtraHomework(t *testing.T) {
	p := fixture()
	p.Lessons[0].Practice.HomeworkExtra = []string{"B1-01-0101", "B1-01-0102"}
	e, one := smallEnv(t, p)
	e.failLevelCheck(one)
	if got := ids(e.start(one, KindLevelCheck)); !slices.Equal(got, []string{"B1-01-0005"}) {
		t.Errorf("the retake took %v", got)
	}
	if r := e.do(http.MethodPost, "/v1/me/foundation/attempts", one, `{"kind":"extra_practice","place":"l-1"}`); r.status != http.StatusConflict {
		t.Errorf("extra practice from extra homework: %d %s", r.status, r.raw)
	}
}

// Extra practice never holds an exercise of an open attempt (the retake's),
// and an own-pace set keeps back the answer of an exercise in an open test.
func TestNoAnswerOfAnOpenTest(t *testing.T) {
	e, one := smallEnv(t, fixture())
	e.failLevelCheck(one)
	retake := e.start(one, KindLevelCheck)
	swapped := ids(retake)[0]
	if swapped != "B1-01-0101" && swapped != "B1-01-0102" {
		t.Fatalf("the retake's item: %s", swapped)
	}
	if got := ids(e.start(one, KindExtraPractice)); len(got) != 1 || got[0] == swapped {
		t.Errorf("extra practice beside the open retake: %v (retake %s)", got, swapped)
	}
	// Defence in depth: an own-pace attempt that holds the retake's item
	// (the course never makes one) shows no answer until the retake is in.
	e.exec(`INSERT INTO foundation_attempts (student_client_id, course, place, kind, version, item_ids, state)
		VALUES (1, $1, 'l-1', 'homework_extra', 1, ARRAY[$2::text], '{}')`, CourseID, swapped)
	var own string
	if err := e.pool.QueryRow(e.ctx, `SELECT id::text FROM foundation_attempts WHERE kind = 'homework_extra'`).Scan(&own); err != nil {
		t.Fatal(err)
	}
	check := func() reply {
		return e.do(http.MethodPost, "/v1/me/foundation/attempts/"+own+"/items/"+swapped+"/check", one, `{"parts":["1"]}`)
	}
	check()
	r := check()
	if st := stateOf(r, swapped); st["final"] != true || strings.Contains(r.raw, `"answer"`) {
		t.Errorf("the answer of an open test's exercise came out: %s", r.raw)
	}
	e.do(http.MethodPost, "/v1/me/foundation/attempts/"+retake.body["id"].(string)+"/submit", one, `{}`)
	if r := e.do(http.MethodGet, "/v1/me/foundation/attempts/"+own, one, ""); !strings.Contains(r.raw, `"answer"`) {
		t.Errorf("the answer stays hidden after the test: %s", r.raw)
	}
}

// Exercises of checkpoints (and month tests, later lessons' practice) that
// belong to a lesson's sets are never drawn for its extra practice.
func TestReservedNotDrawn(t *testing.T) {
	p := fixture()
	for _, id := range []string{"B1-01-0011", "B1-01-0023", "B1-01-0008"} { // checkpoint, month test, lesson 2's class work
		it := p.Items[id]
		it.Lesson, it.Step = "l-1", 1
		p.Items[id] = it
	}
	e, one := smallEnv(t, p)
	e.failLevelCheck(one)
	got := ids(e.start(one, KindExtraPractice))
	for _, id := range got {
		if id != "B1-01-0101" && id != "B1-01-0102" {
			t.Errorf("extra practice drew %s: %v", id, got)
		}
	}
}

// "Your turn" and own-pace checks that reach the marker share one limit;
// previews have their own, so typing never uses up the checks; the fast path
// and the cache don't count.
func TestMarkerLimit(t *testing.T) {
	e, one := smallEnv(t, fixture())
	e.svc.limiter, e.svc.previews = ratelimit.New(2, time.Minute), ratelimit.New(2, time.Minute)
	post := http.MethodPost
	preview := func(text string) reply {
		return e.do(post, "/v1/me/foundation/preview", one, `{"kind":"expression","text":"`+text+`"}`)
	}
	for _, text := range []string{"x+1", "x+2"} {
		if r := preview(text); r.status != http.StatusOK {
			t.Fatalf("preview: %d %s", r.status, r.raw)
		}
	}
	if r := preview("x+3"); r.status != http.StatusTooManyRequests || !strings.Contains(r.raw, httpx.CodeRateLimited) {
		t.Errorf("previews over their limit: %d %s", r.status, r.raw)
	}
	if r := preview("x+1"); r.status != http.StatusOK {
		t.Errorf("a cached preview: %d %s", r.status, r.raw)
	}
	cw := e.start(one, KindClasswork).body["id"].(string)
	check := func(answer string) reply {
		return e.do(post, "/v1/me/foundation/attempts/"+cw+"/items/B1-01-0003/check", one, `{"parts":["`+answer+`"]}`)
	}
	for _, answer := range []string{"form", "??"} { // the previews used none of these
		if r := check(answer); r.status != http.StatusOK {
			t.Fatalf("a check after many previews: %d %s", r.status, r.raw)
		}
	}
	if r := check("7"); r.status != http.StatusTooManyRequests || !strings.Contains(r.raw, httpx.CodeRateLimited) {
		t.Errorf("a check over the limit: %d %s", r.status, r.raw)
	}
	if r := check("form"); r.status != http.StatusOK {
		t.Errorf("a cached check: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/lessons/l-1/items/B1-01-0002/check", one, `{"parts":["4"]}`); r.status != http.StatusOK {
		t.Errorf("a fast check: %d %s", r.status, r.raw)
	}
}

// Control characters are refused, not stored.
func TestControlCharacters(t *testing.T) {
	e, one := smallEnv(t, fixture())
	post := http.MethodPost
	for _, c := range []string{`\u0000`, `\u0007`, `\t`, `\u007f`} {
		if r := e.do(post, "/v1/me/foundation/lessons/l-1/items/B1-01-0002/check", one, `{"parts":["4`+c+`"]}`); r.status != http.StatusUnprocessableEntity ||
			!strings.Contains(r.raw, "parts.0") {
			t.Errorf("your turn with %s: %d %s", c, r.status, r.raw)
		}
	}
	if r := e.do(post, "/v1/me/foundation/preview", one, `{"kind":"number","text":"1\u0000"}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("preview with NUL: %d %s", r.status, r.raw)
	}
	lc := e.start(one, KindLevelCheck).body["id"].(string)
	if r := e.do(http.MethodPut, "/v1/me/foundation/attempts/"+lc+"/answers", one, `{"answers":{"B1-01-0005":["1\u0000"]}}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("save with NUL: %d %s", r.status, r.raw)
	}
}

// Every mark sends the book's answer, the corrected one for a book error
// (the fake marker refuses a mark whose answer isn't the check's).
func TestMarkSendsTheBookAnswer(t *testing.T) {
	p := fixture()
	it := p.Items["B1-01-0003"] // class work, marked by the marker; its check's answer is 6
	it.Answer, it.AnswerCorrected, it.Verified = `\(5\)`, `\(6\)`, "book-error"
	p.Items["B1-01-0003"] = it
	e, one := smallEnv(t, p)
	cw := e.start(one, KindClasswork).body["id"].(string)
	r := e.do(http.MethodPost, "/v1/me/foundation/attempts/"+cw+"/items/B1-01-0003/check", one, `{"parts":["6"]}`)
	if r.status != http.StatusOK || stateOf(r, "B1-01-0003")["result"] != marker.Right {
		t.Errorf("a mark of a book error: %d %s", r.status, r.raw)
	}
	if bookAnswer := (markItem{answer: ItemAnswer{Answer: `\(5\)`}}).bookAnswer(); bookAnswer != `\(5\)` {
		t.Errorf("without a correction: %q", bookAnswer)
	}
}
