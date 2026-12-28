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
		questions := loadBank(subject, "school1")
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
	for _, online := range []bool{true, false} {
		payload, _ := json.Marshal(map[string]any{"online": online, "subject": "math", "phone": "+998935550010", "first": "Student", "last": "Test"})
		firstBody := do("placement/start", string(payload), "", 201)
		var part struct {
			Ticket     string
			Questions  []question
			HasNext    bool
			Calculator bool
		}
		if err := json.Unmarshal([]byte(firstBody), &part); err != nil || !part.HasNext || part.Calculator || len(part.Questions) != 28 && online {
			t.Fatal("first", err)
		}
		id := 26
		if online {
			id = 7
		}
		key := part.Ticket
		perform := func(action string, answers map[int]string, status int) string {
			b, _ := json.Marshal(map[string]any{"ticket": key, "answers": answers})
			return do("placement/"+action, string(b), "", status)
		}
		perform("finish", map[int]string{id: "63"}, 422)
		body := perform("lock", map[int]string{1: "A"}, 200)
		if strings.Contains(body, `"correct":`) || json.Unmarshal([]byte(body), &part) != nil || !part.Calculator || part.HasNext || part.Questions[0].ID != id {
			t.Fatal("second")
		}
		perform("lock", map[int]string{1: "B"}, 200)
		perform("finish", map[int]string{1: "C"}, 422)
		resultBody := perform("finish", map[int]string{id: "63"}, 200)
		var got result
		if json.Unmarshal([]byte(resultBody), &got) != nil || got.Breakdown.First.Correct != 1 || online && (got.Score != nil || got.Breakdown.Second.Correct != 1) {
			t.Fatal(resultBody)
		}
		perform("lock", nil, 409)
		if perform("finish", nil, 200) != resultBody {
			t.Fatal("retry")
		}
	}
	do("placement/start", `{"subject":"english"}`, "", 422)
	do("placement/start", `{"subject":"english","qr":true}`, "", 201)
	if got := do("admin/placement?department=online", "", "", 200); strings.Count(got, `"online":true`) != 1 || strings.Contains(got, `"online":false`) {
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

func TestOnlineKeys(t *testing.T) {
	for _, s := range []struct {
		subject         string
		count, top, min int
	}{{"math", 38, 750, 14}, {"english", 27, 700, 10}} {
		qs := loadBank(s.subject, "online1")
		if len(qs) != s.count {
			t.Fatal(s.subject, len(qs))
		}
		a := map[int]string{}
		for i, q := range qs {
			if q.ID != i+1 || q.Question == "" {
				t.Fatal(q.ID)
			}
			v := q.Correct.(string)
			if q.Options != nil && (len(q.Options) != 4 || q.Options[v] == "") {
				t.Fatal(q.ID)
			}
			a[q.ID] = v
			score, level, _ := evaluate("online1", s.subject, a)
			if q.ID < s.min && (score != nil || level != "foundation") {
				t.Fatal(q.ID)
			}
			if q.ID == s.min && (score == nil || *score != 500) {
				t.Fatal(q.ID)
			}
			if q.ID == s.count && (*score != s.top || level != "advanced") {
				t.Fatal(s.subject, score)
			}
		}
		if s.subject == "english" && (a[13] != "B" || a[27] != "C") {
			t.Fatal(a)
		}
	}
}

func TestSections(t *testing.T) {
	for version, expected := range map[string]int{"online1": 10, "school1": 12} {
		first := section(version, "math", false, time.Now())["questions"].([]question)
		second := section(version, "math", true, time.Now())["questions"].([]question)
		if len(second) != expected || len(first)+len(second) != len(loadBank("math", version)) {
			t.Fatal(version)
		}
		seen := map[int]bool{}
		for _, q := range append(first, second...) {
			if seen[q.ID] || q.Correct != nil || q.Explanation != "" {
				t.Fatal(version, q.ID)
			}
			seen[q.ID] = true
		}
		if section(version, "english", false, time.Now())["hasNext"] != false {
			t.Fatal("English must be single section")
		}
	}
}
