package admin

// SATMAKON's own panel accounts (spec 13.2), for people HolliHop doesn't
// list. An account is a username and a password of ours; the person chooses
// the password through a one-time setup link that whoever made the account
// passes on, and a new link replaces a forgotten one. The account's access
// is an ordinary access-list row of type Account, given and changed like
// anyone's; taking it away deletes the account.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nazacd/makonbook-api/internal/admin/admindb"
)

// SetupTTL is how long a setup link works.
const SetupTTL = 48 * time.Hour

// Password limits for SATMAKON accounts: the panel opens every student's
// data, so longer than the app's.
const (
	minPassword = 10
	maxPassword = 128
)

var (
	ErrBadAccount     = errors.New("wrong username or password")
	ErrUsernameFormat = errors.New("a username is 3 to 30 characters: latin letters, digits, '_' or '.', starting with a letter")
	ErrUsernameTaken  = errors.New("this username is taken")
	ErrAccountName    = errors.New("the name is required (at most 100 characters)")
	ErrSetupInvalid   = errors.New("this link has expired or was already used; ask whoever gave it to you for a new one")
	ErrWeakPassword   = errors.New("the password needs 10 to 128 characters and mustn't contain your username")
)

// SetupLink is a one-time link's token, to pass on to the account's owner.
type SetupLink struct {
	Account   admindb.AdminAccount
	Token     string
	ExpiresAt time.Time
}

// CreateAccount makes a SATMAKON account with the role and returns its
// setup link; by is nil for the server command, which alone makes a CEO or
// an IT moderator.
func (s *Service) CreateAccount(ctx context.Context, by *Principal, username, name string, role Role, officeIDs []int32) (SetupLink, error) {
	username, err := NormalizeUsername(username)
	if err != nil {
		return SetupLink{}, err
	}
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || utf8.RuneCountInString(name) > 100 {
		return SetupLink{}, ErrAccountName
	}
	if by != nil && role.Valid() && !by.Role.CanGrant(role) {
		return SetupLink{}, ErrRoleProtected
	}
	officeIDs, err = checkRole(role, officeIDs)
	if err != nil {
		return SetupLink{}, err
	}
	if err := s.checkOffices(ctx, officeIDs); err != nil {
		return SetupLink{}, err
	}
	token, err := newToken()
	if err != nil {
		return SetupLink{}, err
	}
	now := s.now()
	link := SetupLink{Token: token, ExpiresAt: now.Add(SetupTTL)}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := admindb.New(tx)
		a, err := q.CreateAccount(ctx, admindb.CreateAccountParams{
			Username: username, Name: name, SetupHash: hash(token), SetupExpiresAt: ts(link.ExpiresAt), CreatedAt: ts(now),
		})
		if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrUsernameTaken
		}
		if err != nil {
			return fmt.Errorf("create account: %w", err)
		}
		link.Account = a
		_, err = s.grantTx(ctx, q, by, TypeAccount, a.ID, a.Name, role, officeIDs)
		return err
	})
	if err != nil {
		return SetupLink{}, err
	}
	return link, nil
}

// NewSetupLink gives an account a new setup link, in place of any earlier
// one; the password, if set, works until the link is used. In the panel,
// only for someone whose role the reader could give, never themselves.
func (s *Service) NewSetupLink(ctx context.Context, by *Principal, id int32) (SetupLink, error) {
	if by != nil && by.Is(TypeAccount, id) {
		return SetupLink{}, ErrSelf
	}
	q := admindb.New(s.pool)
	access, err := q.GetAccess(ctx, admindb.GetAccessParams{MemberType: TypeAccount, MemberID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return SetupLink{}, ErrNotFound
	}
	if err != nil {
		return SetupLink{}, fmt.Errorf("load access: %w", err)
	}
	if by != nil && !by.Role.CanGrant(Role(access.Role)) {
		return SetupLink{}, ErrRoleProtected
	}
	token, err := newToken()
	if err != nil {
		return SetupLink{}, err
	}
	link := SetupLink{Token: token, ExpiresAt: s.now().Add(SetupTTL)}
	link.Account, err = q.SetSetup(ctx, admindb.SetSetupParams{ID: id, SetupHash: hash(token), SetupExpiresAt: ts(link.ExpiresAt)})
	if errors.Is(err, pgx.ErrNoRows) {
		return SetupLink{}, ErrNotFound
	}
	if err != nil {
		return SetupLink{}, fmt.Errorf("new setup link: %w", err)
	}
	return link, nil
}

// AccountByUsername finds an account, for the server command.
func (s *Service) AccountByUsername(ctx context.Context, username string) (admindb.AdminAccount, error) {
	u, err := NormalizeUsername(username)
	if err != nil {
		return admindb.AdminAccount{}, ErrNotFound
	}
	a, err := admindb.New(s.pool).AccountByUsername(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) {
		return admindb.AdminAccount{}, ErrNotFound
	}
	return a, err
}

// Accounts lists every SATMAKON account.
func (s *Service) Accounts(ctx context.Context) ([]admindb.AdminAccount, error) {
	return admindb.New(s.pool).ListAccounts(ctx)
}

// SetupAccount is the account a working setup link is for.
func (s *Service) SetupAccount(ctx context.Context, token string) (admindb.AdminAccount, error) {
	a, err := admindb.New(s.pool).AccountBySetup(ctx, hash(token))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !a.SetupExpiresAt.Time.After(s.now())) {
		return admindb.AdminAccount{}, ErrSetupInvalid
	}
	return a, err
}

