// Package admin is the admin panel's sign-in and access control (spec 13).
//
// Admins sign in with their HolliHop login and password, which HolliHop
// checks; MakonBook never stores them, nor the HolliHop key that comes back.
// HolliHop has no roles, so admin_access lists who may use the panel and as
// what (roles.go): each role is a set of rights checked on every request,
// and admins see only the branches they were given, enforced in every admin
// query, not in the page.
package admin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/admin/admindb"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// SessionTTL: an admin session lasts one working day, then they sign in again.
const SessionTTL = 12 * time.Hour

var (
	ErrBadCredentials  = errors.New("wrong HolliHop login or password")
	ErrNotAdmin        = errors.New("this HolliHop account has no access to the admin panel")
	ErrUnavailable     = errors.New("HolliHop isn't answering; try again in a minute")
	ErrUnauthorized    = errors.New("not signed in")
	ErrNotFound        = errors.New("no such admin")
	ErrInvalid         = errors.New("an admin needs at least one branch")
	ErrUnknownRole     = errors.New("no such role")
	ErrUnknownTeacher  = errors.New("no such teacher in MakonBook (only teachers with classes are synced)")
	ErrUnknownEmployee = errors.New("no such employee in HolliHop")
	ErrFired           = errors.New("fired in HolliHop")
	ErrLastTop         = errors.New("this is the last CEO or IT moderator; make someone else one first")
	ErrUnknownOffice   = errors.New("no such branch")
	ErrRoleProtected   = errors.New("your role can't give, change or remove this one")
	ErrSelf            = errors.New("you can't change or remove your own access")
)

// Member types: HolliHop's two, as it reports them, and SATMAKON's own
// accounts (accounts.go).
const (
	TypeEmployee = "Employee"
	TypeTeacher  = "Teacher"
	TypeAccount  = "Account"
)

// HolliHop is what admin needs from the HolliHop client.
type HolliHop interface {
	CheckLogin(ctx context.Context, login, password string) (hollihop.Member, error)
	GetEmployee(ctx context.Context, id int32) (hollihop.Employee, bool, error)
	FindEmployees(ctx context.Context, term string) ([]hollihop.Employee, error)
}

// Principal is someone signed in to the panel.
type Principal struct {
	MemberType string
	MemberID   int32
	Name       string
	Role       Role
	OfficeIDs  []int32 // an admin's branches; every other role sees all
}

// Has reports whether they have the right.
func (p Principal) Has(r Right) bool { return p.Role.Has(r) }

// Is reports whether p is the given person.
func (p Principal) Is(memberType string, memberID int32) bool {
	return p.MemberType == memberType && p.MemberID == memberID
}

// Scope is the branches they may see and change.
func (p Principal) Scope() scope.Offices {
	if !p.Role.Branched() {
		return scope.Offices{All: true}
	}
	return scope.Offices{IDs: p.OfficeIDs}
}

// CanSeeOffice reports whether the admin may see and change lessons of an office.
func (p Principal) CanSeeOffice(officeID int32) bool { return p.Scope().Has(officeID) }

type Service struct {
	pool     *pgxpool.Pool
	hollihop HolliHop
	hasher   *auth.Hasher // SATMAKON accounts' passwords
	now      func() time.Time
}

func NewService(pool *pgxpool.Pool, hh HolliHop) *Service {
	return &Service{pool: pool, hollihop: hh, hasher: auth.NewHasher(), now: time.Now}
}

// Login checks the credentials with HolliHop, then the access list, and
// opens a session. It returns the session token for the cookie.
func (s *Service) Login(ctx context.Context, login, password string) (token string, p Principal, err error) {
	if s.hollihop == nil {
		return "", Principal{}, ErrUnavailable
	}
	m, err := s.hollihop.CheckLogin(ctx, strings.TrimSpace(login), password)
	if errors.Is(err, hollihop.ErrBadCredentials) {
		return "", Principal{}, ErrBadCredentials
	}
	if err != nil {
		return "", Principal{}, fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	if m.Type != TypeEmployee && m.Type != TypeTeacher {
		return "", Principal{}, ErrNotAdmin
	}

	q := admindb.New(s.pool)
	access, err := q.GetAccess(ctx, admindb.GetAccessParams{MemberType: m.Type, MemberID: m.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", Principal{}, ErrNotAdmin
	}
	if err != nil {
		return "", Principal{}, fmt.Errorf("load access: %w", err)
	}
	if gone, err := s.gone(ctx, m); err != nil {
		return "", Principal{}, err
	} else if gone {
		return "", Principal{}, ErrNotAdmin
	}

	name := strings.TrimSpace(m.FirstName + " " + m.LastName)
	token, err = s.openSession(ctx, m.Type, m.ID, name)
	if err != nil {
		return "", Principal{}, err
	}
	access.Name = name
	return token, principal(access), nil
}

// openSession records the sign-in (and the name they go by now) and opens a
// session, returning its token.
func (s *Service) openSession(ctx context.Context, memberType string, memberID int32, name string) (string, error) {
	now := s.now()
	token, err := newToken()
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := admindb.New(tx)
		if err := q.RecordLogin(ctx, admindb.RecordLoginParams{Name: name, At: ts(now), MemberType: memberType, MemberID: memberID}); err != nil {
			return err
		}
		return q.CreateSession(ctx, admindb.CreateSessionParams{
			TokenHash: hash(token), MemberType: memberType, MemberID: memberID, CreatedAt: ts(now), ExpiresAt: ts(now.Add(SessionTTL)),
		})
	})
	if err != nil {
		return "", fmt.Errorf("open session: %w", err)
	}
	return token, nil
}

