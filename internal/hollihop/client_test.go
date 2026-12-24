package hollihop

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testKey = "SECRET-AUTH-KEY"

func TestPagingStopsOnShortPage(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/Api/V2/GetTeachers" || r.URL.Query().Get("authkey") != testKey {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
		take, _ := strconv.Atoi(r.URL.Query().Get("take"))
		var rows []Teacher
		for i := skip; i < min(skip+take, 5); i++ { // 5 teachers in total
			rows = append(rows, Teacher{ID: int32(i + 1)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Teachers": rows})
	}))
	defer srv.Close()

	c := New(srv.URL+"/Api/V2/", testKey, WithPageSize(2))
	got, err := c.GetTeachers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[4].ID != 5 {
		t.Errorf("got %d teachers: %+v", len(got), got)
	}
	if calls.Load() != 3 { // pages of 2, 2, 1
		t.Errorf("calls = %d, want 3", calls.Load())
	}
}

func TestGetStudentsReturnsFirstPageNowAndPassesCursor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("lastUpdatedFrom"); got != "2026-10-01T00:00:00" {
			t.Errorf("lastUpdatedFrom = %q", got)
		}
		skip, _ := strconv.Atoi(r.URL.Query().Get("skip"))
		rows := []Student{{ClientID: int32(skip + 1)}}
		if skip == 0 {
			rows = append(rows, Student{ClientID: 2})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Students": rows,
			"Now":      fmt.Sprintf("2026-10-10T12:00:0%d", skip/2),
		})
	}))
	defer srv.Close()

	c := New(srv.URL, testKey, WithPageSize(2))
	students, now, err := c.GetStudents(t.Context(), "2026-10-01T00:00:00")
	if err != nil {
		t.Fatal(err)
	}
	if len(students) != 3 || now != "2026-10-10T12:00:00" {
		t.Errorf("students=%d now=%q", len(students), now)
	}
}

func TestRetriesTransientErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			http.Error(w, "oops", http.StatusBadGateway)
		case 2:
			_, _ = w.Write([]byte(`{"Errors":["Requests limit is exceeded."]}`))
		default:
			_, _ = w.Write([]byte(`{"EdUnits":[{"Id":7}]}`))
		}
	}))
	defer srv.Close()

	c := New(srv.URL, testKey, WithRetry(3, time.Millisecond))
	units, err := c.GetEdUnits(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(units) != 1 || calls.Load() != 3 {
		t.Errorf("units=%v calls=%d", units, calls.Load())
	}
}

func TestDoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "bad key", http.StatusForbidden)
	}))
	defer srv.Close()

	_, err := New(srv.URL, testKey, WithRetry(3, time.Millisecond)).GetEdUnits(t.Context())
	if err == nil || !strings.Contains(err.Error(), "status 403") {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want 1", calls.Load())
	}
}

// When HolliHop is down its web server sends an HTML page; the error (which
// reaches admins as a sync alert) says so instead of quoting the page.
func TestErrorSummarisesHTMLPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("\ufeff<!DOCTYPE html>\n<html><head><title>Hollihop Schoolmaster</title></head></html>"))
	}))
	defer srv.Close()

	_, err := New(srv.URL, testKey, WithRetry(1, time.Millisecond)).GetTeachers(t.Context())
	want := "hollihop GetTeachers: status 503 Service Unavailable: HolliHop is down or under maintenance"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
}

// A refused key (HTTP 401, or HolliHop's "unauthorized operation" with
// another status) is said plainly, with what to do, and isn't retried.
func TestErrorSaysWhenTheKeyIsRefused(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusUnauthorized, `{"Error":"Попытка выполнить несанкционированную операцию.\r\nПожалуйста, выполните повторный вход в систему."}`},
		{http.StatusInternalServerError, `{"Error":"Попытка выполнить несанкционированную операцию."}`},
		{http.StatusUnauthorized, ``},
	} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		_, err := New(srv.URL, testKey, WithRetry(3, time.Millisecond)).GetTeachers(t.Context())
		srv.Close()
		if !errors.Is(err, ErrKeyRefused) || !strings.Contains(err.Error(), "HOLLIHOP_AUTHKEY") || strings.Contains(err.Error(), testKey) {
			t.Errorf("%d: err = %v", tc.status, err)
		}
		if calls.Load() != 1 {
			t.Errorf("%d: calls = %d, want 1", tc.status, calls.Load())
		}
	}
}

// Go's HTTP client puts the full URL — auth key included — into its errors.
func TestErrorsNeverContainAuthKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Close() // connection refused from now on

	_, err := New(srv.URL, testKey, WithRetry(1, time.Millisecond)).GetTeachers(t.Context())
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), testKey) || strings.Contains(err.Error(), "authkey") {
		t.Errorf("error leaks the auth key: %v", err)
	}
}

