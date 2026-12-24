package migrate_test

import (
	"context"
	"io"
	"io/fs"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/nazacd/makonbook-api/db"
	"github.com/nazacd/makonbook-api/internal/platform/migrate"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// Every migration must apply cleanly, roll back cleanly, and apply again —
// otherwise `migrate down` is useless in an incident.
func TestMigrationsAreReversible(t *testing.T) {
	pool := testdb.NewEmpty(t)
	ctx := t.Context()

	files, err := fs.Glob(db.Migrations(), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found: %v", err)
	}

	if err := migrate.Up(ctx, pool, io.Discard); err != nil {
		t.Fatalf("first up: %v", err)
	}
	if pending, err := migrate.HasPending(ctx, pool); err != nil || pending {
		t.Fatalf("HasPending after up = %v, %v; want false, nil", pending, err)
	}

	for range files {
		if err := migrate.Down(ctx, pool, io.Discard); err != nil {
			t.Fatalf("down: %v", err)
		}
	}

	if err := migrate.Up(ctx, pool, io.Discard); err != nil {
		t.Fatalf("second up: %v", err)
	}
}

// 00085 on (the homework check) while a sync's transaction writes students:
// nobody who reads the courses' attempts waits behind the migration, which
// gives up after its lock_timeout and can be run again (review L2).
func TestHomeworkMigrationsDoNotBlock(t *testing.T) {
	pool := testdb.NewEmpty(t)
	ctx := t.Context()
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, db.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 84); err != nil {
		t.Fatal(err)
	}
	busy, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Rollback(ctx) }()
	if _, err := busy.Exec(ctx, `UPDATE students SET updated_at = now(); LOCK TABLE students IN ROW EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- migrate.Up(ctx, pool, io.Discard) }()
	var migrated error
	slowest, started := time.Duration(0), time.Now()
	for waiting := true; waiting; {
		select {
		case migrated = <-done:
			waiting = false
		default:
			at := time.Now()
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			var n int
			err := pool.QueryRow(rctx, `SELECT count(*) FROM foundation_attempts`).Scan(&n)
			cancel()
			if err != nil {
				_ = busy.Rollback(ctx)
				<-done
				t.Fatalf("a read of the attempts waited for the migration: %v", err)
			}
			slowest = max(slowest, time.Since(at))
			time.Sleep(20 * time.Millisecond)
		}
		if time.Since(started) > 30*time.Second {
			t.Fatal("the migration doesn't give up")
		}
	}
	if migrated == nil {
		t.Fatal("the migration didn't need the students' lock")
	}
	if slowest > time.Second {
		t.Errorf("a read waited %s", slowest)
	}
	if err := busy.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(ctx, pool, io.Discard); err != nil {
		t.Errorf("run again: %v", err)
	}
}
