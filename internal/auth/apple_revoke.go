package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
)

// Apple asks that deleting an account also ends its Sign in with Apple at
// Apple (spec 21.9). For that the server needs the owner's key: with it, the
// one-time code the app sends at sign-in is traded for a token, which is kept
// and revoked when the account is deleted. The deletion only leaves a note
// (apple_revocations); the worker tells Apple, again later if it fails.

// AppleURL is where Apple's token and revoke endpoints are.
const AppleURL = "https://appleid.apple.com"

// AppleKey is the owner's key for Sign in with Apple, from the Apple
// Developer account.
type AppleKey struct {
	TeamID, KeyID string
	Private       *ecdsa.PrivateKey
}

// ParseAppleKey reads a .p8 file as it can be written in .env: its text, its
// text on one line with \n between the lines, or the whole file in base64.
func ParseAppleKey(s string) (*ecdsa.PrivateKey, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), `\n`, "\n")
	if !strings.HasPrefix(s, "-----BEGIN") {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, errors.New("not a .p8 key, nor one in base64")
		}
		s = string(b)
	}
	block, _ := pem.Decode([]byte(s))
	if block == nil {
		return nil, errors.New("not a .p8 key: it starts with -----BEGIN PRIVATE KEY-----")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("the .p8 key is damaged")
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve != elliptic.P256() {
		return nil, errors.New("not Apple's kind of key (ES256)")
	}
	return ec, nil
}

// appleTokens talks to Apple's token and revoke endpoints.
type appleTokens struct {
	key    AppleKey
	url    string // AppleURL; tests use their own
	client *http.Client
	now    func() time.Time
}

// appleError is Apple's answer when it isn't a yes: the OAuth error code,
// which names nobody.
type appleError struct {
	status int
	code   string
}

func (e *appleError) Error() string { return fmt.Sprintf("apple: %d %s", e.status, e.code) }

// useless: Apple no longer knows the code or token, so trying again is no use.
func useless(err error) bool {
	var e *appleError
	return errors.As(err, &e) && e.code == "invalid_grant"
}

