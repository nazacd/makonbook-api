package satresults

import (
	"slices"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// A subject split between teachers by a person (spec 37.8): each teacher
// counts the top score with their share of the points, each share counts
// for its teacher's place, the school counts the subject once, and the
// split keeps its proportions when the points table changes.
func TestSplit(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO offices (id, name) VALUES (3, 'NOVZA'), (1, 'DRUJBA'), (7, 'Online')`); err != nil {
		t.Fatal(err)
	}
	pl := places.NewService(pool)
	var tashkent int32
	if err := pool.QueryRow(ctx, `SELECT id FROM regions WHERE name = 'Tashkent'`).Scan(&tashkent); err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		office int32
		dept   string
		region int32
	}{{3, places.Offline, tashkent}, {1, places.Excluded, 0}, {7, places.Online, 0}} {
		if _, err := pl.PlaceOffice(ctx, p.office, p.dept, p.region, "boss"); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	// Testbek: Reading and Writing 750 (3.5 points), Math 800 (2.5).
	if _, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: 1, SenderID: 901,
		SenderName: "someone", PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: fakePDF(goodPaper())}); err != nil {
		t.Fatal(err)
	}
	ours := testbek(t, s)
	all := scope.Offices{All: true}
	split := func(shares ...ShareIn) (Detail, error) {
		return s.SetCredit(ctx, all, ours, English, 0, 0, shares, 0, "boss")
	}

	for name, shares := range map[string][]ShareIn{
		"not adding up":       {{TeacherID: 10, Points: 1.5}, {TeacherID: 21, Points: 1.5}},
		"an unknown teacher":  {{TeacherID: 10, Points: 1.5}, {TeacherID: 5000, Points: 2}},
		"a teacher twice":     {{TeacherID: 10, Points: 1.5}, {TeacherID: 10, Points: 2}},
		"a left-out office":   {{TeacherID: 10, Points: 1.5}, {TeacherID: 21, OfficeID: 1, Points: 2}},
		"one teacher":         {{TeacherID: 10, Points: 3.5}},
		"three decimals":      {{TeacherID: 10, Points: 1.505}, {TeacherID: 21, Points: 1.995}},
		"nothing for someone": {{TeacherID: 10, Points: 3.5}, {TeacherID: 21, Points: 0}},
		"six teachers": {{TeacherID: 10, Points: 1}, {TeacherID: 21, Points: 1}, {TeacherID: 99, Points: 0.5},
			{TeacherID: 11, Points: 0.5}, {TeacherID: 12, Points: 0.25}, {TeacherID: 13, Points: 0.25}},
	} {
		if _, err := split(shares...); err == nil {
			t.Errorf("%s: split", name)
		}
	}

	// 1.5 for Sanjar at Novza, 2 for Laziz in the Online department.
	d, err := split(ShareIn{TeacherID: 10, OfficeID: 3, Points: 1.5}, ShareIn{TeacherID: 21, OfficeID: 7, Points: 2})
	if err != nil {
		t.Fatal(err)
	}
	c := creditOf(d, English)
	if len(c.Shares) != 2 || c.Shares[0].TeacherID != 10 || c.Shares[0].Points != 1.5 || c.Shares[1].Points != 2 ||
		c.TeacherID == nil || *c.TeacherID != 21 || c.OfficeID == nil || *c.OfficeID != 7 || !c.Manual {
		t.Fatalf("the split: %+v", c)
	}
	if m := creditOf(d, Math); len(m.Shares) != 0 {
		t.Errorf("Math isn't split: %+v", m)
	}

	stats := func(f places.Filter) Overview {
		t.Helper()
		ov, err := s.Stats(ctx, all, Period{Place: f})
		if err != nil {
			t.Fatal(err)
		}
		return ov
	}
	teacher := func(ov Overview, id int32) TeacherRow {
		for _, tr := range ov.Teachers {
			if tr.ID == id {
				return tr
			}
		}
		return TeacherRow{}
	}
	ov := stats(places.Filter{})
	if ov.Totals.English != 1 || ov.Totals.Math != 1 || ov.Totals.Points != 6 || ov.Totals.Teachers != 2 {
		t.Errorf("totals: %+v", ov.Totals)
	}
	sanjar, laziz := teacher(ov, 10), teacher(ov, 21)
	if sanjar.English != 1 || sanjar.EnglishPoints != 1.5 || laziz.English != 1 || laziz.EnglishPoints != 2 || laziz.Points != 2 {
		t.Errorf("teachers: %+v %+v", sanjar, laziz)
	}
	byPlace := map[int32]BranchRow{}
	for _, br := range ov.Branches {
		byPlace[br.ID] = br
	}
	if byPlace[7].English != 1 || byPlace[7].Points != 2 || byPlace[3].English != 1 || byPlace[3].Points != sanjar.Points {
		t.Errorf("places: %+v", ov.Branches)
	}
	if len(ov.Top) != 1 || len(ov.Top[0].Taught) != 3 {
		t.Errorf("the board: %+v", ov.Top)
	}
	online := stats(places.Filter{Dept: places.Online})
	if online.Totals.English != 1 || online.Totals.Math != 0 || online.Totals.Points != 2 || len(online.Teachers) != 1 ||
		online.Teachers[0].ID != 21 {
		t.Errorf("online: %+v %+v", online.Totals, online.Teachers)
	}
	page, err := s.Teacher(ctx, all, 21, Period{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Results) != 1 || page.Results[0].Points != 2 || page.Results[0].Of != 3.5 ||
		!slices.Equal(page.Results[0].SharedWith, []string{"Sanjar Ustoz"}) || page.Teacher.Points != 2 {
		t.Errorf("Laziz's page: %+v %+v", page.Teacher, page.Results)
	}

	// The table changes: 750 earns 5, and the split keeps its proportions.
	table := PointsTable{English: []PointRow{{700, 1}, {750, 5}}, Math: []PointRow{{770, 1}, {800, 2.5}}}
	if _, err := s.SavePoints(ctx, table, "boss"); err != nil {
		t.Fatal(err)
	}
	if l := teacher(stats(places.Filter{}), 21); l.EnglishPoints != 2.86 {
		t.Errorf("after the table: %+v", l)
	}
	if d, err := s.Result(ctx, all, ours); err != nil || creditOf(d, English).Shares[0].Points != 2.14 {
		t.Errorf("the shares shown after the table: %+v %v", creditOf(d, English), err)
	}
	// A score that earns nothing has nothing to split.
	if _, err := s.SavePoints(ctx, PointsTable{English: []PointRow{{760, 1}}, Math: table.Math}, "boss"); err != nil {
		t.Fatal(err)
	}
	if _, err := split(ShareIn{TeacherID: 10, Points: 0.5}, ShareIn{TeacherID: 21, Points: 0.5}); err == nil {
		t.Error("split a score that earns nothing")
	}
	if _, err := s.SavePoints(ctx, table, "boss"); err != nil {
		t.Fatal(err)
	}

	// Matched again, the split stays; a credit to one teacher ends it.
	if _, err := s.Rematch(ctx); err != nil {
		t.Fatal(err)
	}
	if d, err := s.Result(ctx, all, ours); err != nil || len(creditOf(d, English).Shares) != 2 {
		t.Errorf("after Match again: %+v %v", creditOf(d, English), err)
	}
	d, err = s.SetCredit(ctx, all, ours, English, 10, 3, nil, 0, "boss")
	if err != nil {
		t.Fatal(err)
	}
	if c := creditOf(d, English); len(c.Shares) != 0 || c.TeacherID == nil || *c.TeacherID != 10 {
		t.Errorf("one teacher again: %+v", c)
	}
	if l := teacher(stats(places.Filter{}), 21); l.ID != 0 {
		t.Errorf("Laziz after the split ended: %+v", l)
	}
}
