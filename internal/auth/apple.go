package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
	"github.com/nazacd/makonbook-api/internal/people"
)

// Sign in with Apple (spec 21.9), for the phone app on iPhones, where Apple
// requires it beside Google and Telegram. There is no browser round trip and
// no ticket: iOS shows Apple's own sheet, gives the app an identity token (a
// JWT signed by Apple), and the app sends it to POST /v1/auth/apple. The
// token is checked here: Apple's signature (its published keys), issuer,
// audience (the app), expiry.

// Apple's addresses.
const (
	AppleKeysURL = "https://appleid.apple.com/auth/keys"
	appleIssuer  = "https://appleid.apple.com"
)

// ErrAppleOff: Sign in with Apple isn't configured.
var ErrAppleOff = errors.New("sign-in with Apple isn't available")

// AppleConfig turns on Sign in with Apple.
type AppleConfig struct {
	// ClientIDs are the audiences an identity token may be for: the phone
	// app's bundle id (uz.makonbook.app).
	ClientIDs []string
	KeysURL   string // Apple's (AppleKeysURL) unless set; tests use their own
	// Key revokes a deleted account's sign-in at Apple (apple_revoke.go);
	// nil: accounts are deleted without that. TokensURL is AppleURL unless
	// set; tests use their own.
	Key       *AppleKey
	TokensURL string
	Client    *http.Client // a client with a 15 s timeout when nil
}

type appleSignIn struct {
	AppleConfig
	keys   *jwks
	tokens *appleTokens // nil: no key
}

// WithApple turns on Sign in with Apple.
func (s *Service) WithApple(c AppleConfig) *Service {
	if c.KeysURL == "" {
		c.KeysURL = AppleKeysURL
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 15 * time.Second}
	}
	s.apple = &appleSignIn{AppleConfig: c, keys: &jwks{url: c.KeysURL, client: c.Client}}
	if c.Key != nil {
		s.apple.tokens = newAppleTokens(*c.Key, c.TokensURL, c.Client)
	}
	return s
}

// AppleEnabled: Sign in with Apple is configured.
func (s *Service) AppleEnabled() bool { return s.apple != nil }

// AppleAccount is an Apple account as its identity token describes it.
type AppleAccount struct {
	Sub      string // Apple's id for the account, for this developer team; never reused
	ClientID string // the app that signed in, one of AppleConfig.ClientIDs
	// Email is the address Apple shared, verified: the person's own or a
	// private relay address; "" when the token carries none.
	Email string
}

// appleClaims reads and checks a verified identity token's claims.
func (s *Service) appleClaims(payload []byte) (AppleAccount, error) {
	var c struct {
		Iss           string          `json:"iss"`
		Aud           json.RawMessage `json:"aud"`
		Exp           json.Number     `json:"exp"`
		Sub           string          `json:"sub"`
		Email         string          `json:"email"`
		EmailVerified any             `json:"email_verified"` // true or "true"
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&c); err != nil {
		return AppleAccount{}, fmt.Errorf("identity token: %w", err)
	}
	if c.Iss != appleIssuer {
		return AppleAccount{}, fmt.Errorf("identity token: issuer %q", c.Iss)
	}
	client := ""
	for _, id := range s.apple.ClientIDs {
		if client == "" && audience(c.Aud, id) {
			client = id
		}
	}
	if client == "" {
		return AppleAccount{}, errors.New("identity token: not for this app")
	}
	if exp, err := c.Exp.Int64(); err != nil || s.now().Unix() >= exp {
		return AppleAccount{}, errors.New("identity token: expired")
	}
	if c.Sub == "" {
		return AppleAccount{}, errors.New("identity token: no account")
	}
	acc := AppleAccount{Sub: c.Sub, ClientID: client}
	if fmt.Sprint(c.EmailVerified) == "true" {
		acc.Email = strings.ToLower(strings.TrimSpace(c.Email))
	}
	return acc, nil
}

// AppleSignIn signs in with an identity token from the phone:
//   - the Apple account is linked to someone active: them;
//   - else someone active has its (verified) email: Apple is linked to them;
//   - else a registered student is made with no phone: the names the app
//     passed on (Apple gives them to the app only the first time, never in
//     the token), the email if Apple shared one, Apple linked.
//
// A token that doesn't check out is ErrInvalidTicket; why goes to the log.
// authorizationCode, which newer apps send too, lets a deletion revoke the
// sign-in at Apple (keepAppleToken).
func (s *Service) AppleSignIn(ctx context.Context, identityToken, authorizationCode, firstName, lastName, deviceID string) (LoginResult, error) {
	a := s.apple
	if a == nil {
		return LoginResult{}, ErrAppleOff
	}
	payload, err := a.keys.verify(ctx, identityToken)
	if err != nil {
		s.log.WarnContext(ctx, "apple sign-in: token refused", slog.Any("err", err))
		return LoginResult{}, ErrInvalidTicket
	}
	acc, err := s.appleClaims(payload)
	if err != nil {
		s.log.WarnContext(ctx, "apple sign-in: token refused", slog.Any("err", err))
		return LoginResult{}, ErrInvalidTicket
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return LoginResult{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := authdb.New(tx)
	dir := people.NewDirectory(tx)

	// Someone who deleted their account and comes back: Apple's permission is
	// one per person and app, so revoking the old one would end this one too.
	if err := q.ForgetAppleRevocations(ctx, appleAccount(acc.Sub)); err != nil {
		return LoginResult{}, fmt.Errorf("apple revocations: %w", err)
	}

	var p people.Person
	found := false
	if link, err := q.AppleLinkBySub(ctx, acc.Sub); err == nil {
		lp, err := dir.Get(ctx, link.PersonKind, link.PersonID)
		if err != nil && !errors.Is(err, people.ErrNotFound) {
			return LoginResult{}, err
		}
		if err == nil && lp.Active {
			p, found = lp, true
		} else if err := q.DeleteAppleLink(ctx, acc.Sub); err != nil { // they left: the account is free again
			return LoginResult{}, fmt.Errorf("unlink apple: %w", err)
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return LoginResult{}, fmt.Errorf("apple link: %w", err)
	}
	if !found {
		newEmail := false
		owned := false
		if acc.Email != "" {
			o, active, err := emailOwner(ctx, q, dir, acc.Email)
			if err != nil {
				return LoginResult{}, err
			}
			if active {
				p, owned = o, true
			}
		}
		if !owned {
			first, last := personNames(firstName, lastName, strings.Split(acc.Email, "@")[0])
			id, err := people.CreateSelfStudent(ctx, tx, first, last, "")
			if err != nil {
				return LoginResult{}, err
			}
			if p, err = dir.Get(ctx, people.KindStudent, id); err != nil {
				return LoginResult{}, err
			}
			newEmail = acc.Email != ""
		}
		if newEmail {
			if err := linkEmail(ctx, q, dir, p, acc.Email); err != nil {
				return LoginResult{}, err
			}
		}
		if err := q.InsertAppleLink(ctx, authdb.InsertAppleLinkParams{Sub: acc.Sub, PersonKind: p.Kind, PersonID: p.ID, Email: optText(acc.Email)}); err != nil {
			return LoginResult{}, fmt.Errorf("link apple: %w", err)
		}
	}
	res, err := s.signInPerson(ctx, q, p, deviceID)
	if err != nil {
		return LoginResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return LoginResult{}, err
	}
	s.keepAppleToken(ctx, acc.Sub, acc.ClientID, authorizationCode)
	return res, nil
}