// gone reports whether the person has left: fired in HolliHop (employees),
// or fired in the sync's mirror (teachers). A teacher with no classes right
// now is still staff — an admin may teach nothing.
func (s *Service) gone(ctx context.Context, m hollihop.Member) (bool, error) {
	if m.Type == TypeTeacher {
		t, err := admindb.New(s.pool).GetTeacher(ctx, m.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return true, nil
		}
		return t.Fired, err
	}
	e, ok, err := s.hollihop.GetEmployee(ctx, m.ID)
	if err != nil {
		return false, fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	return !ok || e.Fired, nil
}

// Authenticate resolves a session token. Taking someone off the access list
// ends their sessions at once.
func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrUnauthorized
	}
	a, err := admindb.New(s.pool).SessionAccess(ctx, admindb.SessionAccessParams{TokenHash: hash(token), Now: ts(s.now())})
	if errors.Is(err, pgx.ErrNoRows) {
		return Principal{}, ErrUnauthorized
	}
	if err != nil {
		return Principal{}, fmt.Errorf("load session: %w", err)
	}
	return principal(a), nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	return admindb.New(s.pool).RevokeSession(ctx, admindb.RevokeSessionParams{At: ts(s.now()), TokenHash: hash(token)})
}

// Office is a branch.
type Office struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Offices lists every branch.
func (s *Service) Offices(ctx context.Context) ([]Office, error) {
	rows, err := admindb.New(s.pool).Offices(ctx)
	if err != nil {
		return nil, fmt.Errorf("offices: %w", err)
	}
	out := make([]Office, len(rows))
	for i, r := range rows {
		out[i] = Office{ID: r.ID, Name: r.Name}
	}
	return out, nil
}

// Grant gives (or changes) panel access from the server command, the only
// way to make, change or remove a CEO or an IT moderator. The person must
// exist and not be fired: teachers in our copy of HolliHop (sign-in checks
// them there), employees in HolliHop itself when it's configured. name, if
// empty, comes from there too.
func (s *Service) Grant(ctx context.Context, memberType string, memberID int32, name string, role Role, officeIDs []int32) (admindb.AdminAccess, error) {
	return s.grant(ctx, nil, memberType, memberID, name, role, officeIDs)
}

// GrantAs is the panel's grant, by someone signed in: they may give only
// the roles their own allows (Role.CanGrant), change only someone whose role
// they could give, and never themselves.
func (s *Service) GrantAs(ctx context.Context, by Principal, memberType string, memberID int32, role Role, officeIDs []int32) (admindb.AdminAccess, error) {
	if by.Is(memberType, memberID) {
		return admindb.AdminAccess{}, ErrSelf
	}
	if role.Valid() && !by.Role.CanGrant(role) {
		return admindb.AdminAccess{}, ErrRoleProtected
	}
	return s.grant(ctx, &by, memberType, memberID, "", role, officeIDs)
}

func (s *Service) grant(ctx context.Context, by *Principal, memberType string, memberID int32, name string, role Role, officeIDs []int32) (admindb.AdminAccess, error) {
	officeIDs, err := checkRole(role, officeIDs)
	if err != nil {
		return admindb.AdminAccess{}, err
	}
	name, err = s.checkGrant(ctx, memberType, memberID, name, officeIDs)
	if err != nil {
		return admindb.AdminAccess{}, err
	}
	var a admindb.AdminAccess
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		a, err = s.grantTx(ctx, admindb.New(tx), by, memberType, memberID, name, role, officeIDs)
		return err
	})
	return a, err
}

// checkRole checks a role and its branches, and returns the branches to
// keep: an admin's, none for the others.
func checkRole(role Role, officeIDs []int32) ([]int32, error) {
	if !role.Valid() {
		return nil, ErrUnknownRole
	}
	if !role.Branched() || officeIDs == nil {
		officeIDs = []int32{}
	}
	if role.Branched() && len(officeIDs) == 0 {
		return nil, ErrInvalid
	}
	return officeIDs, nil
}

