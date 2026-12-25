package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type fakeTx struct{ pgx.Tx }

func (fakeTx) Commit(context.Context) error   { return nil }
func (fakeTx) Rollback(context.Context) error { return nil }

type fakeDB struct{ begun int }

func (d *fakeDB) Begin(context.Context) (pgx.Tx, error) { d.begun++; return fakeTx{}, nil }

func TestInTxTriesOnceMore(t *testing.T) {
	deadlock, other := &pgconn.PgError{Code: "40P01"}, errors.New("no")
	for _, c := range []struct {
		what  string
		fails []error
		want  error
		runs  int
	}{
		{"fine", nil, nil, 1},
		{"a deadlock, then fine", []error{deadlock}, nil, 2},
		{"twice", []error{deadlock, deadlock}, ErrBusy, 2},
		{"an error of its own", []error{other}, other, 1},
		{"a deadlock, then an error of its own", []error{deadlock, other}, other, 2},
	} {
		db, runs := &fakeDB{}, 0
		err := InTx(t.Context(), db, func(pgx.Tx) error {
			runs++
			if runs <= len(c.fails) {
				return c.fails[runs-1]
			}
			return nil
		})
		if !errors.Is(err, c.want) || (c.want == nil && err != nil) || runs != c.runs || db.begun != c.runs {
			t.Errorf("%s: %v after %d runs, want %v after %d", c.what, err, runs, c.want, c.runs)
		}
	}
}
