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
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestRegistry(t *testing.T) {
	c, ok := Course("math", "foundation")
	if !ok || c.ID != CourseID || c.OldID != OldCourseID {
		t.Errorf("the Foundation course: %+v", c)
	}
	if c, ok := CourseByID("english-pre-sat-v2"); !ok || c.Subject != "english" || c.Level != "pre-sat" || c.OldID != "english-pre-sat" {
		t.Errorf("English Pre-SAT: %+v %v", c, ok)
	}
	if _, ok := CourseByID("math-foundation"); ok {
		t.Error("an old roadmap's id is not a course")
	}
	if c, ok := GroupCourse("PRE SAT MATH", ""); !ok || c.ID != "math-pre-sat-v2" {
		t.Errorf("a Pre-SAT group: %+v", c)
	}
	if c, ok := GroupCourse("SAT MATH", "Advanced"); !ok || c.ID != "math-advanced-v2" {
		t.Errorf("a group by HolliHop's level: %+v", c)
	}
	if webBase(CourseID) != "/foundation" || webBase("math-pre-sat-v2") != "/courses/math-pre-sat-v2" {
		t.Error("the web's paths")
	}
}

func TestGoMarked(t *testing.T) {
	p := preSAT()
	it := func(id string) markItem {
		x := p.Items[id]
		return markItem{ItemStudent: x.ItemStudent, key: x.Key, accepted: x.Accepted}
	}
	for _, c := range []struct {
		id, text, result, read string
	}{
		{"B1-01-0201", "c", marker.Right, "C"},
		{"B1-01-0201", " B ", marker.Wrong, "B"},
		{"B1-01-0201", "E", marker.Unreadable, ""},
		{"B1-01-0201", "C)", marker.Unreadable, ""},
		{"B1-01-0202", "7/2", marker.Right, `\frac{7}{2}`},
		{"B1-01-0202", "3,5", marker.Right, `\frac{7}{2}`},
		{"B1-01-0202", "3.50", marker.Right, `\frac{7}{2}`},
		{"B1-01-0202", "14/4", marker.Right, `\frac{7}{2}`},
		{"B1-01-0202", "3.", marker.Wrong, "3"},
		{"B1-01-0202", "-.5", marker.Wrong, `-\frac{1}{2}`},
		{"B1-01-0202", "3.4999", marker.Wrong, `\frac{34999}{10000}`},
		{"B1-01-0202", "x", marker.Unreadable, ""},
		{"B1-01-0202", "1/0", marker.Unreadable, ""},
	} {
		m, ok := goMark(it(c.id), []string{c.text})
		if !ok || m.Result != c.result || !m.Fast || m.Parts[0].Read != c.read {
			t.Errorf("%s %q: %+v %v", c.id, c.text, m, ok)
		}
	}
	if _, ok := goMark(it("B1-01-0201"), []string{"A", "B"}); ok {
		t.Error("two parts of a multiple choice item")
	}
	f := fixture()
	if _, ok := goMark(markItem{ItemStudent: f.Items["B1-01-0001"].ItemStudent}, []string{"2"}); ok {
		t.Error("a number item is not marked as a grid-in")
	}
}

