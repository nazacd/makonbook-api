package moderation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// The admins hear once a day how many texts wait: the number, never a text.
func TestTellWaiting(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	var told []string
	var down error
	tell := func(when string) int {
		t.Helper()
		now, err := time.Parse(time.DateTime, when)
		if err != nil {
			t.Fatal(err)
		}
		n, err := TellWaiting(ctx, pool, now, func(_ context.Context, msg string) error {
			if down == nil {
				told = append(told, msg)
			}
			return down
		}, "https://admin.example/arena")
		if (err != nil) != (down != nil && n == 0) {
			t.Errorf("%s: %v", when, err)
		}
		return n
	}
	if tell("2026-12-26 12:00:00") != 0 {
		t.Error("told of nothing")
	}
	for i, text := range []string{"SECRETNAME", "another"} {
		if err := Wait(ctx, pool, Waiting{Kind: WaitUsername, PersonKind: "student", PersonID: int32(i + 1), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if tell("2026-12-26 09:59:00") != 0 {
		t.Error("told before ten")
	}
	down = errors.New("telegram is down")
	tell("2026-12-26 10:00:00")
	down = nil
	if tell("2026-12-26 10:10:00") != 2 || tell("2026-12-26 10:20:00") != 0 || tell("2026-12-27 10:00:00") != 2 {
		t.Error("not once a day, and again when it failed")
	}
	if len(told) != 2 || !strings.HasPrefix(told[0], "2 new names") || !strings.Contains(told[0], "https://admin.example/arena") || strings.Contains(told[0], "SECRETNAME") {
		t.Errorf("told: %q", told)
	}
}
