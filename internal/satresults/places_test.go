package satresults

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// The Online department and the places (spec 37.4, 38.5): an account with
// no teacher (the office's Support account) sends a student HolliHop
// doesn't have, then a teacher sends the same certificate and takes it; a
// person credits a subject by hand to a place; the statistics narrow to the
// department, a region or a branch, and leave a left-out office out.
func TestPlaces(t *testing.T) {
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
	n := int64(0)
	send := func(sender int64, name, locator string) Ingested {
		t.Helper()
		p := goodPaper()
		p.name, p.locator = name, locator
		n++
		got, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: n, SenderID: sender,
			SenderName: "someone", PostedAt: now.Add(time.Duration(n) * time.Minute), Name: "report.pdf", Mime: "application/pdf",
			Data: fakePDF(p)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	const support, teacher = 900, 901
	// Support sends a student HolliHop doesn't have: the Online department's
	// (the office placed there), no teacher.
	begona := send(support, "Begona Odam", "4100000011")
	if begona.Status != StatusCounted || begona.Match != Online || begona.Counts[Math].TeacherID != 0 || begona.Counts[Math].OfficeID != 7 ||
		begona.Counts[English].OfficeID != 7 {
		t.Fatalf("support: %+v", begona)
	}
	// A teacher's account: HolliHop's own student goes by the groups, not by
	// who sent it.
	if got := send(teacher, "Testbek Sinovov", "4100000012"); got.Match != Matched || got.Counts[Math].OfficeID != 3 {
		t.Fatalf("ours: %+v", got)
	}
	if _, err := s.SetSender(ctx, teacher, 10, false); err != nil {
		t.Fatal(err)
	}
	// The teacher sends Support's certificate again: the math goes to them,
	// Reading and Writing stays the department's.
	again := send(teacher, "Begona Odam", "4100000011")
	if again.Post != PostAgain || again.ResultID != begona.ResultID || again.Counts[Math].TeacherID != 10 || again.Counts[Math].OfficeID != 7 ||
		again.Counts[English].TeacherID != 0 {
		t.Fatalf("sent again: %+v", again)
	}

	stats := func(f places.Filter) Overview {
		t.Helper()
		ov, err := s.Stats(ctx, scope.Offices{All: true}, Period{Place: f})
		if err != nil {
			t.Fatal(err)
		}
		return ov
	}
	ov := stats(places.Filter{})
	if ov.Totals.Math != 2 || ov.Totals.English != 2 || ov.Totals.NoTeacher != 1 || ov.Totals.Points != 12 || len(ov.Teachers) != 2 {
		t.Errorf("all: %+v %+v", ov.Totals, ov.Teachers)
	}
	if len(ov.Places.Online) != 1 || ov.Places.Online[0].ID != 7 || len(ov.Places.Regions[0].Branches) != 1 || ov.Places.Regions[0].Branches[0].ID != 3 {
		t.Errorf("places: %+v", ov.Places)
	}
	if len(ov.Branches) != 2 || ov.Branches[0].ID != 3 || ov.Branches[0].Region != "Tashkent" || ov.Branches[0].Points != 6 ||
		ov.Branches[1].Department != places.Online || ov.Branches[1].NoTeacher != 1 {
		t.Errorf("branches: %+v", ov.Branches)
	}
	online := stats(places.Filter{Dept: places.Online})
	if online.Totals.Math != 1 || online.Totals.English != 1 || online.Totals.NoTeacher != 1 || len(online.Teachers) != 1 ||
		online.Teachers[0].ID != 10 || online.Teachers[0].Points != 2.5 {
		t.Errorf("online: %+v %+v", online.Totals, online.Teachers)
	}
	if o := stats(places.Filter{Office: 7}); o.Place != (places.Filter{Dept: places.Online, Office: 7}) || o.Totals.Math != 1 {
		t.Errorf("the online office: %+v %+v", o.Place, o.Totals)
	}
	for _, f := range []places.Filter{{Dept: places.Offline}, {Region: tashkent}, {Office: 3}} {
		if o := stats(f); o.Totals.Math != 1 || o.Totals.English != 1 || o.Totals.NoTeacher != 0 || o.Place.Dept != places.Offline {
			t.Errorf("%+v: %+v", f, o.Totals)
		}
	}
	if _, err := s.Stats(ctx, scope.Offices{All: true}, Period{Place: places.Filter{Office: 1}}); err == nil {
		t.Error("a left-out office as a filter")
	}

	// Testbek's Reading and Writing as if taught in a group at Drujba: left
	// out of every figure.
	ours := testbek(t, s)
	if _, err := pool.Exec(ctx, `UPDATE sat_credits SET office_id = 1, office_name = 'DRUJBA' WHERE result_id = $1 AND subject = 'english'`,
		ours); err != nil {
		t.Fatal(err)
	}
	if o := stats(places.Filter{}); o.Totals.English != 1 || len(o.Teachers) != 1 {
		t.Errorf("left out: %+v", o.Totals)
	}
	// By hand.
	credit := func(teacherID, office int32) Detail {
		t.Helper()
		d, err := s.SetCredit(ctx, scope.Offices{All: true}, ours, English, teacherID, office, nil, 0, "boss")
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	if _, err := s.SetCredit(ctx, scope.Offices{All: true}, ours, English, 0, 1, nil, 0, "boss"); err == nil {
		t.Error("credited to a left-out office")
	}
	// To Novza alone: the branch's, no teacher.
	d := credit(0, 3)
	if c := creditOf(d, English); c.TeacherID != nil || c.OfficeID == nil || *c.OfficeID != 3 || !c.Manual {
		t.Errorf("a place alone: %+v", c)
	}
	if o := stats(places.Filter{Office: 3}); o.Totals.English != 1 || o.Totals.NoTeacher != 1 {
		t.Errorf("a place alone: %+v", o.Totals)
	}
	// To Laziz in the Online department.
	d = credit(21, 7)
	if c := creditOf(d, English); c.TeacherID == nil || *c.TeacherID != 21 || c.OfficeID == nil || *c.OfficeID != 7 {
		t.Errorf("a teacher and a place: %+v", c)
	}
	if o := stats(places.Filter{Dept: places.Online}); o.Totals.English != 2 {
		t.Errorf("online by hand: %+v", o.Totals)
	}
	if len(d.Places.Online) != 1 || len(d.Places.Regions) == 0 {
		t.Errorf("the places offered: %+v", d.Places)
	}
	// To nowhere: it counts nowhere, after Match again too.
	credit(0, 0)
	if _, err := s.Rematch(ctx); err != nil {
		t.Fatal(err)
	}
	if o := stats(places.Filter{}); o.Totals.English != 1 {
		t.Errorf("nowhere: %+v", o.Totals)
	}

	// A person's Not ours stays, sent again or matched again.
	if _, err := s.SetStatus(ctx, scope.Offices{All: true}, begona.ResultID, StatusNotOurs, "", "boss"); err != nil {
		t.Fatal(err)
	}
	if got := send(teacher, "Begona Odam", "4100000011"); got.Status != StatusNotOurs {
		t.Errorf("Not ours, sent again: %+v", got)
	}
	if _, err := s.Rematch(ctx); err != nil {
		t.Fatal(err)
	}
	if d, err := s.Result(ctx, scope.Offices{All: true}, begona.ResultID); err != nil || d.Status != StatusNotOurs {
		t.Errorf("Not ours, matched again: %+v %v", d.Item, err)
	}
}

func testbek(t *testing.T, s *Service) int64 {
	t.Helper()
	page, err := s.Results(t.Context(), scope.Offices{All: true}, ListFilter{Query: "Testbek"}, 0)
	if err != nil || len(page.Results) != 1 {
		t.Fatalf("Testbek: %+v %v", page, err)
	}
	return page.Results[0].ID
}

func creditOf(d Detail, subj Subject) ItemCredit {
	for _, c := range d.Credits {
		if c.Subject == string(subj) {
			return c
		}
	}
	return ItemCredit{}
}
