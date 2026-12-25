package auth

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// fakeApple is Apple's token and revoke endpoints.
type fakeApple struct {
	t       *testing.T
	key     *ecdsa.PrivateKey
	mu      gosync.Mutex
	traded  []string
	revoked []string
	answer  int // when not 0: every call answers this status
}

func (f *fakeApple) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.secret(r.PostForm.Get("client_secret"), r.PostForm.Get("client_id"))
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	switch {
	case f.answer != 0:
		fail(f.answer, "server_error")
	case r.URL.Path == "/auth/token" && r.PostForm.Get("grant_type") == "authorization_code":
		code := r.PostForm.Get("code")
		if !strings.HasPrefix(code, "code-") {
			fail(http.StatusBadRequest, "invalid_grant")
			return
		}
		f.traded = append(f.traded, code)
		_ = json.NewEncoder(w).Encode(map[string]string{"refresh_token": "token-of-" + code, "access_token": "x"})
	case r.URL.Path == "/auth/revoke" && r.PostForm.Get("token_type_hint") == "refresh_token":
		f.revoked = append(f.revoked, r.PostForm.Get("token"))
	default:
		http.NotFound(w, r)
	}
}

// secret checks the client secret as Apple does.
func (f *fakeApple) secret(token, clientID string) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		f.t.Errorf("client secret %q", token)
		return
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if len(sig) != 64 || !ecdsa.Verify(&f.key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		f.t.Error("the client secret's signature is wrong")
	}
	read := func(part string) map[string]any {
		b, _ := base64.RawURLEncoding.DecodeString(part)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		return m
	}
	h, c := read(parts[0]), read(parts[1])
	if h["alg"] != "ES256" || h["kid"] != "KEY1" || c["iss"] != "TEAM1" || c["aud"] != "https://appleid.apple.com" || c["sub"] != clientID || clientID != "uz.makonbook.app" {
		f.t.Errorf("client secret: %v %v for %s", h, c, clientID)
	}
	if life := c["exp"].(float64) - c["iat"].(float64); life <= 0 || life > 15777000 {
		f.t.Errorf("a client secret for %v seconds", life)
	}
}

func (f *fakeApple) calls() (traded, revoked int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.traded), len(f.revoked)
}