// SetPassword uses a setup link: the password becomes the account's, the
// link stops working and every session of the account ends.
func (s *Service) SetPassword(ctx context.Context, token, password string) (admindb.AdminAccount, error) {
	a, err := s.SetupAccount(ctx, token)
	if err != nil {
		return a, err
	}
	if n := utf8.RuneCountInString(password); n < minPassword || n > maxPassword ||
		strings.Contains(strings.ToLower(password), a.Username) {
		return a, ErrWeakPassword
	}
	encoded, err := s.hasher.Hash(password)
	if err != nil {
		return a, err
	}
	now := s.now()
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := admindb.New(tx)
		locked, err := q.AccountBySetup(ctx, hash(token)) // FOR UPDATE: a link works once
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (locked.ID != a.ID || !locked.SetupExpiresAt.Time.After(now))) {
			return ErrSetupInvalid
		}
		if err != nil {
			return err
		}
		if err := q.SetPassword(ctx, admindb.SetPasswordParams{ID: a.ID, PasswordHash: text(encoded), At: ts(now)}); err != nil {
			return err
		}
		return q.EndSessions(ctx, admindb.EndSessionsParams{At: ts(now), MemberType: TypeAccount, MemberID: a.ID})
	})
	return a, err
}

// LoginAccount signs in with a SATMAKON account: the username and password
// are ours, so HolliHop isn't asked.
func (s *Service) LoginAccount(ctx context.Context, username, password string) (string, Principal, error) {
	u, err := NormalizeUsername(username)
	var a admindb.AdminAccount
	if err == nil {
		a, err = admindb.New(s.pool).AccountByUsername(ctx, u)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) && !errors.Is(err, ErrUsernameFormat) {
		return "", Principal{}, fmt.Errorf("load account: %w", err)
	}
	if err != nil || !a.PasswordHash.Valid {
		s.hasher.Burn() // the same time whether the account exists or not
		return "", Principal{}, ErrBadAccount
	}
	if !s.hasher.Verify(a.PasswordHash.String, password) {
		return "", Principal{}, ErrBadAccount
	}
	access, err := admindb.New(s.pool).GetAccess(ctx, admindb.GetAccessParams{MemberType: TypeAccount, MemberID: a.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", Principal{}, ErrNotAdmin
	}
	if err != nil {
		return "", Principal{}, fmt.Errorf("load access: %w", err)
	}
	token, err := s.openSession(ctx, TypeAccount, a.ID, a.Name)
	if err != nil {
		return "", Principal{}, err
	}
	access.Name = a.Name
	return token, principal(access), nil
}

// NormalizeUsername lower-cases and checks a username: as the app's, it
// starts with a letter.
func NormalizeUsername(s string) (string, error) {
	u := strings.ToLower(strings.TrimSpace(s))
	if len(u) < 3 || len(u) > 30 || u[0] < 'a' || u[0] > 'z' || strings.HasSuffix(u, ".") {
		return "", ErrUsernameFormat
	}
	for _, r := range u {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '.' {
			return "", ErrUsernameFormat
		}
	}
	return u, nil
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}
