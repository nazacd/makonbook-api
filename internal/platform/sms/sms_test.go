package sms

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/delivery"
)

func jwt(exp time.Time) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"HS256"}`)) + "." + enc([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix()))) + ".sig"
}

func TestEskiz(t *testing.T) {
	var logins, sends atomic.Int32
	var reject atomic.Bool // the next send gets a 401
	var token atomic.Value
	token.Store(jwt(time.Now().Add(30 * 24 * time.Hour)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		switch r.URL.Path {
		case "/api/auth/login":
			logins.Add(1)
			if r.PostForm.Get("email") != "me@example.com" || r.PostForm.Get("password") != "secret" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"Неверный Email или пароль"}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"message":"token_generated","data":{"token":%q},"token_type":"bearer"}`, token.Load())
		case "/api/message/sms/send":
			sends.Add(1)
			if reject.CompareAndSwap(true, false) || r.Header.Get("Authorization") != "Bearer "+token.Load().(string) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"token expired"}`))
				return
			}
			if r.PostForm.Get("mobile_phone") != "998901234567" || r.PostForm.Get("from") != "4546" ||
				r.PostForm.Get("message") != "SATMAKON: your code is 123456" {
				t.Errorf("form = %v", r.PostForm)
			}
			_, _ = w.Write([]byte(`{"id":"8f2c","message":"Waiting for SMS provider","status":"waiting"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	e := &Eskiz{Email: "me@example.com", Password: "secret", From: "4546", BaseURL: srv.URL}
	ctx := context.Background()
	send := func() error {
		return e.Send(ctx, "+998901234567", Message{Text: "SATMAKON: your code is 123456", Code: "123456"})
	}
	for range 2 {
		if err := send(); err != nil {
			t.Fatal(err)
		}
	}
	if logins.Load() != 1 || sends.Load() != 2 {
		t.Errorf("logins %d, sends %d: the token wasn't kept", logins.Load(), sends.Load())
	}

	// Revoked: log in again once and resend.
	reject.Store(true)
	if err := send(); err != nil {
		t.Fatal(err)
	}
	if logins.Load() != 2 {
		t.Errorf("logins = %d after a 401", logins.Load())
	}

	// About to expire: renewed before sending.
	e.expires = time.Now().Add(time.Minute)
	if err := send(); err != nil || logins.Load() != 3 {
		t.Errorf("renewal: %v, logins %d", err, logins.Load())
	}

	// Wrong account: the error says why, and holds no password.
	bad := &Eskiz{Email: "me@example.com", Password: "wrong", From: "4546", BaseURL: srv.URL}
	err := bad.Send(ctx, "+998901234567", Message{Text: "x"})
	if err == nil || !strings.Contains(err.Error(), "status 401") || strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad login: %v", err)
	}
}

func TestTokenExpiry(t *testing.T) {
	exp := time.Now().Add(29 * 24 * time.Hour).Truncate(time.Second)
	if got := tokenExpiry(jwt(exp)); !got.Equal(exp) {
		t.Errorf("expiry = %v, want %v", got, exp)
	}
	if got := tokenExpiry("not-a-jwt"); time.Until(got) > 25*time.Hour || time.Until(got) < 23*time.Hour {
		t.Errorf("fallback = %v", got)
	}
}

