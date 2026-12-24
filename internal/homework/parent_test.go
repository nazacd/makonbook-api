package homework

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/parents"
)

// taughtApp says each check covers two lessons, taught five days and one day
// before it.
type taughtApp struct{}

func (taughtApp) GroupHomework(_ context.Context, _ int32, _ *time.Time, day time.Time, _ []foundation.CheckStudent) (*foundation.CheckHomework, error) {
	return &foundation.CheckHomework{Course: "math-foundation-v2", Lessons: []foundation.CheckLesson{
		{ID: "l-2", Number: 2, Title: "Fractions", Taught: day.AddDate(0, 0, -5)}, {ID: "l-3", Number: 3, Title: "Ratios", Taught: day.AddDate(0, 0, -1)}}}, nil
}

// The support teacher's list names each check's teachers and room.
func TestCheckPlaces(t *testing.T) {
	w, id := attached(t)
	want := []Person{{10, "Ali Valiyev"}}
	d, err := w.svc.Today(t.Context(), 20, time.Time{})
	if err != nil || len(d.Checks) != 1 || !reflect.DeepEqual(d.Checks[0].Teachers, want) || d.Checks[0].Room != "4" {
		t.Errorf("the list: %+v %v", d, err)
	}
	if c, err := w.svc.Check(t.Context(), 20, id); err != nil || !reflect.DeepEqual(c.Teachers, want) || c.Room != "4" {
		t.Errorf("the check: %+v %v", c, err)
	}
	if l, err := w.svc.AdminChecks(t.Context(), all, time.Time{}, nil); err != nil || len(l) != 1 || !reflect.DeepEqual(l[0].Teachers, want) || l[0].Room != "4" {
		t.Errorf("the panel's: %+v %v", l, err)
	}
	if l, err := w.svc.GroupChecks(t.Context(), 10, 100); err != nil || len(l) != 1 || !reflect.DeepEqual(l[0].Teachers, want) || l[0].Room != "4" {
		t.Errorf("the group's: %+v %v", l, err)
	}
	w.exec(`UPDATE schedule_items SET classroom = ''`)
	if d, err := w.svc.Today(t.Context(), 20, time.Time{}); err != nil || d.Checks[0].Room != "" {
		t.Errorf("no room: %+v %v", d, err)
	}
}

// A parent's session sees its own child's marks in finished checks, and
// nothing of who marked or of other students (spec 43.3).
func TestParentChecks(t *testing.T) {
	w, id := attached(t)
	w.svc.WithApp(taughtApp{})
	mux := http.NewServeMux()
	ph := parents.NewHandler(parents.NewService(w.pool, nil, nil, nil, ""), w.tz, nil, false, slog.New(slog.DiscardHandler))
	NewHandler(w.svc, nil, nil).RegisterParent(mux, func(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
		return ph.Require(func(rw http.ResponseWriter, r *http.Request, s parents.Session) { next(rw, r, s.Student) })
	})
	session := func(token string, student int32, expires time.Duration) {
		h := sha256.Sum256([]byte(token))
		if _, err := w.pool.Exec(t.Context(), `INSERT INTO parent_sessions (token_hash, student_client_id, device_id, expires_at) VALUES ($1, $2, $3, $4)`,
			h[:], student, "phone-"+token, time.Now().Add(expires)); err != nil {
			t.Fatal(err)
		}
	}
	session("one", 1, time.Hour)
	session("two", 2, time.Hour)
	session("three", 3, time.Hour)
	session("old", 1, -time.Minute)
	session("revoked", 1, time.Hour)
	w.exec(`UPDATE parent_sessions SET revoked_at = now() WHERE device_id = 'phone-revoked'`)
	get := func(token, query string) (int, []ParentCheck, string) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/v1/parent/homework-checks"+query, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, r)
		var body struct {
			Checks []ParentCheck `json:"checks"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return rec.Code, body.Checks, rec.Body.String()
	}

	w.mark(20, id, 1, false)
	if status, list, raw := get("one", ""); status != http.StatusOK || len(list) != 0 || !strings.Contains(raw, `"checks":[]`) {
		t.Errorf("a check not finished: %d %s", status, raw)
	}
	w.mark(20, id, 2, true)
	w.there(id)
	if _, err := w.svc.Finish(t.Context(), 20, id, false); err != nil {
		t.Fatal(err)
	}
	today := w.svc.today()
	_, list, raw := get("one", "?student=2&client_id=2")
	if len(list) != 1 || list[0].ID != id || list[0].Day != today.Format(time.DateOnly) || list[0].Group != (Group{100, "Foundation Math 1", "NOVZA"}) ||
		list[0].Subject == nil || *list[0].Subject != "math" || list[0].Done || len(list[0].Lessons) != 2 || list[0].Lessons[1].Title != "Ratios" {
		t.Errorf("the child's: %s", raw)
	}
	for _, no := range []string{"Gulya", "Support", "Malika", "marked", `"by"`, "taught"} {
		if strings.Contains(raw, no) {
			t.Errorf("%q is told: %s", no, raw)
		}
	}
	// Another child has their own; the lessons from before they joined are left out.
	w.exec(`UPDATE enrollments SET begin_date = '` + today.AddDate(0, 0, -2).Format(time.DateOnly) + `', joined = NULL WHERE student_client_id = 2`)
	if _, list, raw := get("two", ""); len(list) != 1 || !list[0].Done || len(list[0].Lessons) != 1 || list[0].Lessons[0].ID != "l-3" {
		t.Errorf("the second child's: %s", raw)
	}
	if _, list, raw := get("three", ""); len(list) != 0 {
		t.Errorf("a child of another group: %s", raw)
	}

	for _, token := range []string{"", "nobody", "old", "revoked"} {
		if status, _, raw := get(token, ""); status != http.StatusUnauthorized || strings.Contains(raw, "checks") {
			t.Errorf("token %q: %d %s", token, status, raw)
		}
	}
	w.exec(`UPDATE students SET deactivated_at = now() WHERE client_id = 1`)
	if status, _, _ := get("one", ""); status != http.StatusUnauthorized {
		t.Errorf("a child who left: %d", status)
	}
	w.exec(`UPDATE students SET deactivated_at = NULL WHERE client_id = 1`)

	// A check closed unfinished, one without the child's mark, one 61 days old.
	w.exec(`UPDATE homework_checks SET status = 'closed', finished_at = NULL`)
	if _, list, _ := get("one", ""); len(list) != 0 {
		t.Errorf("a closed check: %+v", list)
	}
	w.exec(`UPDATE homework_checks SET status = 'finished', finished_at = now()`)
	w.exec(`DELETE FROM homework_marks WHERE student_client_id = 1`)
	if _, list, _ := get("one", ""); len(list) != 0 {
		t.Errorf("not marked: %+v", list)
	}
	for days, want := range map[int]int{60: 1, 61: 0} {
		w.exec(`UPDATE homework_checks SET day = '` + today.AddDate(0, 0, -days).Format(time.DateOnly) + `', ends_at = ends_at - interval '1 day'`)
		if _, list, _ := get("two", ""); len(list) != want {
			t.Errorf("%d days ago: %+v", days, list)
		}
	}
}
