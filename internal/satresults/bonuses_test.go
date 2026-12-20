package satresults

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// Teachers' bonuses (spec 37.11): one SAT date at a time, the table's
// amount per top score, never split, nothing for a credit that earns no
// points.
func TestBonuses(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO offices (id, name) VALUES (3, 'NOVZA'), (1, 'DRUJBA'), (7, 'Online')`); err != nil {
		t.Fatal(err)
	}
	pl := places.NewService(pool)
	for _, p := range []struct {
		office int32
		dept   string
	}{{3, places.Offline}, {1, places.Excluded}, {7, places.Online}} {
		if _, err := pl.PlaceOffice(ctx, p.office, p.dept, 0, "boss"); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	// Testbek, 14 March 2026: Reading and Writing 750 with Laziz (21), who
	// took the group over six weeks before; Math 800 with Sanjar (10).
	if _, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: 1, SenderID: 901,
		SenderName: "someone", PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: fakePDF(goodPaper())}); err != nil {
		t.Fatal(err)
	}
	ours := testbek(t, s)
	all := scope.Offices{All: true}
	page := func(day string, f places.Filter) BonusPage {
		t.Helper()
		var d time.Time
		if day != "" {
			d = day0(day)
		}
		p, err := s.Bonuses(ctx, all, d, f)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	amounts := func(p BonusPage) map[int32]int64 {
		out := map[int32]int64{}
		for _, tc := range p.Teachers {
			out[tc.ID] = tc.Total
		}
		return out
	}

	p := page("", places.Filter{})
	if p.Date != "2026-03-14" || len(p.Dates) != 1 || p.Dates[0].Results != 1 {
		t.Fatalf("the newest date: %+v", p)
	}
	if got := amounts(p); got[21] != 600_000 || got[10] != 400_000 || p.Total != 1_000_000 || len(p.Teachers) != 2 {
		t.Errorf("bonuses: %+v", p.Teachers)
	}
	if p.Teachers[0].ID != 21 || p.Teachers[0].Name != "Laziz Ustoz" || len(p.Teachers[0].Offices) != 1 || p.Teachers[0].Offices[0] != "NOVZA" {
		t.Errorf("the biggest first, with its place: %+v", p.Teachers[0])
	}
	if p := page("2025-10-04", places.Filter{}); p.Total != 0 || len(p.Teachers) != 0 {
		t.Errorf("a date without results: %+v", p)
	}

	// The certificate says what each subject pays.
	d, err := s.Result(ctx, all, ours)
	if err != nil {
		t.Fatal(err)
	}
	if c := creditOf(d, English); c.Bonus != 600_000 || !c.Earns || c.WhyNot != "" {
		t.Errorf("the certificate: %+v", c)
	}

	// A split's bonus isn't split: Laziz taught the student last, over a
	// month; Sanjar has no English lessons with them.
	d, err = s.SetCredit(ctx, all, ours, English, 0, 0, []ShareIn{{TeacherID: 10, OfficeID: 3, Points: 1.5}, {TeacherID: 21, OfficeID: 3, Points: 2}}, 0, "boss")
	if err != nil {
		t.Fatal(err)
	}
	c := creditOf(d, English)
	if len(c.Shares) != 2 || c.Shares[0].Bonus || !c.Shares[1].Bonus || c.Shares[1].TaughtDays <= monthDays || c.Shares[0].TaughtDays != 0 ||
		c.Shares[1].LastDay == nil || *c.Shares[1].LastDay != "2026-03-14" {
		t.Fatalf("the split's bonus: %+v", c.Shares)
	}
	if got := amounts(page("", places.Filter{})); got[21] != 600_000 {
		t.Errorf("Laziz keeps the whole bonus: %+v", got)
	}
	// Someone chooses Sanjar instead; someone outside the split can't be.
	if _, err := s.SetCredit(ctx, all, ours, English, 0, 0, []ShareIn{{TeacherID: 10, OfficeID: 3, Points: 1.5}, {TeacherID: 21, OfficeID: 3, Points: 2}}, 99, "boss"); err == nil {
		t.Error("the bonus to someone without a share")
	}
	if _, err := s.SetCredit(ctx, all, ours, English, 0, 0, []ShareIn{{TeacherID: 10, OfficeID: 3, Points: 1.5}, {TeacherID: 21, OfficeID: 3, Points: 2}}, 10, "boss"); err != nil {
		t.Fatal(err)
	}
	if got := amounts(page("", places.Filter{})); got[10] != 1_000_000 || got[21] != 0 {
		t.Errorf("Sanjar's, chosen: %+v", got)
	}
	if got := amounts(page("", places.Filter{Office: 3})); got[10] != 1_000_000 {
		t.Errorf("Novza: %+v", got)
	}

	// Online has no bonuses: the filter doesn't offer it (an old link reads
	// as the whole school), and a bonus that would go there is paid nowhere.
	if p := page("", places.Filter{Dept: places.Online}); len(p.Places.Online) != 0 || !p.Place.All() || p.Total != 1_000_000 {
		t.Errorf("no Online on the page: %+v %+v", p.Place, p.Places)
	}
	if _, err := s.SetCredit(ctx, all, ours, English, 0, 0, []ShareIn{{TeacherID: 10, OfficeID: 7, Points: 1.5}, {TeacherID: 21, OfficeID: 3, Points: 2}}, 10, "boss"); err != nil {
		t.Fatal(err)
	}
	if p := page("", places.Filter{}); amounts(p)[10] != 400_000 || len(p.NoTeacher) != 0 || len(p.Unpaid) != 0 {
		t.Errorf("an Online share's bonus is paid nowhere: %+v %+v %+v", p.Teachers, p.NoTeacher, p.Unpaid)
	}
	if _, err := pool.Exec(ctx, `UPDATE sat_results SET match_outcome = 'online' WHERE id = $1`, ours); err != nil {
		t.Fatal(err)
	}
	if p := page("", places.Filter{}); len(p.Dates) != 0 || len(p.Teachers) != 0 {
		t.Errorf("a student HolliHop doesn't have is Online's: %+v %+v", p.Dates, p.Teachers)
	}
	if _, err := pool.Exec(ctx, `UPDATE sat_results SET match_outcome = 'matched' WHERE id = $1`, ours); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCredit(ctx, all, ours, English, 0, 0, []ShareIn{{TeacherID: 10, OfficeID: 3, Points: 1.5}, {TeacherID: 21, OfficeID: 3, Points: 2}}, 10, "boss"); err != nil {
		t.Fatal(err)
	}

	// The table is the settings'.
	if _, err := s.SaveBonuses(ctx, BonusTable{English: []BonusRow{{705, 1}}}, "boss"); err == nil {
		t.Error("a score not in tens")
	}
	if _, err := s.SaveBonuses(ctx, BonusTable{English: []BonusRow{{750, 0}}}, "boss"); err == nil {
		t.Error("a bonus of nothing")
	}
	tbl := defaultBonuses
	tbl.Math = []BonusRow{{800, 500_000}}
	set, err := s.SaveBonuses(ctx, tbl, "boss")
	if err != nil || len(set.Bonuses.Math) != 1 || set.Bonuses.English[10].Amount != 10_000_000 {
		t.Fatalf("saved: %+v %v", set.Bonuses, err)
	}
	if got := amounts(page("", places.Filter{})); got[10] != 1_100_000 {
		t.Errorf("Math 800 pays 500 000 now: %+v", got)
	}

	// Left the Math group four months before the test: still counted for
	// Sanjar as a top score, with no points and no bonus.
	if _, err := pool.Exec(ctx, `UPDATE sat_credits SET studied_until = '2025-11-10' WHERE result_id = $1 AND subject = 'math'`, ours); err != nil {
		t.Fatal(err)
	}
	p = page("", places.Filter{})
	if got := amounts(p); got[10] != 600_000 || len(p.Unpaid) != 1 || p.Unpaid[0].Subject != "math" ||
		p.Unpaid[0].Why != "left the group 4 months before the test" || p.Unpaid[0].Amount != 0 || p.Unpaid[0].Teacher == "" {
		t.Errorf("unpaid: %+v %+v", got, p.Unpaid)
	}
	st, err := s.Stats(ctx, all, Period{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tr := range st.Teachers {
		if tr.ID == 10 && (tr.Math != 1 || tr.MathPoints != 0) {
			t.Errorf("counted, no points: %+v", tr)
		}
	}
	d, err = s.Result(ctx, all, ours)
	if err != nil {
		t.Fatal(err)
	}
	if c := creditOf(d, Math); c.Earns || c.WhyNot != "left the group 4 months before the test" {
		t.Errorf("the certificate says why: %+v", c)
	}

	// Nobody to pay, and a certificate of the day still in review.
	if _, err := pool.Exec(ctx, `UPDATE sat_credits SET teacher_id = NULL, studied_until = NULL WHERE result_id = $1 AND subject = 'math'`, ours); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sat_results (kind, source, validity, paper_name, test_date, total, reading_writing, math,
		match_outcome, status) VALUES ('pdf', 'telegram', 'original', 'Someone', '2026-03-14', 1400, 700, 700, 'unclear', 'review')`); err != nil {
		t.Fatal(err)
	}
	p = page("", places.Filter{})
	if len(p.NoTeacher) != 1 || p.NoTeacher[0].Amount != 500_000 || p.Waiting != 1 {
		t.Errorf("no teacher and waiting: %+v %d", p.NoTeacher, p.Waiting)
	}
}