func TestGetEdUnitStudentsAsksForNormalStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("statuses") != "Normal" {
			t.Errorf("statuses = %q", r.URL.Query().Get("statuses"))
		}
		_, _ = w.Write([]byte(`{"EdUnitStudents":[{"EdUnitId":1,"StudentClientId":2,"Weekdays":21,"Status":"Normal"}]}`))
	}))
	defer srv.Close()

	rows, err := New(srv.URL, testKey).GetEdUnitStudents(t.Context())
	if err != nil || len(rows) != 1 || rows[0].StudentClientID != 2 || rows[0].BeginDate != "" {
		t.Errorf("rows=%+v err=%v", rows, err)
	}
}

func TestGetEnrollmentHistoryAsksForEveryStatus(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/GetEdUnitStudents" || q.Has("statuses") {
			t.Errorf("unexpected request %s %v", r.URL.Path, q)
		}
		asked = append(asked, q.Get("studentClientId"))
		_, _ = w.Write([]byte(`{"EdUnitStudents":[{"EdUnitId":1,"StudentClientId":7,"BeginDate":"2025-09-01","EndDate":"2026-02-01","Status":"Stopped"}]}`))
	}))
	defer srv.Close()

	c := New(srv.URL, testKey)
	rows, err := c.GetEnrollmentHistory(t.Context(), 7)
	if err != nil || len(rows) != 1 || rows[0].Status != "Stopped" || rows[0].EndDate != "2026-02-01" {
		t.Errorf("rows=%+v err=%v", rows, err)
	}
	if _, err := c.GetEnrollmentHistory(t.Context(), 0); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || asked[0] != "7" || asked[1] != "" {
		t.Errorf("studentClientId asked: %q", asked)
	}
}

func TestGetLessonDays(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/GetEdUnits" || q.Get("queryDays") != "true" || q.Get("dateFrom") != "2026-10-03" || q.Get("dateTo") != "2026-10-24" {
			t.Errorf("unexpected request %s %v", r.URL.Path, q)
		}
		// Shape as documented: Days carry Date, Minutes and ScheduleItemIds;
		// other fields are ignored.
		_, _ = w.Write([]byte(`{"EdUnits":[{"Id":100,"Name":"G","Days":[
			{"Date":"2026-10-12","Minutes":90,"Pass":false,"ScheduleItemIds":[7]},
			{"Date":"2026-10-14","Minutes":67.5,"ScheduleItemIds":[7,8]}]},
			{"Id":101,"Name":"No lessons"}]}`))
	}))
	defer srv.Close()

	got, err := New(srv.URL, testKey).GetLessonDays(t.Context(), "2026-10-03", "2026-10-24")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Days) != 2 || got[0].Days[1].Minutes != 67.5 || got[0].Days[1].ScheduleItemIDs[1] != 8 || got[1].Days != nil {
		t.Errorf("got %+v", got)
	}
}

func TestGetLeadsAndStatuses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/GetLeads":
			if q.Get("createdFrom") != "2025-01-01" || q.Get("authkey") != testKey {
				t.Errorf("unexpected query %v", q)
			}
			// As documented, less the contacts, which are never decoded.
			_, _ = w.Write([]byte(`{"Leads":[{"Id":123,"Created":"2026-03-01T19:30:00","FirstName":"X","StatusId":52,
				"Status":"Came","OfficesAndCompanies":[{"Id":4,"Name":"North"}],"StudentClientId":9}],"Now":"2026-03-02T00:00:00"}`))
		case "/GetLeadStatuses":
			_, _ = w.Write([]byte(`{"Statuses":[{"Id":52,"Name":"Came","Type":"successful"},{"Id":53,"Name":"No","Type":"unsuccessful"}]}`))
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New(srv.URL, testKey)
	leads, err := c.GetLeads(t.Context(), "2025-01-01")
	if err != nil {
		t.Fatal(err)
	}
	if len(leads) != 1 || leads[0].ID != 123 || leads[0].Created != "2026-03-01T19:30:00" || leads[0].StatusID != 52 || leads[0].OfficesAndCompanies[0].ID != 4 {
		t.Errorf("leads %+v", leads)
	}
	statuses, err := c.GetLeadStatuses(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 || statuses[1].Type != "unsuccessful" || statuses[0].ID != 52 {
		t.Errorf("statuses %+v", statuses)
	}
}

