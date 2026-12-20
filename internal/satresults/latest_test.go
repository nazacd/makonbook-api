package satresults

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestLatestScoreHasThePoints(t *testing.T) {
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
	// Again on 2 May: 720 and 790, the same teachers; the student had left
	// their groups on 20 April.
	var may int64
	if err := pool.QueryRow(ctx, `INSERT INTO sat_results (kind, source, validity, paper_name, test_date, total, reading_writing, math,
		match_outcome, status, student_id, student_name)
		SELECT kind, source, validity, paper_name, '2026-05-02', 1510, 720, 790, match_outcome, 'counted', student_id, student_name
		FROM sat_results WHERE id = $1 RETURNING id`, march).Scan(&may); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sat_credits (result_id, subject, teacher_id, teacher_name, group_id, group_name, office_id,
		office_name, manual, studied_until, taught_days)
		SELECT $2, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, manual, '2026-04-20', taught_days
		FROM sat_credits WHERE result_id = $1`, march, may); err != nil {
		t.Fatal(err)
	}
	stats := func(p Period) Overview {
		t.Helper()
		st, err := s.Stats(ctx, all, p)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	teacher := func(st Overview, id int32) TeacherRow {
		for _, tr := range st.Teachers {
			if tr.ID == id {
				return tr
			}
		}
		return TeacherRow{}
	}
	detail := func(id int64) Detail {
		t.Helper()
		d, err := s.Result(ctx, all, id)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	// The latest score has the points; the student counts once, with it.
	st := stats(Period{})
	if tr := teacher(st, 21); tr.English != 1 || tr.EnglishPoints != st.Points.Of(English, 720) || tr.Best != 720 {
		t.Errorf("Laziz, by the May score: %+v", tr)
	}
	if tr := teacher(st, 10); tr.Math != 1 || tr.MathPoints != st.Points.Of(Math, 790) {
		t.Errorf("Sanjar, by the May score: %+v", tr)
	}
	// March alone: it still counts, with no points, and says why.
	spring := Period{From: day0("2026-03-01"), To: day0("2026-03-31")}
	if tr := teacher(stats(spring), 21); tr.English != 1 || tr.EnglishPoints != 0 {
		t.Errorf("March, no points: %+v", tr)
	}
	td, err := s.Teacher(ctx, all, 21, spring)
	if err != nil {
		t.Fatal(err)
	}
	if len(td.Results) != 1 || td.Results[0].Points != 0 || td.Results[0].NoPoints != "the score of 2 May 2026 has the points" {
		t.Errorf("the teacher page says why: %+v", td.Results)
	}
	// The certificate points to the later score, and the bonus stays.
	d := detail(march)
	if c := creditOf(d, English); c.ReplacedBy == nil || c.ReplacedBy.ResultID != may || c.ReplacedBy.TestDate != "2026-05-02" ||
		!c.Earns || c.Bonus == 0 {
		t.Errorf("March's certificate: %+v", c)
	}
	if p, err := s.Bonuses(ctx, all, day0("2026-03-14"), places.Filter{}); err != nil || p.Total == 0 {
		t.Errorf("March's bonuses stay paid: %+v %v", p, err)
	}
	// The score history, oldest first, with whose points each has.
	if len(d.History) != 2 || d.History[0].ID != march || len(d.History[0].Points) != 0 || d.History[1].ID != may ||
		len(d.History[1].Points) != 2 || d.History[1].ReadingWriting != 720 {
		t.Errorf("history: %+v", d.History)
	}
	if c := creditOf(detail(may), English); c.ReplacedBy != nil {
		t.Errorf("the latest isn't replaced: %+v", c)
	}

	// Had they left the groups over two months before May, the May score
	// would earn nothing and take nothing: March keeps its points.
	if _, err := pool.Exec(ctx, `UPDATE sat_credits SET studied_until = '2026-02-20' WHERE result_id = $1`, may); err != nil {
		t.Fatal(err)
	}
	st = stats(Period{})
	if tr := teacher(st, 21); tr.English != 1 || tr.EnglishPoints != st.Points.Of(English, 750) || tr.Best != 750 {
		t.Errorf("Laziz, by March again: %+v", tr)
	}
	if c := creditOf(detail(march), English); c.ReplacedBy != nil {
		t.Errorf("nothing replaces March: %+v", c)
	}
	if c := creditOf(detail(may), English); c.Earns || c.WhyNot != "left the group 2 months before the test" {
		t.Errorf("May earns nothing: %+v", c)
	}
}
