package parents

import (
	"errors"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// The office's switch (spec 12.2): for some hours only phones and networks
// used before sign in; it goes off by itself.
func TestKnownOnly(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	now := time.Now()
	svc := NewService(pool, nil, nil, nil, "")
	svc.now = func() time.Time { return now }
	const old, fresh, childs, today = "11111111-aaaa-4aaa-8aaa-111111111111", "22222222-aaaa-4aaa-8aaa-222222222222", "33333333-aaaa-4aaa-8aaa-333333333333", "44444444-aaaa-4aaa-8aaa-444444444444"
	if _, err := pool.Exec(ctx, `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (1, 1, 'A', 'B', '', '{}');
INSERT INTO parent_sessions (token_hash, student_client_id, device_id, created_at, expires_at) VALUES
  ('a', 1, '`+old+`', now() - interval '3 days', now()), ('b', 1, '`+today+`', now() - interval '2 hours', now()), ('c', 1, 'web', now() - interval '3 days', now());
INSERT INTO auth_sessions (token_hash, person_kind, person_id, device_id, created_at, expires_at) VALUES ('d', 'student', 1, '`+childs+`', now() - interval '3 days', now())`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(-48 * time.Hour)
	if err := svc.SawNetwork(ctx, "a parent's, two days ago", false); err != nil {
		t.Fatal(err)
	}
	now = now.Add(47 * time.Hour)
	for n, trusted := range map[string]bool{"a parent's, two days ago": false, "found one an hour ago": false, "school": true} {
		if err := svc.SawNetwork(ctx, n, trusted); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Hour)
	paused := func(network, device string, wrong ...int) bool {
		t.Helper()
		until, err := svc.Paused(ctx, network, device, append(wrong, 0)[0])
		if err != nil {
			t.Fatal(err)
		}
		return until != nil
	}
	if paused("new", fresh) {
		t.Error("off, and somebody is refused")
	}
	var bad *InvalidError
	if _, err := svc.SetKnownOnly(ctx, "Manager", 25); !errors.As(err, &bad) {
		t.Errorf("for more than a day: %v", err)
	}
	set, err := svc.SetKnownOnly(ctx, "Manager", 3)
	if err != nil || set.KnownOnlyUntil == nil || !set.KnownOnlyUntil.Equal(now.Add(3*time.Hour).Truncate(time.Microsecond)) || set.KnownOnlyBy != "Manager" {
		t.Fatalf("on: %+v %v", set, err)
	}
	for name, c := range map[string]struct {
		network, device string
		wrong           int
		refused         bool
	}{
		"a new phone on a new network":        {"new", fresh, 0, true},
		"a phone used before":                 {"new", old, 0, false},
		"the child's own phone":               {"new", childs, 0, false},
		"a parent signed in from it before":   {"a parent's, two days ago", fresh, 9, false},
		"the school's, since today":           {"school", fresh, 9, false},
		"a parent signed in from it today":    {"found one an hour ago", fresh, 2, false},
		"somebody found a code from it today": {"found one an hour ago", fresh, 3, true},
		"a phone that did":                    {"new", today, 0, true},
		"an id everybody can have":            {"new", "web", 0, true},
	} {
		if got := paused(c.network, c.device, c.wrong); got != c.refused {
			t.Errorf("%s: refused %v", name, got)
		}
	}
	// It is off by itself; or at once.
	now = now.Add(3 * time.Hour)
	if set, err := svc.Settings(ctx); paused("new", fresh) || err != nil || set.KnownOnlyUntil != nil {
		t.Errorf("three hours later: %+v %v", set, err)
	}
	if _, err := svc.SetKnownOnly(ctx, "Manager", 24); err != nil || !paused("new", fresh) {
		t.Errorf("on again: %v", err)
	}
	if set, err := svc.SetKnownOnly(ctx, "Manager", 0); err != nil || set.KnownOnlyUntil != nil || paused("new", fresh) {
		t.Errorf("off: %+v %v", set, err)
	}
	// Networks nobody uses are forgotten.
	now = now.Add(networkLife + time.Hour)
	if err := svc.SawNetwork(ctx, "another", false); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM parent_networks`).Scan(&n); err != nil || n != 1 {
		t.Errorf("kept: %d %v", n, err)
	}
}
