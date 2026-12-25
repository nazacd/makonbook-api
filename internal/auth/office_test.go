package auth

import (
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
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

// Sign-ins that wait for a number to be given out (a sync has the numbers for
// seconds) don't keep the API's database connections meanwhile: a pool of 4,
// as on the server, still serves everyone else.
func TestWaitingForNumbersLeavesConnections(t *testing.T) {
	a := setupTelegram(t)
	const waiters = 4
	tickets := make([]string, waiters)
	for i := range tickets {
		tickets[i] = a.tgRoundTrip(TelegramSignIn, "", a.tgClaims(int64(7200+i), "99890300008"+strconv.Itoa(i))).Get("ticket")
	}
	holder := a.pool
	cfg := a.pool.Config().Copy()
	cfg.MaxConns = 4
	small, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(small.Close)
	a.svc.db, a.svc.q, a.svc.people = small, authdb.New(small), people.NewDirectory(small)

	login := func() time.Duration {
		began := time.Now()
		if _, err := a.svc.Login(t.Context(), "+998901000010", "0010", "web"); err != nil {
			t.Errorf("sign in: %v", err)
		}
		return time.Since(began)
	}
	login() // the pool's first connection
	alone := login()

	tx, err := holder.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := people.LockPhones(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	signedIn := make(chan error, waiters)
	for _, ticket := range tickets {
		go func() {
			_, err := a.svc.TelegramTicket(t.Context(), ticket, "phone")
			signedIn <- err
		}()
	}
	time.Sleep(300 * time.Millisecond)
	const held = 2 * time.Second
	release := time.AfterFunc(held, func() { _ = tx.Commit(t.Context()) })
	defer release.Stop()
	var slowest time.Duration
	for range 5 {
		slowest = max(slowest, login())
	}
	t.Logf("a password sign-in: %v alone, %v at most while %d others wait", alone.Round(time.Millisecond), slowest.Round(time.Millisecond), waiters)
	if slowest > held/2 {
		t.Errorf("a password sign-in took %v while %d others waited for a number", slowest, waiters)
	}
	for range waiters {
		if err := <-signedIn; err != nil {
			t.Errorf("a waiting sign-in: %v", err)
		}
	}
}