// grantTx is grant's part inside the transaction, the role and the person
// already checked.
func (s *Service) grantTx(ctx context.Context, q *admindb.Queries, by *Principal, memberType string, memberID int32, name string, role Role, officeIDs []int32) (admindb.AdminAccess, error) {
	if err := keepATop(ctx, q, memberType, memberID, role); err != nil {
		return admindb.AdminAccess{}, err
	}
	before, err := q.LockAccess(ctx, admindb.LockAccessParams{MemberType: memberType, MemberID: memberID})
	had := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return admindb.AdminAccess{}, err
	}
	if had && by != nil && !by.Role.CanGrant(Role(before.Role)) {
		return admindb.AdminAccess{}, ErrRoleProtected
	}
	a, err := q.UpsertAccess(ctx, admindb.UpsertAccessParams{
		MemberType: memberType, MemberID: memberID, Name: name, Role: string(role), OfficeIds: officeIDs,
	})
	if err != nil {
		return admindb.AdminAccess{}, err
	}
	change := admindb.RecordChangeParams{
		MemberType: memberType, MemberID: memberID, Name: a.Name, RoleAfter: text(a.Role),
		OfficesBefore: []int32{}, OfficesAfter: a.OfficeIds,
	}
	if had {
		if before.Role == a.Role && slices.Equal(before.OfficeIds, a.OfficeIds) {
			return a, nil // nothing changed
		}
		change.RoleBefore, change.OfficesBefore = text(before.Role), before.OfficeIds
	}
	return a, s.record(ctx, q, by, change)
}

// checkGrant validates a grant and returns the person's name.
func (s *Service) checkGrant(ctx context.Context, memberType string, memberID int32, name string, officeIDs []int32) (string, error) {
	if memberType != TypeEmployee && memberType != TypeTeacher && memberType != TypeAccount {
		return "", fmt.Errorf("member type must be %s, %s or %s", TypeEmployee, TypeTeacher, TypeAccount)
	}
	if err := s.checkOffices(ctx, officeIDs); err != nil {
		return "", err
	}
	switch memberType {
	case TypeAccount:
		a, err := admindb.New(s.pool).GetAccount(ctx, memberID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		} else if err != nil {
			return "", fmt.Errorf("load account: %w", err)
		}
		name = a.Name
	case TypeTeacher:
		t, err := admindb.New(s.pool).GetTeacher(ctx, memberID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrUnknownTeacher
		} else if err != nil {
			return "", fmt.Errorf("load teacher: %w", err)
		}
		if t.Fired {
			return "", ErrFired
		}
		if name == "" {
			name = t.Name
		}
	case TypeEmployee:
		if s.hollihop != nil {
			e, ok, err := s.hollihop.GetEmployee(ctx, memberID)
			if err != nil {
				return "", fmt.Errorf("%w (%w)", ErrUnavailable, err)
			}
			if !ok {
				return "", ErrUnknownEmployee
			}
			if e.Fired {
				return "", ErrFired
			}
			if name == "" {
				name = strings.TrimSpace(e.FirstName + " " + e.LastName)
			}
		}
	}
	return name, nil
}

// Revoke takes panel access away from the server command; their sessions
// end with it.
func (s *Service) Revoke(ctx context.Context, memberType string, memberID int32) error {
	return s.revoke(ctx, nil, memberType, memberID)
}

// RevokeAs is the panel's revoke: only someone whose role they could give,
// and never themselves.
func (s *Service) RevokeAs(ctx context.Context, by Principal, memberType string, memberID int32) error {
	if by.Is(memberType, memberID) {
		return ErrSelf
	}
	return s.revoke(ctx, &by, memberType, memberID)
}

func (s *Service) revoke(ctx context.Context, by *Principal, memberType string, memberID int32) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := admindb.New(tx)
		if err := keepATop(ctx, q, memberType, memberID, ""); err != nil {
			return err
		}
		before, err := q.LockAccess(ctx, admindb.LockAccessParams{MemberType: memberType, MemberID: memberID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if by != nil && !by.Role.CanGrant(Role(before.Role)) {
			return ErrRoleProtected
		}
		if _, err := q.DeleteAccess(ctx, admindb.DeleteAccessParams{MemberType: memberType, MemberID: memberID}); err != nil {
			return err
		}
		// A SATMAKON account exists only for its access.
		if memberType == TypeAccount {
			if err := q.DeleteAccount(ctx, memberID); err != nil {
				return err
			}
		}
		return s.record(ctx, q, by, admindb.RecordChangeParams{
			MemberType: memberType, MemberID: memberID, Name: before.Name, RoleBefore: text(before.Role),
			OfficesBefore: before.OfficeIds, OfficesAfter: []int32{},
		})
	})
}