// playMobile answers as PlayMobile does and keeps what it was sent.
func playMobile(t *testing.T, status int, answer string) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		login, password, ok := r.BasicAuth()
		if !ok || login != "makon" || password != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("%s with %q", r.Method, r.Header.Get("Content-Type"))
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Messages []map[string]any `json:"messages"`
		}
		if err := json.Unmarshal(raw, &body); err != nil || len(body.Messages) != 1 {
			t.Errorf("body %s: %v", raw, err)
		}
		got = append(got, body.Messages...)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestPlayMobile(t *testing.T) {
	ctx := context.Background()
	msg := Message{Text: "SATMAKON: Your verification code for SATMAKON is 123456", Code: "123456"}

	// Text mode: the approved text from the originator.
	srv, got := playMobile(t, http.StatusOK, "Request is received")
	p := &PlayMobile{URL: srv.URL, Login: "makon", Password: "secret", Originator: "SATMAKON"}
	if err := p.Send(ctx, "+998901234567", msg); err != nil {
		t.Fatal(err)
	}
	m := (*got)[0]
	id, _ := m["message-id"].(string)
	if m["recipient"] != "998901234567" || len(id) != 20 || !strings.HasPrefix(id, "mb") || m["template-id"] != nil {
		t.Errorf("text mode: %v", m)
	}
	if sms, _ := m["sms"].(map[string]any); sms["originator"] != "SATMAKON" || fmt.Sprint(sms["content"]) != "map[text:"+msg.Text+"]" {
		t.Errorf("text mode sms: %v", m["sms"])
	}

	// Template mode: the template id and the code in its variable, no text.
	p.TemplateID, p.Variable = "4821", "otp"
	if err := p.Send(ctx, "+998901234567", msg); err != nil {
		t.Fatal(err)
	}
	m = (*got)[1]
	if m["template-id"] != "4821" || fmt.Sprint(m["variables"]) != "map[otp:123456]" || m["sms"] != nil {
		t.Errorf("template mode: %v", m)
	}
	p.Variable = ""
	if err := p.Send(ctx, "+998901234567", msg); err != nil || fmt.Sprint((*got)[2]["variables"]) != "map[code:123456]" {
		t.Errorf("default variable: %v, %v", err, (*got)[2]["variables"])
	}

	// Not an Uzbek number: nothing is sent.
	if err := p.Send(ctx, "+77011234567", msg); err == nil || len(*got) != 3 {
		t.Errorf("a Kazakh number: %v, %d sent", err, len(*got))
	}

	// A wrong password says so and holds no password.
	bad := &PlayMobile{URL: srv.URL, Login: "makon", Password: "wrong", Originator: "SATMAKON"}
	if err := bad.Send(ctx, "+998901234567", msg); err == nil || !strings.Contains(err.Error(), "status 401") || strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad login: %v", err)
	}

	// A 2xx that says it was rejected, and a gateway error.
	srv, _ = playMobile(t, http.StatusOK, "Request is rejected")
	if err := (&PlayMobile{URL: srv.URL, Login: "makon", Password: "secret"}).Send(ctx, "+998901234567", msg); err == nil {
		t.Error("a rejected request passed")
	}
	srv, _ = playMobile(t, http.StatusBadRequest, `{"error-code":"BAD_TEMPLATE"}`)
	if err := (&PlayMobile{URL: srv.URL, Login: "makon", Password: "secret"}).Send(ctx, "+998901234567", msg); err == nil || !strings.Contains(err.Error(), "BAD_TEMPLATE") {
		t.Errorf("a 400: %v", err)
	}
}

// Another kind of message (a homework alert, spec 43.4): its own template and
// variables, or its text from the originator even when the verification
// template is set; its id kept for a retry.
func TestPlayMobileAlert(t *testing.T) {
	ctx := context.Background()
	srv, got := playMobile(t, http.StatusOK, "Request is received")
	p := &PlayMobile{URL: srv.URL, Login: "makon", Password: "secret", Originator: "SATMAKON", TemplateID: "4821"}
	alert := Message{Text: "SAT MAKON: an alert", ID: "hw000000000000000042"}
	if err := p.Send(ctx, "+998901234567", alert); err != nil {
		t.Fatal(err)
	}
	m := (*got)[0]
	if m["message-id"] != "hw000000000000000042" || m["template-id"] != nil || fmt.Sprint(m["sms"].(map[string]any)["content"]) != "map[text:SAT MAKON: an alert]" {
		t.Errorf("an alert's text: %v", m)
	}
	alert.Template, alert.Vars = "5000", map[string]string{"name": "Ali", "group": "Math 1", "date": "24-dekabr"}
	if err := p.Send(ctx, "+998901234567", alert); err != nil {
		t.Fatal(err)
	}
	if m := (*got)[1]; m["template-id"] != "5000" || fmt.Sprint(m["variables"]) != "map[date:24-dekabr group:Math 1 name:Ali]" || m["sms"] != nil {
		t.Errorf("an alert's template: %v", m)
	}
}

// Which errors are clear refusals, safe to try again (review M2).
func TestPlayMobileNotSent(t *testing.T) {
	msg := Message{Text: "x", ID: "hw000000000000000001"}
	send := func(url string) error {
		ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		defer cancel()
		return (&PlayMobile{URL: url, Login: "makon", Password: "secret"}).Send(ctx, "+998901234567", msg)
	}
	for _, c := range []struct {
		status  int
		answer  string
		notSent bool
	}{{400, "{}", true}, {429, "", true}, {500, "", true}, {503, "", true}, {200, "Request is rejected", true}, {502, "", false}, {504, "", false}, {408, "", false}} {
		srv, _ := playMobile(t, c.status, c.answer)
		if err := send(srv.URL); err == nil || delivery.IsNotSent(err) != c.notSent {
			t.Errorf("status %d %q: %v, not sent: %v, want %v", c.status, c.answer, err, delivery.IsNotSent(err), c.notSent)
		}
	}
	// Taken, but the answer never comes.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer slow.Close()
	if err := send(slow.URL); err == nil || delivery.IsNotSent(err) {
		t.Errorf("a timeout: %v", err)
	}
	// Nobody there: nothing left.
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if err := send(gone.URL); err == nil || !delivery.IsNotSent(err) {
		t.Errorf("refused connection: %v", err)
	}
}
