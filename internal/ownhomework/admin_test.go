package ownhomework

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

func TestOffice(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	w.assign(100, at(4, 14, 10), at(6, 14, 0))
	w.assign(101, at(4, 14, 10), at(20, 14, 0))
	w.exec(`INSERT INTO homework_lesson_answers (group_id, day, answer, teacher_id) VALUES (100, '2027-01-06', 'paper', 10)`)
	groups, err := w.svc.OfficeGroups(ctx, all, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]OfficeGroup{}
	for _, g := range groups {
		by[g.Name] = g
	}
	says := func(g OfficeGroup) string {
		var out []string
		for _, l := range g.Lessons {
			out = append(out, l.Day[8:]+" "+l.Homework)
		}
		return strings.Join(out, ", ")
	}
	// One to one isn't asked for; today isn't over yet.
	if len(groups) != 3 || says(by["Math A"]) != "28 none, 30 none, 04 given, 06 paper, 11 waiting" || by["Math A"].Without != 2 ||
		says(by["Math B"]) != "28 none, 30 none, 04 given, 06 given, 11 given" || !slices.Equal(by["Math A"].Teachers, []string{"Test Teacher", "Other Teacher"}) {
		t.Fatalf("groups: %+v", groups)
	}
	// A branch's admin sees and switches theirs only.
	novza := scope.Offices{IDs: []int32{3}}
	if got, err := w.svc.OfficeGroups(ctx, novza, 0, true); err != nil || len(got) != 2 || got[0].OfficeName != "NOVZA" {
		t.Errorf("a branch: %+v %v", got, err)
	}
	if err := w.svc.SetReminders(ctx, novza, "Admin", 102, false); err != ErrNotFound { //nolint:errorlint // returned as it is
		t.Errorf("another branch's group: %v", err)
	}
	if err := w.svc.SetReminders(ctx, novza, "Admin", 100, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := w.svc.OfficeGroups(ctx, novza, 3, true); got[0].Reminders || !got[1].Reminders {
		t.Errorf("switched off: %+v", got)
	}
	if err := w.svc.SetReminders(ctx, novza, "Admin", 100, true); err != nil {
		t.Fatal(err)
	}

	// The switches and limits.
	on, pages, bad := true, 25, 41
	set, err := w.svc.SaveSettings(ctx, "Manager", SettingsChange{RemindersOn: &on})
	if err != nil || !set.RemindersOn || set.MaxPages != 40 || set.MonthDollars != 50 || set.LeftDollars != 50 || *set.UpdatedBy != "Manager" || !set.ImportReady {
		t.Fatalf("on: %+v %v", set, err)
	}
	since := value[time.Time](w, `SELECT reminders_since FROM homework_settings`)
	w.now = w.now.Add(time.Hour)
	if set, err = w.svc.SaveSettings(ctx, "CEO", SettingsChange{RemindersOn: &on, MaxPages: &pages}); err != nil || set.MaxPages != 25 {
		t.Fatalf("limits: %+v %v", set, err)
	}
	if !since.Equal(value[time.Time](w, `SELECT reminders_since FROM homework_settings`)) {
		t.Error("on again is no new start")
	}
	if _, err := w.svc.SaveSettings(ctx, "CEO", SettingsChange{MaxMB: &bad}); err == nil {
		t.Error("41 MB is taken")
	}
	if (SettingsChange{RemindersOn: &on}).Costs() || !(SettingsChange{MaxMB: &bad}).Costs() {
		t.Error("what costs")
	}

	// What reading used, by month and teacher.
	w.exec(`INSERT INTO homework_imports (id, teacher_id, created_at, pages, questions, error) VALUES
		(1, 10, '2027-01-02', 4, 20, NULL), (2, 10, '2027-01-03', 2, 0, 'no_questions'), (3, 11, '2026-12-31 20:00Z', 3, 10, NULL), (4, 11, '2026-12-20', 3, 10, NULL)`)
	// The fourth was tried again in January: that part is January's cost.
	w.exec(`INSERT INTO homework_costs (import_id, month, step, tokens_in, tokens_out, cost_micro) VALUES (1, '2027-01-01', 'read', 90000, 20000, 200000), (1, '2027-01-01', 'solve', 10000, 10000, 254999),
		(2, '2027-01-01', 'outline', 2000, 100, 1000), (3, '2027-01-01', 'read', 50000, 10000, 100000), (4, '2026-12-01', 'read', 1000, 1000, 70000), (4, '2027-01-01', 'solve', 500, 500, 30000)`)
	use, err := w.svc.Usage(ctx)
	if err != nil || len(use) != 3 || use[0] != (Usage{Month: "2027-01", TeacherID: 10, Teacher: "Test Teacher", Imports: 2, Failed: 1, Pages: 6, Questions: 20, TokensIn: 102000, TokensOut: 30100, Dollars: 0.46}) ||
		use[1] != (Usage{Month: "2027-01", TeacherID: 11, Teacher: "Other Teacher", Imports: 1, Pages: 3, Questions: 10, TokensIn: 50500, TokensOut: 10500, Dollars: 0.13}) || use[2].Month != "2026-12" || use[2].Dollars != 0.07 {
		t.Errorf("usage: %+v %v", use, err) // 20:00 UTC on the 31st is January in Tashkent
	}
	if set, err := w.svc.Settings(ctx); err != nil || set.UsedDollars != 0.59 || set.LeftDollars != 49.41 || set.UsedMonth != 3 {
		t.Errorf("the month: %+v %v", set, err)
	}
}

func TestAdminGuards(t *testing.T) {
	refuse := func(right string) func(http.HandlerFunc) http.HandlerFunc {
		return func(http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Guard", right)
				w.WriteHeader(http.StatusForbidden)
			}
		}
	}
	mux := http.NewServeMux()
	NewHandler(NewService(nil, nil, time.UTC, nil), nil).RegisterAdmin(mux, refuse("homework"), refuse("homework_costs"))
	for path, want := range map[string]string{
		"GET /v1/admin/homework/settings": "homework", "PUT /v1/admin/homework/settings": "homework", "GET /v1/admin/homework/groups": "homework",
		"PUT /v1/admin/homework/groups/7/reminders": "homework", "GET /v1/admin/homework/usage": "homework_costs", "GET /v1/admin/homework/imports": "homework_costs", "GET /v1/admin/homework/imports/7/failures": "homework_costs",
	} {
		method, url, _ := strings.Cut(path, " ")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		if w.Header().Get("X-Guard") != want {
			t.Errorf("%s: guard %q, want %q", path, w.Header().Get("X-Guard"), want)
		}
	}
}
