package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
)

// add makes an account in the panel, in Novza, and signs them in with a password of
// their own.
func (p *panel) add() (page, token string) {
	p.t.Helper()
	const phone = "901112233"
	s, b := p.do("POST", "/v1/admin/support/accounts", "novza", "", map[string]any{"first_name": "Aziza", "last_name": "Test", "phone": phone, "office_id": 1, "active": true})
	if s != 201 {
		p.t.Fatalf("make the account: %d %v", s, b)
	}
	page = fmt.Sprintf("/v1/admin/support/teachers/%d", int(at(b, "profile.id").(float64)))
	s, token = p.signIn(phone, phone[len(phone)-4:])
	if s != 200 {
		p.t.Fatalf("sign in: %d", s)
	}
	if s, b := p.do("POST", "/v1/auth/password", "", token, map[string]any{"new_password": "a strong one"}); s != 204 {
		p.t.Fatalf("password: %d %v", s, b)
	}
	return page, token
}

// The review's finding 1: an admin decides about two people with one number
// only with the right for both.
func TestSamePhoneNeedsBothBranches(t *testing.T) {
	p := newPanel(t)
	_, token := p.add()
	// Teacher 4 teaches in Buxoro and is a support teacher there; 5 teaches
	// nobody, but is Buxoro's support teacher; student 13 is Buxoro's.
	p.exec(`INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (5, 'Kamola', 'Nazarova', '901112233', false);
		UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 4;
		INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (5, 2, 'x');
		INSERT INTO support_joins (id, account_id, person_kind, person_id, reason) VALUES
		  (5, -1000001, 'teacher', 4, 'name'), (6, -1000001, 'student', 13, 'student'), (7, -1000001, 'teacher', 5, 'name')`)
	const path = "/v1/admin/support/same-phone"
	_, b := p.do("GET", path, "novza", "", nil)
	raw, _ := json.Marshal(b)
	if len(b["pairs"].([]any)) != 3 || strings.Contains(string(raw), "998") || strings.Contains(string(raw), "Dilnoza") || strings.Contains(string(raw), "Kamola") ||
		strings.Contains(string(raw), "Dana") || strings.Contains(string(raw), `"can_decide":true`) || strings.Contains(string(raw), `"can_join":true`) {
		t.Errorf("novza sees %s", raw)
	}
	for _, id := range []string{"5", "6", "7"} {
		for _, what := range []string{"join", "leave"} {
			s, b := p.do("POST", path+"/"+id+"/"+what, "novza", "", nil)
			if msg, _ := at(b, "error.message").(string); s != 403 || at(b, "error.code") != "support_ask_manager" || !strings.Contains(msg, "manager") {
				t.Errorf("novza %ss %s: %d %v", what, id, s, b)
			}
		}
	}
	if n := p.value(`SELECT count(*) FROM support_joins WHERE left_at IS NULL`); n != 3 {
		t.Error("something was decided")
	}
	if s, b := p.do("GET", "/v1/me", "", token, nil); s != 200 || b["id"] != -1000001.0 {
		t.Errorf("the account: %d %v", s, b)
	}
	// Between two terms the Buxoro teacher has no lesson: which branch they
	// belong to isn't certain, so it stays a manager's to say.
	p.exec(`UPDATE schedule_items SET begin_date = current_date - 90, end_date = current_date - 2 WHERE 4 = ANY (teacher_ids)`)
	for _, what := range []string{"join", "leave"} {
		if s, b := p.do("POST", path+"/5/"+what, "novza", "", nil); s != 403 || at(b, "error.code") != "support_ask_manager" {
			t.Errorf("no lessons now, novza %ss: %d %v", what, s, b)
		}
	}
	// Nor is a lesson in Novza that is weeks away.
	p.exec(`UPDATE schedule_items SET begin_date = current_date + 30, end_date = NULL, group_id = 7 WHERE 4 = ANY (teacher_ids)`)
	if s, _ := p.do("POST", path+"/5/join", "novza", "", nil); s != 403 {
		t.Errorf("a lesson in a month: %d", s)
	}
	// A manager sees both, and decides.
	_, b = p.do("GET", path, "manager", "", nil)
	if raw, _ := json.Marshal(b); !strings.Contains(string(raw), "Dilnoza Aliyeva") || !strings.Contains(string(raw), "+998901112233") {
		t.Errorf("the manager sees %s", raw)
	}
	if s, b := p.do("POST", path+"/6/leave", "manager", "", nil); s != 200 {
		t.Errorf("the manager leaves two apart: %d %v", s, b)
	}
	// The other one with the number leaves: the manager joins.
	p.exec(`UPDATE teachers SET deactivated_at = now() WHERE id = 5`)
	if s, b := p.do("POST", path+"/5/join", "manager", "", nil); s != 200 || b["teacher_id"] != 4.0 {
		t.Errorf("the manager joins: %d %v", s, b)
	}
}

