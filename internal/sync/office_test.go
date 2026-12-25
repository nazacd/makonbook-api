package sync

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// officeAccount makes Aziza's account as the panel does (spec
// 36.6), with a password of their own, and signs them in.
func officeAccount(t *testing.T, pool *pgxpool.Pool, svc *auth.Service, last string) (int32, string) {
	t.Helper()
	const phone = "+998935550010"
	ctx := t.Context()
	var id int32
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) (err error) {
		if err = people.LockPhones(ctx, tx); err != nil {
			return err
		}
		if id, err = people.CreateOfficeTeacher(ctx, tx, "Aziza", last, phone); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES ($1, 3, 'Admin')`, id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.Login(ctx, phone, phone[len(phone)-4:], "phone") // the first password: the last 4 digits
	if err != nil || !res.Principal.MustChangePassword || !res.Principal.Office {
		t.Fatalf("first sign-in: %+v %v", res.Principal, err)
	}
	if err := svc.ChangePassword(ctx, res.Principal, "", "a strong one"); err != nil {
		t.Fatal(err)
	}
	return id, res.Token
}

func run(t *testing.T, r *Runner) people.Result {
	t.Helper()
	rep, err := r.Run(t.Context(), ModeFull, Options{})
	if err != nil {
		t.Fatal(err)
	}
	return rep.People
}

// card gives HolliHop a teacher with a lesson.
func card(src *fakeSource, id int32, first, last, mobile string) *hollihop.Teacher {
	src.teachers = append(src.teachers, hollihop.Teacher{ID: id, FirstName: first, LastName: last, Mobile: mobile})
	it := &src.units[0].ScheduleItems[0]
	it.TeacherIDs = append(it.TeacherIDs, id)
	return &src.teachers[len(src.teachers)-1]
}

func office(t *testing.T) (*pgxpool.Pool, *fakeSource, *Runner, *auth.Service) {
	t.Helper()
	pool := testdb.New(t)
	src := newFixture(3)
	r := newRunner(pool, src, &fakeNotifier{})
	run(t, r)
	return pool, src, r, auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher())
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

const reason = `SELECT coalesce((SELECT reason FROM support_joins WHERE resolved_at IS NULL), 'none')`

func text(t *testing.T, pool *pgxpool.Pool, sql string) string {
	t.Helper()
	var s string
	if err := pool.QueryRow(t.Context(), sql).Scan(&s); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func TestSyncLeavesOfficeAccountsAlone(t *testing.T) {
	pool, _, r, svc := office(t)
	id, token := officeAccount(t, pool, svc, "Test")
	if id != -1000001 {
		t.Errorf("first account = %d", id)
	}
	for range 2 {
		res := run(t, r)
		if res.ActiveTeachersBefore != 1 || res.ActiveTeachers != 1 || len(res.JoinedTeachers)+len(res.DeactivatedTeachers)+res.Issues[people.IssueSupportAccount] != 0 {
			t.Errorf("people = %+v", res)
		}
	}
	if p, err := svc.Authenticate(t.Context(), token); err != nil || p.ID != id || p.MustChangePassword {
		t.Errorf("session after two runs: %+v %v", p, err)
	}
}

func TestNewCardTakesTheOfficeAccount(t *testing.T) {
	pool, src, r, svc := office(t)
	id, token := officeAccount(t, pool, svc, "To'rayeva")
	card(src, 77, "Азиза", "ТЎРАЕВА", "93 555 00 10")
	res := run(t, r)
	if len(res.JoinedTeachers) != 1 || res.JoinedTeachers[0].AccountID != id || res.JoinedTeachers[0].TeacherID != 77 {
		t.Fatalf("joined = %+v, failed = %+v", res.JoinedTeachers, res.JoinsFailed)
	}
	p, err := svc.Authenticate(t.Context(), token)
	if err != nil || p.ID != 77 || p.MustChangePassword || p.Office {
		t.Errorf("the session after joining: %+v %v", p, err)
	}
	if res, err := svc.Login(t.Context(), "+998935550010", "a strong one", "web"); err != nil || res.Principal.ID != 77 {
		t.Errorf("signing in after joining: %+v %v", res.Principal, err)
	}
	if by := text(t, pool, `SELECT by_name FROM support_log WHERE teacher_id = 77 AND action = 'joined'`); by != people.SyncName {
		t.Errorf("by %q", by)
	}
	// The card's last lesson ends: they are a support teacher still, also
	// while students don't find them.
	src.units[0].ScheduleItems[0].TeacherIDs = []int32{10}
	run(t, r)
	if _, err := svc.Authenticate(t.Context(), token); err != nil {
		t.Errorf("a joined support teacher without lessons: %v", err)
	}
	exec(t, pool, `UPDATE support_teachers SET active = false WHERE teacher_id = 77`)
	run(t, r)
	if _, err := svc.Authenticate(t.Context(), token); err != nil {
		t.Errorf("hidden from students: %v", err)
	}
	// An earlier image's sync lets them go (a rollback): the next run of this
	// one brings them back.
	exec(t, pool, `UPDATE teachers SET deactivated_at = now(), login_phone = NULL WHERE id = 77`)
	run(t, r)
	if res, err := svc.Login(t.Context(), "+998935550010", "0010", "web"); err != nil || res.Principal.ID != 77 {
		t.Errorf("after a rollback: %+v %v", res.Principal, err)
	} else {
		token = res.Token
	}
	// Switched off, and no lessons: gone like any teacher without them.
	exec(t, pool, `UPDATE support_teachers SET active = false, ended_at = now() WHERE teacher_id = 77`)
	run(t, r)
	if _, err := svc.Authenticate(t.Context(), token); err == nil {
		t.Error("switched off without lessons, and still signed in")
	}
	exec(t, pool, `UPDATE support_teachers SET active = true, ended_at = NULL WHERE teacher_id = 77`)
	run(t, r)
	// Fired in HolliHop: gone.
	src.teachers[1].Fired = true
	run(t, r)
	if n := count(t, pool, `SELECT count(*) FROM teachers WHERE id = 77 AND deactivated_at IS NOT NULL`); n != 1 {
		t.Error("fired, and still active")
	}
}

// A card stored long ago whose number is corrected later, and one with a
// password of its own.
func TestStoredCardTakesTheOfficeAccount(t *testing.T) {
	pool, src, r, svc := office(t)
	c := card(src, 77, "Aziza", "Test", "+998935550099")
	run(t, r)
	old, err := svc.Login(t.Context(), "+998935550099", "0099", "phone")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ChangePassword(t.Context(), old.Principal, "", "the card's own"); err != nil {
		t.Fatal(err)
	}
	_, token := officeAccount(t, pool, svc, "Test")
	c.Mobile = "+998935550010"
	res := run(t, r)
	if len(res.JoinedTeachers) != 1 || strings.Join(res.JoinedTeachers[0].Dropped, " ") != "password" {
		t.Fatalf("joined = %+v, failed = %+v", res.JoinedTeachers, res.JoinsFailed)
	}
	for _, tk := range []string{token, old.Token} {
		if p, err := svc.Authenticate(t.Context(), tk); err != nil || p.ID != 77 {
			t.Errorf("session: %+v %v", p, err)
		}
	}
	if _, err := svc.Login(t.Context(), "+998935550010", "a strong one", "web"); err != nil {
		t.Errorf("the account's password: %v", err)
	}
}

func TestSameNumberOtherPeople(t *testing.T) {
	pool, src, r, svc := office(t)
	id, token := officeAccount(t, pool, svc, "Test")
	works := func(when string) {
		t.Helper()
		if p, err := svc.Authenticate(t.Context(), token); err != nil || p.ID != id {
			t.Errorf("%s: the account's session: %+v %v", when, p, err)
		}
		if res, err := svc.Login(t.Context(), "+998935550010", "a strong one", "web"); err != nil || res.Principal.ID != id {
			t.Errorf("%s: signing in: %+v %v", when, res.Principal, err)
		}
	}

	// A teacher with another name.
	c := card(src, 77, "Botir", "Test", "+998935550010")
	res := run(t, r)
	if len(res.JoinedTeachers) != 0 || res.Issues[people.IssueSupportAccount] != 1 || text(t, pool, reason) != people.JoinOtherName {
		t.Fatalf("another name: %+v, %s", res, text(t, pool, reason))
	}
	works("another name")
	if n := count(t, pool, `SELECT count(*) FROM teachers WHERE id = 77 AND login_phone IS NULL`); n != 1 {
		t.Error("the card got the account's number")
	}

	// The issue on HolliHop's side, which other branches read, names nobody.
	detail := text(t, pool, `SELECT detail FROM data_quality_issues WHERE kind = 'support_account_conflict' AND resolved_at IS NULL`)
	if strings.Contains(detail, "Aziza") || strings.Contains(detail, "1000001") || !strings.Contains(detail, "manager") || !strings.Contains(detail, "NOVZA") {
		t.Errorf("the issue says %q", detail)
	}

	// Someone left them apart: not even the same name joins them.
	if _, err := pool.Exec(t.Context(), `UPDATE support_joins SET left_at = now(), left_by = 'Admin'`); err != nil {
		t.Fatal(err)
	}
	c.FirstName = "Aziza"
	if res := run(t, r); len(res.JoinedTeachers) != 0 || text(t, pool, reason) != people.JoinOtherName {
		t.Errorf("left apart: %+v", res)
	}
	works("left apart")

	// The number is corrected in HolliHop: settled, the card signs in.
	c.Mobile = "+998935550077"
	if res := run(t, r); res.Issues[people.IssueSupportAccount] != 0 || text(t, pool, reason) != "none" {
		t.Errorf("corrected: %+v", res)
	}
	if n := count(t, pool, `SELECT count(*) FROM teachers WHERE id = 77 AND login_phone = '+998935550077'`); n != 1 {
		t.Error("the card has no number after the correction")
	}

	// A student's number.
	src.students[0].Mobile = "+998935550010"
	if res := run(t, r); res.Issues[people.IssueSupportAccount] != 1 || text(t, pool, reason) != people.JoinStudent {
		t.Errorf("a student: %+v, %s", res, text(t, pool, reason))
	}
	works("a student's")

	// Several people's in HolliHop, one of them with the same name: nobody
	// can say.
	card(src, 78, "Aziza", "Test", "+998935550010")
	res = run(t, r)
	if len(res.JoinedTeachers) != 0 || count(t, pool, `SELECT count(*) FROM support_joins WHERE resolved_at IS NULL AND reason = 'shared'`) != 2 {
		t.Errorf("shared: %+v", res)
	}
	works("shared")
}

// A pair that can't be joined doesn't stop the run: nothing of it is
// changed, and it waits in the panel.
func TestFailedJoinIsReported(t *testing.T) {
	pool, src, r, svc := office(t)
	id, token := officeAccount(t, pool, svc, "Test")
	if _, err := pool.Exec(t.Context(), `INSERT INTO sat_results (id, kind, source, validity, paper_name, test_date, total, reading_writing, math, match_outcome, status)
			VALUES (1, 'pdf', 'import', 'original', 'X', '2026-10-03', 1200, 600, 600, 'matched', 'counted');
		INSERT INTO sat_credits (result_id, subject) VALUES (1, 'math');
		INSERT INTO sat_credit_shares (result_id, subject, teacher_id, points) VALUES (1, 'math', -1000001, 1), (1, 'math', 77, 1)`); err != nil {
		t.Fatal(err)
	}
	card(src, 77, "Aziza", "Test", "+998935550010")
	src.students[1].FirstName = "Changed"
	res := run(t, r)
	if len(res.JoinedTeachers) != 0 || len(res.JoinsFailed) != 1 || text(t, pool, reason) != people.JoinFailed {
		t.Fatalf("people = %+v, %s", res, text(t, pool, reason))
	}
	if strings.Contains(res.JoinsFailed[0].Error, "93555") {
		t.Errorf("a number in the log: %s", res.JoinsFailed[0].Error)
	}
	if p, err := svc.Authenticate(t.Context(), token); err != nil || p.ID != id {
		t.Errorf("the account after a failed join: %+v %v", p, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM students WHERE first_name = 'Changed'`); n != 1 {
		t.Error("the run stopped")
	}
}

