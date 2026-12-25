package auth

import (
	"context"
	"fmt"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// MoveStudent moves a student's login data from one id to another, inside
// the sync's transaction: a self-registered student who enrols becomes the
// HolliHop student (people.Link), signed in as before with the same
// password, username, Google, Apple and Telegram accounts (spec 21).
func MoveStudent(ctx context.Context, tx authdb.DBTX, from, to int32) error {
	q := authdb.New(tx)
	p := authdb.MoveStudentCredentialsParams{FromID: from, ToID: to}
	if err := q.MoveStudentCredentials(ctx, p); err != nil {
		return fmt.Errorf("move credentials of %d: %w", from, err)
	}
	if err := q.MoveStudentSessions(ctx, authdb.MoveStudentSessionsParams(p)); err != nil {
		return fmt.Errorf("move sessions of %d: %w", from, err)
	}
	if err := q.MoveStudentGoogle(ctx, authdb.MoveStudentGoogleParams(p)); err != nil {
		return fmt.Errorf("move the Google link of %d: %w", from, err)
	}
	if err := q.MoveStudentApple(ctx, authdb.MoveStudentAppleParams(p)); err != nil {
		return fmt.Errorf("move the Apple link of %d: %w", from, err)
	}
	if err := q.MoveStudentTelegram(ctx, authdb.MoveStudentTelegramParams(p)); err != nil {
		return fmt.Errorf("move the Telegram link of %d: %w", from, err)
	}
	if err := permissions.Move(ctx, tx, people.KindStudent, from, people.KindStudent, to); err != nil {
		return err
	}
	return moderation.MoveWaiting(ctx, tx, people.KindStudent, from, people.KindStudent, to)
}

// EndSessions signs a person out everywhere, inside the caller's transaction
// (a support teacher's account switched off, or its number changed: spec
// 36.6). Their password and linked accounts stay.
func EndSessions(ctx context.Context, db authdb.DBTX, kind string, id int32) error {
	if _, err := authdb.New(db).RevokeAllSessions(ctx, authdb.RevokeAllSessionsParams{PersonKind: kind, PersonID: id}); err != nil {
		return fmt.Errorf("end the sessions: %w", err)
	}
	return nil
}

// HasOwnPassword says whether a person has set a password of their own in
// this active period; until then they sign in with the last 4 digits of
// their number.
func (s *Service) HasOwnPassword(ctx context.Context, kind string, id int32) (bool, error) {
	p, err := s.people.Get(ctx, kind, id)
	if err != nil {
		return false, err
	}
	c, err := s.credential(ctx, p)
	if err != nil {
		return false, err
	}
	_, has := ownPassword(c.PasswordHash, c.PasswordChangedAt, p)
	return has, nil
}
