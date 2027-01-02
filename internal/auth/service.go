// Package auth handles login for students and teachers (spec 7): phone or
// username plus password, the default password, lockouts, and sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/mail"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
)

const (
	// SessionTTL is how long a session lives without use; every use (at most
	// hourly) extends it.
	SessionTTL    = 30 * 24 * time.Hour
	touchInterval = time.Hour
)

var (
	ErrInvalidCredentials = errors.New("invalid login or password")
	ErrUnauthenticated    = errors.New("not logged in")
	ErrWrongPassword      = errors.New("current password is wrong")
	ErrUsernameTaken      = errors.New("username is taken")
	// ErrNameNotAllowed: the automatic check (spec 33) found a name or
	// username unfit to show other students.
	ErrNameNotAllowed = errors.New("that name can't be used; choose another")
)

// LockedError means the account is temporarily locked after repeated
// failures.
type LockedError struct{ Until time.Time }

func (e *LockedError) Error() string { return "account temporarily locked" }

// ValidationError carries a user-facing reason a new password or username
// was rejected.
type ValidationError struct {
	Field string // "password" or "username"
	Err   error
}

func (e *ValidationError) Error() string { return e.Err.Error() }

// People is what auth needs from the people feature. Satisfied by
// *people.Directory.
type People interface {
	ByLoginPhone(ctx context.Context, phone string) (people.Person, error)
	Get(ctx context.Context, kind string, id int32) (people.Person, error)
	Groups(ctx context.Context, kind string, id int32, today time.Time) ([]people.GroupInfo, error)
	AddTeachers(ctx context.Context, groups []people.GroupInfo) error
	SetNames(ctx context.Context, kind string, id int32, firstName, lastName *string) error
	SetName(ctx context.Context, kind string, id int32, first bool, name *string) error
	AcceptName(ctx context.Context, kind string, id int32, first bool, name string) error
	// What parents see of a teacher (spec 12.7).
	TeacherCards(ctx context.Context, ids []int32) (map[int32]people.TeacherCard, error)
	SetTelegramUsername(ctx context.Context, teacher int32, name string) error
	Portrait(ctx context.Context, teacher int32) (string, error)
	ShowPhone(ctx context.Context, teacher int32, phone string) error
	ConfirmTelegramUsername(ctx context.Context, teacher int32, name string) error
}

