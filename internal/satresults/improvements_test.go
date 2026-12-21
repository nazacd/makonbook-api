package satresults

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// The list's views (spec 37.8): the self-studied results, a teacher's
// results, and the students with more than one result.
func TestListViews(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO offices (id, name) VALUES (3, 'NOVZA'), (7, 'Online')`); err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	// Testbek, 14 March 2026: Reading and Writing 750 with Laziz (21), Math
	// 800 with Sanjar (10).
	if _, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: 1, SenderID: 901,
		SenderName: "someone", PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: fakePDF(goodPaper())}); err != nil {
		t.Fatal(err)
	}
	march := testbek(t, s)
	all := scope.Offices{All: true}
	// sitting copies Testbek's March result to another day and scores, the
	// student having left the groups on left.
	sitting := func(day string, rw, math int, left string) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO sat_results (kind, source, validity, paper_name, test_date, total, reading_writing,
			math, match_outcome, status, student_id, student_name)
			SELECT kind, source, validity, paper_name, $2, $3::int + $4::int, $3, $4, match_outcome, 'counted', student_id, student_name
			FROM sat_results WHERE id = $1 RETURNING id`, march, day, rw, math).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO sat_credits (result_id, subject, teacher_id, teacher_name, group_id, group_name,
			office_id, office_name, manual, studied_until, taught_days)
			SELECT $2, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, manual, $3, taught_days
			FROM sat_credits WHERE result_id = $1`, march, id, left); err != nil {
			t.Fatal(err)
		}
		return id
	}
	// May, still ours (left on 20 April); October, on their own.
	may := sitting("2026-05-02", 720, 790, "2026-04-20")
	october := sitting("2026-10-03", 740, 790, "2026-04-20")
	list := func(f ListFilter) Page {
		t.Helper()
		p, err := s.Results(ctx, all, f, 0)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	ids := func(p Page) []int64 {
		out := []int64{}
		for _, r := range p.Results {
			out = append(out, r.ID)
		}
		return out
	}

	// Self-studies: October alone, saying why.
	p := list(ListFilter{View: ViewSelfStudy})
	if got := ids(p); len(got) != 1 || got[0] != october || p.Views.SelfStudy != 1 || p.Total != 1 {
		t.Fatalf("self-studies: %v %+v", got, p.Views)
	}
	for _, c := range p.Results[0].Credits {
		if c.Earns || c.WhyNot != "left the group 5 months before the test" {
			t.Errorf("October's %s: %+v", c.Subject, c)
		}
	}
	// Taught them a month or less is self-study too, unless the subject is
	// split, where only the two months apply.
	if _, err := pool.Exec(ctx, `UPDATE sat_credits SET taught_days = 20 WHERE result_id = $1 AND subject = 'english'`, may); err != nil {
		t.Fatal(err)
	}
	if got := ids(list(ListFilter{View: ViewSelfStudy})); len(got) != 2 || got[0] != october || got[1] != may {
		t.Errorf("May, taught 3 weeks: %v", got)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sat_credit_shares (result_id, subject, teacher_id, teacher_name, group_name, office_id,
		office_name, points, position, bonus)
		VALUES ($1, 'english', 21, 'Laziz', '', 3, 'NOVZA', 2, 0, true), ($1, 'english', 40, 'Malika', '', 3, 'NOVZA', 1.5, 1, false)`,
		may); err != nil {
		t.Fatal(err)
	}
	if got := ids(list(ListFilter{View: ViewSelfStudy})); len(got) != 1 || got[0] != october {
		t.Errorf("May, split: %v", got)
	}
	if _, err := s.Results(ctx, all, ListFilter{View: ViewImprovements}, 0); err == nil {
		t.Error("improvements are asked for on their own")
	}

	// A teacher's results: a credit, a share of a split, a merged record;
	// another teacher has none, and every count follows.
	if got := ids(list(ListFilter{Teacher: 21})); len(got) != 3 {
		t.Errorf("Laziz: %v", got)
	}
	if p := list(ListFilter{Teacher: 40}); len(p.Results) != 1 || p.Results[0].ID != may || p.Statuses[StatusCounted] != 1 ||
		p.Views.SelfStudy != 0 || p.Views.Improvements != 1 {
		t.Errorf("Malika, by her share: %v %+v %+v", ids(p), p.Statuses, p.Views)
	}
	if p := list(ListFilter{Teacher: 99}); len(p.Results) != 0 || p.Statuses[StatusCounted] != 0 || p.Views != (Views{}) {
		t.Errorf("nobody's: %+v", p)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sat_teacher_merges (teacher_id, into_id, set_by) VALUES (21, 30, 'test')`); err != nil {
		t.Fatal(err)
	}
	p = list(ListFilter{Teacher: 30})
	if len(p.Results) != 3 || len(list(ListFilter{Teacher: 21}).Results) != 0 {
		t.Errorf("the merged record counts for the one it went into: %v", ids(p))
	}
	names := map[int32]int{}
	for _, o := range p.Teachers {
		names[o.ID] = o.Results
	}
	if names[30] != 3 || names[10] != 3 || names[40] != 1 || names[21] != 0 {
		t.Errorf("the teachers to filter by: %+v", p.Teachers)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sat_teacher_merges`); err != nil {
		t.Fatal(err)
	}

	// Improvements. Another student, 1300 then 1450 in the Online office,
	// and a third with one result only.
	two := func(student int32, day string, rw, math int) int64 {
		t.Helper()
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO sat_results (kind, source, validity, paper_name, test_date, total, reading_writing,
			math, match_outcome, status, student_id, student_name)
			VALUES ('pdf', 'telegram', 'original', 'Aziza K', $2, $3::int + $4::int, $3, $4, 'matched', 'counted', $1, 'Aziza Karimova')
			RETURNING id`, student, day, rw, math).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO sat_credits (result_id, subject, teacher_id, teacher_name, group_name, office_id,
			office_name, manual) VALUES ($1, 'english', 50, 'Dilnoza', '', 7, 'Online', false), ($1, 'math', 50, 'Dilnoza', '', 7, 'Online', false)`,
			id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := two(555, "2026-03-14", 650, 650)
	latest := two(555, "2026-06-06", 720, 730)
	two(556, "2026-06-06", 700, 700)
	better := func(sc scope.Offices, teacher int32, q string) ImprovementPage {
		t.Helper()
		p, err := s.Improvements(ctx, sc, teacher, q, 0)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	im := better(all, 0, "")
	if im.Total != 2 || len(im.Students) != 2 {
		t.Fatalf("two students with more than one: %+v", im)
	}
	a, b := im.Students[0], im.Students[1]
	if a.StudentID != 555 || a.Name != "Aziza Karimova" || a.Change != (ScoreChange{150, 70, 80}) || len(a.Sittings) != 2 ||
		a.Sittings[0].ID != first || a.Sittings[1].ID != latest || len(a.Sittings[1].Points) != 2 || len(a.Sittings[0].Points) != 0 {
		t.Errorf("Aziza rose the most: %+v", a)
	}
	// Testbek: 1550 to 1530; May, the last still ours, has the points.
	if len(b.Sittings) != 3 || b.Change != (ScoreChange{-20, -10, -10}) || b.Sittings[1].ID != may ||
		len(b.Sittings[1].Points) != 2 || len(b.Sittings[2].Points) != 0 || len(b.Sittings[0].Points) != 0 {
		t.Errorf("Testbek: %+v", b)
	}
	if ts := b.Sittings[1].Teachers; len(ts) != 3 {
		t.Errorf("May's teachers, the split's shares each: %+v", ts)
	}
	// A teacher of any of the sittings finds the student; the search; a
	// branch admin sees the students with a result in their branches.
	if p := better(all, 40, ""); p.Total != 1 || p.Students[0].Name != b.Name {
		t.Errorf("Malika's student: %+v", p)
	}
	if p := better(all, 99, ""); p.Total != 0 || p.Students == nil {
		t.Errorf("nobody's: %+v", p)
	}
	if p := better(all, 0, "aziza"); p.Total != 1 || p.Students[0].StudentID != 555 {
		t.Errorf("search: %+v", p)
	}
	if p := better(all, 0, "testbek sinovov"); p.Total != 1 || p.Students[0].Name != b.Name {
		t.Errorf("search by the certificate's name: %+v", p)
	}
	if p := better(scope.Offices{IDs: []int32{3}}, 0, ""); p.Total != 1 || p.Students[0].Name != b.Name {
		t.Errorf("NOVZA's admin: %+v", p)
	}
	if p := better(all, 0, ""); list(ListFilter{}).Views.Improvements != p.Total {
		t.Error("the tab counts the same students")
	}
	if p, err := s.Improvements(ctx, all, 0, "", 5); err != nil || p.Total != 2 || len(p.Students) != 0 {
		t.Errorf("past the last page: %+v %v", p, err)
	}
}
