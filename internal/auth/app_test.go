package auth

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestReturnTarget(t *testing.T) {
	for in, want := range map[string]string{
		"app":                  ReturnApp,
		"/practice?tab=math":   "/practice?tab=math",
		"":                     "/",
		"/app":                 "/app", // a path of the web's, not the phone app
		"App":                  "/",
		"makonbookmobile://x":  "/",
		"//evil.example":       "/",
		"https://evil.example": "/",
	} {
		if got := returnTarget(in); got != want {
			t.Errorf("returnTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

var appHref = regexp.MustCompile(`<a href="(makonbookmobile://[^"]+)"`)

// page asks like a browser would and returns the status and the page.
func (a googleAccounts) page(path string, cookie *http.Cookie) (int, http.Header, string) {
	a.t.Helper()
	req, _ := http.NewRequestWithContext(a.t.Context(), http.MethodGet, a.srv.URL+path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(body)
}

// appLinkOn finds the link into the phone app on a page that sends the
// browser back to it, checking the page tries on its own too.
func appLinkOn(t *testing.T, status int, header http.Header, body string) *url.URL {
	t.Helper()
	m := appHref.FindStringSubmatch(body)
	if status != http.StatusOK || m == nil || !strings.HasPrefix(header.Get("Content-Type"), "text/html") ||
		header.Get("Cache-Control") != "no-store" || header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("not a page back to the app: %d %v %q", status, header, body)
	}
	link := strings.ReplaceAll(m[1], "&amp;", "&")
	if !strings.Contains(body, `http-equiv="refresh" content="0;url=`+m[1]+`"`) {
		t.Errorf("the page doesn't open the app by itself: %q", body)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestGoogleComesBackToTheApp(t *testing.T) {
	a := setupGoogle(t)

	start := a.get("/v1/auth/google/start?return=app", nil)
	if start.status != http.StatusFound || len(start.cookies) != 1 {
		t.Fatalf("start: %d %v", start.status, start.cookies)
	}
	at, _ := url.Parse(start.location)
	state := at.Query().Get("state")

	// Declined at Google: the app hears it, on its own sign-in screen.
	status, header, body := a.page(GoogleCallbackPath+"?error=access_denied&state="+url.QueryEscape(state), start.cookies[0])
	if u := appLinkOn(t, status, header, body); u.Scheme != AppScheme || u.Host+u.Path != "auth/google" || u.Query().Get("error") != GoogleDenied {
		t.Errorf("declined: %s", u)
	}
	// Without the cookie nothing says the app started it: the web's page.
	if r := a.get(GoogleCallbackPath+"?code=x&state="+url.QueryEscape(state), nil); r.status != http.StatusFound ||
		r.location != "https://sat.example/auth/google#error="+GoogleFailed {
		t.Errorf("no cookie: %d %q", r.status, r.location)
	}

	// Approved: a ticket in the app's link, traded like the web's.
	code := "code-" + state[:8]
	a.google.mu.Lock()
	a.google.codes[code] = pendingCode{challenge: at.Query().Get("code_challenge"), claims: a.claims("g-app")}
	a.google.mu.Unlock()
	status, header, body = a.page(GoogleCallbackPath+"?state="+url.QueryEscape(state)+"&code="+code, start.cookies[0])
	u := appLinkOn(t, status, header, body)
	if u.Scheme != AppScheme || u.Host+u.Path != "auth/google" || u.Query().Get("ticket") == "" || len(u.Query()) != 1 {
		t.Fatalf("link = %s", u)
	}
	r := a.trade(u.Query().Get("ticket"))
	user, _ := r.body["user"].(map[string]any)
	if r.status != http.StatusOK || r.body["token"] == "" || user["status"] != StatusRegistered || user["email"] != "g-app@gmail.com" {
		t.Fatalf("trade: %d %v", r.status, r.body)
	}
}

func TestTelegramComesBackToTheApp(t *testing.T) {
	a := setupTelegram(t)
	roundTrip := func(purpose, token string, claims map[string]any) *url.URL {
		t.Helper()
		r := a.do("POST", "/v1/auth/telegram/start", token, map[string]any{"purpose": purpose, "return": "app"})
		if r.status != http.StatusOK {
			t.Fatalf("start: %d %v", r.status, r.body)
		}
		at, _ := url.Parse(r.body["url"].(string))
		q := at.Query()
		code := "code-" + q.Get("state")[:8]
		a.tg.mu.Lock()
		a.tg.codes[code] = pendingCode{challenge: q.Get("code_challenge"), claims: claims}
		a.tg.mu.Unlock()
		status, header, body := a.page(TelegramCallbackPath+"?state="+url.QueryEscape(q.Get("state"))+"&code="+code, nil)
		return appLinkOn(t, status, header, body)
	}

	// Signing in: back on the app's Telegram screen, with a ticket.
	u := roundTrip(TelegramSignIn, "", a.tgClaims(7001, "+998935550001"))
	if u.Host+u.Path != "auth/telegram" || u.Query().Get("ticket") == "" || len(u.Query()) != 1 {
		t.Fatalf("sign-in link = %s", u)
	}
	if r := a.do("POST", "/v1/auth/telegram/ticket", "", map[string]string{"ticket": u.Query().Get("ticket")}); r.status != http.StatusOK || r.body["token"] == "" {
		t.Fatalf("trade: %d %v", r.status, r.body)
	}

	// Proving a signed-in person's number: back on the app's phone screen.
	token, _ := a.emailSignup("no.phone@example.com", "Nodir")
	u = roundTrip(TelegramVerify, token, a.tgClaims(7002, "+998935550002"))
	if u.Host+u.Path != "phone" || u.Query().Get("ticket") == "" {
		t.Fatalf("verify link = %s", u)
	}
	r := a.do("POST", "/v1/me/phone/telegram", token, map[string]string{"ticket": u.Query().Get("ticket")})
	user, _ := r.body["user"].(map[string]any)
	if r.status != http.StatusOK || user["phone"] != "+998935550002" {
		t.Fatalf("verify: %d %v", r.status, r.body)
	}

	// Declined at Telegram: the app's screen hears it.
	st := a.do("POST", "/v1/auth/telegram/start", "", map[string]any{"purpose": "signin", "return": "app"})
	at, _ := url.Parse(st.body["url"].(string))
	status, header, body := a.page(TelegramCallbackPath+"?state="+url.QueryEscape(at.Query().Get("state"))+"&error=access_denied", nil)
	if u := appLinkOn(t, status, header, body); u.Host+u.Path != "auth/telegram" || u.Query().Get("error") != TelegramDenied {
		t.Errorf("declined: %s", u)
	}
}

func TestDeleteAccount(t *testing.T) {
	a := setupAccounts(t, nil)

	// An account made here, with a phone and things of its own, goes for good.
	token, user := a.emailSignup("leaver@example.com", "Lola")
	id := int32(user["id"].(float64))
	if r := a.addPhone(token, "+998935550101"); r.status != http.StatusOK {
		t.Fatalf("add phone: %d %v", r.status, r.body)
	} else {
		token = r.body["token"].(string)
	}
	if r := a.do("DELETE", "/v1/me", token, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if r := a.do("GET", "/v1/me", token, nil); r.status != http.StatusUnauthorized {
		t.Errorf("the session outlived the account: %d", r.status)
	}
	if r := a.login("leaver@example.com", "a good password"); r.status != http.StatusUnauthorized {
		t.Errorf("signed in after deletion: %d %v", r.status, r.body)
	}
	for table, where := range map[string]string{
		"students":    "client_id = $1",
		"credentials": "person_kind = 'student' AND person_id = $1",
	} {
		var n int
		if err := a.pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table+" WHERE "+where, id).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still has %d rows of the account (%v)", table, n, err)
		}
	}
	// The address and the number are free again.
	a.clock.add(2 * time.Minute)
	if v := a.emailCode("leaver@example.com"); v.body["status"] != "new" {
		t.Errorf("the email isn't free: %v", v.body)
	}

	// SAT MAKON's own people can't: they live in HolliHop.
	student, _ := a.mustLogin("+998902001234", "1234")
	if r := a.do("DELETE", "/v1/me", student, nil); r.status != http.StatusForbidden || r.code() != CodeSchoolAccount {
		t.Errorf("an enrolled student: %d %v", r.status, r.body)
	}
	teacher, _ := a.mustLogin("+998901000010", "0010")
	if r := a.do("DELETE", "/v1/me", teacher, nil); r.status != http.StatusForbidden || r.code() != CodeSchoolAccount {
		t.Errorf("a teacher: %d %v", r.status, r.body)
	}
	if r := a.do("GET", "/v1/me", student, nil); r.status != http.StatusOK {
		t.Errorf("the refused student lost their session: %d", r.status)
	}
	if r := a.do("DELETE", "/v1/me", "", nil); r.status != http.StatusUnauthorized {
		t.Errorf("nobody: %d", r.status)
	}
}

func TestAppleSignIn(t *testing.T) {
	a := setupAccounts(t, nil)
	apple := func(token, first, last string) response {
		return a.do("POST", "/v1/auth/apple", "", map[string]string{"identity_token": token, "first_name": first, "last_name": last, "device_id": "iphone"})
	}
	// Off until it is configured.
	if r := apple("x.y.z", "", ""); r.status != http.StatusServiceUnavailable || r.code() != CodeAppleUnavailable {
		t.Fatalf("off: %d %v", r.status, r.body)
	}

	keys := newFakeTelegram(t) // its keys and signing stand in for Apple's
	srv := httptest.NewServer(keys)
	t.Cleanup(srv.Close)
	a.svc.WithApple(AppleConfig{ClientIDs: []string{"uz.makonbook.app"}, KeysURL: srv.URL + "/jwks"})
	claims := func(sub, email string) map[string]any {
		c := map[string]any{"iss": "https://appleid.apple.com", "aud": "uz.makonbook.app", "sub": sub,
			"iat": a.clock.now().Unix(), "exp": a.clock.now().Add(10 * time.Minute).Unix()}
		if email != "" {
			c["email"], c["email_verified"] = email, "true"
		}
		return c
	}

	// Tokens that don't check out.
	for name, change := range map[string]func(map[string]any){
		"audience": func(c map[string]any) { c["aud"] = "com.someone.else" },
		"issuer":   func(c map[string]any) { c["iss"] = "https://evil.example" },
		"expired":  func(c map[string]any) { c["exp"] = a.clock.now().Add(-time.Minute).Unix() },
		"no sub":   func(c map[string]any) { delete(c, "sub") },
	} {
		c := claims("apple-bad", "bad@example.com")
		change(c)
		if r := apple(keys.sign(c), "", ""); r.status != http.StatusUnprocessableEntity || r.code() != CodeInvalidTicket {
			t.Errorf("%s: %d %v", name, r.status, r.body)
		}
	}
	keys.forge = true
	if r := apple(keys.sign(claims("apple-forged", "")), "", ""); r.status != http.StatusUnprocessableEntity {
		t.Errorf("a forged signature: %d %v", r.status, r.body)
	}
	keys.forge = false
	if r := apple("not-a-token", "", ""); r.status != http.StatusUnprocessableEntity {
		t.Errorf("not a token: %d %v", r.status, r.body)
	}

	// A new Apple account: an account at once, with the names the phone
	// passed on and the email Apple shared, and no phone yet.
	r := apple(keys.sign(claims("apple-1", "Madina@Example.com")), "Madina", "Tosheva")
	user, _ := r.body["user"].(map[string]any)
	if r.status != http.StatusOK || r.body["token"] == "" || user["status"] != StatusRegistered || user["first_name"] != "Madina" ||
		user["last_name"] != "Tosheva" || user["email"] != "madina@example.com" || user["phone"] != nil {
		t.Fatalf("new: %d %v", r.status, r.body)
	}
	// Again, without names (Apple gives them once): the same person.
	again := apple(keys.sign(claims("apple-1", "madina@example.com")), "", "")
	if u, _ := again.body["user"].(map[string]any); again.status != http.StatusOK || u["id"] != user["id"] || u["first_name"] != "Madina" {
		t.Fatalf("again: %d %v", again.status, again.body)
	}

	// No email shared and no names: still an account.
	if r := apple(keys.sign(claims("apple-2", "")), "", ""); r.status != http.StatusOK {
		t.Fatalf("no email: %d %v", r.status, r.body)
	} else if u, _ := r.body["user"].(map[string]any); u["first_name"] != "Student" || u["email"] != nil {
		t.Errorf("no email: %v", u)
	}

	// Apple's email is someone's already: Apple signs that person in.
	_, existing := a.emailSignup("already@example.com", "Aziza")
	r = apple(keys.sign(claims("apple-3", "already@example.com")), "Other", "Name")
	if u, _ := r.body["user"].(map[string]any); r.status != http.StatusOK || u["id"] != existing["id"] || u["first_name"] != "Aziza" {
		t.Fatalf("an existing email: %d %v", r.status, r.body)
	}

	// Deleting the account frees the Apple account for a new one.
	if d := a.do("DELETE", "/v1/me", r.body["token"].(string), nil); d.status != http.StatusNoContent {
		t.Fatalf("delete: %d %v", d.status, d.body)
	}
	r = apple(keys.sign(claims("apple-3", "already@example.com")), "Aziza", "Again")
	if u, _ := r.body["user"].(map[string]any); r.status != http.StatusOK || u["id"] == existing["id"] || u["first_name"] != "Aziza" {
		t.Fatalf("after deletion: %d %v", r.status, r.body)
	}
}