// DB is the database (a pool): queries, and transactions for sign-up.
type DB interface {
	authdb.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Principal is the logged-in person behind a request.
type Principal struct {
	SessionID int64
	Kind      string // people.KindStudent or people.KindTeacher
	ID        int32
	// MustChangePassword is true while the person uses the default password;
	// only a few endpoints are reachable until they choose their own.
	MustChangePassword bool
	// Registered: a student who signed up themselves and isn't enrolled at
	// SAT MAKON (yet); they see only some practice tests (spec 21).
	Registered bool
	// NeedsPhone: a registered student without a phone yet; the content is
	// locked until they add one (403 phone_required, spec 21.4).
	NeedsPhone bool
	// Office: a support teacher the office added, with no HolliHop card
	// (spec 36.6).
	Office bool
}

type Service struct {
	db     DB
	q      *authdb.Queries
	people People
	hasher *Hasher
	now    func() time.Time
	log    *slog.Logger

	// Accounts (spec 21): nil when not configured.
	sms        sms.Sender
	smsText    string
	google     *GoogleConfig
	mail       mail.Sender
	telegram   *telegramOIDC
	apple      *appleSignIn
	photos     photoFetcher
	photoLimit *ratelimit.Limiter // own photo uploads per person

	// onboarded says whether a registered student has done onboarding
	// (roadmaps, spec 22); nil: none has.
	onboarded func(ctx context.Context, student int32) (bool, error)

	// support says whether a teacher gives support lessons (spec 36); nil:
	// none does.
	support func(ctx context.Context, teacher int32) (bool, error)

	// mod checks the names people type (spec 33); nil: not checked.
	mod *moderation.Service
}

// WithModeration checks usernames and the names people type themselves.
func (s *Service) WithModeration(m *moderation.Service) *Service {
	s.mod = m
	return s
}

// checkName asks the automatic check about a name someone typed. waits: they
// don't let the AI read it, so a person looks first (spec 45.2).
func (s *Service) checkName(ctx context.Context, kind string, id int32, label, value string) (waits bool, err error) {
	v := s.mod.Check(ctx, moderation.Input{Kind: moderation.KindName, Text: label + ": " + value, Subject: label, PersonKind: kind, PersonID: id})
	if !v.Allowed && !v.Withheld {
		return false, ErrNameNotAllowed
	}
	return v.Withheld, nil
}

func NewService(db DB, p People, h *Hasher) *Service {
	return &Service{db: db, q: authdb.New(db), people: p, hasher: h, now: time.Now, log: slog.New(slog.DiscardHandler),
		photos:     photoFetcher{client: &http.Client{Timeout: 10 * time.Second}},
		photoLimit: ratelimit.New(photoUploads, photoUploadWindow)}
}

// WithOnboarded tells the service how to know whether a registered student
// has done onboarding (Profile.onboarded).
func (s *Service) WithOnboarded(f func(ctx context.Context, student int32) (bool, error)) *Service {
	s.onboarded = f
	return s
}

// WithSupport tells the service how to know whether a teacher gives support
// lessons (Profile.support).
func (s *Service) WithSupport(f func(ctx context.Context, teacher int32) (bool, error)) *Service {
	s.support = f
	return s
}

// WithLog sets the logger for what fails quietly (photo copies, background
// SMS).
func (s *Service) WithLog(log *slog.Logger) *Service {
	if log != nil {
		s.log = log
	}
	return s
}

// LoginResult is a new session.
type LoginResult struct {
	Token     string
	ExpiresAt time.Time
	Principal Principal
}

// Login checks a phone-or-username and password and opens a session.
//
// Every failure that isn't a lockout returns ErrInvalidCredentials, whether
// the account exists or not.
func (s *Service) Login(ctx context.Context, login, password, deviceID string) (LoginResult, error) {
	p, err := s.lookup(ctx, login)
	if errors.Is(err, people.ErrNotFound) || (err == nil && !p.Active) {
		s.hasher.Burn()
		return LoginResult{}, ErrInvalidCredentials
	}
	if err != nil {
		return LoginResult{}, err
	}

	cred, err := s.credential(ctx, p)
	if err != nil {
		return LoginResult{}, err
	}
	if cred.LockedUntil.Valid && cred.LockedUntil.Time.After(s.now()) {
		return LoginResult{}, &LockedError{Until: cred.LockedUntil.Time}
	}

	custom, ok := s.checkPassword(p, cred, password)
	if !ok {
		if err := s.recordFailure(ctx, p); err != nil {
			return LoginResult{}, err
		}
		return LoginResult{}, ErrInvalidCredentials
	}
	if err := s.q.ResetLoginFailures(ctx, authdb.ResetLoginFailuresParams{PersonKind: p.Kind, PersonID: p.ID}); err != nil {
		return LoginResult{}, fmt.Errorf("reset failures: %w", err)
	}
	return s.openSession(ctx, s.q, p, deviceID, usesDefault(p, custom))
}

// openSession starts a session for p (q: the pool's queries, or a
// transaction's).
func (s *Service) openSession(ctx context.Context, q *authdb.Queries, p people.Person, deviceID string, mustChange bool) (LoginResult, error) {
	token, hash, err := newToken()
	if err != nil {
		return LoginResult{}, err
	}
	expires := s.now().Add(SessionTTL)
	row, err := q.CreateSession(ctx, authdb.CreateSessionParams{
		TokenHash:  hash,
		PersonKind: p.Kind,
		PersonID:   p.ID,
		DeviceID:   deviceID,
		ExpiresAt:  pgtype.Timestamptz{Time: expires, Valid: true},
	})
	if err != nil {
		return LoginResult{}, fmt.Errorf("create session: %w", err)
	}
	return LoginResult{
		Token:     token,
		ExpiresAt: expires,
		Principal: Principal{SessionID: row.ID, Kind: p.Kind, ID: row.PersonID, MustChangePassword: mustChange, Registered: p.Registered,
			NeedsPhone: p.Registered && p.LoginPhone == "", Office: p.Office},
	}, nil
}

// usesDefault: the person has no password of their own, so the default one
// (the last 4 digits of their phone) applies and must be replaced. People who
// signed up themselves have no default password: without their own they
// sign in only with Google (spec 21).
func usesDefault(p people.Person, custom bool) bool {
	return !custom && !p.Registered
}

// lookup resolves a login identifier: phone numbers go through people's login
// phone, anything else is a username.
func (s *Service) lookup(ctx context.Context, login string) (people.Person, error) {
	if strings.Contains(login, "@") {
		email, ok := normalizeEmail(login)
		if !ok {
			return people.Person{}, people.ErrNotFound
		}
		c, err := s.q.EmailOwner(ctx, pgText(email))
		if errors.Is(err, pgx.ErrNoRows) {
			return people.Person{}, people.ErrNotFound
		}
		if err != nil {
			return people.Person{}, fmt.Errorf("find email: %w", err)
		}
		return s.people.Get(ctx, c.PersonKind, c.PersonID)
	}
	if looksLikePhone(login) {
		phone, ok := people.NormalizePhone(login)
		if !ok {
			return people.Person{}, people.ErrNotFound
		}
		return s.people.ByLoginPhone(ctx, phone)
	}
	username, err := normalizeUsername(login)
	if err != nil {
		return people.Person{}, people.ErrNotFound
	}
	c, err := s.q.GetCredentialByUsername(ctx, pgtype.Text{String: username, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return people.Person{}, people.ErrNotFound
	}
	if err != nil {
		return people.Person{}, fmt.Errorf("find username: %w", err)
	}
	return s.people.Get(ctx, c.PersonKind, c.PersonID)
}

// credential returns the person's credentials row, or an empty one.
func (s *Service) credential(ctx context.Context, p people.Person) (authdb.Credential, error) {
	c, err := s.q.GetCredential(ctx, authdb.GetCredentialParams{PersonKind: p.Kind, PersonID: p.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return authdb.Credential{PersonKind: p.Kind, PersonID: p.ID}, nil
	}
	if err != nil {
		return authdb.Credential{}, fmt.Errorf("get credential: %w", err)
	}
	return c, nil
}

// ownPassword returns the person's own password hash if they set one during
// their current active period. Otherwise the default password applies.
func ownPassword(hash pgtype.Text, changedAt pgtype.Timestamptz, p people.Person) (string, bool) {
	if !hash.Valid || !changedAt.Valid || changedAt.Time.Before(p.ActivatedAt) {
		return "", false
	}
	return hash.String, true
}

// checkPassword verifies password against the person's own password or, if
// they have none, the default one. custom reports which applied.
func (s *Service) checkPassword(p people.Person, c authdb.Credential, password string) (custom, ok bool) {
	if hash, has := ownPassword(c.PasswordHash, c.PasswordChangedAt, p); has {
		return true, s.hasher.Verify(hash, password)
	}
	s.hasher.Burn() // same cost as a real check
	def := defaultPassword(p.LoginPhone)
	if def == "" || p.Registered {
		return false, false // no valid phone, or signed up themselves: no default password
	}
	return false, subtle.ConstantTimeCompare([]byte(password), []byte(def)) == 1
}

func (s *Service) recordFailure(ctx context.Context, p people.Person) error {
	if _, err := s.q.RecordLoginFailure(ctx, authdb.RecordLoginFailureParams{PersonKind: p.Kind, PersonID: p.ID}); err != nil {
		return fmt.Errorf("record login failure: %w", err)
	}
	return nil
}

// Authenticate resolves a bearer token. Sessions die with deactivation and
// don't survive into a later active period.
func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrUnauthenticated
	}
	row, err := s.q.GetLiveSession(ctx, hashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, fmt.Errorf("get session: %w", err)
	}

	p, err := s.people.Get(ctx, row.PersonKind, row.PersonID)
	if errors.Is(err, people.ErrNotFound) {
		return Principal{}, ErrUnauthenticated
	}
	if err != nil {
		return Principal{}, err
	}
	if !p.Active || row.CreatedAt.Time.Before(p.ActivatedAt) {
		return Principal{}, ErrUnauthenticated
	}

	if now := s.now(); now.Sub(row.LastSeenAt.Time) > touchInterval {
		err := s.q.TouchSession(ctx, authdb.TouchSessionParams{ID: row.ID, ExpiresAt: pgtype.Timestamptz{Time: now.Add(SessionTTL), Valid: true}})
		if err != nil {
			return Principal{}, fmt.Errorf("touch session: %w", err)
		}
	}

	_, custom := ownPassword(row.PasswordHash, row.PasswordChangedAt, p)
	// A phone-derived temporary password alone cannot unlock student data.
	pending := usesDefault(p, custom)
	if pending && p.LoginPhone != "" {
		if err := s.db.QueryRow(ctx, "SELECT verified_login_phone IS DISTINCT FROM $2 FROM auth_sessions WHERE id=$1", row.ID, p.LoginPhone).Scan(&pending); err != nil {
			return Principal{}, err
		}
	}
	return Principal{SessionID: row.ID, Kind: p.Kind, ID: p.ID, MustChangePassword: pending, Registered: p.Registered,
		NeedsPhone: p.Registered && p.LoginPhone == "", Office: p.Office}, nil
}

// ChangePassword replaces the password (the default one included) after
// checking the current one, and logs out every other session. Someone
// without a password of their own (signed up with Google or Telegram, or
// still on the default one) may leave current empty: the session is proof
// enough.
func (s *Service) ChangePassword(ctx context.Context, pr Principal, current, next string) error {
	p, err := s.people.Get(ctx, pr.Kind, pr.ID)
	if err != nil {
		return err
	}
	cred, err := s.credential(ctx, p)
	if err != nil {
		return err
	}
	if cred.LockedUntil.Valid && cred.LockedUntil.Time.After(s.now()) {
		return &LockedError{Until: cred.LockedUntil.Time}
	}
	_, hasOwn := ownPassword(cred.PasswordHash, cred.PasswordChangedAt, p)
	if hasOwn || current != "" {
		if _, ok := s.checkPassword(p, cred, current); !ok {
			if err := s.recordFailure(ctx, p); err != nil {
				return err
			}
			return ErrWrongPassword
		}
	}
	if err := checkNewPassword(next, current, p.LoginPhone); err != nil {
		return &ValidationError{Field: "password", Err: err}
	}

	hash, err := s.hasher.Hash(next)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	return s.write(ctx, p.Kind, p.ID, func(q *authdb.Queries, id int32) error {
		if err := q.SetPassword(ctx, authdb.SetPasswordParams{PersonKind: p.Kind, PersonID: id, PasswordHash: pgtype.Text{String: hash, Valid: true}}); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if _, err := q.RevokeOtherSessions(ctx, authdb.RevokeOtherSessionsParams{PersonKind: p.Kind, PersonID: id, KeepID: pr.SessionID}); err != nil {
			return fmt.Errorf("revoke other sessions: %w", err)
		}
		return nil
	})
}

// write runs fn in a transaction with the id to write for a person under: a
// support teacher's account that is being joined to their HolliHop card (spec
// 36.6) is held, or already the card's (people.HoldTeacher).
func (s *Service) write(ctx context.Context, kind string, id int32, fn func(q *authdb.Queries, id int32) error) error {
	return postgres.InTx(ctx, s.db, func(tx pgx.Tx) error {
		held, err := holdPerson(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		return fn(authdb.New(tx), held)
	})
}

func holdPerson(ctx context.Context, tx pgx.Tx, kind string, id int32) (int32, error) {
	if kind != people.KindTeacher {
		return id, nil
	}
	return people.HoldTeacher(ctx, tx, id)
}

// SetUsername sets (or changes) the person's optional login name, or keeps it
// for a person to read first (waits).
func (s *Service) SetUsername(ctx context.Context, pr Principal, username string) (name string, waits bool, err error) {
	u, err := normalizeUsername(username)
	if err != nil {
		return "", false, &ValidationError{Field: "username", Err: err}
	}
	if waits, err = s.checkName(ctx, pr.Kind, pr.ID, "username", u); err != nil {
		return "", false, err
	}
	if waits {
		who := authdb.GetCredentialParams{PersonKind: pr.Kind, PersonID: pr.ID}
		if c, err := s.q.GetCredential(ctx, who); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", false, fmt.Errorf("get credential: %w", err)
		} else if err != nil || c.Username.String != u { // a new one
			if taken, err := s.q.UsernameTaken(ctx, authdb.UsernameTakenParams{Username: u, PersonKind: pr.Kind, PersonID: pr.ID}); err != nil {
				return "", false, fmt.Errorf("username taken: %w", err)
			} else if taken {
				return "", false, ErrUsernameTaken
			}
			return u, true, s.waitName(ctx, pr.Kind, pr.ID, moderation.WaitUsername, u)
		}
	}
	err = s.write(ctx, pr.Kind, pr.ID, func(q *authdb.Queries, id int32) error {
		return q.SetUsername(ctx, authdb.SetUsernameParams{PersonKind: pr.Kind, PersonID: id, Username: pgtype.Text{String: u, Valid: true}})
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
		return "", false, ErrUsernameTaken
	}
	if err != nil {
		return "", false, fmt.Errorf("set username: %w", err)
	}
	return u, false, moderation.Unwait(ctx, s.db, pr.Kind, pr.ID, moderation.WaitUsername, "")
}

// Logout ends the current session.
func (s *Service) Logout(ctx context.Context, pr Principal) error {
	return s.q.RevokeSession(ctx, pr.SessionID)
}

// ResetToDefault forgets a person's own password (they log in with the last
// 4 digits of their phone again and must choose a new one), unlocks the
// account and ends all their sessions. For admins helping someone who forgot
// their password.
func (s *Service) ResetToDefault(ctx context.Context, kind string, id int32) (people.Person, error) {
	p, err := s.people.Get(ctx, kind, id)
	if err != nil {
		return people.Person{}, err
	}
	if _, err := s.q.ResetPasswordToDefault(ctx, authdb.ResetPasswordToDefaultParams{PersonKind: kind, PersonID: id}); err != nil {
		return people.Person{}, fmt.Errorf("reset password: %w", err)
	}
	if _, err := s.q.RevokeAllSessions(ctx, authdb.RevokeAllSessionsParams{PersonKind: kind, PersonID: id}); err != nil {
		return people.Person{}, fmt.Errorf("revoke sessions: %w", err)
	}
	return p, nil
}

// Profile is the logged-in person as shown to the app.
type Profile struct {
	Kind string `json:"kind"`
	ID   int32  `json:"id"`
	// The names the person chose (PUT /v1/me/profile), else HolliHop's.
	FirstName          string  `json:"first_name"`
	LastName           string  `json:"last_name"`
	Username           *string `json:"username"`
	MustChangePassword bool    `json:"must_change_password"`
	// Status: "registered" (signed up themselves, not a SAT MAKON student
	// yet) or "enrolled" (in HolliHop; teachers too).
	Status      string  `json:"status"`
	Phone       *string `json:"phone"`        // the login phone, E.164
	Email       *string `json:"email"`        // their email (sign-in and sign-up), lower case
	Google      bool    `json:"google"`       // a Google account is linked
	Telegram    bool    `json:"telegram"`     // a Telegram account is linked
	PhotoURL    *string `json:"photo_url"`    // /v1/photos/…, same origin
	HasPassword bool    `json:"has_password"` // their own, not the default one
	// PortraitURL is the school's portrait of a teacher, their public photo:
	// what parents see, and everybody else while they have no photo of their
	// own (PhotoURL).
	PortraitURL *string `json:"portrait_url"`
	// Onboarded: a registered student has done onboarding (spec 22.3);
	// always true for enrolled students and teachers.
	Onboarded bool               `json:"onboarded"`
	Groups    []people.GroupInfo `json:"groups"`
	// Support: a teacher the office made a support teacher (spec 36); always
	// false for students.
	Support bool `json:"support"`
	// Arena: the Arena is open to them. Everybody's since 2 Jan 2027 (spec
	// 36.6); the apps read it, for servers that still say no.
	Arena bool `json:"arena"`
	// AIPermission is whether the AI may read what they write, ChatRules the
	// edition of the Arena chat's rules they accepted, NamesWaiting the names
	// a person reads before they show (spec 45).
	AIPermission permissions.AI        `json:"ai_permission"`
	ChatRules    permissions.ChatRules `json:"chat_rules"`
	NamesWaiting moderation.Names      `json:"names_waiting"`
	// ParentCard is what parents of a teacher's students see of them; null
	// for students and support teachers the office added.
	ParentCard *ParentCard `json:"parent_card"`
}

// Profile statuses.
const (
	StatusEnrolled   = "enrolled"
	StatusRegistered = "registered"
)

// Profile returns the principal's profile with their groups as of today
// (a date in the school's time zone, as midnight UTC).
func (s *Service) Profile(ctx context.Context, pr Principal, today time.Time) (Profile, error) {
	p, err := s.people.Get(ctx, pr.Kind, pr.ID)
	if err != nil {
		return Profile{}, err
	}
	cred, err := s.credential(ctx, p)
	if err != nil {
		return Profile{}, err
	}
	groups, err := s.people.Groups(ctx, p.Kind, p.ID, today)
	if err != nil {
		return Profile{}, err
	}
	if p.Kind == people.KindStudent {
		if err := s.people.AddTeachers(ctx, groups); err != nil {
			return Profile{}, err
		}
	}
	google, err := s.q.HasGoogleLink(ctx, authdb.HasGoogleLinkParams{PersonKind: p.Kind, PersonID: p.ID})
	if err != nil {
		return Profile{}, fmt.Errorf("google link: %w", err)
	}
	tg, err := s.q.HasTelegramLink(ctx, authdb.HasTelegramLinkParams{PersonKind: p.Kind, PersonID: p.ID})
	if err != nil {
		return Profile{}, fmt.Errorf("telegram link: %w", err)
	}
	_, hasPassword := ownPassword(cred.PasswordHash, cred.PasswordChangedAt, p)
	prof := Profile{
		Kind:               p.Kind,
		ID:                 p.ID,
		FirstName:          p.FirstName,
		LastName:           p.LastName,
		MustChangePassword: pr.MustChangePassword,
		Status:             StatusEnrolled,
		Google:             google,
		Telegram:           tg,
		HasPassword:        hasPassword,
		Groups:             groups,
	}
	prof.Onboarded, prof.Arena = true, true
	if p.Registered {
		prof.Status = StatusRegistered
		prof.Onboarded = false
		if s.onboarded != nil {
			if prof.Onboarded, err = s.onboarded(ctx, p.ID); err != nil {
				return Profile{}, fmt.Errorf("onboarded: %w", err)
			}
		}
	}
	if !p.Registered && p.Kind == people.KindStudent {
		if err := s.db.QueryRow(ctx, "SELECT EXISTS(SELECT FROM student_goals WHERE student_client_id=$1 AND target_math IS NOT NULL AND target_rw IS NOT NULL)", p.ID).Scan(&prof.Onboarded); err != nil {
			return Profile{}, err
		}
	}
	if p.Kind == people.KindTeacher && s.support != nil {
		if prof.Support, err = s.support(ctx, p.ID); err != nil {
			return Profile{}, fmt.Errorf("support: %w", err)
		}
	}
	if prof.AIPermission, prof.ChatRules, err = permissions.Of(ctx, s.db, p.Kind, p.ID); err != nil {
		return Profile{}, err
	}
	if prof.NamesWaiting, err = moderation.WaitingNames(ctx, s.db, p.Kind, p.ID); err != nil {
		return Profile{}, err
	}
	if prof.ParentCard, err = s.parentCard(ctx, p); err != nil {
		return Profile{}, err
	}
	if p.Kind == people.KindTeacher {
		portrait, err := s.people.Portrait(ctx, p.ID)
		if err != nil {
			return Profile{}, err
		}
		if portrait != "" {
			u := photoPath + portrait
			prof.PortraitURL = &u
		}
	}
	if p.LoginPhone != "" {
		prof.Phone = &p.LoginPhone
	}
	if cred.Username.Valid {
		prof.Username = &cred.Username.String
	}
	if cred.Email.Valid {
		prof.Email = &cred.Email.String
	}
	if cred.PhotoID.Valid {
		u := photoPath + cred.PhotoID.String
		prof.PhotoURL = &u
	}
	return prof, nil
}

// newToken returns a random bearer token and the hash stored for it. Tokens
// are 256-bit random values, so a fast hash is enough.
func newToken() (token string, hash []byte, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token), nil
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
