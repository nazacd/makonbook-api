package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// ErrSchoolAccount: the account is SAT MAKON's (a student or teacher from
// HolliHop), not one the person made; only the office removes those.
var ErrSchoolAccount = errors.New("this account belongs to SAT MAKON's records; ask the office to remove it")

// DeleteAccount removes a registered (self-made) account for good (spec
// 21.8), at its owner's request: the ways in (password, email, Google,
// Apple and Telegram links, the photo, every session) and everything the
// student did (attempts, reviews, games, decks, goals, roadmaps, XP…), the
// same removal as folding a web account into a teacher (MergeSelfStudent).
// appleCode is a new code of Sign in with Apple, if the app asked for one, to
// revoke the sign-in with (leaveApple). There is no way back. An enrolled student or a teacher is ErrSchoolAccount:
// they exist in HolliHop and would come back with the next sync.
func (s *Service) DeleteAccount(ctx context.Context, pr Principal, appleCode string) error {
	if pr.Kind != people.KindStudent {
		return ErrSchoolAccount
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	u, err := people.NewDirectory(tx).Get(ctx, pr.Kind, pr.ID)
	if errors.Is(err, people.ErrNotFound) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	if !u.Registered {
		return ErrSchoolAccount
	}
	q := authdb.New(tx)
	who := authdb.GetCredentialParams{PersonKind: u.Kind, PersonID: u.ID}
	c, err := q.GetCredential(ctx, who)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("delete account: credential: %w", err)
	}
	if c.PhotoID.Valid {
		if err := q.DeletePhoto(ctx, c.PhotoID.String); err != nil {
			return fmt.Errorf("delete account: photo: %w", err)
		}
	}
	if err := q.DeletePersonGoogle(ctx, authdb.DeletePersonGoogleParams(who)); err != nil {
		return fmt.Errorf("delete account: google: %w", err)
	}
	if err := s.leaveApple(ctx, q, u.Kind, u.ID, appleCode); err != nil {
		return fmt.Errorf("delete account: revoke apple: %w", err)
	}
	if err := permissions.Delete(ctx, tx, u.Kind, u.ID); err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	if err := moderation.DropPersonWaiting(ctx, tx, u.Kind, u.ID); err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	if err := q.DeletePersonApple(ctx, authdb.DeletePersonAppleParams(who)); err != nil {
		return fmt.Errorf("delete account: apple: %w", err)
	}
	if err := q.DeletePersonTelegram(ctx, authdb.DeletePersonTelegramParams(who)); err != nil {
		return fmt.Errorf("delete account: telegram: %w", err)
	}
	if _, err := q.RevokeAllSessions(ctx, authdb.RevokeAllSessionsParams(who)); err != nil {
		return fmt.Errorf("delete account: sessions: %w", err)
	}
	if err := q.DeleteCredential(ctx, authdb.DeleteCredentialParams(who)); err != nil {
		return fmt.Errorf("delete account: credential: %w", err)
	}
	if err := people.MergeSelfStudent(ctx, tx, u.ID, 0); err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	return tx.Commit(ctx)
}