// A switched-off account holds no number; its history comes back with the
// person, its password doesn't.
func TestSwitchedOffAccountComesBackAsACard(t *testing.T) {
	pool, src, r, svc := office(t)
	id, token := officeAccount(t, pool, svc, "Test")
	if err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		if err := auth.EndSessions(t.Context(), tx, people.KindTeacher, id); err != nil {
			return err
		}
		if _, err := tx.Exec(t.Context(), `UPDATE support_teachers SET active = false, ended_at = now(), ended_by = 'Admin'`); err != nil {
			return err
		}
		return people.SwitchOfficeTeacher(t.Context(), tx, id, false)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(t.Context(), "+998935550010", "a strong one", "web"); err == nil {
		t.Error("switched off, and signed in")
	}
	// A student may have the number now: no question for anyone.
	src.students[0].Mobile = "+998935550010"
	if res := run(t, r); res.Issues[people.IssueSupportAccount] != 0 || text(t, pool, reason) != "none" {
		t.Errorf("a student with a free number: %+v", res)
	}
	src.students[0].Mobile = "+998902000001"
	card(src, 77, "Aziza", "Test", "+998935550010")
	if res := run(t, r); len(res.JoinedTeachers) != 1 {
		t.Fatalf("people = %+v", res)
	}
	if _, err := svc.Authenticate(t.Context(), token); err == nil {
		t.Error("the old session works")
	}
	if res, err := svc.Login(t.Context(), "+998935550010", "0010", "web"); err != nil || !res.Principal.MustChangePassword || res.Principal.ID != 77 {
		t.Errorf("the first password: %+v %v", res.Principal, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_teachers WHERE teacher_id = 77 AND ended_at IS NOT NULL AND NOT active`); n != 1 {
		t.Error("the role came back by itself")
	}
}

// Only exactly the same first name and surname join by themselves: the same
// number and another way to write a name wait for a person.
func TestSyncAsksAboutNamesThatDiffer(t *testing.T) {
	pool, src, r, svc := office(t)
	id, _ := officeAccount(t, pool, svc, "Rustam")
	c := card(src, 77, "", "", "+998935550010")
	for _, n := range [][2]string{{"Rustam", "Aziza"}, {"Aziza", "Rustamov"}, {"Asiza", "Rustam"}, {"Aziza", "Rustam Olimovna"}, {"Aziza Olimovna", "Rustam"}} {
		c.FirstName, c.LastName = n[0], n[1]
		if res := run(t, r); len(res.JoinedTeachers) != 0 || text(t, pool, reason) != people.JoinOtherName {
			t.Fatalf("%v: joined %+v, %s", n, res.JoinedTeachers, text(t, pool, reason))
		}
	}
	c.FirstName, c.LastName = " AZIZA", "рустам"
	if res := run(t, r); len(res.JoinedTeachers) != 1 || res.JoinedTeachers[0].AccountID != id {
		t.Errorf("the same name: %+v", res)
	}
}

// The sync asks nobody, so it joins only where someone could speak for the
// teacher: in the account's own branch, or in the branches of who made it.
// Else an admin could take another branch's teacher over with an account in
// their name and with their number.
func TestSyncJoinsOnlyInVouchedBranches(t *testing.T) {
	// The card teaches in BUXORO (4); the account is NOVZA's (3).
	elsewhere := func(src *fakeSource, begins string) {
		src.teachers = append(src.teachers, hollihop.Teacher{ID: 77, FirstName: "Aziza", LastName: "Test", Mobile: "+998935550010"})
		src.units = append(src.units, hollihop.EdUnit{ID: 200, Name: "B", LearningType: "GROUP", OfficeOrCompanyID: 4, OfficeOrCompanyName: "BUXORO",
			ScheduleItems: []hollihop.ScheduleItem{{ID: 2, BeginDate: begins, BeginTime: "14:00", EndTime: "15:30", Weekdays: 21, TeacherIDs: []int32{77}}}})
	}
	waits := func(t *testing.T, pool *pgxpool.Pool, r *Runner, svc *auth.Service, token string) {
		t.Helper()
		if res := run(t, r); len(res.JoinedTeachers) != 0 || text(t, pool, reason) != people.JoinBranch || res.Issues[people.IssueSupportAccount] != 1 {
			t.Errorf("joined %+v, %s", res.JoinedTeachers, text(t, pool, reason))
		}
		if p, err := svc.Authenticate(t.Context(), token); err != nil || p.ID != -1000001 {
			t.Errorf("the account: %+v %v", p, err)
		}
	}
	joins := func(t *testing.T, r *Runner) {
		t.Helper()
		if res := run(t, r); len(res.JoinedTeachers) != 1 {
			t.Errorf("not joined: %+v", res)
		}
	}

	t.Run("another branch, then the account's", func(t *testing.T) {
		pool, src, r, svc := office(t)
		_, token := officeAccount(t, pool, svc, "Test")
		elsewhere(src, "2026-09-01")
		waits(t, pool, r, svc, token)
		// Whoever made it speaks for another branch, not for this one.
		exec(t, pool, `INSERT INTO admin_access (member_type, member_id, name, role, office_ids) VALUES ('Employee', 1, 'A', 'admin', '{3,5}');
			UPDATE support_teachers SET vouched_type = 'Employee', vouched_id = 1, vouched_offices = '{3,5}'`)
		waits(t, pool, r, svc, token)
		// They get a lesson in NOVZA, from a day soon.
		src.units[0].ScheduleItems = append(src.units[0].ScheduleItems, hollihop.ScheduleItem{ID: 3, BeginDate: "2026-10-20",
			BeginTime: "16:00", EndTime: "17:00", Weekdays: 2, TeacherIDs: []int32{77}})
		joins(t, r)
	})
	// Who made it, with their branches then, and what they have now: their
	// word is good where both hold.
	for _, c := range []struct {
		what, vouched, access string
		joined                bool
	}{
		{"made by someone of both branches", "false, '{3,4}'", "'admin', '{3,4}'", true},
		{"made by someone of every branch", "true, '{}'", "'manager', '{}'", true},
		{"of every branch then, of both now", "true, '{}'", "'admin', '{3,4}'", true},
		{"of every branch then, of the account's now", "true, '{}'", "'admin', '{3}'", false},
		{"of both then, of the account's now", "false, '{3,4}'", "'admin', '{3}'", false},
		{"of the account's then, of both now", "false, '{3}'", "'admin', '{3,4}'", false},
		{"without the support right now", "true, '{}'", "'examiner', '{}'", false},
		{"off the panel now", "true, '{}'", "", false},
	} {
		t.Run(c.what, func(t *testing.T) {
			pool, src, r, svc := office(t)
			_, token := officeAccount(t, pool, svc, "Test")
			exec(t, pool, `UPDATE support_teachers SET vouched_type = 'Employee', vouched_id = 1, (vouched_all, vouched_offices) = (`+c.vouched+`::int[])`)
			if c.access != "" {
				exec(t, pool, `INSERT INTO admin_access (member_type, member_id, name, role, office_ids) VALUES ('Employee', 1, 'A', `+c.access+`)`)
			}
			elsewhere(src, "2026-10-20") // within 14 days
			if c.joined {
				joins(t, r)
			} else {
				waits(t, pool, r, svc, token)
				// The account's own branch needs nobody's word.
				src.units[1].OfficeOrCompanyID, src.units[1].OfficeOrCompanyName = 3, "NOVZA"
				joins(t, r)
			}
		})
	}
	t.Run("another branch's support teacher", func(t *testing.T) {
		pool, src, r, svc := office(t)
		_, token := officeAccount(t, pool, svc, "Test")
		card(src, 77, "Aziza", "Tests", "+998935550010") // teaches in NOVZA
		run(t, r)
		exec(t, pool, `INSERT INTO offices (id, name) VALUES (4, 'BUXORO') ON CONFLICT DO NOTHING;
			INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (77, 4, 'x')`)
		src.teachers[1].LastName = "Test"
		waits(t, pool, r, svc, token)
		exec(t, pool, `INSERT INTO admin_access (member_type, member_id, name, role, office_ids) VALUES ('Employee', 1, 'A', 'admin', '{4}');
			UPDATE support_teachers SET vouched_type = 'Employee', vouched_id = 1, vouched_offices = '{4}' WHERE teacher_id < 0`)
		joins(t, r)
	})
}

// A card deleted in HolliHop isn't one without lessons: the sync marks it,
// and a new account with the number is possible.
func TestDeletedCardIsMarked(t *testing.T) {
	pool, src, r, svc := office(t)
	officeAccount(t, pool, svc, "Test")
	card(src, 77, "Aziza", "Test", "+998935550010")
	run(t, r)
	marked := func() int { return count(t, pool, `SELECT count(*) FROM teachers WHERE missing_at IS NOT NULL`) }
	src.units[0].ScheduleItems[0].TeacherIDs = []int32{10} // no lessons, listed still
	run(t, r)
	if marked() != 0 || count(t, pool, `SELECT count(*) FROM teachers WHERE id = 77 AND deactivated_at IS NULL`) != 1 {
		t.Error("without lessons is taken for deleted")
	}
	gone := src.teachers[1]
	src.teachers = src.teachers[:1]
	for range 2 {
		run(t, r)
		if marked() != 1 || count(t, pool, `SELECT count(*) FROM teachers WHERE id = 77 AND missing_at IS NOT NULL AND deactivated_at IS NOT NULL`) != 1 {
			t.Error("the deleted card isn't marked and let go")
		}
	}
	// Someone new with their number and name: the deleted card is out of it.
	id, token := officeAccount(t, pool, svc, "Test")
	if res := run(t, r); len(res.JoinedTeachers) != 0 || text(t, pool, reason) != "none" {
		t.Errorf("the new account: %+v", res)
	}
	if p, err := svc.Authenticate(t.Context(), token); err != nil || p.ID != id {
		t.Errorf("the new account's session: %+v %v", p, err)
	}
	// Listed again: theirs again.
	src.teachers = append(src.teachers, gone)
	run(t, r)
	if marked() != 0 {
		t.Error("listed again, and still marked")
	}
}
