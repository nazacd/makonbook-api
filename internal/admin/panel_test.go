package admin

import (
	"errors"
	"slices"
	"testing"
)

func names(body map[string]any, list, field string) []string {
	var out []string
	items, _ := body[list].([]any)
	for _, it := range items {
		out = append(out, it.(map[string]any)[field].(string))
	}
	slices.Sort(out)
	return out
}

func roleOf(body map[string]any, id float64) string {
	items, _ := body["access"].([]any)
	for _, it := range items {
		if m := it.(map[string]any); m["member_id"] == id {
			r, _ := m["role"].(string)
			return r
		}
	}
	return ""
}

// Branch admins see only their branches' lessons and data problems.
func TestPanelScope(t *testing.T) {
	e := setup(t)
	_, _, novza := e.login("novza", "pw-novza") // NOVZA, MINOR
	_, _, boss := e.login("boss", "pw-boss")

	_, body, _ := e.do("GET", "/v1/admin/lessons?date=2026-10-12", novza, nil, false)
	if got := names(body, "lessons", "group_name"); !slices.Equal(got, []string{"SAT ENGLISH"}) {
		t.Errorf("novza's lessons: %v", got)
	}
	_, body, _ = e.do("GET", "/v1/admin/lessons?date=2026-10-12", boss, nil, false)
	if got := names(body, "lessons", "group_name"); !slices.Equal(got, []string{"SAT ENGLISH", "SAT MATH"}) {
		t.Errorf("boss's lessons: %v", got)
	}
	// Asking for another branch's lessons by id yields nothing.
	_, body, _ = e.do("GET", "/v1/admin/lessons?date=2026-10-12&office_id=5", novza, nil, false)
	if got := names(body, "lessons", "group_name"); len(got) != 0 {
		t.Errorf("novza asking for CHILONZOR: %v", got)
	}
	_, body, _ = e.do("GET", "/v1/admin/lessons?date=2026-10-12&office_id=5", boss, nil, false)
	if got := names(body, "lessons", "group_name"); !slices.Equal(got, []string{"SAT MATH"}) {
		t.Errorf("boss asking for CHILONZOR: %v", got)
	}
	if status, _, _ := e.do("GET", "/v1/admin/lessons?date=12.10.2026", boss, nil, false); status != 400 {
		t.Errorf("bad date: %d", status)
	}

	// The students' problems twice: their own number, and no parent's
	// number in HolliHop (spec 12.5).
	_, body, _ = e.do("GET", "/v1/admin/data-quality", novza, nil, false)
	if got := names(body, "issues", "last_name"); !slices.Equal(got, []string{"Karimov", "Karimov", "Tursunov"}) {
		t.Errorf("novza's issues: %v", got)
	}
	_, body, _ = e.do("GET", "/v1/admin/data-quality", boss, nil, false)
	if got := names(body, "issues", "last_name"); !slices.Equal(got, []string{"Karimov", "Karimov", "Saidova", "Saidova", "Tursunov"}) {
		t.Errorf("boss's issues: %v", got)
	}

	if n, _ := body["parent_numbers"].(map[string]any); n["allowed"] != 0.0 || n["not_allowed"] != 0.0 || n["not_said"] != 0.0 {
		t.Errorf("the parents' numbers: %v", body["parent_numbers"])
	}

	if status, body, _ := e.do("GET", "/v1/admin/hollihop/writes", novza, nil, false); status != 200 || body["writing_enabled"] != false {
		t.Errorf("writes: %d %v", status, body)
	}
	if status, _, _ := e.do("GET", "/v1/admin/hollihop/writes?status=lost", novza, nil, false); status != 400 {
		t.Errorf("unknown write status: %d", status)
	}
	if status, _, _ := e.do("GET", "/v1/admin/reports/corrections?from=2026-10-12&to=2026-10-01", novza, nil, false); status != 400 {
		t.Errorf("from after to: %d", status)
	}
	if status, _, _ := e.do("GET", "/v1/admin/attendance/sessions/00000000-0000-0000-0000-000000000000", novza, nil, false); status != 404 {
		t.Errorf("unknown session: %d", status)
	}
	// Signed out: nothing.
	if status, _, _ := e.do("GET", "/v1/admin/data-quality", "", nil, false); status != 401 {
		t.Errorf("signed out: %d", status)
	}
}