// Finding 2: a joined support teacher whose card has no lessons is switched
// off and on again, with their history.
func TestJoinedTeacherSwitchesOnAgain(t *testing.T) {
	p := newPanel(t)
	p.add()
	p.exec(`UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 3;
		INSERT INTO support_sessions (id, teacher_id, topic_id, starts_at, ends_at, capacity, status) VALUES
		  ('00000000-0000-0000-0000-0000000000a1', -1000001, 1, now() - interval '2 days', now() - interval '47 hours', 5, 'done');
		INSERT INTO support_joins (id, account_id, person_kind, person_id, reason) VALUES (5, -1000001, 'teacher', 3, 'name')`)
	if s, b := p.do("POST", "/v1/admin/support/same-phone/5/join", "novza", "", nil); s != 200 {
		t.Fatalf("join: %d %v", s, b)
	}
	const page = "/v1/admin/support/teachers/3"
	on := func(what string) {
		t.Helper()
		if _, b := p.do("GET", page, "novza", "", nil); b["can_switch_on"] != true {
			t.Errorf("%s: can't be switched on: %v", what, b["can_switch_on"])
		}
		s, b := p.do("POST", page+"/on", "novza", "", nil)
		if s != 200 || b["employed"] != true || b["off_at"] != nil || b["can_switch_on"] != false || len(b["history"].([]any)) != 1 {
			t.Fatalf("%s: switch on: %d %v", what, s, b)
		}
		if s, _ := p.signIn("901112233", "2233"); s != 200 {
			t.Errorf("%s: signing in: %d", what, s)
		}
	}
	// Switched off, then let go by the sync: no lessons any more.
	if s, b := p.do("POST", page+"/off", "novza", "", map[string]any{"confirm": true}); s != 200 {
		t.Fatalf("off: %d %v", s, b)
	}
	p.exec(`DELETE FROM schedule_items WHERE 3 = ANY (teacher_ids); UPDATE teachers SET deactivated_at = now(), login_phone = NULL WHERE id = 3`)
	on("off and on")
	// An earlier image's sync let them go while they were on.
	p.exec(`UPDATE teachers SET deactivated_at = now(), login_phone = NULL WHERE id = 3`)
	on("after a rollback")
	if s, b := p.do("POST", page+"/on", "novza", "", nil); s != 409 || at(b, "error.code") != "support_on" {
		t.Errorf("on already: %d %v", s, b)
	}
	// Never taken off the list: their page has the log (finding 8).
	if _, b := p.do("GET", page, "novza", "", nil); b["removable"] != false {
		t.Error("a joined teacher can be removed")
	}
	p.exec(`DELETE FROM support_sessions`)
	if s, _ := p.do("DELETE", page, "novza", "", nil); s != 409 {
		t.Errorf("removing a joined teacher: %d", s)
	}
	// Deleted there: a new account is the way, and it can be made.
	p.exec(`UPDATE teachers SET deactivated_at = now(), login_phone = NULL, missing_at = now() WHERE id = 3`)
	if s, b := p.do("POST", page+"/on", "novza", "", nil); s != 409 || !strings.Contains(at(b, "error.message").(string), "add them as a new support teacher") {
		t.Errorf("deleted: %d %v", s, b)
	}
	if _, b := p.do("GET", page, "novza", "", nil); b["deleted"] != true || b["can_switch_on"] != false || b["joined"] != true {
		t.Errorf("deleted: %v %v %v", b["deleted"], b["can_switch_on"], b["joined"])
	}
	p.add()
	p.exec(`UPDATE teachers SET missing_at = NULL WHERE id = 3`)
	// Fired in HolliHop is fired.
	p.exec(`UPDATE teachers SET deactivated_at = now(), login_phone = NULL, fired = true WHERE id = 3`)
	if s, b := p.do("POST", page+"/on", "novza", "", nil); s != 409 || !strings.Contains(at(b, "error.message").(string), "fired") {
		t.Errorf("fired: %d %v", s, b)
	}
}

