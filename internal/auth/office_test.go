package auth

import (
	"net/http"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/people"
)

// Someone proves a number at the moment the office makes a support teacher's
// account with it (spec 36.6): numbers are given out one at a time, so the
// second sees the first, and nobody ends with a number two people have.
func TestNumbersAreGivenOutOneAtATime(t *testing.T) {
	a := setupTelegram(t)
	token, _ := a.emailSignup("numbers@example.com", "Web")
	for _, c := range []struct {
		what, phone string
		prove       func(phone string) response
	}{
		{"by SMS", "+998903000071", func(phone string) response { return a.addPhone(token, phone) }},
		{"with Telegram", "+998903000072", func(phone string) response { return a.tgSignIn(a.tgClaims(7100, phone[1:])) }},
	} {
		tx, err := a.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := people.LockPhones(t.Context(), tx); err != nil {
			t.Fatal(err)
		}
		id, err := people.CreateOfficeTeacher(t.Context(), tx, "Aziza", "Test", c.phone)
		if err != nil {
			t.Fatal(err)
		}
		proved := make(chan response, 1)
		go func() { proved <- c.prove(c.phone) }()
		select {
		case r := <-proved:
			t.Errorf("%s: didn't wait: %d %v", c.what, r.status, r.body)
			_ = tx.Rollback(t.Context())
			continue
		case <-time.After(700 * time.Millisecond):
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
		r := <-proved
		u, _ := r.body["user"].(map[string]any)
		if r.status != http.StatusOK || u["id"] != float64(id) || u["kind"] != "teacher" {
			t.Errorf("%s: %d %v, want the support teacher", c.what, r.status, r.body)
		}
		if p, err := people.NewDirectory(a.pool).ByLoginPhone(t.Context(), c.phone); err != nil || p.ID != id {
			t.Errorf("%s: the number is %+v's: %v", c.what, p, err)
		}
	}
}