// record writes a change to the access list's history; by is nil for the
// server command.
func (s *Service) record(ctx context.Context, q *admindb.Queries, by *Principal, c admindb.RecordChangeParams) error {
	c.At = ts(s.now())
	if by != nil {
		c.ByType, c.ByID, c.ByName = by.MemberType, by.MemberID, by.Name
	}
	if err := q.RecordChange(ctx, c); err != nil {
		return fmt.Errorf("record access change: %w", err)
	}
	return nil
}

// keepATop refuses to leave nobody who is a CEO or an IT moderator, who alone
// may make managers: role is the person's new one ("" when access goes).
func keepATop(ctx context.Context, q *admindb.Queries, memberType string, memberID int32, role Role) error {
	tops, err := q.LockTop(ctx)
	if err != nil {
		return fmt.Errorf("load CEOs and IT moderators: %w", err)
	}
	if !role.Top() && len(tops) == 1 && tops[0].MemberType == memberType && tops[0].MemberID == memberID {
		return ErrLastTop
	}
	return nil
}

func (s *Service) checkOffices(ctx context.Context, ids []int32) error {
	all, err := s.Offices(ctx)
	if err != nil {
		return err
	}
	known := make(map[int32]bool, len(all))
	for _, o := range all {
		known[o.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			return fmt.Errorf("%w: %d", ErrUnknownOffice, id)
		}
	}
	return nil
}

// Person is someone found by name to give access to: a HolliHop employee
// or a teacher.
type Person struct {
	Type     string // TypeEmployee or TypeTeacher
	ID       int32
	Name     string
	Position string
	Fired    bool
	Offices  []string
}

// FindPeople searches the teachers (our copy of HolliHop's) and HolliHop's
// employees, to give one access. Teachers come first; without HolliHop,
// only teachers.
func (s *Service) FindPeople(ctx context.Context, term string) ([]Person, error) {
	teachers, err := admindb.New(s.pool).FindTeachers(ctx, term)
	if err != nil {
		return nil, fmt.Errorf("find teachers: %w", err)
	}
	out := make([]Person, 0, len(teachers))
	for _, t := range teachers {
		out = append(out, Person{Type: TypeTeacher, ID: t.ID, Name: t.Name, Position: "Teacher", Fired: t.Fired})
	}
	if s.hollihop == nil {
		return out, nil
	}
	found, err := s.hollihop.FindEmployees(ctx, term)
	if err != nil {
		return nil, fmt.Errorf("%w (%w)", ErrUnavailable, err)
	}
	for _, e := range found {
		p := Person{Type: TypeEmployee, ID: e.ID, Name: strings.TrimSpace(e.FirstName + " " + e.LastName), Position: e.Position, Fired: e.Fired}
		for _, o := range e.Offices {
			p.Offices = append(p.Offices, o.Name)
		}
		out = append(out, p)
	}
	return out, nil
}

// StaffEntry is who a panel member is on the employees' list (spec 44), and
// their photo: their own there, or their teacher portrait.
func (s *Service) StaffEntry(ctx context.Context, p Principal) (*string, *StaffEntry, error) {
	q := admindb.New(s.pool)
	e, err := q.StaffProfile(ctx, admindb.StaffProfileParams{MemberType: p.MemberType, MemberID: p.MemberID})
	switch {
	case err == nil:
		position := e.Position
		if position == "" {
			position = e.EmployeePosition
		}
		return photoURL(e.PhotoID), &StaffEntry{Name: e.Name, Position: position, Office: e.OfficeName, Phone: e.Phone}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, nil, fmt.Errorf("staff profile: %w", err)
	case p.MemberType != TypeTeacher:
		return nil, nil, nil
	}
	photo, err := q.OwnPortrait(ctx, p.MemberID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("own portrait: %w", err)
	}
	return photoURL(photo), nil, nil
}

// photoURL is where the panel shows a photo (internal/staff serves it).
func photoURL(id string) *string {
	if id == "" {
		return nil
	}
	u := "/v1/admin/photos/" + id
	return &u
}

// Changes is the access list's history, newest first.
func (s *Service) Changes(ctx context.Context, limit int32) ([]admindb.AdminAccessChange, error) {
	return admindb.New(s.pool).ListChanges(ctx, limit)
}

// List returns the access list.
func (s *Service) List(ctx context.Context) ([]admindb.AdminAccess, error) {
	return admindb.New(s.pool).ListAccess(ctx)
}

func principal(a admindb.AdminAccess) Principal {
	return Principal{MemberType: a.MemberType, MemberID: a.MemberID, Name: a.Name, Role: Role(a.Role), OfficeIDs: a.OfficeIds}
}

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
