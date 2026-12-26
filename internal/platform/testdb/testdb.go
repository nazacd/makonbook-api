// Package testdb gives integration tests their own freshly migrated database.
//
// Tests that need Postgres call New; they are skipped unless
// TEST_DATABASE_URL points at a server where that role may CREATE DATABASE.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/migrate"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
)

// template is a migrated database the package's tests copy (Main): a copy
// takes a tenth of the time of all the migrations.
var template struct {
	wanted bool
	once   sync.Once
	name   string
	err    error
}

// Main runs a package's tests with one migrated database, made when the first
// test needs it and copied for each New. For a package with many database
// tests: func TestMain(m *testing.M) { os.Exit(testdb.Main(m)) }.
func Main(m *testing.M) int {
	template.wanted = true
	defer func() {
		if template.name != "" {
			_ = onServer(context.Background(), "DROP DATABASE IF EXISTS "+template.name+" WITH (FORCE)")
		}
	}()
	return m.Run()
}

func onServer(ctx context.Context, sql string) error {
	admin, err := pgx.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		return err
	}
	defer func() { _ = admin.Close(ctx) }()
	_, err = admin.Exec(ctx, sql)
	return err
}

// makeTemplate migrates the database that is copied. Nobody may be connected
// to it afterwards, or it can't be.
func makeTemplate() (name string, err error) {
	ctx := context.Background() // not the first test's: the others use it too
	name = randomName()
	if err := onServer(ctx, "CREATE DATABASE "+name); err != nil {
		return "", err
	}
	dsn, err := addressOf(name)
	if err != nil {
		return name, err
	}
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		return name, err
	}
	defer pool.Close()
	return name, migrate.Up(ctx, pool, io.Discard)
}

// New creates a database with all migrations applied and returns a pool
// connected to it. The database is dropped when the test ends.
func New(t *testing.T) *pgxpool.Pool {
	if template.wanted && os.Getenv("TEST_DATABASE_URL") != "" {
		template.once.Do(func() { template.name, template.err = makeTemplate() })
		if template.err != nil {
			t.Fatalf("migrate the database that is copied: %v", template.err)
		}
		return create(t, " TEMPLATE "+template.name)
	}
	pool := NewEmpty(t)
	if err := migrate.Up(t.Context(), pool, io.Discard); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}
	return pool
}

// NewEmpty is like New but applies no migrations.
func NewEmpty(t *testing.T) *pgxpool.Pool { return create(t, "") }

func randomName() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "test_" + hex.EncodeToString(b)
}

// addressOf is the test server's URL with another database.
func addressOf(name string) (string, error) {
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		return "", err
	}
	if u.Scheme == "" {
		return "", errors.New("TEST_DATABASE_URL must be a postgres:// URL")
	}
	u.Path = "/" + name
	return u.String(), nil
}

func create(t *testing.T, like string) *pgxpool.Pool {
	t.Helper()
	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database test")
	}

	ctx := t.Context()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect to TEST_DATABASE_URL: %v", err)
	}

	name := randomName()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name+like); err != nil {
		t.Fatalf("create test database: %v", err)
	}

	dsn, err := addressOf(name)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := postgres.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		ctx := context.Background()
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		_ = admin.Close(ctx)
	})
	return pool
}
