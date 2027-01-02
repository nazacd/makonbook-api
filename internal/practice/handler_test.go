package practice

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestHandler(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	now := time.Now().In(tashkent)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = people.Apply(ctx, tx, people.Snapshot{
		Today:            time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC),
		StudentsComplete: true,
		Offices:          []people.Office{{ID: 3, Name: "NOVZA"}},
		Groups: []people.Group{{ID: 100, Name: "SAT Math", Discipline: "SAT MATH", LearningType: "GROUP", OfficeID: 3,
			Schedule: []people.ScheduleItem{{ID: 1, BeginTime: 14 * time.Hour, EndTime: 15 * time.Hour, Weekdays: 1, TeacherIDs: []int32{10}}}}},
		Teachers: []people.Teacher{{ID: 10, FirstName: "Ali", LastName: "Valiyev", PhoneRaw: "+998901000010"}},
		Students: []people.Student{
			{ClientID: 1, FirstName: "S", LastName: "One", PhoneRaw: "+998902000001", StatusID: people.StatusStudying},
		},
		Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1, Weekdays: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := (Importer{Pool: pool}).Import(ctx, load(t, review(t, "DAY1", nil)), false); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, signingStore{memStore{}})
	if _, err := svc.Publish(ctx); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	authHandler := auth.NewHandler(auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher()), tashkent, false)
	authHandler.Register(mux)
	NewHandler(svc, tashkent, authHandler.Require).Register(mux)
	srv := httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(slog.New(slog.NewTextHandler(io.Discard, nil)))))
	defer srv.Close()
	do := func(method, path, token string, body any) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, rd)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	signIn := func(phone, password string) string {
		t.Helper()
		_, body := do("POST", "/v1/auth/login", "", map[string]string{"login": phone, "password": password, "device_id": "d"})
		token, _ := body["token"].(string)
		if status, body := do("POST", "/v1/auth/password", token, map[string]string{"current_password": password, "new_password": "a-good-password"}); status != http.StatusNoContent {
			t.Fatalf("sign in %s: %d %v", phone, status, body)
		}
		return token
	}
	student, teacher := signIn("+998902000001", "0001"), signIn("+998901000010", "0010")

	if status, _ := do("GET", "/v1/practice/tests", "", nil); status != http.StatusUnauthorized {
		t.Errorf("catalog signed out: %d", status)
	}
	status, body := do("GET", "/v1/practice/tests", student, nil)
	tests, _ := body["tests"].([]any)
	if status != http.StatusOK || len(tests) != 1 || tests[0].(map[string]any)["version"] != 1.0 {
		t.Fatalf("catalog: %d %v", status, body)
	}
	if status, body := do("GET", "/v1/practice/tests/DAY1/package", teacher, nil); status != http.StatusOK || body["package"].(map[string]any)["code"] != "DAY1" {
		t.Errorf("package: %d %v", status, body)
	}
	for path, want := range map[string]int{"/v1/practice/tests/DAY2/package": 404, "/v1/practice/tests/DAY1/package?version=2": 404,
		"/v1/practice/tests/DAY1/package?version=x": 400} {
		if status, _ := do("GET", path, student, nil); status != want {
			t.Errorf("%s: %d, want %d", path, status, want)
		}
	}

	attempt := map[string]any{"id": "3f2b8a6e-1c4d-4e5f-9a0b-1c2d3e4f5a6b", "test": "DAY1", "version": 1, "sections": []string{"math"},
		"started_at": "2026-10-20T09:00:00Z", "finished_at": "2026-10-20T10:10:00Z",
		"answers": []map[string]any{{"subject": "math", "module": 1, "position": 1, "answer": "B", "seconds": 40}}}
	// A teacher tries it too: their attempt is theirs, and in no list or figure below.
	tried := maps.Clone(attempt)
	tried["id"] = "9c0d1e2f-3a4b-4c5d-8e6f-7a8b9c0d1e2f"
	if status, body := do("POST", "/v1/practice/attempts", teacher, tried); status != http.StatusOK {
		t.Errorf("a teacher's attempt: %d %v", status, body)
	}
	if status, body := do("GET", "/v1/me/practice/attempts", teacher, nil); status != http.StatusOK || len(body["attempts"].([]any)) != 1 {
		t.Errorf("a teacher's attempts: %d %v", status, body)
	}
	if status, _ := do("GET", "/v1/me/parked", teacher, nil); status != http.StatusForbidden {
		t.Errorf("a teacher's questions for a teacher: %d", status)
	}
	for range 2 {
		status, body := do("POST", "/v1/practice/attempts", student, attempt)
		if scores, _ := body["scores"].(map[string]any); status != http.StatusOK || scores["math"].(map[string]any)["raw"] != 1.0 {
			t.Errorf("attempt: %d %v", status, body)
		}
	}
	attempt["id"], attempt["version"] = "7d1e2f3a-4b5c-4d6e-8f70-8192a3b4c5d6", 5
	if status, body := do("POST", "/v1/practice/attempts", student, attempt); status != http.StatusUnprocessableEntity || body["error"].(map[string]any)["code"] != CodeInvalidAttempt {
		t.Errorf("a version that doesn't exist: %d %v", status, body)
	}
	if status, body := do("GET", "/v1/me/practice/attempts", student, nil); status != http.StatusOK || len(body["attempts"].([]any)) != 1 {
		t.Errorf("my attempts: %d %v", status, body)
	}
	status, body = do("GET", "/v1/practice/tests/DAY1/stats", teacher, nil)
	if qs, _ := body["questions"].([]any); status != http.StatusOK || len(qs) != 98 ||
		qs[54].(map[string]any)["answered"] != 1.0 || qs[54].(map[string]any)["correct"] != 1.0 {
		t.Errorf("stats: %d %v", status, body)
	}
	if status, body := do("GET", "/v1/practice/tests/DAY2/stats", student, nil); status != http.StatusNotFound || body["error"].(map[string]any)["code"] != CodeTestNotFound {
		t.Errorf("stats of an unknown test: %d %v", status, body)
	}
	if status, _ := do("GET", "/v1/practice/tests/DAY1/stats", "", nil); status != http.StatusUnauthorized {
		t.Errorf("stats signed out: %d", status)
	}

	// Ask later.
	pkg, _ := svc.LatestPackage(ctx, "DAY1")
	parked := map[string]any{"test": "DAY1", "version": 1, "subject": "math", "module": 1, "position": 1,
		"question_id": pkg.Sections[1].Modules[0].Questions[0].ID, "folder": "Algebra", "reason": "didnt_understand", "note": "", "fix": "", "status": "waiting"}
	const parkedPath = "/v1/me/parked/5c4d3e2f-1a0b-4c9d-8e7f-6a5b4c3d2e1f"
	if status, _ := do("PUT", parkedPath, teacher, parked); status != http.StatusForbidden {
		t.Errorf("a teacher parks: %d", status)
	}
	if status, body := do("PUT", parkedPath, student, parked); status != http.StatusOK || body["folder"] != "Algebra" || body["question_id"] != parked["question_id"] {
		t.Errorf("park: %d %v", status, body)
	}
	parked["reason"] = "bored"
	if status, body := do("PUT", parkedPath, student, parked); status != http.StatusUnprocessableEntity || body["error"].(map[string]any)["code"] != CodeInvalidParked {
		t.Errorf("a wrong reason: %d %v", status, body)
	}
	if status, body := do("GET", "/v1/me/parked", student, nil); status != http.StatusOK || len(body["items"].([]any)) != 1 {
		t.Errorf("my parked: %d %v", status, body)
	}
	status, body = do("GET", "/v1/teacher/groups/100/parked", teacher, nil)
	if items, _ := body["items"].([]any); status != http.StatusOK || len(items) != 1 || items[0].(map[string]any)["student"].(map[string]any)["id"] != 1.0 {
		t.Errorf("group parked: %d %v", status, body)
	}
	for path, token := range map[string]string{"/v1/teacher/groups/100/parked": student, "/v1/teacher/groups/999/parked": teacher} {
		if status, _ := do("GET", path, token, nil); status != http.StatusForbidden {
			t.Errorf("%s: %d", path, status)
		}
	}
	if status, _ := do("DELETE", parkedPath, student, nil); status != http.StatusNoContent {
		t.Errorf("delete parked: %d", status)
	}
	if status, _ := do("DELETE", parkedPath, student, nil); status != http.StatusNotFound {
		t.Errorf("delete parked again: %d", status)
	}

	// Report an issue.
	report := map[string]any{"id": "6b5a4c3d-2e1f-4a0b-9c8d-7e6f5a4b3c2d", "test": "DAY1", "version": 1, "subject": "math", "module": 1,
		"position": 1, "question_id": parked["question_id"], "kind": "question", "reason": "typo", "text": "A typo in choice C."}
	if status, _ := do("POST", "/v1/practice/reports", teacher, report); status != http.StatusForbidden {
		t.Errorf("a teacher reports: %d", status)
	}
	for _, want := range []int{http.StatusCreated, http.StatusOK} {
		if status, body := do("POST", "/v1/practice/reports", student, report); status != want || body["id"] != report["id"] {
			t.Errorf("report: %d %v, want %d", status, body, want)
		}
	}
	report["id"], report["kind"] = "1c2d3e4f-5a6b-4c7d-8e9f-0a1b2c3d4e5f", "bug"
	if status, body := do("POST", "/v1/practice/reports", student, report); status != http.StatusUnprocessableEntity || body["error"].(map[string]any)["code"] != CodeInvalidReport {
		t.Errorf("a wrong kind: %d %v", status, body)
	}

	// Goals.
	if status, body := do("GET", "/v1/me/goals", student, nil); status != http.StatusOK || len(body) != 7 || body["target_total"] != nil || body["university"] != nil || body["updated_at"] != nil {
		t.Errorf("goals never set: %d %v", status, body)
	}
	exam := now.AddDate(0, 1, 0).Format("2006-01-02")
	goals := map[string]any{"target_math": 700, "target_rw": 650, "exam_date": exam}
	if status, _ := do("PUT", "/v1/me/goals", teacher, goals); status != http.StatusForbidden {
		t.Errorf("a teacher's goals: %d", status)
	}
	if status, body := do("PUT", "/v1/me/goals", student, goals); status != http.StatusOK || body["target_total"] != 1350.0 || body["exam_date"] != exam {
		t.Errorf("set goals: %d %v", status, body)
	}
	goals["exam_date"] = now.AddDate(0, 0, -1).Format("2006-01-02")
	if status, body := do("PUT", "/v1/me/goals", student, goals); status != http.StatusUnprocessableEntity || body["error"].(map[string]any)["code"] != CodeInvalidGoals {
		t.Errorf("an exam in the past: %d %v", status, body)
	}
	if status, body := do("GET", "/v1/me/goals", student, nil); status != http.StatusOK || body["target_math"] != 700.0 || body["exam_date"] != exam {
		t.Errorf("goals: %d %v", status, body)
	}
	status, body = do("GET", "/v1/teacher/groups/100/practice", teacher, nil)
	if students, _ := body["students"].([]any); status != http.StatusOK || len(students) != 1 ||
		len(students[0].(map[string]any)["attempts"].([]any)) != 1 {
		t.Errorf("group practice: %d %v", status, body)
	}
	for path, token := range map[string]string{"/v1/teacher/groups/100/practice": student, "/v1/teacher/groups/999/practice": teacher} {
		if status, _ := do("GET", path, token, nil); status != http.StatusForbidden {
			t.Errorf("%s: %d", path, status)
		}
	}
}
