package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Beginner starts a transaction: a pool, or a transaction (a savepoint).
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// ErrBusy: others hold what this needs; the same request works in a moment
// (503 unavailable, with Retry-After).
var ErrBusy = errors.New("this is being changed by someone else at the moment: try again")

// Transient reports whether a transaction failed only because of another at
// the same moment, so that running it again is right: a deadlock, a
// serialization failure, a lock not given in time.
func Transient(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && (pg.Code == "40P01" || pg.Code == "40001" || pg.Code == "55P03")
}

// InTx runs fn in a transaction, and once more when it lost to another
// (Transient); a second loss is ErrBusy. fn may run twice, so it sets what it
// gives back rather than adding to it.
func InTx(ctx context.Context, db Beginner, fn func(tx pgx.Tx) error) error {
	var err error
	for range 2 {
		if err = pgx.BeginFunc(ctx, db, fn); !Transient(err) {
			return err
		}
	}
	return fmt.Errorf("%w (%v)", ErrBusy, err) //nolint:errorlint // the cause is for the log
}