func TestSetStudentPasses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/SetStudentPasses" || r.URL.Query().Get("authkey") != testKey ||
			!strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("unexpected request %s %s %q", r.Method, r.URL.Path, r.Header.Get("Content-Type"))
		}
		var rows []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&rows); err != nil {
			t.Fatal(err)
		}
		// Payable is left out (unchanged) unless set; the manual-entry guard is explicit.
		if _, has := rows[0]["Payable"]; has || rows[0]["OverwriteAcceptedManually"] != false || rows[0]["Pass"] != false || rows[0]["Date"] != "2026-10-12" {
			t.Errorf("row 0 = %v", rows[0])
		}
		if rows[1]["Payable"] != true || rows[1]["Pass"] != true || rows[1]["EdUnitId"] != 100.0 || rows[1]["StudentClientId"] != 7.0 {
			t.Errorf("row 1 = %v", rows[1])
		}
		_, _ = w.Write([]byte(`{"Errors":[{"errorType":"x","errorMessage":"The day info was set manually","Date":"2026-10-12T00:00:00","EdUnitId":100,"StudentClientId":7}]}`))
	}))
	defer srv.Close()

	yes := true
	errs, err := New(srv.URL, testKey).SetStudentPasses(t.Context(), []StudentPass{
		{Date: "2026-10-12", EdUnitID: 100, StudentClientID: 6},
		{Date: "2026-10-12", EdUnitID: 100, StudentClientID: 7, Pass: true, Payable: &yes},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 || errs[0].Message != PassSetManually || errs[0].StudentClientID != 7 {
		t.Errorf("errors = %+v", errs)
	}
}

func TestGetStudentDays(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/GetEdUnitStudents" || q.Get("queryDays") != "true" || q.Get("statuses") != "Normal" ||
			q.Get("dateFrom") != "2026-10-03" || q.Get("dateTo") != "2026-10-10" {
			t.Errorf("unexpected request %s %v", r.URL.Path, q)
		}
		_, _ = w.Write([]byte(`{"EdUnitStudents":[{"EdUnitId":100,"StudentClientId":7,"BeginDate":"2026-09-01","Days":[
			{"Date":"2026-10-07","Pass":false,"Payable":true,"Minutes":90},{"Date":"2026-10-09","Pass":true}]}]}`))
	}))
	defer srv.Close()

	got, err := New(srv.URL, testKey).GetStudentDays(t.Context(), "2026-10-03", "2026-10-10")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].StudentClientID != 7 || len(got[0].Days) != 2 || !got[0].Days[1].Pass {
		t.Errorf("got %+v", got)
	}
}

func TestCheckLogin(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Method != http.MethodPost || r.URL.Path != "/GetMemberAuthKey" || r.URL.Query().Get("authkey") != testKey {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("password") != "" {
			t.Error("password sent in the URL")
		}
		switch r.PostForm.Get("password") {
		case "right":
			_, _ = w.Write([]byte(`{"Id":42,"Type":"Employee","AuthKey":"secret-key","FirstName":"Dilnoza","LastName":"R"}`))
		case "wrong":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"Error":"Неверный логин или пароль."}`))
		default:
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`<html>bad gateway</html>`))
		}
	}))
	defer srv.Close()
	c := New(srv.URL, testKey, WithRetry(3, time.Millisecond))

	m, err := c.CheckLogin(t.Context(), "dilnoza", "right")
	if err != nil || m.ID != 42 || m.Type != "Employee" {
		t.Errorf("right password: %+v %v", m, err)
	}
	if _, err := c.CheckLogin(t.Context(), "dilnoza", "wrong"); !errors.Is(err, ErrBadCredentials) {
		t.Errorf("wrong password: %v", err)
	}
	calls.Store(0)
	_, err = c.CheckLogin(t.Context(), "dilnoza", "down")
	if err == nil || errors.Is(err, ErrBadCredentials) || calls.Load() != 1 {
		t.Errorf("HolliHop down: %v after %d calls (want one, no retry)", err, calls.Load())
	}
	if strings.Contains(err.Error(), testKey) {
		t.Error("error leaks the auth key")
	}
}

// A student's contact persons: only the numbers and "who is" are read (spec
// 12.5); names, emails and the rest are never decoded. Invented data.
func TestGetStudentsReadsAgentsNumbersOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Now":"2026-12-24T10:00:00","Students":[{"ClientId":7,"Agents":[
			{"FirstName":"Ona","LastName":"Example","MiddleName":"","WhoIs":"Onasi","Mobile":"+998900000001","Phone":"",
			 "EMail":"ona@example.com","UseMobileBySystem":true,"IsCustomer":true,"Birthday":"1980-01-01"}]}]}`))
	}))
	defer srv.Close()
	students, _, err := New(srv.URL, testKey).GetStudents(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(students) != 1 || students[0].Agents == nil || len(*students[0].Agents) != 1 {
		t.Fatalf("students: %+v", students)
	}
	if a := (*students[0].Agents)[0]; a != (Agent{WhoIs: "Onasi", Mobile: "+998900000001", UseMobileBySystem: Flag{Bool: true, Valid: true}}) {
		t.Errorf("agent: %+v", a)
	}
}

// Agents absent or null isn't an empty list; an odd flag fails nothing
// (review H1, L7).
func TestAgentsAbsent(t *testing.T) {
	var got []Student
	if err := json.Unmarshal([]byte(`[{"ClientId":1},{"ClientId":2,"Agents":null},{"ClientId":3,"Agents":[]},
		{"ClientId":4,"Agents":[{"UseMobileBySystem":false},{"UseMobileBySystem":"True"},{"UseMobileBySystem":{}},{}]}]`), &got); err != nil {
		t.Fatal(err)
	}
	if got[0].Agents != nil || got[1].Agents != nil || got[2].Agents == nil || len(*got[2].Agents) != 0 {
		t.Errorf("absent, null, empty: %v %v %v", got[0].Agents, got[1].Agents, got[2].Agents)
	}
	want := []Flag{{Valid: true}, {Bool: true, Valid: true}, {}, {}}
	for i, a := range *got[3].Agents {
		if a.UseMobileBySystem != want[i] {
			t.Errorf("flag %d: %+v", i, a.UseMobileBySystem)
		}
	}
}