// TestCourses: two courses live at once, each with its own versions, paths,
// groups, attempts and XP; the Foundation course keeps its paths.
func TestCourses(t *testing.T) {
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
	final := ImportOptions{MinStatus: "final"}
	if h, err := svc.Hidden(ctx); err != nil || len(h) != 0 {
		t.Fatalf("nothing live, nothing hidden: %v %v", h, err)
	}
	f, err := svc.Import(ctx, fixture(), final)
	if err != nil || f.Course != CourseID || f.Version != 1 {
		t.Fatalf("Foundation: %+v %v", f, err)
	}
	ps, err := svc.Import(ctx, preSAT(), final)
	if err != nil || ps.Course != "math-pre-sat-v2" || ps.Version != 2 || !ps.Changed {
		t.Fatalf("Pre-SAT: %+v %v", ps, err)
	}
	// The same Foundation package again changes nothing, though a version of
	// another course came after it.
	if again, err := svc.Import(ctx, fixture(), final); err != nil || again.Changed || again.Version != 1 {
		t.Fatalf("Foundation again: %+v %v", again, err)
	}
	if h, err := svc.Hidden(ctx); err != nil || !slices.Equal(h, []string{"math-foundation", "math-pre-sat"}) {
		t.Errorf("hidden roadmaps: %v %v", h, err)
	}
	if vs, _ := svc.Versions(ctx); len(vs) != 2 || vs[0].CourseID != CourseID || vs[1].CourseID != "math-pre-sat-v2" {
		t.Errorf("versions: %+v", vs)
	}

	// A Pre-SAT group (200: teacher 11, student 3) begun before the lesson
	// flow: only the Foundation course is seeded from the old count.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err = people.Apply(ctx, tx, people.Snapshot{
		Today: today, StudentsComplete: true, Offices: []people.Office{{ID: 3, Name: "NOVZA"}},
		Groups: []people.Group{{ID: 200, Name: "Pre SAT Math 1", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 3,
			Schedule: []people.ScheduleItem{{ID: 2, BeginDate: today.AddDate(0, 0, -30), BeginTime: 16 * time.Hour, EndTime: 17 * time.Hour,
				Weekdays: 127, TeacherIDs: []int32{11}}}}},
		Teachers:    []people.Teacher{{ID: 11, FirstName: "Bek", LastName: "Karimov", PhoneRaw: "+998901000011"}},
		Students:    []people.Student{{ClientID: 3, FirstName: "S", LastName: "Three", PhoneRaw: "+998902000003", StatusID: people.StatusStudying}},
		Enrollments: []people.Enrollment{{GroupID: 200, StudentClientID: 3, Weekdays: 127}},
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
	defer srv.Close()
	e := &env{t: t, ctx: ctx, pool: pool, srv: srv, svc: svc, today: today}
	student, teacher := e.login("+998902000003", "0003", true), e.login("+998901000011", "0011", true)
	const get, post = http.MethodGet, http.MethodPost
	const base = "/v1/me/courses/math-pre-sat-v2"

	// The list: both courses, the student's own marked.
	r := e.do(get, "/v1/me/courses", student, "")
	list, _ := r.body["courses"].([]any)
	if r.status != http.StatusOK || len(list) != 2 {
		t.Fatalf("courses: %d %s", r.status, r.raw)
	}
	fc, pc := list[0].(map[string]any), list[1].(map[string]any)
	if fc["id"] != CourseID || fc["yours"] != false || fc["web_path"] != "/foundation" ||
		pc["id"] != "math-pre-sat-v2" || pc["yours"] != true || pc["group_name"] != "Pre SAT Math 1" || pc["title"] != "Pre-SAT Math" ||
		pc["web_path"] != "/courses/math-pre-sat-v2" || pc["done_lessons"] != 0.0 {
		t.Errorf("courses: %s", r.raw)
	}
	// Unknown and not imported courses.
	if r := e.do(get, "/v1/me/courses/nope", student, ""); r.status != http.StatusNotFound || strings.Contains(r.raw, CodeNoCourse) {
		t.Errorf("no such course: %d %s", r.status, r.raw)
	}
	if r := e.do(get, "/v1/me/courses/english-foundation-v2", student, ""); r.status != http.StatusNotFound || !strings.Contains(r.raw, CodeNoCourse) {
		t.Errorf("a course not imported: %d %s", r.status, r.raw)
	}
	// Pre-SAT's map: nothing started for the group.
	r = e.do(get, base, student, "")
	if s, lock := lessonState(r, 0, 1); r.status != http.StatusOK || s != StateLocked || lock != LockNotStarted ||
		r.body["course"].(map[string]any)["id"] != "math-pre-sat-v2" || r.body["version"] != 2.0 {
		t.Fatalf("the Pre-SAT map: %d %s", r.status, r.raw)
	}
	// The Foundation course's own paths are Foundation's: the student has no group of it, so they go in order.
	r = e.do(get, "/v1/me/foundation", student, "")
	if s, _ := lessonState(r, 0, 0); s != StateOpen || r.body["yours"] != false || r.body["course"].(map[string]any)["id"] != CourseID {
		t.Errorf("Foundation for a Pre-SAT student: %s", r.raw)
	}
	// The group's teacher: on the course's paths only.
	if r := e.do(get, "/v1/teacher/groups/200/foundation", teacher, ""); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeNotFoundationGroup) {
		t.Errorf("a Pre-SAT group on Foundation's paths: %d %s", r.status, r.raw)
	}
	if r := e.do(get, "/v1/teacher/groups/200/courses/"+CourseID, teacher, ""); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeNotCourseGroup) {
		t.Errorf("a Pre-SAT group as a Foundation one: %d %s", r.status, r.raw)
	}
	r = e.do(get, "/v1/teacher/groups/200/courses/math-pre-sat-v2/flow", teacher, "")
	if r.status != http.StatusOK || r.body["seeded_lesson"] != nil || r.body["next"].(map[string]any)["start"] != "l-1" {
		t.Fatalf("the Pre-SAT flow: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/teacher/groups/200/courses/math-pre-sat-v2/flow/start", teacher, `{"place":"l-1"}`); r.status != http.StatusOK {
		t.Fatalf("start: %d %s", r.status, r.raw)
	}
	if r := e.do(get, "/v1/teacher/courses/math-pre-sat-v2/lessons/l-1", teacher, ""); r.status != http.StatusOK ||
		r.body["items"].(map[string]any)["B1-01-0201"].(map[string]any)["answer"] != "C" || r.body["passages"].(map[string]any)["P-01"] == nil {
		t.Errorf("the teacher's Pre-SAT lesson: %d %s", r.status, r.raw)
	}

	// Multiple choice and grid-in, marked in Go; the passage comes with them.
	r = e.do(get, base+"/lessons/l-1", student, "")
	if it := r.body["items"].(map[string]any)["B1-01-0201"].(map[string]any); r.status != http.StatusOK || it["passage"] != "P-01" ||
		len(it["choices"].([]any)) != 3 || it["answer"] != nil || strings.Contains(r.raw, `"key"`) || strings.Contains(r.raw, `"accepted"`) {
		t.Errorf("the student's Pre-SAT lesson: %d %s", r.status, r.raw)
	}
	r = e.do(post, base+"/attempts", student, `{"kind":"homework_extra","place":"l-1"}`)
	hw, _ := r.body["id"].(string)
	if r.status != http.StatusOK || r.body["course"] != "math-pre-sat-v2" || r.body["passages"].(map[string]any)["P-01"] == nil ||
		strings.Contains(r.raw, `"key"`) || strings.Contains(r.raw, "7/2") {
		t.Fatalf("Pre-SAT homework: %d %s", r.status, r.raw)
	}
	before := calls.Load()
	check := func(item, answer string) reply {
		return e.do(post, base+"/attempts/"+hw+"/items/"+item+"/check", student, `{"parts":["`+answer+`"]}`)
	}
	if r := check("B1-01-0201", "x"); r.status != http.StatusOK || stateOf(r, "B1-01-0201")["result"] != marker.Unreadable || stateOf(r, "B1-01-0201")["tries"] != 0.0 {
		t.Errorf("not a letter: %d %s", r.status, r.raw)
	}
	if r := check("B1-01-0201", "b"); stateOf(r, "B1-01-0201")["result"] != marker.Wrong || stateOf(r, "B1-01-0201")["tries"] != 1.0 {
		t.Errorf("a wrong letter: %s", r.raw)
	}
	if r := check("B1-01-0201", "c"); stateOf(r, "B1-01-0201")["final"] != true || itemsOf(r)["B1-01-0201"]["item"].(map[string]any)["answer"] != "C" {
		t.Errorf("the right letter: %s", r.raw)
	}
	if r := check("B1-01-0202", "3,5"); stateOf(r, "B1-01-0202")["result"] != marker.Right {
		t.Errorf("a grid-in: %s", r.raw)
	}
	if calls.Load() != before {
		t.Error("multiple choice or grid-in reached the marker")
	}
	if r := e.do(post, base+"/preview", student, `{"kind":"grid_in","text":"14/4"}`); r.body["read"] != `\frac{7}{2}` || calls.Load() != before {
		t.Errorf("a grid-in preview: %s", r.raw)
	}
	if r := e.do(post, base+"/preview", student, `{"kind":"mcq","text":"A"}`); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a multiple choice preview: %d", r.status)
	}
	// An attempt belongs to its course.
	if r := e.do(get, "/v1/me/foundation/attempts/"+hw, student, ""); r.status != http.StatusNotFound {
		t.Errorf("a Pre-SAT attempt on Foundation's path: %d", r.status)
	}
	if r := e.do(get, base+"/attempts/"+hw, student, ""); r.status != http.StatusOK {
		t.Errorf("the attempt on its course's path: %d", r.status)
	}
	if r := e.do(post, base+"/attempts/"+hw+"/items/B1-01-0103/self", student, `{"right":true}`); r.body["finished_at"] == nil {
		t.Errorf("the homework finished: %s", r.raw)
	}
	var key string
	if err := pool.QueryRow(ctx, `SELECT key FROM xp_events WHERE student_client_id = 3 AND kind = 'foundation' ORDER BY id LIMIT 1`).Scan(&key); err != nil ||
		key != "math-pre-sat-v2:homework_extra:l-1" {
		t.Errorf("Pre-SAT XP key: %q %v", key, err)
	}
	var answers int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM foundation_answers WHERE course = 'math-pre-sat-v2' AND fast`).Scan(&answers); err != nil || answers != 4 {
		t.Errorf("the answers kept under the course: %d %v", answers, err)
	}
}
