package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

type panel struct {
	t    *testing.T
	srv  *httptest.Server
	pool *pgxpool.Pool
}

// do calls the API as an admin (who: "manager", or "novza" and "buxoro" with
// one branch each) or with a person's bearer token.
func (p *panel) do(method, path, who, token string, body any) (int, map[string]any) {
	p.t.Helper()
	var in io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		in = bytes.NewReader(raw)
	}
	r, err := http.NewRequestWithContext(p.t.Context(), method, p.srv.URL+path, in)
	if err != nil {
		p.t.Fatal(err)
	}
	if who != "" {
		r.AddCookie(&http.Cookie{Name: "mb_admin", Value: who})
		r.Header.Set("X-MakonBook-Admin", "1")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // a test
	var out map[string]any
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func (p *panel) exec(sql string) {
	p.t.Helper()
	if _, err := p.pool.Exec(p.t.Context(), sql); err != nil {
		p.t.Fatal(err)
	}
}

func (p *panel) value(sql string) (v int) {
	p.t.Helper()
	if err := p.pool.QueryRow(p.t.Context(), sql).Scan(&v); err != nil {
		p.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (p *panel) signIn(phone, password string) (int, string) {
	p.t.Helper()
	status, body := p.do("POST", "/v1/auth/login", "", "", map[string]any{"login": phone, "password": password, "device_id": "phone"})
	token, _ := body["token"].(string)
	return status, token
}

func at(body map[string]any, path string) any {
	var v any = body
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func newPanel(t *testing.T, more ...func(*Deps)) *panel {
	pool := testdb.New(t)
	p := &panel{t: t, pool: pool}
	p.exec(`
INSERT INTO offices (id, name) VALUES (1, 'Novza'), (2, 'Buxoro');
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (7, 'Math A', 'ADV MATH', '', 'GROUP', 1), (9, 'Math B', 'ADV MATH', '', 'GROUP', 2);
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired) VALUES
  (3, 'Sarvar', 'Karimov', '90 000 00 03', '+998900000003', false), (4, 'Dilnoza', 'Aliyeva', '90 000 00 04', '+998900000004', false);
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
  (1, 7, '10:00', '12:00', 127, '4', '{3}'), (2, 9, '14:00', '15:00', 127, '', '{4}');
INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (7, (now() AT TIME ZONE 'Asia/Tashkent')::date, 120, '{1}');
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, office_ids) VALUES
  (11, 1, 'Ali', 'Valiyev', '90 000 00 11', '+998900000011', '{1}'), (13, 3, 'Dana', 'Usmonova', '90 000 00 13', '+998900000013', '{2}');
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, office_ids, source) VALUES
  (-1000001, -1000001, 'Web', 'Person', '+998900000099', '+998900000099', '{}', 'self');
INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, 11, 127), (9, 13, 127);
INSERT INTO admin_access (member_type, member_id, name, role, office_ids) VALUES ('Employee', 1, 'Manager M', 'manager', '{}'),
  ('Employee', 2, 'Novza N', 'admin', '{1}'), ('Employee', 3, 'Buxoro B', 'admin', '{2}'), ('Employee', 4, 'Exam E', 'examiner', '{}');`)
	for i, who := range []string{"manager", "novza", "buxoro", "examiner"} {
		h := sha256.Sum256([]byte(who))
		if _, err := pool.Exec(t.Context(), `INSERT INTO admin_sessions (token_hash, member_type, member_id, expires_at) VALUES ($1, 'Employee', $2, now() + interval '1 hour')`,
			h[:], i+1); err != nil {
			t.Fatal(err)
		}
	}
	tashkent, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		t.Fatal(err)
	}
	deps := Deps{Ctx: t.Context(), Pool: pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Location: tashkent}
	for _, f := range more {
		f(&deps)
	}
	p.srv = httptest.NewServer(Handler(deps))
	t.Cleanup(p.srv.Close)
	return p
}

func TestSupportAccounts(t *testing.T) {
	p := newPanel(t)
	account := func(phone string, office int) map[string]any {
		return map[string]any{"first_name": " Aziza ", "last_name": "Test", "phone": phone, "office_id": office, "subjects": []string{"math"}, "notice_hours": 2, "active": true}
	}
	const teachers = "/v1/admin/support/teachers"
	want := func(what string, status int, body map[string]any, wantStatus int, wantCode string) {
		t.Helper()
		if code, _ := at(body, "error.code").(string); status != wantStatus || code != wantCode {
			t.Fatalf("%s: %d %v, want %d %s", what, status, body, wantStatus, wantCode)
		}
	}

	// Who may: the support right, within their branches.
	s, b := p.do("POST", "/v1/admin/support/accounts", "examiner", "", account("90 111 22 33", 1))
	want("an examiner", s, b, 403, "forbidden")
	s, b = p.do("POST", "/v1/admin/support/accounts", "novza", "", account("90 111 22 33", 2))
	want("into another branch", s, b, 422, "invalid_support")
	s, b = p.do("POST", "/v1/admin/support/accounts", "novza", "", account("12345", 1))
	want("a number that isn't one", s, b, 422, "invalid_support")

	// A number that is someone's; who, only if this admin may see them.
	for _, c := range []struct{ who, phone, code, names string }{
		{"novza", "90 000 00 03", "phone_hollihop_teacher", "Sarvar Karimov"},
		{"novza", "90 000 00 04", "phone_hollihop_teacher", ""},
		{"manager", "90 000 00 04", "phone_hollihop_teacher", "Dilnoza Aliyeva"},
		{"novza", "90 000 00 11", "phone_taken", "Ali Valiyev"},
		{"novza", "90 000 00 13", "phone_taken", ""},
		{"manager", "90 000 00 13", "phone_taken", "Dana Usmonova"},
		{"novza", "90 000 00 99", "phone_taken", ""},
		{"manager", "90 000 00 99", "phone_taken", "Web Person"},
	} {
		s, b := p.do("POST", "/v1/admin/support/accounts", c.who, "", account(c.phone, 1))
		want(c.who+" "+c.phone, s, b, 409, c.code)
		msg, _ := at(b, "error.message").(string)
		for _, n := range []string{"Sarvar", "Dilnoza", "Ali V", "Dana", "Web Person"} {
			if strings.Contains(msg, n) && (c.names == "" || !strings.HasPrefix(c.names, n)) {
				t.Errorf("%s %s: says %q", c.who, c.phone, msg)
			}
		}
		if c.names != "" && !strings.Contains(msg, c.names) {
			t.Errorf("%s %s: %q doesn't say who", c.who, c.phone, msg)
		}
		if teacher := at(b, "error.teacher.name"); c.code == "phone_hollihop_teacher" && (c.names == "") != (teacher == nil) {
			t.Errorf("%s %s: offers %v", c.who, c.phone, teacher)
		}
	}

	s, b = p.do("POST", "/v1/admin/support/accounts", "novza", "", account("90 111 22 33", 1))
	want("make the account", s, b, 201, "")
	if at(b, "account.phone") != "+998901112233" || at(b, "account.own_password") != false || at(b, "profile.name") != "Aziza Test" ||
		at(b, "removable") != false || at(b, "profile.id") != -1000001.0 {
		t.Fatalf("the account: %v", b)
	}
	id := int(at(b, "profile.id").(float64))
	page := fmt.Sprintf("%s/%d", teachers, id)
	s, b = p.do("POST", "/v1/admin/support/accounts", "manager", "", account("+998901112233", 2))
	want("the same number again", s, b, 409, "phone_support_teacher")
	s, _ = p.do("GET", page, "buxoro", "", nil)
	if s != 404 {
		t.Errorf("another branch's admin reads the page: %d", s)
	}

	// They sign in as teachers do, and have the homework checks and support
	// lessons, no groups; the Arena is open to them like to any teacher.
	s, token := p.signIn("90 111 22 33", "2233")
	if s != 200 {
		t.Fatalf("first sign-in: %d", s)
	}
	if s, b := p.do("GET", "/v1/teacher/support", "", token, nil); s != 403 || at(b, "error.code") != "password_change_required" {
		t.Errorf("before a password of their own: %d %v", s, b)
	}
	if s, b := p.do("POST", "/v1/auth/password", "", token, map[string]any{"current_password": "2233", "new_password": "a strong one"}); s != 200 && s != 204 {
		t.Fatalf("password: %d %v", s, b)
	}
	s, b = p.do("GET", "/v1/me", "", token, nil)
	if groups, _ := b["groups"].([]any); s != 200 || b["kind"] != "teacher" || b["support"] != true || b["arena"] != true || len(groups) != 0 {
		t.Errorf("me: %d %v", s, b)
	}
	if s, b := p.do("POST", page+"/attached", "novza", "", map[string]any{"teacher_id": 3}); s != 200 {
		t.Fatalf("attach: %d %v", s, b)
	}
	if s, b := p.do("POST", teachers+"/3/attached", "manager", "", map[string]any{"teacher_id": id}); s == 200 {
		t.Errorf("an account that teaches nobody was given a support teacher: %v", b)
	}
	s, b = p.do("GET", "/v1/teacher/homework-checks", "", token, nil)
	if checks, _ := b["checks"].([]any); s != 200 || len(checks) != 1 {
		t.Errorf("homework checks: %d %v", s, b)
	}
	for path, want := range map[string]int{"/v1/teacher/support": 200, "/v1/arena/me": 200, "/v1/universities": 200, "/v1/practice/tests": 200, "/v1/competitions": 200, "/v1/me/notifications": 200, "/v1/teacher/lessons": 200} {
		if s, b := p.do("GET", path, "", token, nil); s != want {
			t.Errorf("GET %s: %d %v", path, s, b)
		}
	}
	if n := p.value(`SELECT count(*) FROM arena_players WHERE person_kind = 'teacher' AND person_id = -1000001`); n != 1 {
		t.Error("they aren't an Arena player")
	}

	// Their public photo, set on their page: theirs until they choose one of
	// their own; another branch's admin can't.
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 3, 4))); err != nil {
		t.Fatal(err)
	}
	photo := func(method, who string, data []byte) (int, map[string]any) {
		t.Helper()
		r, _ := http.NewRequestWithContext(t.Context(), method, p.srv.URL+page+"/portrait", bytes.NewReader(data))
		r.AddCookie(&http.Cookie{Name: "mb_admin", Value: who})
		r.Header.Set("X-MakonBook-Admin", "1")
		res, err := p.srv.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	s, b = photo("PUT", "buxoro", picture.Bytes())
	want("another branch's admin sets the photo", s, b, 404, "not_found")
	s, b = photo("PUT", "novza", []byte("words"))
	want("not a picture", s, b, 422, "invalid_photo")
	s, b = photo("PUT", "novza", picture.Bytes())
	want("the public photo", s, b, 200, "")
	if at(b, "portrait_url") == nil || at(b, "profile.photo_url") != at(b, "portrait_url") {
		t.Errorf("the photo on their page: %v %v", at(b, "portrait_url"), at(b, "profile.photo_url"))
	}
	if _, me := p.do("GET", "/v1/me", "", token, nil); me["portrait_url"] != at(b, "portrait_url") || me["photo_url"] != nil {
		t.Errorf("the photo in /v1/me: %v %v", me["portrait_url"], me["photo_url"])
	}
	s, b = photo("DELETE", "novza", nil)
	want("take it away", s, b, 200, "")
	if at(b, "portrait_url") != nil || p.value(`SELECT count(*) FROM photos`) != 0 {
		t.Errorf("the photo stays: %v", at(b, "portrait_url"))
	}

	// Names and phone: only of accounts made here; a new number signs out.
	s, b = p.do("PUT", teachers+"/3/account", "manager", "", map[string]any{"first_name": "X", "last_name": "Y", "phone": "90 111 22 44"})
	want("not a support teacher", s, b, 404, "not_found")
	s, b = p.do("PUT", page+"/account", "novza", "", map[string]any{"first_name": "Aziza", "last_name": "Test", "phone": "90 000 00 11"})
	want("a student's number", s, b, 409, "phone_taken")
	s, b = p.do("PUT", page+"/account", "novza", "", map[string]any{"first_name": "Aziza", "last_name": "Testova", "phone": "90 111 22 33"})
	want("another surname", s, b, 200, "")
	if s, _ := p.do("GET", "/v1/me", "", token, nil); s != 200 {
		t.Errorf("a new surname signed them out: %d", s)
	}
	s, b = p.do("PUT", page+"/account", "novza", "", map[string]any{"first_name": "Aziza", "last_name": "Testova", "phone": "90 111 22 44"})
	want("another number", s, b, 200, "")
	if s, _ := p.do("GET", "/v1/me", "", token, nil); s != 401 {
		t.Errorf("still signed in with the old number: %d", s)
	}
	if s, _ := p.signIn("90 111 22 33", "a strong one"); s != 401 {
		t.Errorf("the old number: %d", s)
	}
	if s, token = p.signIn("90 111 22 44", "a strong one"); s != 200 {
		t.Fatalf("the new number, the same password: %d", s)
	}

	// Switching off: asks first, then cancels and tells.
	p.exec(`INSERT INTO support_sessions (id, teacher_id, topic_id, starts_at, ends_at, capacity) VALUES
		('00000000-0000-0000-0000-0000000000a1', -1000001, 1, now() + interval '1 day', now() + interval '25 hours', 5),
		('00000000-0000-0000-0000-0000000000a2', -1000001, 1, now() - interval '3 hours', now() - interval '2 hours', 5);
	INSERT INTO support_requests (student_client_id, teacher_id, topic_id, status, session_id) VALUES
		(11, -1000001, 1, 'booked', '00000000-0000-0000-0000-0000000000a1'), (11, -1000001, 1, 'booked', '00000000-0000-0000-0000-0000000000a2'), (13, -1000001, 1, 'waiting', NULL)`)
	s, b = p.do("POST", page+"/off", "novza", "", map[string]any{})
	want("without a confirm", s, b, 409, "support_confirm")
	if at(b, "error.sessions") != 1.0 || at(b, "error.waiting") != 1.0 || at(b, "error.teachers") != 1.0 {
		t.Errorf("what it takes away: %v", b)
	}
	if s, _ := p.do("GET", "/v1/me", "", token, nil); s != 200 {
		t.Error("the question switched them off")
	}
	s, b = p.do("POST", page+"/off", "novza", "", map[string]any{"confirm": true, "reason": "They moved away."})
	want("switch off", s, b, 200, "")
	if at(b, "off_by") != "Novza N" {
		t.Errorf("off by %v", at(b, "off_by"))
	}
	for sql, want := range map[string]int{
		`SELECT count(*) FROM support_sessions WHERE status = 'cancelled'`:                                                 1,
		`SELECT count(*) FROM support_sessions WHERE status = 'done'`:                                                      1, // it had been given
		`SELECT count(*) FROM support_requests WHERE status = 'cancelled' AND cancelled_by = 'admin'`:                      2,
		`SELECT count(*) FROM support_requests WHERE status = 'done'`:                                                      1,
		`SELECT count(*) FROM notifications WHERE person_kind = 'student' AND body LIKE '%They moved away.'`:               2,
		`SELECT count(*) FROM support_attachments`:                                                                         0,
		`SELECT count(*) FROM homework_checks`:                                                                             0, // nothing was marked
		`SELECT count(*) FROM teachers WHERE id = -1000001 AND login_phone IS NULL AND deactivated_at IS NOT NULL`:         1,
		`SELECT count(*) FROM auth_sessions WHERE person_kind = 'teacher' AND person_id = -1000001 AND revoked_at IS NULL`: 0,
	} {
		if n := p.value(sql); n != want {
			t.Errorf("%s = %d, want %d", sql, n, want)
		}
	}
	if s, _ := p.do("GET", "/v1/me", "", token, nil); s != 401 {
		t.Errorf("switched off and signed in: %d", s)
	}
	if s, _ := p.signIn("90 111 22 44", "a strong one"); s != 401 {
		t.Errorf("switched off and signing in: %d", s)
	}
	s, b = p.do("PUT", page, "novza", "", account("", 1))
	if s == 200 {
		t.Errorf("a switched-off record changed: %v", b)
	}
	s, b = p.do("POST", "/v1/admin/support/accounts", "novza", "", account("90 111 22 44", 1))
	want("a switched-off account's number", s, b, 409, "phone_switched_off")
	if at(b, "error.teacher.id") != -1000001.0 {
		t.Errorf("doesn't offer to switch on: %v", b)
	}

	// On again: the first password, once.
	s, b = p.do("POST", page+"/on", "novza", "", nil)
	want("switch on", s, b, 200, "")
	s, b = p.do("POST", page+"/on", "novza", "", nil)
	want("switch on twice", s, b, 409, "support_on")
	if s, _ := p.signIn("90 111 22 44", "a strong one"); s != 401 {
		t.Errorf("the old password after coming back: %d", s)
	}
	if s, _ = p.signIn("90 111 22 44", "2244"); s != 200 {
		t.Errorf("the first password after coming back: %d", s)
	}
	s, b = p.do("DELETE", page, "novza", "", nil)
	want("removing an account", s, b, 409, "support_used")

	// The log says who did what, with no whole number.
	_, b = p.do("GET", page, "novza", "", nil)
	var actions []string
	for _, e := range b["log"].([]any) {
		actions = append(actions, e.(map[string]any)["action"].(string))
	}
	if got := strings.Join(actions, " "); got != "on off changed changed photo photo attached added" {
		t.Errorf("log: %s", got)
	}
	if raw, _ := json.Marshal(b["log"]); strings.Contains(string(raw), "901112244") || strings.Contains(string(raw), "1112233") {
		t.Errorf("a number in the log: %s", raw)
	}

	// A HolliHop teacher only stops being a support teacher.
	if s, b := p.do("POST", teachers, "novza", "", map[string]any{"teacher_id": 3, "office_id": 1, "active": true}); s != 201 || b["account"] != nil {
		t.Fatalf("a HolliHop teacher: %d %v", s, b)
	}
	s, b = p.do("PUT", teachers+"/3/account", "novza", "", map[string]any{"first_name": "X", "last_name": "Y", "phone": "90 111 22 55"})
	want("a HolliHop teacher's name", s, b, 422, "invalid_support")
	_, hh := p.signIn("90 000 00 03", "0003")
	s, b = p.do("POST", teachers+"/3/off", "novza", "", map[string]any{})
	want("nothing to confirm", s, b, 200, "")
	if s, b := p.do("GET", "/v1/me", "", hh, nil); s != 200 || b["support"] != false {
		t.Errorf("the teacher after the role: %d %v", s, b)
	}
	s, b = p.do("POST", teachers, "novza", "", map[string]any{"teacher_id": 3, "office_id": 1, "active": true})
	want("choosing them again", s, b, 409, "support_taken")
	s, b = p.do("POST", teachers+"/3/on", "novza", "", nil)
	want("on again", s, b, 200, "")
}

// Two people with one number: joined or left apart by hand, in the branch.
func TestSamePhoneByHand(t *testing.T) {
	p := newPanel(t)
	s, b := p.do("POST", "/v1/admin/support/accounts", "novza", "", map[string]any{"first_name": "Aziza", "last_name": "Test", "phone": "90 111 22 33", "office_id": 1, "active": true})
	if s != 201 {
		t.Fatalf("%d %v", s, b)
	}
	_, token := p.signIn("90 111 22 33", "2233")
	// What a sync with a card of another name leaves (internal/sync tests it).
	p.exec(`UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 3;
		INSERT INTO support_joins (id, account_id, person_kind, person_id, reason) VALUES (5, -1000001, 'teacher', 3, 'name'), (6, -1000001, 'student', 11, 'student')`)
	const path = "/v1/admin/support/same-phone"
	if _, b := p.do("GET", path, "buxoro", "", nil); len(b["pairs"].([]any)) != 0 {
		t.Errorf("another branch sees it: %v", b)
	}
	_, b = p.do("GET", path, "novza", "", nil)
	pairs := b["pairs"].([]any)
	if len(pairs) != 2 {
		t.Fatalf("pairs: %v", b)
	}
	teacher, student := pairs[0].(map[string]any), pairs[1].(map[string]any)
	if teacher["name"] != "Sarvar Karimov" || teacher["can_join"] != true || student["name"] != "Ali Valiyev" || student["can_join"] != false {
		t.Errorf("pairs: %v", pairs)
	}
	if s, _ := p.do("POST", path+"/5/join", "buxoro", "", nil); s != 404 {
		t.Errorf("another branch joins: %d", s)
	}
	if s, b := p.do("POST", path+"/6/join", "novza", "", nil); s != 409 || at(b, "error.code") != "support_not_joinable" {
		t.Errorf("a student: %d %v", s, b)
	}
	s, b = p.do("POST", path+"/5/leave", "novza", "", nil)
	if s != 200 || b["pairs"].([]any)[1].(map[string]any)["left_by"] != "Novza N" {
		t.Errorf("leave: %d %v", s, b)
	}
	// They change their mind.
	s, b = p.do("POST", path+"/5/join", "novza", "", nil)
	if s != 200 || b["teacher_id"] != 3.0 {
		t.Fatalf("join: %d %v", s, b)
	}
	if s, b := p.do("GET", "/v1/me", "", token, nil); s != 200 || b["id"] != 3.0 || b["phone"] != "+998901112233" {
		t.Errorf("the session after joining: %d %v", s, b)
	}
	if s, _ := p.signIn("90 111 22 33", "2233"); s != 200 {
		t.Errorf("signing in right after joining: %d", s)
	}
	if s, b := p.do("GET", "/v1/admin/support/teachers/3", "novza", "", nil); s != 200 || b["account"] != nil || len(b["log"].([]any)) != 3 {
		t.Errorf("the page after joining: %d %v", s, b)
	}
	if n := p.value(`SELECT count(*) FROM teachers WHERE id < 0`); n != 0 {
		t.Error("the account is still there")
	}
	if n := p.value(`SELECT count(*) FROM support_joins`); n != 0 {
		t.Error("the pairs are still there")
	}
}
