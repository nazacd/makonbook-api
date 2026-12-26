package app

import "testing"

// Who sees what of a child and of their teachers, over the whole API (spec
// 12.6 and 12.7).
func TestParentPages(t *testing.T) {
	p := newPanel(t)
	p.exec(`INSERT INTO parent_codes (student_client_id, code) VALUES (11, '10011'), (13, '10013');
UPDATE teachers SET telegram_username = 'dilnoza_a', telegram_confirmed_at = now() WHERE id = 4`)
	s, b := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": "10011", "device_id": "phone"})
	token, _ := b["token"].(string)
	if s != 200 {
		t.Fatalf("login: %d %v", s, b)
	}
	for path, want := range map[string]int{"home": 200, "diary": 200, "diary?month=x": 422, "grades": 200, "teachers": 200, "rating": 200, "homework-checks": 200,
		"child": 200, "attendance": 200, "reports": 200} {
		if s, b := p.do("GET", "/v1/parent/"+path, "", token, nil); s != want {
			t.Errorf("%s: %d %v, want %d", path, s, b, want)
		}
	}
	_, b = p.do("GET", "/v1/parent/teachers", "", token, nil)
	list, _ := b["teachers"].([]any)
	if len(list) != 1 || at(list[0].(map[string]any), "phone") != "+998900000003" || at(list[0].(map[string]any), "telegram") != nil {
		t.Errorf("the child's teachers: %v", b)
	}

	// Nobody else's token opens a parent's page.
	_, student := p.signIn("90 000 00 11", "0011")
	_, teacher := p.signIn("90 000 00 03", "0003")
	for _, other := range []string{"", "x", student, teacher} {
		for _, path := range []string{"home", "diary", "grades", "teachers"} {
			if s, _ := p.do("GET", "/v1/parent/"+path, "", other, nil); s != 401 {
				t.Errorf("%s with another's token: %d", path, s)
			}
		}
	}

	// The teacher's own card, and their username.
	p.do("POST", "/v1/auth/password", "", teacher, map[string]any{"current_password": "0003", "new_password": "a-good-password"})
	p.do("POST", "/v1/auth/password", "", student, map[string]any{"current_password": "0011", "new_password": "a-good-password"})
	for name, c := range map[string]struct {
		status int
		want   any
	}{"@Sarvar_K": {200, "Sarvar_K"}, "https://t.me/sarvar1/": {200, "sarvar1"}, "сарвар": {422, nil}, "a b": {422, nil}, "1abcd": {422, nil}, "": {200, nil}} {
		s, b := p.do("PUT", "/v1/me/telegram-username", "", teacher, map[string]any{"username": name})
		if s != c.status || s == 200 && (at(b, "parent_card.telegram_to_confirm") != c.want || at(b, "parent_card.telegram_username") != nil || at(b, "parent_card.phone") != "+998900000003") {
			t.Errorf("%q: %d %v", name, s, b)
		}
	}
	const username = "/v1/me/telegram-username"
	tg := func(method, path, name string, status int, code string) map[string]any {
		t.Helper()
		s, b := p.do(method, path, "", teacher, map[string]any{"username": name})
		if got, _ := at(b, "error.code").(string); s != status || got != code {
			t.Fatalf("%s %s %q: %d %v", method, path, name, s, b)
		}
		return b
	}
	parentsRead := func() any {
		t.Helper()
		_, b := p.do("GET", "/v1/parent/teachers", "", token, nil)
		return at(b["teachers"].([]any)[0].(map[string]any), "telegram")
	}
	// Saved, parents see nothing; another name than the saved one can't be confirmed.
	tg("PUT", username, "sarvar_k", 200, "")
	if parentsRead() != nil {
		t.Error("parents read a username nobody confirmed")
	}
	tg("POST", username+"/confirm", "sarvar_x", 409, "telegram_username_changed")
	tg("POST", username+"/confirm", "@Sarvar_K", 200, "")
	if parentsRead() != "sarvar_k" {
		t.Errorf("confirmed: %v", parentsRead())
	}
	tg("PUT", username, "Sarvar_K", 200, "") // the same one again stays confirmed
	if parentsRead() != "Sarvar_K" {
		t.Errorf("the same again: %v", parentsRead())
	}
	// Another teacher's is refused, whatever its case, also when both save it before either confirms.
	tg("PUT", username, "DILNOZA_a", 409, "telegram_username_taken")
	p.exec(`UPDATE teachers SET telegram_username = 'both_of_us', telegram_confirmed_at = NULL WHERE id = 4`)
	tg("PUT", username, "both_of_us", 200, "")
	if parentsRead() != nil {
		t.Error("a new username is seen before it is confirmed")
	}
	p.exec(`UPDATE teachers SET telegram_confirmed_at = now() WHERE id = 4`)
	tg("POST", username+"/confirm", "both_of_us", 409, "telegram_username_taken")
	tg("PUT", username, "sarvar_k", 200, "")
	tg("POST", username+"/confirm", "sarvar_k", 200, "")

	// The office reads them, on the employees' list or not, and takes one away.
	p.exec(`INSERT INTO staff (name, teacher_id) VALUES ('Sarvar Karimov', 3)`)
	_, b = p.do("GET", "/v1/admin/employees", "manager", "", nil)
	if e := b["employees"].([]any)[0].(map[string]any); at(e, "teacher.telegram.username") != "sarvar_k" || at(e, "teacher.telegram.confirmed") != true || len(b["telegrams"].([]any)) != 2 {
		t.Errorf("the office's record: %v %v", e["teacher"], b["telegrams"])
	}
	for _, c := range []struct {
		who    string
		id     string
		status int
	}{{"novza", "3", 403}, {"manager", "3", 204}, {"manager", "3", 404}} {
		if s, _ := p.do("DELETE", "/v1/admin/teachers/"+c.id+"/telegram-username", c.who, "", nil); s != c.status {
			t.Errorf("%s removes it: %d, want %d", c.who, s, c.status)
		}
	}
	if _, b := p.do("GET", "/v1/me", "", teacher, nil); at(b, "parent_card.telegram_username") != nil || parentsRead() != nil {
		t.Errorf("after it was removed: %v", b["parent_card"])
	}
	if s, _ := p.do("PUT", "/v1/me/telegram-username", "", student, map[string]any{"username": "someone"}); s != 403 {
		t.Errorf("a student sets one: %d", s)
	}
	if _, b := p.do("GET", "/v1/me", "", student, nil); at(b, "parent_card") != nil {
		t.Errorf("a student's card: %v", b)
	}

	// The school's phone: for who sees every branch.
	const settings = "/v1/admin/parent-settings"
	phone := map[string]any{"school_phone": "+998 71 200 00 00"}
	for who, want := range map[string]int{"examiner": 403, "novza": 403, "manager": 200} {
		if s, _ := p.do("PUT", settings, who, "", phone); s != want {
			t.Errorf("%s sets the school's phone: %d", who, s)
		}
	}
	if s, b := p.do("PUT", settings, "manager", "", map[string]any{"school_phone": "12"}); s != 422 {
		t.Errorf("a phone that isn't one: %d %v", s, b)
	}
	if _, b := p.do("GET", "/v1/parent/teachers", "", token, nil); at(b, "school.phone") != "+998712000000" {
		t.Errorf("the school's phone: %v", b)
	}

	// Too many wrong codes on a phone: a wait of minutes, for the right one too;
	// the phone that is signed in doesn't notice.
	for i := range 5 {
		if s, _ := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": "99999", "device_id": "guesser"}); s != 401 {
			t.Errorf("wrong code %d: %d", i, s)
		}
	}
	if s, b := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": "10011", "device_id": "guesser"}); s != 429 || at(b, "error.message") != "too many wrong codes, try again in 5 min" {
		t.Errorf("after five: %d %v", s, b)
	}
	if s, _ := p.do("GET", "/v1/parent/home", "", token, nil); s != 200 {
		t.Errorf("the phone that is signed in: %d", s)
	}

	// The office's switch: a new phone can't sign in, whatever the code; the one
	// that is signed in goes on, and so does everybody once it is off.
	const known = "/v1/admin/parent-settings/known-only"
	for who, want := range map[string]int{"examiner": 403, "novza": 403} {
		if s, _ := p.do("PUT", known, who, "", map[string]any{"hours": 3}); s != want {
			t.Errorf("%s switches it on: %d", who, s)
		}
	}
	// The networks a teacher or the office use are known from their first request on.
	if n := p.value(`SELECT count(*) FROM parent_networks WHERE trusted`); n != 1 {
		t.Errorf("a teacher's network: %d", n)
	}
	p.do("PUT", known, "manager", "", map[string]any{"hours": 3})
	if s, b := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": "10011", "device_id": "a parent at the school's Wi-Fi"}); s != 200 {
		t.Errorf("a new phone at the school, on the day of the release: %d %v", s, b)
	}
	p.exec(`DELETE FROM parent_networks`)
	for _, code := range []string{"10011", "99999"} {
		if s, b := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": code, "device_id": "a new phone's own long id"}); s != 403 || at(b, "error.code") != "parent_sign_in_paused" || at(b, "error.until") == nil || at(b, "error.school.phone") != "+998712000000" {
			t.Errorf("a new phone, %s: %d %v", code, s, b)
		}
	}
	if s, _ := p.do("GET", "/v1/parent/home", "", token, nil); s != 200 {
		t.Errorf("signed in, with the switch on: %d", s)
	}
	p.do("PUT", known, "manager", "", map[string]any{"hours": 0})
	if s, _ := p.do("POST", "/v1/parent/login", "", "", map[string]any{"code": "10011", "device_id": "a new phone's own long id"}); s != 200 {
		t.Errorf("off again: %d", s)
	}

	// The office's list of teachers without a number, by branch.
	p.exec(`UPDATE teachers SET login_phone = NULL, phone_raw = '' WHERE id = 4`)
	for who, c := range map[string]struct {
		phone string
		want  int
	}{"examiner": {"+998900000003", 403}, "buxoro": {"+998900000003", 404}, "novza": {"+998900000004", 422}, "manager": {"+998900000003", 204}} {
		if s, b := p.do("PUT", "/v1/admin/teachers/3/phone-confirmed", who, "", map[string]any{"phone": c.phone}); s != c.want {
			t.Errorf("%s says %s is teacher 3's: %d %v", who, c.phone, s, b)
		}
	}
	if s, b := p.do("GET", "/v1/admin/data-quality", "novza", "", nil); s != 200 || len(b["confirmed_phones"].([]any)) != 1 || at(b["confirmed_phones"].([]any)[0].(map[string]any), "by") != "Manager M" {
		t.Errorf("who said it: %v", b["confirmed_phones"])
	}
	if s, _ := p.do("DELETE", "/v1/admin/teachers/3/phone-confirmed", "novza", "", nil); s != 204 {
		t.Errorf("taken back: %d", s)
	}
	// Groups whose attendance nobody takes in the app.
	p.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) SELECT g, (now() AT TIME ZONE 'Asia/Tashkent')::date - 3, 60, '{}' FROM unnest(ARRAY[7, 9]) g;
INSERT INTO attendance_records (group_id, student_client_id, date, pass) VALUES (7, 11, (now() AT TIME ZONE 'Asia/Tashkent')::date - 3, true);
INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at) VALUES (9, (now() AT TIME ZONE 'Asia/Tashkent')::date - 3, 4, '\x00', now() - interval '3 days', now() - interval '3 days')`)
	if _, b := p.do("GET", "/v1/admin/data-quality", "manager", "", nil); at(b, "without_attendance.of") != 2.0 || len(at(b, "without_attendance.groups").([]any)) != 1 ||
		at(at(b, "without_attendance.groups").([]any)[0].(map[string]any), "absences") != 1.0 {
		t.Errorf("groups without attendance: %v", b["without_attendance"])
	}
	for who, want := range map[string]int{"manager": 1, "buxoro": 1, "novza": 0} {
		if s, b := p.do("GET", "/v1/admin/data-quality", who, "", nil); s != 200 || len(b["teachers_without_phone"].([]any)) != want {
			t.Errorf("%s: %d %v", who, s, b["teachers_without_phone"])
		}
	}
}
