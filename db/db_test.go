package db

import (
	"io/fs"
	"strings"
	"testing"
)

// Two migrations with the same number stop every deploy: goose refuses to
// start. They come from two branches that each took the next number, which
// merge without a conflict because the file names differ.
func TestMigrationNumbersAreUnique(t *testing.T) {
	files, err := fs.Glob(Migrations(), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations: %v", err)
	}
	seen := map[string]string{}
	for _, f := range files {
		number, _, ok := strings.Cut(f, "_")
		if !ok {
			t.Errorf("%s: a migration is named NNNNN_what.sql", f)
			continue
		}
		if other, dup := seen[number]; dup {
			t.Errorf("%s and %s have the same number: give the newer one the next free number", other, f)
		}
		seen[number] = f
	}
}
