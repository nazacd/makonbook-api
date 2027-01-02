package auth

import (
	"net/http"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/people"
)

// A signed-in person makes another address theirs with a code sent to it.
func TestChangeEmail(t *testing.T) {
	a := setupAccounts(t, nil)
	signup := func(email string) string {
		t.Helper()
		v := a.emailCode(email)
		r := a.do("POST", "/v1/auth/signup", "", map[string]any{"email_ticket": v.body["email_ticket"], "first_name": "Malika", "last_name": "Yusupova", "password": "a good password"})
		if r.status != http.StatusOK {
			t.Fatalf("signup %s: %d %v", email, r.status, r.body)
		}
		// Content needs a phone, the email doesn't.
		return r.body["token"].(string)
	}
	malika, other := signup("malika@example.com"), signup("other@example.com")
	start := func(token, email string) response {
		return a.do("POST", "/v1/me/email/start", token, map[string]string{"email": email})
	}
	verify := func(token, email, code string) response {
		return a.do("POST", "/v1/me/email/verify", token, map[string]string{"email": email, "code": code})
	}
	// ask sends a code to the address and reads it.
	ask := func(token, email string) string {
		t.Helper()
		a.clock.add(2 * time.Minute)
		n := a.mail.count(email)
		if r := start(token, email); r.status != http.StatusOK || r.body["resend_in"] != float64(60) {
			t.Fatalf("start %s: %d %v", email, r.status, r.body)
		}
		return a.mail.code(t, email, n+1)
	}

	if r := start("", "new@example.com"); r.status != http.StatusUnauthorized {
		t.Errorf("signed out: %d %v", r.status, r.body)
	}
	if r := start(malika, "not an email"); r.code() != CodeInvalidEmail {
		t.Errorf("not an address: %d %v", r.status, r.body)
	}
	if r := start(malika, " Malika@Example.com "); r.status != http.StatusConflict || r.code() != CodeEmailSame {
		t.Errorf("the same one: %d %v", r.status, r.body)
	}

	code := ask(malika, "new@example.com")
	if r := start(malika, "new@example.com"); r.code() != "rate_limited" {
		t.Errorf("another within a minute: %d %v", r.status, r.body)
	}
	// The code is good for this, by whoever asked for it, and for nothing else.
	if r := a.verifyEmail("new@example.com", code); r.code() != CodeCodeExpired {
		t.Errorf("signing in with it: %d %v", r.status, r.body)
	}
	if r := verify(other, "new@example.com", code); r.code() != CodeCodeExpired {
		t.Errorf("somebody else's code: %d %v", r.status, r.body)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	if r := verify(malika, "new@example.com", wrong); r.code() != CodeInvalidCode {
		t.Errorf("a wrong code: %d %v", r.status, r.body)
	}
	told := a.mail.count("malika@example.com")
	if r := verify(malika, "new@example.com", code); r.status != http.StatusOK || r.body["email"] != "new@example.com" {
		t.Fatalf("changed: %d %v", r.status, r.body)
	}
	if r := verify(malika, "new@example.com", code); r.code() != CodeCodeExpired {
		t.Errorf("the code twice: %d %v", r.status, r.body)
	}
	// The new address signs in, the old one doesn't and is told.
	a.mustLogin("new@example.com", "a good password")
	if r := a.login("malika@example.com", "a good password"); r.code() != CodeInvalidCredentials {
		t.Errorf("the old address: %d %v", r.status, r.body)
	}
	for range 200 {
		if a.mail.count("malika@example.com") > told {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if a.mail.count("malika@example.com") != told+1 {
		t.Error("the old address wasn't told")
	}

	// A sign-in code changes nobody's email.
	a.clock.add(2 * time.Minute)
	n := a.mail.count("third@example.com")
	if r := a.startEmail("third@example.com"); r.status != http.StatusOK {
		t.Fatalf("a sign-in code: %d %v", r.status, r.body)
	}
	if r := verify(malika, "third@example.com", a.mail.code(t, "third@example.com", n+1)); r.code() != CodeCodeExpired {
		t.Errorf("with a sign-in code: %d %v", r.status, r.body)
	}
	// An address somebody has is refused, once the code proved whose it is.
	if r := verify(malika, "other@example.com", ask(malika, "other@example.com")); r.status != http.StatusConflict || r.code() != CodeEmailTaken {
		t.Errorf("somebody's address: %d %v", r.status, r.body)
	}
	a.mustLogin("other@example.com", "a good password")

	// A teacher adds one they never had, and then signs in with a code sent to it.
	teacher := a.passwordFor("+998901000010", "0010")
	if r := verify(teacher, "ali@example.com", ask(teacher, "ali@example.com")); r.status != http.StatusOK || r.body["email"] != "ali@example.com" || r.body["kind"] != people.KindTeacher {
		t.Fatalf("a teacher's: %d %v", r.status, r.body)
	}
	if v := a.emailCode("ali@example.com"); v.body["status"] != "signed_in" {
		t.Errorf("signing in with it: %v", v.body)
	}
}

// A teacher whose number the school's records don't give may let parents see
// the one they sign in with, and take it back.
func TestTeacherShowsPhone(t *testing.T) {
	a := setupAccounts(t, nil)
	const phone = "+998901000010"
	teacher := a.passwordFor(phone, "0010")
	student := a.passwordFor("+998902001234", "1234")
	put := func(token string, phone any) response {
		return a.do("PUT", "/v1/me/parent-phone", token, map[string]any{"phone": phone})
	}
	card := func(r response) (shown, toShow any, byThem any) {
		t.Helper()
		c, _ := r.body["parent_card"].(map[string]any)
		if r.status != http.StatusOK || c == nil {
			t.Fatalf("profile: %d %v", r.status, r.body)
		}
		return c["phone"], c["phone_to_show"], c["phone_shown_by_teacher"]
	}
	want := func(what string, r response, shown, toShow any, byThem bool) {
		t.Helper()
		if a, b, c := card(r); a != shown || b != toShow || c != byThem {
			t.Errorf("%s: phone %v, to show %v, by them %v", what, a, b, c)
		}
	}
	me := func() response { return a.do("GET", "/v1/me", teacher, nil) }
	exec := func(sql string) {
		t.Helper()
		if _, err := a.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	// The school's record gives it: there is nothing to agree to.
	want("the school's", me(), phone, nil, false)

	// A colleague has it too: it is theirs to show.
	exec(`INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (11, 'Other', 'Person', '90 100 00 10', false)`)
	want("shared", me(), nil, phone, false)
	if r := put(teacher, "+998901112233"); r.status != http.StatusConflict || r.code() != CodePhoneChanged {
		t.Errorf("another number: %d %v", r.status, r.body)
	}
	if r := put(student, phone); r.status != http.StatusForbidden {
		t.Errorf("a student: %d %v", r.status, r.body)
	}
	want("agreed", put(teacher, phone), phone, nil, true)
	want("agreed twice", put(teacher, phone), phone, nil, true)
	want("taken back", put(teacher, nil), nil, phone, false)
	want("agreed again", put(teacher, phone), phone, nil, true)

	// The office's word is stronger, and it isn't offered again.
	exec(`UPDATE teachers SET phone_said = '` + phone + `', phone_said_theirs = false, phone_said_by = 'Aziz', phone_said_at = now() WHERE id = 10`)
	want("refused by the office", me(), nil, nil, false)
	if r := put(teacher, phone); r.code() != CodePhoneChanged {
		t.Errorf("a number the office refused: %d %v", r.status, r.body)
	}
	exec(`UPDATE teachers SET phone_said = NULL, phone_said_theirs = NULL, phone_said_by = NULL, phone_said_at = NULL WHERE id = 10`)
	want("the office's word taken back", me(), phone, nil, true)

	// Another number to sign in with is another question.
	exec(`UPDATE teachers SET login_phone = '+998901000099' WHERE id = 10`)
	want("a new number", me(), nil, "+998901000099", false)
}

// passwordFor signs in with the default password and chooses one.
func (a accounts) passwordFor(phone, standard string) string {
	a.t.Helper()
	token, _ := a.mustLogin(phone, standard)
	if r := a.do("POST", "/v1/auth/password", token, map[string]string{"current_password": standard, "new_password": "a good password"}); r.status != http.StatusNoContent {
		a.t.Fatalf("a password for %s: %d %v", phone, r.status, r.body)
	}
	return token
}