// secret is the client secret: a short-lived token signed with the key.
func (a *appleTokens) secret(clientID string) (string, error) {
	now := a.now()
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": a.key.KeyID})
	claims, _ := json.Marshal(map[string]any{"iss": a.key.TeamID, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"aud": appleIssuer, "sub": clientID})
	body := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(body))
	r, s, err := ecdsa.Sign(rand.Reader, a.key.Private, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign for apple: %w", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return body + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func (a *appleTokens) post(ctx context.Context, path, clientID string, form url.Values) ([]byte, error) {
	secret, err := a.secret(clientID)
	if err != nil {
		return nil, err
	}
	form.Set("client_id", clientID)
	form.Set("client_secret", secret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url+path, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("apple: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return nil, fmt.Errorf("apple: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if len(e.Error) > 40 {
			e.Error = e.Error[:40]
		}
		return nil, &appleError{status: resp.StatusCode, code: e.Error}
	}
	return b, nil
}

// trade gives a sign-in's one-time code (good for five minutes) for the token
// that revokes it.
func (a *appleTokens) trade(ctx context.Context, clientID, code string) (string, error) {
	b, err := a.post(ctx, "/auth/token", clientID, url.Values{"grant_type": {"authorization_code"}, "code": {code}})
	if err != nil {
		return "", err
	}
	var t struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(b, &t); err != nil || t.RefreshToken == "" {
		return "", errors.New("apple: no refresh token in the answer")
	}
	return t.RefreshToken, nil
}

func (a *appleTokens) revoke(ctx context.Context, clientID, refreshToken string) error {
	_, err := a.post(ctx, "/auth/revoke", clientID, url.Values{"token": {refreshToken}, "token_type_hint": {"refresh_token"}})
	return err
}

func newAppleTokens(key AppleKey, address string, client *http.Client) *appleTokens {
	if address == "" {
		address = AppleURL
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &appleTokens{key: key, url: address, client: client, now: time.Now}
}

// keepAppleToken trades a sign-in's code for its token and keeps it with the
// link, in the background: signing in never waits for it, or fails with it.
func (s *Service) keepAppleToken(ctx context.Context, sub, clientID, code string) {
	t := s.apple.tokens
	if t == nil || code == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		token, err := t.trade(ctx, clientID, code)
		if err != nil {
			s.log.WarnContext(ctx, "apple: a sign-in's code wasn't traded; deleting that account can't revoke it at Apple", slog.Any("err", err))
			return
		}
		q := authdb.New(s.db)
		n, err := q.KeepAppleToken(ctx, authdb.KeepAppleTokenParams{Sub: sub, RefreshToken: pgText(token), ClientID: pgText(clientID)})
		if err == nil && n == 0 { // the account was deleted meanwhile
			err = q.QueueAppleToken(ctx, authdb.QueueAppleTokenParams{Account: appleAccount(sub), ClientID: clientID, RefreshToken: pgText(token)})
		}
		if err != nil {
			s.log.ErrorContext(ctx, "apple: keep a sign-in's token", slog.Any("err", err))
		}
	}()
}

// leaveApple notes that a deleted account's Sign in with Apple is to be
// revoked, inside the deletion's transaction: with the token kept at sign-in,
// and with the code the app got for the deletion, if it sent one.
func (s *Service) leaveApple(ctx context.Context, q *authdb.Queries, kind string, id int32, code string) error {
	links, err := q.PersonApple(ctx, authdb.PersonAppleParams{PersonKind: kind, PersonID: id})
	if err != nil || len(links) == 0 {
		return err
	}
	noted := false
	clientID := ""
	for _, l := range links {
		if l.ClientID.Valid {
			clientID = l.ClientID.String
		}
		if !l.RefreshToken.Valid {
			continue
		}
		if err := q.QueueAppleToken(ctx, authdb.QueueAppleTokenParams{Account: appleAccount(l.Sub), ClientID: l.ClientID.String, RefreshToken: l.RefreshToken}); err != nil {
			return err
		}
		noted = true
	}
	hasKey := s.apple != nil && s.apple.tokens != nil
	if code != "" && hasKey {
		if clientID == "" {
			clientID = s.apple.ClientIDs[0]
		}
		if err := q.QueueAppleCode(ctx, authdb.QueueAppleCodeParams{Account: appleAccount(links[0].Sub), ClientID: clientID, AuthCode: pgText(code)}); err != nil {
			return err
		}
		noted = true
	}
	switch {
	case noted:
	case !hasKey:
		s.log.InfoContext(ctx, "apple: an account was deleted without revoking its Sign in with Apple: APPLE_KEY_ID isn't set")
	default:
		s.log.InfoContext(ctx, "apple: an account was deleted without revoking its Sign in with Apple: no token (its last sign-in was before the key, or with an older app)")
	}
	return nil
}

// AppleRevoker revokes deleted accounts' sign-ins at Apple; the worker runs it.
type AppleRevoker struct {
	db     DB
	tokens *appleTokens
	log    *slog.Logger
}

// Apple's codes are good for five minutes; a note is given up after about
// three weeks of trying.
const (
	appleCodeFor  = 5 * time.Minute
	appleMaxTries = 30
)

// errCameBack: the person signed in with Apple anew, and the note is gone.
var errCameBack = errors.New("apple: signed in again meanwhile")

// appleAccount is how a note knows the account: the SHA-256 of Apple's id for
// it, which can't be turned back.
func appleAccount(sub string) []byte {
	h := sha256.Sum256([]byte(sub))
	return h[:]
}

// NewAppleRevoker makes it; address "" is Apple's.
func NewAppleRevoker(db DB, key AppleKey, address string, log *slog.Logger) *AppleRevoker {
	if log == nil {
		log = slog.Default()
	}
	return &AppleRevoker{db: db, tokens: newAppleTokens(key, address, nil), log: log}
}

// Loop revokes what is due every interval until ctx ends.
func (a *AppleRevoker) Loop(ctx context.Context, every time.Duration) {
	for {
		if n, err := a.RunOnce(ctx); err != nil && ctx.Err() == nil {
			a.log.Error("apple: revoke deleted accounts' sign-ins", slog.Any("err", err))
		} else if n > 0 {
			a.log.Info("apple: deleted accounts' sign-ins revoked", slog.Int("sign_ins", n))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// RunOnce revokes what is due and says how many. One that fails is tried
// again: after two minutes, four, eight … a day.
func (a *AppleRevoker) RunOnce(ctx context.Context) (int, error) {
	q := authdb.New(a.db)
	now := a.tokens.now()
	rows, err := q.DueAppleRevocations(ctx, timestamp(now))
	if err != nil {
		return 0, err
	}
	done := 0
	for _, r := range rows {
		// Counted first: what stops the worker half way isn't tried without end.
		wait := min(time.Minute<<min(r.Tries+1, 11), 24*time.Hour)
		if err := q.TriedAppleRevocation(ctx, authdb.TriedAppleRevocationParams{ID: r.ID, NextAt: timestamp(now.Add(wait))}); err != nil {
			return done, err
		}
		err := a.revoke(ctx, q, r, now)
		switch {
		case err == nil:
			done++
		case ctx.Err() != nil:
			return done, ctx.Err()
		case errors.Is(err, errCameBack):
		case useless(err):
			a.log.Info("apple: a sign-in to revoke is no longer known to Apple", slog.Any("err", err))
		case int(r.Tries)+1 >= appleMaxTries:
			a.log.Error("apple: a deleted account's sign-in couldn't be revoked; giving up", slog.Any("err", err))
		default:
			a.log.Warn("apple: a sign-in wasn't revoked; it is tried again", slog.Int("tries", int(r.Tries)+1), slog.Any("err", err))
			continue
		}
		if err := q.DeleteAppleRevocation(ctx, r.ID); err != nil {
			return done, err
		}
	}
	return done, nil
}

func (a *AppleRevoker) revoke(ctx context.Context, q *authdb.Queries, r authdb.AppleRevocation, now time.Time) error {
	token := r.RefreshToken.String
	if r.AuthCode.Valid {
		if now.Sub(r.CreatedAt.Time) > appleCodeFor {
			return &appleError{code: "invalid_grant"} // it expired
		}
		var err error
		if token, err = a.tokens.trade(ctx, r.ClientID, r.AuthCode.String); err != nil {
			return err
		}
		// The code is spent: from now on it is the token that is tried.
		if err := q.TradedAppleCode(ctx, authdb.TradedAppleCodeParams{ID: r.ID, RefreshToken: pgText(token)}); err != nil {
			return err
		}
	}
	if stands, err := q.AppleRevocationStands(ctx, r.ID); err != nil {
		return err
	} else if !stands {
		return errCameBack
	}
	return a.tokens.revoke(ctx, r.ClientID, token)
}
