package app

import "testing"

// Who sees what of a child and of their teachers, over the whole API (spec
// 12.6 and 12.7).
func TestParentPages(t *testing.T) {
	p := newPanel(t)
	p.exec(`INSERT INTO parent_codes (student_client_id, code) VALUES (11, '10011'), (13, '10013');
UPDATE teachers SET telegram_username = 'dilnoza_a' WHERE id = 4`)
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
		if s != c.status || s == 200 && (at(b, "parent_card.telegram_username") != c.want || at(b, "parent_card.phone") != "+998900000003") {
			t.Errorf("%q: %d %v", name, s, b)
		}
	}
	p.do("PUT", "/v1/me/telegram-username", "", teacher, map[string]any{"username": "sarvar_k"})
	if s, _ := p.do("PUT", "/v1/me/telegram-username", "", student, map[string]any{"username": "someone"}); s != 403 {
		t.Errorf("a student sets one: %d", s)
	}
	if _, b := p.do("GET", "/v1/me", "", student, nil); at(b, "parent_card") != nil {
		t.Errorf("a student's card: %v", b)
	}
	if _, b := p.do("GET", "/v1/parent/teachers", "", token, nil); at(b["teachers"].([]any)[0].(map[string]any), "telegram") != "sarvar_k" {
		t.Errorf("the username the teacher set: %v", b)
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

	// The office's list of teachers without a number, by branch.
	p.exec(`UPDATE teachers SET login_phone = NULL, phone_raw = '' WHERE id = 4`)
	for who, want := range map[string]int{"manager": 1, "buxoro": 1, "novza": 0} {
		if s, b := p.do("GET", "/v1/admin/data-quality", who, "", nil); s != 200 || len(b["teachers_without_phone"].([]any)) != want {
			t.Errorf("%s: %d %v", who, s, b["teachers_without_phone"])
		}
	}
}
