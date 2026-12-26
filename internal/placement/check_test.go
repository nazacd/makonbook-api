package placement

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestChecks(t *testing.T) {
	for _, subject := range []string{"math", "english"} {
		questions := bank(subject)
		if len(questions) != 50 {
			t.Fatal(subject)
		}
		answers := map[int]string{}
		for i, q := range questions {
			if q.ID != i+1 {
				t.Fatal(q.ID)
			}
			if v, ok := q.Correct.(string); ok {
				answers[q.ID] = v
			} else {
				v, _ := json.Marshal(q.Correct)
				answers[q.ID] = string(v)
			}
		}
		if score, level := grade(questions, answers); score != 800 || level != "advanced" {
			t.Fatal(subject, score, level)
		}
		if score, level := grade(questions, nil); score != 200 || level != "foundation" {
			t.Fatal(subject, score, level)
		}
	}
	if !(question{Correct: 0.375}).right("3/8") {
		t.Fatal("fraction")
	}
}
func TestFlow(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	svc := auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher())
	login := func(phone string) string {
		id, err := people.CreateSelfStudent(ctx, pool, "Test", "Student", phone)
		if err != nil {
			t.Fatal(err)
		}
		hash, err := auth.NewHasher().Hash("test-password")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, `INSERT INTO credentials(person_kind,person_id,password_hash,password_changed_at)VALUES('student',$1,$2,now())`, id, hash); err != nil {
			t.Fatal(err)
		}
		session, err := svc.Login(ctx, phone, "test-password", "web")
		if err != nil {
			t.Fatal(err)
		}
		return session.Token
	}
	token := login("+998935550010")
	other := login("+998935550011")
	mux := http.NewServeMux()
	Register(mux, pool, auth.NewHandler(svc, time.UTC, false).RequireContent, func(next http.HandlerFunc) http.HandlerFunc { return next }, false)
	do := func(path, body, token string, status int) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/v1/"+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	do("placement/start", `{"subject":"english"}`, "", 422)
	do("placement/start", `{"subject":"english","qr":true}`, "", 201)
	if got := do("admin/placement", "", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	body := do("placement/start", `{"subject":"math","phone":"+998935550010","first":"Test","last":"Student"}`, "", 201)
	if strings.Contains(body, `"correct":`) {
		t.Fatal("answer key exposed")
	}
	var start struct{ Ticket string }
	if err := json.Unmarshal([]byte(body), &start); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(do("admin/placement", "", "", 200), "Test") {
		t.Fatal("missing lead")
	}
	claim := `{"ticket":"` + start.Ticket + `"}`
	do("me/placement/claim", claim, token, 404)
	res := do("placement/finish", `{"ticket":"`+start.Ticket+`","answers":{"1":"A"}}`, "", 200)
	if res != do("placement/finish", claim, "", 200) {
		t.Fatal("result changed on retry")
	}
	do("me/placement/claim", claim, "", 401)
	do("me/placement/claim", claim, token, 200)
	do("me/placement/claim", claim, token, 200)
	do("me/placement/claim", claim, other, 404)
	var reviews []review
	if err := json.Unmarshal([]byte(do("me/placement", "", token, 200)), &reviews); err != nil || len(reviews) != 1 || len(reviews[0].Missed) != 49 {
		t.Fatal("review", err)
	}
	if strings.TrimSpace(do("me/placement", "", other, 200)) != "[]" {
		t.Fatal("cross-student leak")
	}
}
