package support

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Switching an account made here off or on waits for a save on the teacher's
// row, holding nothing the save needs next: it locks that row for its change
// first, not lightly and then again after the support record.
func TestSwitchLocksTheAccountFirst(t *testing.T) {
	svc, pool, _ := setup(t)
	ctx := t.Context()
	const account = -1000001
	if _, err := pool.Exec(ctx, `INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired, source) VALUES (-1000001, 'Aziza', 'Test', '+998901112233', '+998901112233', false, 'office');
		INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (-1000001, 1, 'Admin')`); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name string
		run  func() error
	}{
		{"off", func() error {
			_, err := svc.SwitchOff(ctx, scope.Offices{All: true}, "Admin", account, true, "")
			return err
		}},
		{"on", func() error {
			_, err := svc.SwitchOn(ctx, scope.Offices{All: true}, "Admin", account)
			return err
		}},
	} {
		save, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := people.HoldTeacher(ctx, save, account); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { done <- step.run() }()
		time.Sleep(300 * time.Millisecond) // it waits for the save now
		if _, err := save.Exec(ctx, `SELECT 1 FROM support_teachers WHERE teacher_id = -1000001 FOR UPDATE NOWAIT`); err != nil {
			t.Errorf("switching %s holds the support record while it waits for the teacher's: %v", step.name, err)
			_ = save.Rollback(ctx)
		} else if err := save.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Errorf("switch %s: %v", step.name, err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM teachers WHERE id = -1000001 AND deactivated_at IS NULL`); n != 1 {
		t.Error("off and on again, and not on")
	}
}
