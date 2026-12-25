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
	// Whatever the body is, the account goes.
	leave(in("sub-5", ""), "not an object")
	// Given up after many tries.
	if _, err := a.pool.Exec(t.Context(), `INSERT INTO apple_revocations (client_id, refresh_token, tries) VALUES ('uz.makonbook.app', 'x', 29)`); err != nil {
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

// What someone answered and typed goes where the account goes (21.4), and
// with it when it is deleted.
func TestAnswersFollowTheAccount(t *testing.T) {
	a := setupAccounts(t, nil)
	ctx := t.Context()
	a.svc.WithModeration(moderation.New(a.pool, &rudeNames{}, "test", tashkent, slogDiscard()))
	allowed := func(kind string, id int32) *bool {
		t.Helper()
		ai, _, err := permissions.Of(ctx, a.pool, kind, id)
		if err != nil {
			t.Fatal(err)
		}
		return ai.Allowed
	}
	// Student 1 said yes long ago; the web account that turns out to be
	// theirs said no since: the later answer stays.
	if _, err := a.pool.Exec(ctx, `INSERT INTO person_permissions (person_kind, person_id, what, allowed, version, answered_at) VALUES
		('student', 1, 'ai', true, 0, now() - interval '30 days'), ('student', 1, 'chat_rules', true, 3, now() - interval '30 days')`); err != nil {
		t.Fatal(err)
	}
	token, u := a.emailSignup("later@example.com", "Aziz")
	uid := int32(u["id"].(float64))
	if r := a.do("PUT", "/v1/me/ai-permission", token, map[string]bool{"allowed": false}); r.status != http.StatusOK {
		t.Fatal(r.status)
	}
	if r := a.do("PUT", "/v1/auth/username", token, map[string]string{"username": "aziz.new"}); r.status != http.StatusOK || r.body["waiting"] != true {
		t.Fatalf("username: %d %v", r.status, r.body)
	}
	r := a.addPhone(token, "+998902001234")
	user := r.body["user"].(map[string]any)
	if user["id"] != 1.0 || user["ai_permission"].(map[string]any)["allowed"] != false || user["chat_rules"].(map[string]any)["version"] != 3.0 ||
		user["names_waiting"].(map[string]any)["username"] != "aziz.new" {
		t.Errorf("merged: %v", user)
	}
	if allowed("student", uid) != nil {
		t.Error("the old account still has an answer")
	}
	// Enrolled (the sync): theirs under the new id.
	if err := MoveStudent(ctx, a.pool, 1, 2); err != nil {
		t.Fatal(err)
	}
	if v := allowed("student", 2); v == nil || *v {
		t.Errorf("after enrolling: %v", v)
	}

	// Deleted: nothing left.
	token, u = a.emailSignup("gone@example.com", "Gone")
	uid = int32(u["id"].(float64))
	a.do("PUT", "/v1/me/ai-permission", token, map[string]bool{"allowed": false})
	a.do("PUT", "/v1/me/profile", token, map[string]string{"first_name": "Another", "last_name": "Web"})
	if r := a.do("DELETE", "/v1/me", token, nil); r.status != http.StatusNoContent {
		t.Fatal(r.status)
	}
	var left int
	if err := a.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM person_permissions WHERE person_id = $1) + (SELECT count(*) FROM moderation_waiting WHERE person_id = $1)`, uid).Scan(&left); err != nil || left != 0 {
		t.Errorf("left of a deleted account: %d (%v)", left, err)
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
