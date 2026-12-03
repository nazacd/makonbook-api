package activity

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestActivity(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	loc, _ := time.LoadLocation("Asia/Tashkent")
	r := NewRecorder(pool, loc)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, loc)
	r.now = func() time.Time { return now }
	rows := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM activity_days`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A person counts once a day, however many requests; a student and a teacher with the same id are two people.
	for range 3 {
		r.Seen(ctx, Student, 11)
	}
	r.Seen(ctx, Teacher, 11)
	r.Seen(ctx, Parent, 12)
	if rows() != 3 {
		t.Fatalf("rows after the first day: %d", rows())
	}
	// Another process may have written it already: still one row.
	other := NewRecorder(pool, loc)
	other.now = r.now
	other.Seen(ctx, Student, 11)
	if rows() != 3 {
		t.Fatalf("written twice: %d", rows())
	}

	// 23:30 in Tashkent is still that day; half an hour later it is the next.
	now = time.Date(2026, 12, 10, 23, 30, 0, 0, loc)
	r.Seen(ctx, Student, 11)
	now = time.Date(2026, 12, 11, 0, 5, 0, 0, loc)
	r.Seen(ctx, Student, 11)
	r.Seen(ctx, Student, 13)
	if rows() != 5 {
		t.Fatalf("rows after midnight: %d", rows())
	}
	// Someone from last month, and someone 20 days ago.
	if _, err := pool.Exec(ctx, `INSERT INTO activity_days (person_kind, person_id, day) VALUES ('student', 20, '2026-11-05'), ('student', 11, '2026-11-06'), ('teacher', 30, '2026-11-21')`); err != nil {
		t.Fatal(err)
	}

	rep, err := r.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Today: students 11 and 13. Fifteen days: those, the teacher and the parent. Thirty: also teacher 30.
	if rep.Today != 2 || rep.Last15 != 4 || rep.Last30 != 5 || rep.PreviousMonth != "2026-11" || rep.PreviousCount != 3 {
		t.Fatalf("figures: %+v", rep)
	}
	if len(rep.Days) != 30 || rep.Days[0].Date != "2026-12-11" || rep.Days[0].Students != 2 || rep.Days[0].Total != 2 ||
		rep.Days[1].Students != 1 || rep.Days[1].Teachers != 1 || rep.Days[1].Parents != 1 || rep.Days[1].Total != 3 || rep.Days[2].Total != 0 || rep.Days[20].Teachers != 1 {
		t.Fatalf("days: %+v", rep.Days[:3])
	}
	// Nil is fine where nothing is counted.
	var none *Recorder
	none.Seen(ctx, Student, 1)
}