func newP8(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// The .p8 file goes in .env as it is, on one line, or in base64.
func TestParseAppleKey(t *testing.T) {
	k, file := newP8(t)
	for name, s := range map[string]string{"the file": file, "one line": strings.ReplaceAll(file, "\n", `\n`), "base64": base64.StdEncoding.EncodeToString([]byte(file))} {
		if got, err := ParseAppleKey(s); err != nil || !got.Equal(k) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, s := range []string{"", "not a key", "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"} {
		if _, err := ParseAppleKey(s); err == nil || (len(s) > 9 && strings.Contains(err.Error(), "AAAA")) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

// Deleting an account revokes its Sign in with Apple at Apple, afterwards:
// with the token its sign-in left, or a code the app sent for it (21.9).
func TestAppleRevoked(t *testing.T) {
	a := setupAccounts(t, nil)
	var logs syncBuffer
	a.svc.WithLog(slog.New(slog.NewTextHandler(&logs, nil)))
	keys := newFakeTelegram(t)
	keySrv := httptest.NewServer(keys)
	t.Cleanup(keySrv.Close)
	k, _ := newP8(t)
	apple := &fakeApple{t: t, key: k}
	srv := httptest.NewServer(apple)
	t.Cleanup(srv.Close)
	key := AppleKey{TeamID: "TEAM1", KeyID: "KEY1", Private: k}
	cfg := AppleConfig{ClientIDs: []string{"uz.makonbook.app"}, KeysURL: keySrv.URL + "/jwks", TokensURL: srv.URL}
	in := func(sub, code string) string {
		t.Helper()
		now := a.clock.now()
		r := a.do("POST", "/v1/auth/apple", "", map[string]any{"authorization_code": code, "first_name": "Madina", "identity_token": keys.sign(map[string]any{
			"iss": "https://appleid.apple.com", "aud": "uz.makonbook.app", "sub": sub, "iat": now.Unix(), "exp": now.Add(10 * time.Minute).Unix(),
			"email": sub + "@example.com", "email_verified": "true"})})
		if r.status != http.StatusOK {
			t.Fatalf("sign in %s: %d %v", sub, r.status, r.body)
		}
		return r.body["token"].(string)
	}
	leave := func(token string, body any) {
		t.Helper()
		if r := a.do("DELETE", "/v1/me", token, body); r.status != http.StatusNoContent {
			t.Fatalf("delete: %d %v", r.status, r.body)
		}
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := a.pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	until := func(sql string) {
		t.Helper()
		for range 100 {
			if count(sql) == 1 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("never: %s", sql)
	}

	// No key: deleted as ever, and the log says so without saying who.
	a.svc.WithApple(cfg)
	leave(in("sub-none", "code-0"), nil)
	if traded, _ := apple.calls(); traded != 0 || count(`SELECT count(*) FROM apple_revocations`) != 0 {
		t.Error("something was sent to Apple without a key")
	}
	if l := logs.String(); !strings.Contains(l, "APPLE_KEY_ID isn't set") || strings.Contains(l, "sub-none") || strings.Contains(l, "Madina") {
		t.Errorf("the log: %s", l)
	}

	cfg.Key = &key
	a.svc.WithApple(cfg)
	revoker := NewAppleRevoker(a.pool, key, srv.URL, slogDiscard())
	at := time.Now()
	revoker.tokens.now = func() time.Time { return at }
	run := func(want int) {
		t.Helper()
		if n, err := revoker.RunOnce(t.Context()); err != nil || n != want {
			t.Fatalf("revoked %d (%v), want %d", n, err, want)
		}
	}

	// The code of the sign-in leaves a token; Apple down doesn't hold the
	// deletion up, and the worker tries again, later each time.
	token := in("sub-1", "code-1")
	until(`SELECT count(*) FROM apple_links WHERE refresh_token = 'token-of-code-1' AND client_id = 'uz.makonbook.app'`)
	apple.answer = http.StatusInternalServerError
	leave(token, nil)
	if count(`SELECT count(*) FROM apple_revocations`) != 1 || count(`SELECT count(*) FROM apple_links`) != 0 {
		t.Fatal("no note of what to revoke, or the link is still there")
	}
	at = at.Add(time.Second)
	run(0)
	if count(`SELECT tries FROM apple_revocations`) != 1 {
		t.Error("the try isn't counted")
	}
	apple.answer = 0
	run(0) // not yet
	at = at.Add(3 * time.Minute)
	run(1)
	if _, revoked := apple.calls(); revoked != 1 || apple.revoked[0] != "token-of-code-1" || count(`SELECT count(*) FROM apple_revocations`) != 0 {
		t.Errorf("revoked: %v", apple.revoked)
	}

	// An old app's sign-in left none: the code the app gets for the deletion.
	leave(in("sub-2", ""), map[string]string{"apple_authorization_code": "code-2"})
	at = time.Now().Add(time.Second)
	run(1)
	if apple.revoked[len(apple.revoked)-1] != "token-of-code-2" {
		t.Errorf("revoked with the new code: %v", apple.revoked)
	}
	// A code Apple doesn't know, or one that is too old, is let go.
	leave(in("sub-3", ""), map[string]string{"apple_authorization_code": "bad"})
	at = time.Now().Add(time.Second)
	run(0)
	leave(in("sub-4", ""), map[string]string{"apple_authorization_code": "code-4"})
	at = time.Now().Add(10 * time.Minute)
	run(0)
	if n := count(`SELECT count(*) FROM apple_revocations`); n != 0 {
		t.Errorf("%d still waiting", n)
	}
	// Back with the same Apple account before the worker came by: at Apple the
	// old permission is the new one, so it isn't revoked, until they leave again.
	_, had := apple.calls()
	token = in("sub-6", "code-6")
	until(`SELECT count(*) FROM apple_links WHERE refresh_token = 'token-of-code-6'`)
	leave(token, nil)
	leave(in("sub-7", ""), map[string]string{"apple_authorization_code": "code-7"})
	token = in("sub-6", "code-6b")
	until(`SELECT count(*) FROM apple_links WHERE refresh_token = 'token-of-code-6b'`)
	at = time.Now().Add(time.Second)
	run(1) // the other one's
	if _, revoked := apple.calls(); revoked != had+1 || apple.revoked[revoked-1] != "token-of-code-7" {
		t.Errorf("revoked: %v", apple.revoked)
	}
	leave(token, nil)
	at = time.Now().Add(time.Second)
	run(1)
	if l := apple.revoked[len(apple.revoked)-1]; l != "token-of-code-6b" {
		t.Errorf("left again: %v", l)
	}
	if a.count(`SELECT count(*) FROM apple_revocations WHERE position('sub-' in encode(account, 'escape')) > 0`) != 0 {
		t.Error("a note says whose it is")
	}
	// Whatever the body is, the account goes.
	leave(in("sub-5", ""), "not an object")
	// Given up after many tries.
	if _, err := a.pool.Exec(t.Context(), `INSERT INTO apple_revocations (account, client_id, refresh_token, tries) VALUES ('x', 'uz.makonbook.app', 'x', 29)`); err != nil {
		t.Fatal(err)
	}
	apple.answer = http.StatusServiceUnavailable
	at = time.Now().Add(time.Second)
	run(0)
	if n := count(`SELECT count(*) FROM apple_revocations`); n != 0 {
		t.Error("tried without end")
	}
}

// The numbers being given out just then (503) doesn't spend the SMS code: the
// same one works a moment later, and only once.
func TestPhoneCodeWorksAfterBusy(t *testing.T) {
	a := setupAccounts(t, nil)
	token, _ := a.emailSignup("busy@example.com", "Aziz")
	const phone = "+998903000077"
	a.clock.add(2 * time.Minute)
	if r := a.do("POST", "/v1/me/phone/start", token, map[string]string{"phone": phone}); r.status != http.StatusOK {
		t.Fatal(r.status)
	}
	verify := func() response {
		return a.do("POST", "/v1/me/phone/verify", token, map[string]string{"phone": phone, "code": a.sms.code(t, phone, 1)})
	}
	tx, err := a.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := people.LockPhones(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	r := verify()
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r.status != http.StatusServiceUnavailable {
		t.Fatalf("while a sync gives numbers: %d %v", r.status, r.body)
	}
	if r := verify(); r.status != http.StatusOK || r.body["user"].(map[string]any)["phone"] != phone {
		t.Fatalf("the same code again: %d %v", r.status, r.body)
	}
	var used bool
	if err := a.pool.QueryRow(t.Context(), `SELECT used_at IS NOT NULL FROM phone_codes WHERE phone = $1`, phone).Scan(&used); err != nil || !used {
		t.Errorf("the code isn't spent: %v", err)
	}
}

// allowed is a person's answer about the AI, "" when they weren't asked.
func (a accounts) allowed(kind string, id int32) string {
	a.t.Helper()
	ai, _, err := permissions.Of(a.t.Context(), a.pool, kind, id)
	if err != nil {
		a.t.Fatal(err)
	}
	switch {
	case ai.Allowed == nil:
		return ""
	case *ai.Allowed:
		return "yes"
	}
	return "no"
}

func (a accounts) run(sql string, args ...any) {
	a.t.Helper()
	if _, err := a.pool.Exec(a.t.Context(), sql, args...); err != nil {
		a.t.Fatal(err)
	}
}

func (a accounts) count(sql string, args ...any) (n int) {
	a.t.Helper()
	if err := a.pool.QueryRow(a.t.Context(), sql, args...).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

// What someone answered and typed goes where the account goes (21.4), and
// with it when it is deleted. A no stays a no, whichever account said it and
// when.
func TestAnswersFollowTheAccount(t *testing.T) {
	a := setupAccounts(t, nil)
	a.svc.WithModeration(moderation.New(a.pool, &rudeNames{}, "test", tashkent, slogDiscard()))
	// Student 1 said no 30 days ago; the web account that turns out to be
	// theirs says yes today.
	a.run(`INSERT INTO person_permissions (person_kind, person_id, what, allowed, version, answered_at) VALUES
		('student', 1, 'ai', false, 0, now() - interval '30 days'), ('student', 1, 'chat_rules', true, 3, now() - interval '30 days')`)
	token, _ := a.emailSignup("later@example.com", "Aziz")
	a.do("PUT", "/v1/me/ai-permission", token, map[string]bool{"allowed": true})
	a.do("PUT", "/v1/me/chat-rules", token, map[string]int{"version": 2})
	r := a.addPhone(token, "+998902001234")
	user := r.body["user"].(map[string]any)
	if user["id"] != 1.0 || user["ai_permission"].(map[string]any)["allowed"] != false || user["chat_rules"].(map[string]any)["version"] != 3.0 {
		t.Errorf("merged: %v", user)
	}
	if a.count(`SELECT count(*) FROM person_permissions WHERE person_id = 1 AND what = 'ai' AND answered_at < now() - interval '29 days'`) != 1 {
		t.Error("the date isn't the no's")
	}
	// The other way round: the web account says no, the teacher had said yes
	// since. What waits goes along, but not the names: theirs are the school's.
	token, u := a.emailSignup("no@example.com", "Nickname")
	uid := int32(u["id"].(float64))
	a.do("PUT", "/v1/me/ai-permission", token, map[string]bool{"allowed": false})
	a.do("PUT", "/v1/me/profile", token, map[string]string{"first_name": "Another", "last_name": "Name"})
	if r := a.do("PUT", "/v1/auth/username", token, map[string]string{"username": "new.one"}); r.status != http.StatusOK || r.body["waiting"] != true {
		t.Fatalf("username: %d %v", r.status, r.body)
	}
	a.run(`INSERT INTO person_permissions (person_kind, person_id, what, allowed, answered_at) VALUES ('teacher', 10, 'ai', true, now() + interval '1 day')`)
	r = a.addPhone(token, "+998901000010")
	user = r.body["user"].(map[string]any)
	if waits := user["names_waiting"].(map[string]any); user["kind"] != "teacher" || a.allowed("teacher", 10) != "no" ||
		waits["first_name"] != nil || waits["last_name"] != nil || waits["username"] != "new.one" {
		t.Errorf("into a teacher: %v", user)
	}
	if a.allowed("student", uid) != "" || a.count(`SELECT count(*) FROM moderation_waiting WHERE person_id = $1`, uid) != 0 {
		t.Error("the old account still has something")
	}

	// The same answer again renews its date.
	a.run(`UPDATE person_permissions SET answered_at = now() - interval '30 days'`)
	if err := permissions.SetAI(t.Context(), a.pool, "student", 1, false); err != nil {
		t.Fatal(err)
	}
	if a.count(`SELECT count(*) FROM person_permissions WHERE person_id = 1 AND what = 'ai' AND answered_at > now() - interval '1 minute'`) != 1 {
		t.Error("said again, the answer kept its old date")
	}

	// Deleted: nothing left.
	token, u = a.emailSignup("gone@example.com", "Gone")
	uid = int32(u["id"].(float64))
	a.do("PUT", "/v1/me/ai-permission", token, map[string]bool{"allowed": false})
	a.do("PUT", "/v1/me/profile", token, map[string]string{"first_name": "Another", "last_name": "Web"})
	if r := a.do("DELETE", "/v1/me", token, nil); r.status != http.StatusNoContent {
		t.Fatal(r.status)
	}
	if n := a.count(`SELECT (SELECT count(*) FROM person_permissions WHERE person_id = $1) + (SELECT count(*) FROM moderation_waiting WHERE person_id = $1)`, uid); n != 0 {
		t.Errorf("left of a deleted account: %d", n)
	}
}

// Someone who enrols keeps their no, and gets the school's name whatever they
// had typed, waiting or accepted.
func TestNoFollowsWhoEnrols(t *testing.T) {
	a := setupAccounts(t, nil)
	a.svc.WithModeration(moderation.New(a.pool, &rudeNames{}, "test", tashkent, slogDiscard()))
	for i, accepted := range []bool{false, true} {
		email := []string{"a@example.com", "b@example.com"}[i]
		r := a.do("POST", "/v1/auth/signup", "", map[string]any{"email_ticket": a.emailCode(email).body["email_ticket"], "first_name": "Nickname",
			"last_name": "Web", "password": "a good password", "ai_permission": false})
		id := int32(r.body["user"].(map[string]any)["id"].(float64))
		if accepted {
			if err := a.svc.DecideName(t.Context(), moderation.Waiting{Kind: moderation.WaitFirstName, PersonKind: "student", PersonID: id, Text: "Nickname"}, true); err != nil {
				t.Fatal(err)
			}
			if p, err := a.svc.people.Get(t.Context(), "student", id); err != nil || p.FirstName != "Nickname" {
				t.Fatalf("accepted: %+v %v", p, err)
			}
		}
		to := int32(501 + i) // as people.Link does it, whatever image runs
		a.run(`UPDATE students SET client_id = $1, hh_student_id = $1, first_name = 'School', last_name = 'Name', source = 'hollihop' WHERE client_id = $2`, to, id)
		if p, err := a.svc.people.Get(t.Context(), "student", to); err != nil || p.FirstName != "School" || p.LastName != "Name" {
			t.Errorf("accepted %v: %+v %v", accepted, p, err)
		}
		if a.allowed("student", to) != "no" || a.allowed("student", id) != "" || a.count(`SELECT count(*) FROM moderation_waiting`) != 0 {
			t.Errorf("accepted %v: the no or the names didn't follow", accepted)
		}
	}
}

// An image from before the answers doesn't move them: the database does
// (00097). Here is what those images run.
func TestNoSurvivesAnOlderImage(t *testing.T) {
	a := setupAccounts(t, nil)
	self := func(id int32) {
		a.run(`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids, source) VALUES ($1, $1, 'W', 'P', '', '{}', 'self')`, id)
		a.run(`INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', $1, 'ai', false)`, id)
		a.run(`INSERT INTO moderation_waiting (kind, person_kind, person_id, body) VALUES ('username', 'student', $1, 'w')`, id)
	}
	inTx := func(sql ...string) {
		t.Helper()
		if err := pgx.BeginFunc(t.Context(), a.pool, func(tx pgx.Tx) error {
			for _, s := range sql {
				if _, err := tx.Exec(t.Context(), s); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	const session = `INSERT INTO auth_sessions (person_kind, person_id, device_id, token_hash, expires_at) VALUES ('student', 1, 'x', sha256(random()::text::bytea), now() + interval '1 day')`

	// Deleting an account is nobody else's no, also on the same connection.
	self(-1000101)
	inTx(`DELETE FROM students WHERE client_id = -1000101`)
	inTx(session)
	if a.allowed("student", 1) != "" || a.count(`SELECT count(*) FROM moderation_waiting`) != 0 {
		t.Error("a deleted account's no went to somebody, or its username still waits")
	}
	// Merged by proving a number: the owner is signed in at the end.
	self(-1000102)
	inTx(`DELETE FROM students WHERE client_id = -1000102`, session)
	if a.allowed("student", 1) != "no" {
		t.Error("a merge lost the no")
	}
	// Merged in the panel: the issue is settled.
	self(-1000103)
	a.run(`INSERT INTO data_quality_issues (person_kind, person_id, kind, detail) VALUES ('teacher', 10, 'self_account_conflict', 'x')`)
	inTx(`DELETE FROM students WHERE client_id = -1000103`, `UPDATE data_quality_issues SET resolved_at = now() WHERE person_id = 10 AND kind = 'self_account_conflict'`, session)
	if a.allowed("teacher", 10) != "no" {
		t.Error("a merge in the panel lost the no")
	}
}

// An app that asks before sign-up: with a no the names aren't sent, and wait.
func TestSignupWithoutTheAI(t *testing.T) {
	a := setupAccounts(t, nil)
	check := &rudeNames{}
	a.svc.WithModeration(moderation.New(a.pool, check, "test", tashkent, slogDiscard()))
	up := func(email string, more map[string]any) map[string]any {
		t.Helper()
		in := map[string]any{"email_ticket": a.emailCode(email).body["email_ticket"], "first_name": "Laylo", "last_name": "Web", "password": "a good password"}
		for k, v := range more {
			in[k] = v
		}
		r := a.do("POST", "/v1/auth/signup", "", in)
		if r.status != http.StatusOK {
			t.Fatalf("sign up: %d %v", r.status, r.body)
		}
		return r.body["user"].(map[string]any)
	}
	u := up("no@example.com", map[string]any{"ai_permission": false})
	waiting := u["names_waiting"].(map[string]any)
	if len(check.seen) != 0 || u["first_name"] != "Student" || u["last_name"] != "" || waiting["first_name"] != "Laylo" || waiting["last_name"] != "Web" ||
		u["ai_permission"].(map[string]any)["allowed"] != false {
		t.Errorf("a no: %v, checked %v", u, check.seen)
	}
	if err := a.svc.DecideName(t.Context(), moderation.Waiting{Kind: moderation.WaitFirstName, PersonKind: "student", PersonID: int32(u["id"].(float64)), Text: "Laylo"}, true); err != nil {
		t.Fatal(err)
	}
	if p, err := a.svc.people.Get(t.Context(), "student", int32(u["id"].(float64))); err != nil || p.FirstName != "Laylo" || p.LastName != "" {
		t.Errorf("accepted: %+v %v", p, err)
	}
	if u := up("yes@example.com", map[string]any{"ai_permission": true}); u["first_name"] != "Laylo" || u["ai_permission"].(map[string]any)["allowed"] != true || len(check.seen) != 1 {
		t.Errorf("a yes: %v", u)
	}
	if u := up("old@example.com", nil); u["first_name"] != "Laylo" || u["ai_permission"].(map[string]any)["allowed"] != nil || len(check.seen) != 2 {
		t.Errorf("not asked: %v", u)
	}
}

// syncBuffer is a buffer written from more than one goroutine.
type syncBuffer struct {
	mu gosync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
