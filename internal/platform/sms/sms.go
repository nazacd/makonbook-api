// Package sms sends text messages: the codes people sign up, prove their
// phone and reset their password with (spec 21). Three senders: Log
// (development: the message goes to the log), Eskiz (Eskiz.uz) and
// PlayMobile (smsxabar.uz, the gateway the old MakonBook sent its codes
// through), the two Uzbek SMS gateways.
package sms

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	gosync "sync"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/delivery"
)

// Message is an SMS. A code's (spec 21): Text is the whole message with the
// code in it; Code is the code alone, for a gateway that puts it into a
// template it has approved (PlayMobile with a template id). Any other kind
// (the parents' homework alerts, spec 43.4) has no Code: Text, or with
// Template a PlayMobile template of its own and its Vars. ID, when set, is
// the gateway's message id (the same on a retry of the same alert).
type Message struct {
	Text, Code string
	Template   string
	Vars       map[string]string
	ID         string
}

// Sender sends one message to an E.164 phone number. PlayMobile's error is a
// delivery.NotSent one when the message surely wasn't sent; any other leaves
// that open.
type Sender interface {
	Send(ctx context.Context, phone string, m Message) error
}

// Log is the development sender: it writes the message, code included, to
// the log instead of sending it.
type Log struct{ Logger *slog.Logger }

func (l Log) Send(_ context.Context, phone string, m Message) error {
	l.Logger.Warn("SMS not sent (SMS_PROVIDER=log)", slog.String("phone", phone), slog.String("text", m.Text))
	return nil
}

// EskizURL is Eskiz's API.
const EskizURL = "https://notify.eskiz.uz"

// Eskiz sends through Eskiz.uz: POST /api/auth/login with the account's email
// and password gives a bearer token (a JWT, valid for weeks), used for
// POST /api/message/sms/send (mobile_phone as digits without "+", message,
// from). The token is kept and fetched again before it expires, or when Eskiz
// answers 401. Eskiz moderates message texts: the text must match a template
// approved in the Eskiz account.
type Eskiz struct {
	Email, Password string
	From            string       // the sender name, e.g. "4546" (Eskiz's default)
	BaseURL         string       // EskizURL when empty; tests use their own
	Client          *http.Client // a client with a 15 s timeout when nil

	mu      gosync.Mutex
	token   string
	expires time.Time
}

// renewBefore: a token this close to its expiry is renewed first.
const renewBefore = time.Hour

func (e *Eskiz) Send(ctx context.Context, phone string, m Message) error {
	for attempt := 0; ; attempt++ {
		token, err := e.currentToken(ctx)
		if err != nil {
			return err
		}
		form := url.Values{
			"mobile_phone": {strings.TrimPrefix(phone, "+")},
			"message":      {m.Text},
			"from":         {e.From},
		}
		status, body, err := e.post(ctx, "/api/message/sms/send", form, token)
		if err != nil {
			return err
		}
		switch {
		case status == http.StatusUnauthorized && attempt == 0:
			e.forget(token) // expired or revoked: log in again, once
			continue
		case status/100 != 2:
			return fmt.Errorf("eskiz send: status %d: %s", status, message(body))
		}
		var res struct {
			Status any `json:"status"`
		}
		if json.Unmarshal(body, &res) == nil && fmt.Sprint(res.Status) == "error" {
			return fmt.Errorf("eskiz send: %s", message(body))
		}
		return nil // {"id": …, "status": "waiting", "message": "Waiting for SMS provider"}
	}
}

// currentToken returns a token that isn't about to expire, logging in when
// needed.
func (e *Eskiz) currentToken(ctx context.Context) (string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.token != "" && time.Until(e.expires) > renewBefore {
		return e.token, nil
	}
	status, body, err := e.post(ctx, "/api/auth/login", url.Values{"email": {e.Email}, "password": {e.Password}}, "")
	if err != nil {
		return "", err
	}
	if status/100 != 2 {
		return "", fmt.Errorf("eskiz login: status %d: %s", status, message(body))
	}
	var res struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.Data.Token == "" {
		return "", errors.New("eskiz login: no token in the answer")
	}
	e.token, e.expires = res.Data.Token, tokenExpiry(res.Data.Token)
	return e.token, nil
}

func (e *Eskiz) forget(token string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.token == token {
		e.token = ""
	}
}