// Finding 4: what comes in while the account is being joined waits, and is
// done for the teacher they are now.
func TestRequestsDuringAJoinAreKept(t *testing.T) {
	p := newPanel(t)
	page, token := p.add()
	if s, b := p.do("POST", page+"/attached", "novza", "", map[string]any{"teacher_id": 3}); s != 200 {
		t.Fatalf("attach: %d %v", s, b)
	}
	// The lesson is now, whatever the hour the test runs at.
	p.exec(`UPDATE homework_checks SET starts_at = now() - interval '5 minutes', ends_at = now() + interval '1 hour';
		UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 4`)
	_, b := p.do("GET", "/v1/teacher/homework-checks", "", token, nil)
	check, _ := b["checks"].([]any)[0].(map[string]any)["id"].(string)

	tx, err := p.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := people.JoinTeacher(t.Context(), tx, -1000001, 4, "Manager"); err != nil {
		t.Fatal(err)
	}
	type answer struct {
		what   string
		status int
		body   map[string]any
	}
	answers := make(chan answer, 4)
	ask := func(what, method, path, token string, body any) {
		go func() {
			s, b := p.do(method, path, "", token, body)
			answers <- answer{what, s, b}
		}()
	}
	ask("sign in", "POST", "/v1/auth/login", "", map[string]any{"login": "901112233", "password": "a strong one", "device_id": "web"})
	ask("username", "PUT", "/v1/auth/username", token, map[string]any{"username": "aziza_t"})
	ask("mark", "PUT", "/v1/teacher/homework-checks/"+check+"/marks/11", token, map[string]any{"done": true})
	select {
	case a := <-answers:
		t.Fatalf("%s didn't wait: %d %v", a.what, a.status, a.body)
	case <-time.After(700 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	var fresh string
	for range 3 {
		a := <-answers
		if a.status != 200 {
			t.Errorf("%s: %d %v", a.what, a.status, a.body)
		}
		if a.what == "sign in" {
			fresh, _ = a.body["token"].(string)
		}
	}
	if s, b := p.do("GET", "/v1/me", "", fresh, nil); s != 200 || b["id"] != 4.0 || b["username"] != "aziza_t" {
		t.Errorf("the session of that moment: %d %v", s, b)
	}
	if n := p.value(`SELECT count(*) FROM homework_marks WHERE marked_by = 4 AND done`); n != 1 {
		t.Error("the mark is lost")
	}
	if n := p.value(`SELECT (SELECT count(*) FROM credentials WHERE person_id = -1000001) + (SELECT count(*) FROM auth_sessions WHERE person_kind = 'teacher' AND person_id = -1000001)`); n != 0 {
		t.Errorf("%d rows are left under the account's id", n)
	}
}

// Everything else a support teacher saves while the join runs is the card's.
func TestSavesDuringAJoinAreKept(t *testing.T) {
	p := newPanel(t)
	_, token := p.add()
	p.exec(`UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 4;
		INSERT INTO library_books (id, title, author, subject, description, pages, pdf_key, pdf_sha256, pdf_bytes, listed) VALUES ('b1', 'B', 'A', 'math', '', 90, 'k', 'x', 1, true);
		INSERT INTO notifications (person_kind, person_id, kind, title, body) VALUES ('teacher', -1000001, 'support', 'x', 'y')`)
	tx, err := p.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := people.JoinTeacher(t.Context(), tx, -1000001, 4, "Manager"); err != nil {
		t.Fatal(err)
	}
	saves := []struct {
		method, path string
		body         any
		saved        string // counts what is the card's afterwards
	}{
		{"PUT", "/v1/library/b1/progress", map[string]any{"page": 41}, `SELECT count(*) FROM library_progress WHERE person_kind = 'teacher' AND person_id = 4 AND page = 41`},
		{"PUT", "/v1/me/notification-settings", map[string]any{"quiet_hours": false}, `SELECT count(*) FROM push_prefs WHERE person_kind = 'teacher' AND person_id = 4 AND NOT quiet`},
		{"PUT", "/v1/me/profile", map[string]any{"first_name": "Azi", "last_name": "T"}, `SELECT count(*) FROM teachers WHERE id = 4 AND first_name_custom = 'Azi'`},
		{"PUT", "/v1/teacher/support/hours", map[string]any{"hours": []any{map[string]any{"weekday": 1, "starts": "10:00", "ends": "12:00"}}}, `SELECT count(*) FROM support_hours WHERE teacher_id = 4`},
		{"PUT", "/v1/teacher/support/profile", map[string]any{"headline": "Mine"}, `SELECT count(*) FROM support_teachers WHERE teacher_id = 4 AND headline = 'Mine'`},
		{"PUT", "/v1/me/notifications/read", map[string]any{"all": true}, `SELECT count(*) FROM notifications WHERE person_kind = 'teacher' AND person_id = 4 AND read_at IS NOT NULL`},
	}
	type answer struct {
		path   string
		status int
		body   map[string]any
	}
	answers := make(chan answer, len(saves))
	for _, c := range saves {
		go func() {
			s, b := p.do(c.method, c.path, "", token, c.body)
			answers <- answer{c.path, s, b}
		}()
	}
	select {
	case a := <-answers:
		t.Fatalf("%s didn't wait: %d %v", a.path, a.status, a.body)
	case <-time.After(700 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range saves {
		if a := <-answers; a.status != 200 && a.status != 204 {
			t.Errorf("%s: %d %v", a.path, a.status, a.body)
		}
	}
	for _, c := range saves {
		if n := p.value(c.saved); n != 1 {
			t.Errorf("%s was answered and isn't saved", c.path)
		}
	}
}

// The panel, the planner and the join take their locks in one order: joins
// under constant saving neither fail nor fail a save.
func TestJoinsAndSavesDontLockEachOther(t *testing.T) {
	p := newPanel(t)
	const rounds = 12
	for i := range rounds {
		_, token := p.add()
		p.exec(`UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 4`)
		account := p.value(`SELECT id FROM teachers WHERE source = 'office'`)
		page := fmt.Sprintf("/v1/admin/support/teachers/%d", account)
		hours := map[string]any{"hours": []any{map[string]any{"weekday": 1 + i%7, "starts": "10:00", "ends": "12:00"}}}
		stop, done := make(chan struct{}), make(chan string, 4)
		for _, save := range []func() (int, map[string]any){
			func() (int, map[string]any) { return p.do("PUT", page+"/hours", "manager", "", hours) },
			func() (int, map[string]any) { return p.do("PUT", "/v1/teacher/support/hours", "", token, hours) },
			func() (int, map[string]any) {
				return p.do("PUT", page, "manager", "", map[string]any{"office_id": 1, "active": true, "headline": time.Now().String()})
			},
			func() (int, map[string]any) {
				return p.do("PUT", "/v1/teacher/support/profile", "", token, map[string]any{"headline": time.Now().String()})
			},
		} {
			go func() {
				for {
					if s, b := save(); s >= 500 {
						done <- fmt.Sprintf("%d %v", s, b)
						return
					}
					select {
					case <-stop:
						done <- ""
						return
					default:
					}
				}
			}()
		}
		time.Sleep(30 * time.Millisecond)
		err := pgx.BeginFunc(t.Context(), p.pool, func(tx pgx.Tx) error {
			_, err := people.JoinTeacher(t.Context(), tx, int32(account), 4, "Manager") //nolint:gosec // an id
			return err
		})
		if err != nil {
			t.Errorf("join %d: %v", i, err)
		}
		close(stop)
		for range 4 {
			if bad := <-done; bad != "" {
				t.Errorf("a save in round %d: %s", i, bad)
			}
		}
		p.exec(`DELETE FROM support_teachers WHERE teacher_id = 4; UPDATE teachers SET phone_raw = '', login_phone = NULL WHERE id = 4; DELETE FROM teachers WHERE source = 'office'`)
		if t.Failed() {
			return
		}
	}
}

func TestPasswordDuringAJoinIsKept(t *testing.T) {
	p := newPanel(t)
	_, token := p.add()
	_, other := p.signIn("901112233", "a strong one")
	p.exec(`UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 4`)
	tx, err := p.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err := people.JoinByHand(t.Context(), tx, -1000001, 4, "Manager"); err != nil {
		t.Fatal(err)
	}
	status := make(chan int, 1)
	go func() {
		s, _ := p.do("POST", "/v1/auth/password", "", token, map[string]any{"current_password": "a strong one", "new_password": "a stronger one"})
		status <- s
	}()
	select {
	case s := <-status:
		t.Fatalf("the password didn't wait for the join: %d", s)
	case <-time.After(1500 * time.Millisecond): // hashing takes a while
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s := <-status; s != 204 {
		t.Fatalf("password: %d", s)
	}
	if s, _ := p.signIn("901112233", "a stronger one"); s != 200 {
		t.Errorf("the new password: %d", s)
	}
	if s, _ := p.signIn("901112233", "a strong one"); s != 401 {
		t.Errorf("the old password: %d", s)
	}
	if s, _ := p.do("GET", "/v1/me", "", other, nil); s != 401 {
		t.Errorf("the other session after a new password: %d", s)
	}
	if s, _ := p.do("GET", "/v1/me", "", token, nil); s != 200 {
		t.Errorf("this session: %d", s)
	}
}

// Finding 5: planned lessons at one hour are on the person's page.
func TestLessonsAtOneHourAreShown(t *testing.T) {
	p := newPanel(t)
	page, token := p.add()
	if _, b := p.do("GET", page, "novza", "", nil); len(b["overlaps"].([]any)) != 0 {
		t.Errorf("overlaps: %v", b["overlaps"])
	}
	p.exec(`UPDATE teachers SET phone_raw = '901112233', login_phone = NULL WHERE id = 3;
		INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (3, 1, 'x');
		INSERT INTO support_sessions (teacher_id, topic_id, starts_at, ends_at, capacity) VALUES
		  (-1000001, 1, now() + interval '1 day', now() + interval '25 hours', 5), (3, 2, now() + interval '1 day', now() + interval '25 hours', 5);
		INSERT INTO support_joins (id, account_id, person_kind, person_id, reason) VALUES (5, -1000001, 'teacher', 3, 'name')`)
	if s, b := p.do("POST", "/v1/admin/support/same-phone/5/join", "novza", "", nil); s != 200 {
		t.Fatalf("join: %d %v", s, b)
	}
	_, b := p.do("GET", "/v1/admin/support/teachers/3", "novza", "", nil)
	overlaps := b["overlaps"].([]any)
	if len(overlaps) != 1 || len(overlaps[0].(map[string]any)["topics"].([]any)) != 2 || len(b["sessions"].([]any)) != 2 {
		t.Errorf("the page: %v", overlaps)
	}
	_, b = p.do("GET", "/v1/me/notifications", "", token, nil)
	if raw, _ := json.Marshal(b); !strings.Contains(string(raw), "Two support lessons at one hour") {
		t.Errorf("the support teacher isn't told: %s", raw)
	}
}

// Finding 8: a name nobody can read, and the lock on numbers.
func TestNamesAndNumbers(t *testing.T) {
	p := newPanel(t)
	for _, n := range [][2]string{{"\u200b", "Test"}, {"Aziza", "\u200f"}, {"Aziza", "123"}, {".", "Test"}} {
		if s, b := p.do("POST", "/v1/admin/support/accounts", "novza", "", map[string]any{"first_name": n[0], "last_name": n[1], "phone": "901112233", "office_id": 1, "active": true}); s != 422 {
			t.Errorf("%q: %d %v", n, s, b)
		}
	}
	s, b := p.do("POST", "/v1/admin/support/accounts", "novza", "", map[string]any{"first_name": "Az\u200biza\u200f", "last_name": "Test", "phone": "901112233", "office_id": 1, "active": true})
	if s != 201 || at(b, "account.first_name") != "Aziza" {
		t.Errorf("a pasted name: %d %v", s, at(b, "account.first_name"))
	}

	// A web account merged into the person with its number waits for whoever
	// gives numbers out.
	p.exec(`UPDATE teachers SET phone_raw = '+998900000099', login_phone = NULL WHERE id = 3`)
	tx, err := p.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err := pgx.BeginFunc(t.Context(), tx, func(tx pgx.Tx) error { return people.LockPhones(t.Context(), tx) }); err != nil {
		t.Fatal(err)
	}
	merged := make(chan error, 1)
	go func() {
		merged <- auth.NewService(p.pool, people.NewDirectory(p.pool), auth.NewHasher()).MergeWebAccount(t.Context(), -1000001, people.KindTeacher, 3, "+998900000099")
	}()
	select {
	case err := <-merged:
		t.Fatalf("the web account didn't wait: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-merged; err != nil {
		t.Errorf("merge: %v", err)
	}
}

// Whose word an account's name and number are: whoever wrote them last. The
// sync goes by it (internal/sync).
func TestWhoVouchesForAnAccount(t *testing.T) {
	p := newPanel(t)
	vouched := func(what, want string) {
		t.Helper()
		var got string
		if err := p.pool.QueryRow(t.Context(), `SELECT vouched_all::text || ' ' || vouched_offices::text FROM support_teachers WHERE teacher_id = -1000001`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: %s, want %s", what, got, want)
		}
	}
	account := map[string]any{"first_name": "Aziza", "last_name": "Test", "phone": "901112233", "office_id": 1, "active": true}
	if s, b := p.do("POST", "/v1/admin/support/accounts", "manager", "", account); s != 201 {
		t.Fatalf("%d %v", s, b)
	}
	vouched("made by a manager", "true {}")
	if n := p.value(`SELECT count(*) FROM support_teachers WHERE vouched_type = 'Employee' AND vouched_id = 1`); n != 1 {
		t.Error("who made it isn't kept")
	}
	change := func(who, last string) {
		t.Helper()
		if s, b := p.do("PUT", "/v1/admin/support/teachers/-1000001/account", who, "", map[string]any{"first_name": "Aziza", "last_name": last, "phone": "901112233"}); s != 200 {
			t.Fatalf("%d %v", s, b)
		}
	}
	change("novza", "Test")
	vouched("saved as it was", "true {}")
	change("novza", "Aliyeva")
	vouched("another name, by Novza's admin", "false {1}")
	change("manager", "Test")
	vouched("corrected by a manager", "true {}")
}