func TestAccessManagement(t *testing.T) {
	e := setup(t)
	_, _, novza := e.login("novza", "pw-novza")
	_, _, boss := e.login("boss", "pw-boss")

	// Admins don't manage the list.
	for _, path := range []string{"/v1/admin/access", "/v1/admin/access/history", "/v1/admin/staff?q=Recep"} {
		if status, _, _ := e.do("GET", path, novza, nil, false); status != 403 {
			t.Errorf("admin GET %s: %d", path, status)
		}
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/employee/4", novza, map[string]any{"role": "methodist"}, true); status != 403 {
		t.Errorf("admin grants: %d", status)
	}

	// The search finds HolliHop's employees and the teachers.
	_, body, _ := e.do("GET", "/v1/admin/staff?q=Recep", boss, nil, false)
	if staff, _ := body["staff"].([]any); len(staff) != 1 || staff[0].(map[string]any)["position"] != "Receptionist" ||
		staff[0].(map[string]any)["member_type"] != "Employee" {
		t.Errorf("staff search: %v", body)
	}
	_, body, _ = e.do("GET", "/v1/admin/staff?q=Valiyev", boss, nil, false)
	if staff, _ := body["staff"].([]any); len(staff) != 1 || staff[0].(map[string]any)["member_type"] != "Teacher" {
		t.Errorf("teacher search: %v", body)
	}
	// A support teacher the office added has no HolliHop login to give a
	// role to (spec 36.6).
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO teachers (id, first_name, last_name, phone_raw, fired, source)
		VALUES (-1000001, 'Aziza', 'Officeova', '', false, 'office')`); err != nil {
		t.Fatal(err)
	}
	if _, body, _ = e.do("GET", "/v1/admin/staff?q=Officeova", boss, nil, false); len(body["staff"].([]any)) != 0 {
		t.Errorf("an account made here in the staff search: %v", body)
	}

	// Grant: the name comes from HolliHop; an admin's branches are checked.
	status, body, _ := e.do("PUT", "/v1/admin/access/employee/4", boss, map[string]any{"role": "admin", "office_ids": []int{4}}, true)
	if status != 200 || !slices.Contains(names(body, "access", "name"), "Recep R") || roleOf(body, 4) != "admin" {
		t.Errorf("grant: %d %v", status, body)
	}
	if grantable, _ := body["grantable"].([]any); len(grantable) != 4 || grantable[0] != "manager" {
		t.Errorf("the IT moderator grants %v", body["grantable"])
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/employee/4", boss, map[string]any{"role": "admin", "office_ids": []int{99}}, true); status != 400 {
		t.Errorf("unknown branch: %d", status)
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/employee/4", boss, map[string]any{"role": "admin", "office_ids": []int{}}, true); status != 400 {
		t.Errorf("admin without branches: %d", status)
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/employee/4", boss, map[string]any{"role": "boss"}, true); status != 400 {
		t.Errorf("unknown role: %d", status)
	}
	// The other roles need no branches.
	status, body, _ = e.do("PUT", "/v1/admin/access/employee/4", boss, map[string]any{"role": "manager"}, true)
	if status != 200 || roleOf(body, 4) != "manager" {
		t.Errorf("make a manager: %d %v", status, body)
	}
	if status, body, _ := e.do("PUT", "/v1/admin/access/employee/3", boss, map[string]any{"role": "admin", "office_ids": []int{3}}, true); status != 422 || code(body) != "fired" {
		t.Errorf("fired: %d %v", status, body)
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/employee/55", boss, map[string]any{"role": "examiner"}, true); status != 404 {
		t.Errorf("unknown employee: %d", status)
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/teacher/55", boss, map[string]any{"role": "examiner"}, true); status != 404 {
		t.Errorf("unknown teacher: %d", status)
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/student/1", boss, map[string]any{"role": "examiner"}, true); status != 404 {
		t.Errorf("student: %d", status)
	}
	if status, _, _ := e.do("PUT", "/v1/admin/access/employee/4", boss, map[string]any{"role": "examiner"}, false); status != 403 {
		t.Errorf("grant without CSRF header: %d", status)
	}

	// The CEO and the IT moderator are out of the panel's reach: nobody
	// becomes one there, and none, another or oneself, is changed or removed.
	if _, err := e.svc.Grant(t.Context(), TypeEmployee, 5, "Second Top", RoleCEO, nil); err != nil { // the server command
		t.Fatal(err)
	}
	for _, tc := range []struct {
		what, method, path string
		body               any
		code               string
	}{
		{"make a CEO", "PUT", "/v1/admin/access/employee/4", map[string]any{"role": "ceo"}, "role_protected"},
		{"make an IT moderator", "PUT", "/v1/admin/access/teacher/10", map[string]any{"role": "it"}, "role_protected"},
		{"demote the CEO", "PUT", "/v1/admin/access/employee/5", map[string]any{"role": "manager"}, "role_protected"},
		{"remove the CEO", "DELETE", "/v1/admin/access/employee/5", nil, "role_protected"},
		{"demote yourself", "PUT", "/v1/admin/access/employee/1", map[string]any{"role": "manager"}, "own_access"},
		{"remove yourself", "DELETE", "/v1/admin/access/employee/1", nil, "own_access"},
	} {
		if status, body, _ := e.do(tc.method, tc.path, boss, tc.body, true); status != 403 || code(body) != tc.code {
			t.Errorf("%s: %d %v", tc.what, status, body)
		}
	}
	list, _ := e.svc.List(t.Context())
	if len(list) != 6 || list[0].Role != "ceo" || list[1].Role != "it" || list[2].Role != "manager" {
		t.Errorf("the list, from the top: %+v", list)
	}

	// A manager gives admins, methodists and examiners; no manager, nobody
	// above, and nobody of those is changed or removed by them.
	_, _, manager := e.login("nobody", "pw-nobody") // employee 4, a manager now
	_, body, _ = e.do("GET", "/v1/admin/access", manager, nil, false)
	if grantable, _ := body["grantable"].([]any); len(grantable) != 3 || grantable[0] != "admin" {
		t.Errorf("a manager grants %v", body["grantable"])
	}
	for _, it := range body["access"].([]any) {
		a := it.(map[string]any)
		if want := a["role"] == "admin"; a["can_change"] != want {
			t.Errorf("manager can change %v: %v", a["name"], a["can_change"])
		}
	}
	if status, body, _ := e.do("PUT", "/v1/admin/access/teacher/10", manager, map[string]any{"role": "methodist"}, true); status != 200 || roleOf(body, 10) != "methodist" {
		t.Errorf("manager makes a methodist: %d %v", status, body)
	}
	for _, tc := range []struct {
		what, method, path string
		body               any
	}{
		{"make a manager", "PUT", "/v1/admin/access/teacher/10", map[string]any{"role": "manager"}},
		{"change the IT moderator", "PUT", "/v1/admin/access/employee/1", map[string]any{"role": "admin", "office_ids": []int{3}}},
		{"remove the CEO", "DELETE", "/v1/admin/access/employee/5", nil},
	} {
		if status, body, _ := e.do(tc.method, tc.path, manager, tc.body, true); status != 403 || code(body) != "role_protected" {
			t.Errorf("manager: %s: %d %v", tc.what, status, body)
		}
	}
	// ...and a manager made by the IT moderator can't be touched by another.
	if _, err := e.svc.Grant(t.Context(), TypeTeacher, 10, "", RoleManager, nil); err != nil {
		t.Fatal(err)
	}
	if status, body, _ := e.do("DELETE", "/v1/admin/access/teacher/10", manager, nil, true); status != 403 || code(body) != "role_protected" {
		t.Errorf("a manager removes a manager: %d %v", status, body)
	}

	// Admins can be removed; they're signed out at once.
	if status, _, _ := e.do("DELETE", "/v1/admin/access/employee/2", manager, nil, true); status != 200 {
		t.Errorf("remove an admin: %d", status)
	}
	if status, _, _ := e.do("GET", "/v1/admin/me", novza, nil, false); status != 401 {
		t.Errorf("removed admin still signed in: %d", status)
	}
	if status, _, _ := e.do("DELETE", "/v1/admin/access/employee/2", boss, nil, true); status != 404 {
		t.Errorf("remove twice: %d", status)
	}
	if status, _, _ := e.do("DELETE", "/v1/admin/access/employee/4", "", nil, true); status != 401 {
		t.Errorf("signed out: %d", status)
	}

	// The history: each change, newest first, with who made it.
	_, body, _ = e.do("GET", "/v1/admin/access/history", boss, nil, false)
	changes, _ := body["changes"].([]any)
	if len(changes) < 3 {
		t.Fatalf("history: %v", body)
	}
	last := changes[0].(map[string]any)
	if last["by"] != "Recep R" || last["name"] != "Nodira N" || last["role_before"] != "admin" || last["role_after"] != nil ||
		len(last["offices_before"].([]any)) != 2 {
		t.Errorf("the removal: %v", last)
	}
	byServer := changes[1].(map[string]any) // the teacher made a manager on the server
	if byServer["by"] != "" || byServer["role_before"] != "methodist" || byServer["role_after"] != "manager" {
		t.Errorf("the server's change: %v", byServer)
	}
}

// Each role reaches its own pages and no others.
func TestRights(t *testing.T) {
	e := setup(t)
	if _, err := e.svc.Grant(t.Context(), TypeEmployee, 4, "", RoleMethodist, nil); err != nil {
		t.Fatal(err)
	}
	_, _, methodist := e.login("nobody", "pw-nobody")
	_, _, novza := e.login("novza", "pw-novza")
	for _, tc := range []struct {
		who, cookie, path string
		status            int
	}{
		{"methodist", methodist, "/v1/admin/practice/tests", 200},
		{"methodist", methodist, "/v1/admin/practice/reports", 200},
		{"methodist", methodist, "/v1/admin/lessons?date=2026-10-12", 403},
		{"methodist", methodist, "/v1/admin/hollihop/writes", 403},
		{"methodist", methodist, "/v1/admin/parent-codes", 403},
		{"methodist", methodist, "/v1/admin/access", 403},
		{"admin", novza, "/v1/admin/lessons?date=2026-10-12", 200},
		{"admin", novza, "/v1/admin/parent-codes", 200},
		{"admin", novza, "/v1/admin/practice/tests", 403},
		{"admin", novza, "/v1/admin/practice/reports", 403},
	} {
		if status, body, _ := e.do("GET", tc.path, tc.cookie, nil, false); status != tc.status || (status == 403 && code(body) != "forbidden") {
			t.Errorf("%s GET %s: %d %v", tc.who, tc.path, status, body)
		}
	}
	// A right the role lacks refuses a change before it is looked at.
	if status, _, _ := e.do("POST", "/v1/admin/data-quality/issues/1/merge", novza, map[string]any{}, true); status != 403 {
		t.Errorf("admin merges accounts: %d", status)
	}
}

// The server command can do what the panel can't, but never leaves the list
// without a CEO or an IT moderator.
func TestServerGrant(t *testing.T) {
	e := setup(t)
	ctx := t.Context()
	if err := e.svc.Revoke(ctx, TypeEmployee, 1); !errors.Is(err, ErrLastTop) {
		t.Errorf("remove the last IT moderator: %v", err)
	}
	if _, err := e.svc.Grant(ctx, TypeEmployee, 1, "", RoleAdmin, []int32{3}); !errors.Is(err, ErrLastTop) {
		t.Errorf("demote the last IT moderator: %v", err)
	}
	if _, err := e.svc.Grant(ctx, TypeEmployee, 1, "", RoleCEO, nil); err != nil {
		t.Errorf("IT moderator to CEO: %v", err)
	}
	if _, err := e.svc.Grant(ctx, TypeEmployee, 4, "", RoleIT, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Revoke(ctx, TypeEmployee, 1); err != nil {
		t.Errorf("remove the CEO while an IT moderator remains: %v", err)
	}
}
