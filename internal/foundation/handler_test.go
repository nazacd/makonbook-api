package foundation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestFoundation(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	now := time.Now().In(tashkent)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	// Stop logos: the stop logos' index first, then the universities'.
	static := func(m map[string]string) LogoSource {
		return func(context.Context) (map[string]string, error) { return m, nil }
	}
	svc := NewService(pool).WithLogos(static(map[string]string{"example-university": "/v1/logos/example-university?v=1"}),
		static(map[string]string{"example-university": "/elsewhere", "harbour-institute": "/v1/universities/harbour-institute/logo?v=2"}))
	final := ImportOptions{MinStatus: "final"}
	if us, err := svc.Universities(ctx); err != nil || us != nil {
		t.Fatalf("no course, no universities: %v %v", us, err)
	}
	if live, err := svc.Live(ctx, CourseID); err != nil || live {
		t.Fatalf("nothing imported, not live: %v %v", live, err)
	}

	// Nothing imported yet.
	if _, err := svc.Map(ctx, Who{Kind: people.KindStudent, ID: 1}, CourseID); !errors.Is(err, ErrNoCourse) {
		t.Fatalf("no course yet: %v", err)
	}

	// A bad package stores nothing.
	bad := fixture()
	bad.Lessons[0].Practice.Classwork = []string{"B1-99-9999"}
	var invalid *InvalidError
	if _, err := svc.Import(ctx, bad, final); !errors.As(err, &invalid) {
		t.Fatalf("a bad package: %v", err)
	}
	if vs, _ := svc.Versions(ctx); len(vs) != 0 {
		t.Fatalf("a bad package stored something: %v", vs)
	}

	// Import, the same again, then a changed package.
	done, err := svc.Import(ctx, fixture(), final)
	if err != nil || done.Version != 1 || !done.Changed || done.Lessons != 4 || done.Figures != 1 {
		t.Fatalf("first import: %+v %v", done, err)
	}
	if done, err := svc.Import(ctx, fixture(), final); err != nil || done.Version != 1 || done.Changed {
		t.Fatalf("the same package: %+v %v", done, err)
	}
	changed := fixture()
	changed.Hash = strings.Repeat("2", 64)
	changed.Lessons[0].Title = "Lesson one, rewritten"
	if done, err := svc.Import(ctx, changed, final); err != nil || done.Version != 2 || !done.Changed {
		t.Fatalf("a changed package: %+v %v", done, err)
	}
	if live, err := svc.Live(ctx, CourseID); err != nil || !live {
		t.Errorf("imported, live: %v %v", live, err)
	}
	if vs, _ := svc.Versions(ctx); len(vs) != 2 || vs[0].Version != 2 || vs[0].Lessons != 4 || vs[0].Items != int32(len(changed.Items)) {
		t.Fatalf("versions: %+v", vs)
	}

	// People: an enrolled student, a teacher, a registered (free) student.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = people.Apply(ctx, tx, people.Snapshot{
		Today: today, StudentsComplete: true, Offices: []people.Office{{ID: 3, Name: "NOVZA"}},
		Groups: []people.Group{{ID: 100, Name: "Foundation Math 1", Discipline: "FOUNDATION MATH", LearningType: "GROUP", OfficeID: 3,
			Schedule: []people.ScheduleItem{{ID: 1, BeginDate: today.AddDate(0, 0, -30), BeginTime: 14 * time.Hour, EndTime: 15 * time.Hour, Weekdays: 1, TeacherIDs: []int32{10}}}}},
		Teachers:    []people.Teacher{{ID: 10, FirstName: "Ali", LastName: "Valiyev", PhoneRaw: "+998901000010"}},
		Students:    []people.Student{{ClientID: 1, FirstName: "S", LastName: "One", PhoneRaw: "+998902000001", StatusID: people.StatusStudying}},
		Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1, Weekdays: 1}},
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
	type reply struct {
		status int
		raw    string
		body   map[string]any
	}
	do := func(path, token string) reply {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return reply{resp.StatusCode, string(b), out}
	}
	login := func(name, password string, change bool) string {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/auth/login",
			strings.NewReader(`{"login":"`+name+`","password":"`+password+`","device_id":"d"}`))
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out struct{ Token string }
		_ = json.NewDecoder(resp.Body).Decode(&out)
		_ = resp.Body.Close()
		if out.Token == "" {
			t.Fatalf("login %s failed", name)
		}
		if change {
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/auth/password",
				strings.NewReader(`{"current_password":"`+password+`","new_password":"a-good-password"}`))
			req.Header.Set("Authorization", "Bearer "+out.Token)
			resp, err := srv.Client().Do(req)
			if err != nil || resp.StatusCode != http.StatusNoContent {
				t.Fatalf("password %s: %v %v", name, err, resp)
			}
			_ = resp.Body.Close()
		}
		return out.Token
	}
	student, teacher := login("+998902000001", "0001", true), login("+998901000010", "0010", true)
	registered := login("+998935550010", "a-good-password", false)

	if r := do("/v1/me/foundation", ""); r.status != http.StatusUnauthorized {
		t.Errorf("signed out: %d", r.status)
	}

	// The map: the live version, every unit and lesson; a free account's
	// lessons past the third are locked.
	r := do("/v1/me/foundation", student)
	units, _ := r.body["units"].([]any)
	if r.status != http.StatusOK || r.body["version"] != 2.0 || len(units) != 2 || r.body["free_lessons"] != nil {
		t.Fatalf("the map: %d %s", r.status, r.raw)
	}
	// The course is the student's own: their group is a Foundation group (spec 41.5).
	if r.body["yours"] != true || r.body["group_name"] != "Foundation Math 1" {
		t.Errorf("an enrolled student's course: %v %v", r.body["yours"], r.body["group_name"])
	}
	course, _ := r.body["course"].(map[string]any)
	first, _ := units[0].(map[string]any)["lessons"].([]any)
	if course["id"] != CourseID || first[0].(map[string]any)["title"] != "Lesson one, rewritten" ||
		first[0].(map[string]any)["state"] != StateOpen || units[0].(map[string]any)["checkpoint"].(map[string]any)["pass_percent"] != 80.0 {
		t.Errorf("the map's content: %s", r.raw)
	}
	stop0, _ := units[0].(map[string]any)["stop"].(map[string]any)
	stop1, _ := units[1].(map[string]any)["stop"].(map[string]any)
	if stop0["logo_url"] != "/v1/logos/example-university?v=1" || stop0["city"] != "Example" || stop1["logo_url"] != "/v1/universities/harbour-institute/logo?v=2" {
		t.Errorf("the stops' logos: %v %v", stop0, stop1)
	}
	if us, err := svc.Universities(ctx); err != nil || !slices.Equal(us, []string{"Example University", "The Harbour Institute"}) {
		t.Errorf("the course's universities: %v %v", us, err)
	}
	countries, _ := r.body["countries"].([]any)
	if countries[0].(map[string]any)["code"] != "uz" || countries[1].(map[string]any)["code"] != nil {
		t.Errorf("country codes: %v", countries)
	}
	r = do("/v1/me/foundation", registered)
	if r.body["yours"] != false || r.body["group_name"] != nil {
		t.Errorf("a free account that didn't choose Foundation: %v %v", r.body["yours"], r.body["group_name"])
	}
	// Foundation Math chosen in onboarding (the old roadmap's id) means this course.
	if _, err := pool.Exec(ctx, `INSERT INTO roadmap_choices (student_client_id, roadmap_id) VALUES ($1, 'math-foundation')`, free); err != nil {
		t.Fatal(err)
	}
	r = do("/v1/me/foundation", registered)
	if r.body["yours"] != true || r.body["group_name"] != nil {
		t.Errorf("a free account that chose Foundation: %v %v", r.body["yours"], r.body["group_name"])
	}
	units, _ = r.body["units"].([]any)
	last, _ := units[1].(map[string]any)["lessons"].([]any)
	if r.body["free_lessons"] != 3.0 || last[0].(map[string]any)["state"] != StateLocked || last[0].(map[string]any)["lock"] != LockPreviousLesson ||
		last[1].(map[string]any)["state"] != StateLocked || last[1].(map[string]any)["lock"] != LockEnrolledOnly {
		t.Errorf("a free account's map: %s", r.raw)
	}

	// A student's lesson: the exercises as printed, worked examples with
	// their answers, nothing else answered, no teacher notes, no machine check.
	r = do("/v1/me/foundation/lessons/l-1", student)
	if r.status != http.StatusOK {
		t.Fatalf("a student's lesson: %d %s", r.status, r.raw)
	}
	items, _ := r.body["items"].(map[string]any)
	if len(items) != 6 || r.body["next"] != "l-2" || r.body["previous"] != nil ||
		r.body["unit"].(map[string]any)["id"] != "u-1" || r.body["figures"].(map[string]any)["figures/lessons/l-1-a.svg"] == nil {
		t.Errorf("a student's lesson: %s", r.raw)
	}
	if items["B1-01-0001"].(map[string]any)["answer"] != `\(2\)` {
		t.Errorf("a worked example's answer is missing: %v", items["B1-01-0001"])
	}
	for _, id := range []string{"B1-01-0002", "B1-01-0003", "B1-01-0004", "B1-01-0005"} {
		if _, has := items[id].(map[string]any)["answer"]; has {
			t.Errorf("a student sees the answer of %s", id)
		}
	}
	for _, leak := range []string{`"teacher":`, `"reveal"`, `"sym"`, `"note"`, "Count.", "Write it.", `"task"`} {
		if strings.Contains(r.raw, leak) {
			t.Errorf("a student's lesson holds %s", leak)
		}
	}

	// Hint and solution of a "your turn" exercise, on request; not for other items.
	r = do("/v1/me/foundation/lessons/l-1/items/B1-01-0002/reveal", student)
	if r.status != http.StatusOK || r.body["hint"] != "Count." || r.body["answer"] != `\(4\)` {
		t.Errorf("reveal: %d %s", r.status, r.raw)
	}
	if r := do("/v1/me/foundation/lessons/l-1/items/B1-01-0003/reveal", student); r.status != http.StatusNotFound {
		t.Errorf("reveal of class work: %d %s", r.status, r.raw)
	}

	// A free account past its limit; unknown lessons.
	if r := do("/v1/me/foundation/lessons/l-4", registered); r.status != http.StatusForbidden || !strings.Contains(r.raw, CodeEnrolledOnly) {
		t.Errorf("a free account past the limit: %d %s", r.status, r.raw)
	}
	if r := do("/v1/me/foundation/lessons/l-4/items/B1-01-0017/reveal", registered); r.status != http.StatusForbidden {
		t.Errorf("a free account's reveal past the limit: %d %s", r.status, r.raw)
	}
	if r := do("/v1/me/foundation/lessons/l-1", registered); r.status != http.StatusOK {
		t.Errorf("a free account's first lesson: %d", r.status)
	}
	if r := do("/v1/me/foundation/lessons/l-3", registered); r.status != http.StatusForbidden || !strings.Contains(r.raw, CodeLessonLocked) {
		t.Errorf("a free account's third lesson before the second is done: %d %s", r.status, r.raw)
	}
	if r := do("/v1/me/foundation/lessons/nope", student); r.status != http.StatusNotFound {
		t.Errorf("an unknown lesson: %d", r.status)
	}

	// The teacher's lesson: notes, hints and solutions, every answer; not for students.
	if r := do("/v1/teacher/foundation/lessons/l-1", student); r.status != http.StatusForbidden {
		t.Errorf("a student asks for the teacher's lesson: %d", r.status)
	}
	if r := do("/v1/me/foundation", teacher); r.status != http.StatusOK || r.body["yours"] != false || r.body["done_lessons"] != nil {
		t.Errorf("a teacher's map: %d %v %v", r.status, r.body["yours"], r.body["done_lessons"])
	}
	r = do("/v1/teacher/foundation/lessons/l-1", teacher)
	items, _ = r.body["items"].(map[string]any)
	if r.status != http.StatusOK || r.body["teacher"] == nil || r.body["reveal"] == nil ||
		items["B1-01-0005"].(map[string]any)["answer"] != `\(10\)` || items["B1-01-0005"].(map[string]any)["note"] != "note B1-01-0005" ||
		strings.Contains(r.raw, `"sym"`) || strings.Contains(r.raw, `"task"`) {
		t.Errorf("the teacher's lesson: %d %s", r.status, r.raw)
	}
}