func (e *Eskiz) post(ctx context.Context, path string, form url.Values, token string) (int, []byte, error) {
	base := e.BaseURL
	if base == "" {
		base = EskizURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := e.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("eskiz %s: %w", path, short(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return 0, nil, fmt.Errorf("eskiz %s: %w", path, err)
	}
	return resp.StatusCode, body, nil
}

// short drops the URL from a client error: harmless, but errors stay short.
func short(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

// PlayMobileURL is PlayMobile's (smsxabar.uz) send endpoint.
const PlayMobileURL = "https://send.smsxabar.uz/broker-api/send"

// PlayMobile sends through PlayMobile (smsxabar.uz) the way the old MakonBook
// sent its verification codes: POST {"messages": [one]} as JSON with Basic
// auth. With a TemplateID the gateway sends the template it approved, with
// the code in its Variable; without one it sends the text from Originator,
// and the text must be the one PlayMobile approved, exactly. Recipients are
// Uzbek numbers as 998XXXXXXXXX. A 2xx with a short text ("Request is
// received") means the gateway took it. Nothing says that the gateway drops
// a repeated message-id, so an unclear result must not be tried again.
type PlayMobile struct {
	URL             string // PlayMobileURL when empty
	Login, Password string
	Originator      string       // the approved sender name, e.g. "SATMAKON" (11 characters at most)
	TemplateID      string       // the verification template's id; empty: the text is sent as it is
	Variable        string       // the template's code variable; "code" when empty
	Client          *http.Client // a client with a 15 s timeout when nil
}

func (p *PlayMobile) Send(ctx context.Context, phone string, m Message) error {
	recipient := strings.TrimPrefix(phone, "+")
	if len(recipient) != 12 || !strings.HasPrefix(recipient, "998") || strings.Trim(recipient, "0123456789") != "" {
		return delivery.NotSent(errors.New("playmobile: the recipient isn't an Uzbek number"))
	}
	id := make([]byte, 9)
	_, _ = rand.Read(id)
	item := map[string]any{"recipient": recipient, "message-id": "mb" + hex.EncodeToString(id)} // 20 characters, as the old app's
	if m.ID != "" {
		item["message-id"] = m.ID
	}
	switch {
	case m.Template != "": // another kind's own template
		item["template-id"] = m.Template
		item["variables"] = m.Vars
	case m.Code != "" && p.TemplateID != "":
		variable := p.Variable
		if variable == "" {
			variable = "code"
		}
		item["template-id"] = p.TemplateID
		item["variables"] = map[string]string{variable: m.Code}
	default:
		item["sms"] = map[string]any{"originator": p.Originator, "content": map[string]string{"text": m.Text}}
	}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{"messages": []any{item}}); err != nil {
		return fmt.Errorf("playmobile: %w", err)
	}
	u := p.URL
	if u == "" {
		u = PlayMobileURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &body)
	if err != nil {
		return fmt.Errorf("playmobile: %w", err)
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.SetBasicAuth(p.Login, p.Password)
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := delivery.Do(client, req)
	if err != nil {
		if delivery.IsNotSent(err) {
			return delivery.NotSent(fmt.Errorf("playmobile: %w", short(err)))
		}
		return fmt.Errorf("playmobile: %w", short(err))
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return delivery.NotSent(fmt.Errorf("playmobile: status %d: the login or password was rejected", resp.StatusCode))
	case resp.StatusCode/100 != 2:
		serr := fmt.Errorf("playmobile: status %d: %s", resp.StatusCode, message(answer))
		if delivery.Refused(resp.StatusCode) {
			return delivery.NotSent(serr)
		}
		return serr
	case err != nil:
		return fmt.Errorf("playmobile: %w", err)
	case strings.Contains(strings.ToLower(string(answer)), "reject"):
		return delivery.NotSent(fmt.Errorf("playmobile: %s", message(answer)))
	}
	return nil
}

// tokenExpiry reads a JWT's exp claim; a token it can't read is assumed good
// for a day (a 401 renews it sooner).
func tokenExpiry(token string) time.Time {
	fallback := time.Now().Add(24 * time.Hour)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return fallback
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fallback
	}
	var claims struct {
		Exp json.Number `json:"exp"`
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&claims); err != nil {
		return fallback
	}
	exp, err := claims.Exp.Int64()
	if err != nil || exp <= 0 {
		return fallback
	}
	return time.Unix(exp, 0)
}

// message is a gateway's error text ({"message": …}) or the start of the body.
func message(body []byte) string {
	var res struct {
		Message any `json:"message"`
	}
	if json.Unmarshal(body, &res) == nil && res.Message != nil {
		return fmt.Sprint(res.Message)
	}
	s := strings.TrimSpace(string(body))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
