package demo_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/demo"
	"github.com/nazacd/makonbook-api/internal/homework"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/support"
)

// demo.support helps both demo teachers, has a lesson of their own, and finds
// work on every page; the office sees nothing of it.
func TestSupport(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	// A Wednesday, noon in Tashkent: the Math class and the all-day one.
	now := time.Date(2027, 1, 6, 12, 0, 0, 0, tashkent)
	today := time.Date(2027, 1, 6, 0, 0, 0, 0, time.UTC)
	res, err := service(pool).Setup(ctx, password, now)
	if err != nil || res.SupportUsername != demo.SupportUsername {
		t.Fatalf("setup: %+v %v", res, err)
	}
	// Again, as the worker does: nothing doubles.
	if _, err := service(pool).Setup(ctx, password, now); err != nil {
		t.Fatal(err)
	}

	authSvc := auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher())
	login, err := authSvc.Login(ctx, demo.SupportUsername, password, "phone-3")
	if err != nil || login.Principal.ID != demo.SupportID || login.Principal.MustChangePassword {
		t.Fatalf("login: %+v %v", login.Principal, err)
	}
	profile, err := authSvc.Profile(ctx, login.Principal, today)
	if err != nil || len(profile.Groups) != 1 {
		t.Fatalf("their own lessons: %+v %v", profile.Groups, err)
	}

	hw := homework.NewService(pool, tashkent, slog.New(slog.DiscardHandler))
	hw.SetClock(func() time.Time { return now })
	if err := hw.Plan(ctx); err != nil {
		t.Fatal(err)
	}
	day, err := hw.Today(ctx, demo.SupportID, today)
	if err != nil || len(day.Checks) != 2 {
		t.Fatalf("today's checks (Math and the all-day class, never the individual lesson): %+v %v", day, err)
	}
	allDay := false
	for _, c := range day.Checks {
		allDay = allDay || c.Group.ID == -3 && c.CanMarkNow
	}
	if !allDay {
		t.Errorf("the all-day class can't be marked now: %+v", day)
	}
	var finished, marks int
	if err := pool.QueryRow(ctx, `SELECT count(DISTINCT c.id), count(m.*) FROM homework_checks c JOIN homework_marks m ON m.check_id = c.id
		WHERE c.status = 'finished' AND c.day < $1`, today).Scan(&finished, &marks); err != nil || finished != 12 || marks != 12*7 {
		t.Errorf("two weeks of finished checks: %d with %d marks, %v", finished, marks, err)
	}

	sup := support.NewService(pool, tashkent, slog.New(slog.DiscardHandler))
	sup.SetClock(func() time.Time { return now })
	desk, err := sup.Planner(ctx, demo.SupportID)
	if err != nil {
		t.Fatal(err)
	}
	if len(desk.Waiting) != 1 || len(desk.Waiting[0].Requests) != 2 || len(desk.Sessions) != 2 || len(desk.History) != 1 {
		t.Errorf("their planner: %+v waiting, %d planned, %d held", desk.Waiting, len(desk.Sessions), len(desk.History))
	}

	// The office's lists.
	everywhere := scope.Offices{All: true}
	if list, err := sup.Teachers(ctx, everywhere); err != nil || len(list) != 0 {
		t.Errorf("the panel lists the demo's support teacher: %+v %v", list, err)
	}
	if list, err := hw.AdminChecks(ctx, everywhere, today, nil); err != nil || len(list) != 0 {
		t.Errorf("the panel lists the demo's checks: %+v %v", list, err)
	}
	if n, err := hw.ScanClashes(ctx); err != nil || n != 0 {
		t.Errorf("clashes: %d %v", n, err)
	}

	if err := service(pool).Remove(ctx); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"teachers", "support_teachers", "support_sessions", "support_requests", "support_attachments", "homework_checks"} {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s left after remove: %d %v", table, n, err)
		}
	}
}