func day0(s string) time.Time {
	d, _ := time.Parse(time.DateOnly, s)
	return d
}

func TestFmtSom(t *testing.T) {
	for n, want := range map[int64]string{100_000: "100 000", 10_000_000: "10 000 000", 999: "999", 1000: "1 000"} {
		if got := fmtSom(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// Match again (spec 37.4) credits counted results by the rules as they are
// now: one nobody decided is matched again, one a person decided keeps its
// student and the credits a person gave, with what HolliHop says of them
// read again, a split its shares and who gets the bonus.
func TestRematchRecredits(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO offices (id, name) VALUES (3, 'NOVZA'), (7, 'Online')`); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	if _, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: 1, SenderID: 901,
		SenderName: "someone", PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: fakePDF(goodPaper())}); err != nil {
		t.Fatal(err)
	}
	ours := testbek(t, s)
	all := scope.Offices{All: true}
	// As the rules before credited it: Reading and Writing to Sanjar (10),
	// with nothing known of how long.
	old := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE sat_credits SET teacher_id = 10, teacher_name = 'SANJAR', studied_until = NULL, taught_days = NULL
			WHERE result_id = $1 AND subject = 'english' AND NOT manual`, ours); err != nil {
			t.Fatal(err)
		}
	}
	result := func() Detail {
		t.Helper()
		d, err := s.Result(ctx, all, ours)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	facts := func(subject string) (studied *time.Time, days *int32) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT studied_until, taught_days FROM sat_credits WHERE result_id = $1 AND subject = $2`,
			ours, subject).Scan(&studied, &days); err != nil {
			t.Fatal(err)
		}
		return studied, days
	}

	// Nobody decided it: matched again.
	old()
	if _, err := s.Rematch(ctx); err != nil {
		t.Fatal(err)
	}
	if c := creditOf(result(), English); c.TeacherID == nil || *c.TeacherID != 21 {
		t.Errorf("matched again: %+v", c)
	}
	if st, days := facts("english"); st == nil || days == nil || *days <= 30 {
		t.Errorf("facts: %v %v", st, days)
	}

	// A person chose the student and gave Math to Sanjar by hand.
	if _, err := s.SetStudent(ctx, all, ours, 1, "boss"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCredit(ctx, all, ours, Math, 10, 0, nil, 0, "boss"); err != nil {
		t.Fatal(err)
	}
	old()
	if _, err := pool.Exec(ctx, `UPDATE sat_credits SET studied_until = NULL, taught_days = NULL WHERE result_id = $1 AND subject = 'math'`, ours); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rematch(ctx); err != nil {
		t.Fatal(err)
	}
	d := result()
	if d.StudentID == nil || *d.StudentID != 1 || d.ReviewedBy != "boss" {
		t.Errorf("the person's student: %+v", d.Item)
	}
	if c := creditOf(d, English); c.TeacherID == nil || *c.TeacherID != 21 {
		t.Errorf("credited again: %+v", c)
	}
	if c := creditOf(d, Math); c.TeacherID == nil || *c.TeacherID != 10 || !c.Manual {
		t.Errorf("the person's credit: %+v", c)
	}
	if st, days := facts("math"); st == nil || days == nil {
		t.Errorf("the person's credit's facts: %v %v", st, days)
	}

	// Split between Sanjar and Laziz, the bonus Sanjar's by choice.
	if _, err := s.SetCredit(ctx, all, ours, English, 0, 0, []ShareIn{{TeacherID: 10, Points: 1.5}, {TeacherID: 21, Points: 2}}, 10, "boss"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sat_credit_shares SET taught_days = NULL, last_day = NULL WHERE result_id = $1`, ours); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rematch(ctx); err != nil {
		t.Fatal(err)
	}
	c := creditOf(result(), English)
	if len(c.Shares) != 2 {
		t.Fatalf("the split: %+v", c)
	}
	// Laziz taught them English; Sanjar, who teaches them Math, didn't.
	for _, sh := range c.Shares {
		taught := sh.TaughtDays > 30 && sh.LastDay != nil
		if taught != (sh.TeacherID == 21) || sh.Bonus != (sh.TeacherID == 10) {
			t.Errorf("share: %+v", sh)
		}
	}
}
