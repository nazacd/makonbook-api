package satresults

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// fakeHH is a made-up branch (school's groups): Testbek studies math with
// teacher 10 and English with teachers 20 then 21; Kechikkan joined after
// the test.
type fakeHH struct{}

func (fakeHH) GetTeachers(context.Context) ([]hollihop.Teacher, error) {
	return []hollihop.Teacher{{ID: 10, FirstName: "Sanjar", LastName: "Ustoz"}, {ID: 21, FirstName: "Laziz", LastName: "Ustoz"},
		{ID: 99, FirstName: "Yangi", LastName: "Ustoz"}}, nil // 99 has no groups
}

func (fakeHH) GetEdUnits(context.Context) ([]hollihop.EdUnit, error) {
	return school().units(), nil
}

func (fakeHH) GetStudents(context.Context, string) ([]hollihop.Student, string, error) {
	return []hollihop.Student{{ClientID: 1, FirstName: "TESTBEK", LastName: "SINOVOV"}, {ClientID: 2, FirstName: "Kechikkan", LastName: "Bola"}}, "", nil
}

func (fakeHH) GetEnrollmentHistory(_ context.Context, id int32) ([]hollihop.EdUnitStudent, error) {
	all := []hollihop.EdUnitStudent{
		{EdUnitID: 1, StudentClientID: 1, BeginDate: "2025-12-01"},
		{EdUnitID: 2, StudentClientID: 1, BeginDate: "2025-10-01"},
		{EdUnitID: 1, StudentClientID: 2, BeginDate: "2026-04-01"},
	}
	var out []hollihop.EdUnitStudent
	for _, e := range all {
		if id == 0 || e.StudentClientID == id {
			out = append(out, e)
		}
	}
	return out, nil
}

func (g *Groups) units() []hollihop.EdUnit {
	var out []hollihop.EdUnit
	for id := int32(1); id <= 5; id++ {
		out = append(out, g.byID[id])
	}
	return out
}

func TestIngest(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	const chat = -1002603006385
	cert := func(msg int64, data []byte) Certificate {
		return Certificate{Source: SourceTelegram, ChatID: chat, MessageID: msg, SenderID: 555, SenderName: "Sanjar",
			PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: data}
	}
	ingest := func(c Certificate) Ingested {
		t.Helper()
		got, err := s.Ingest(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	// College Board's own PDF of our student: counted for both teachers.
	good := fakePDF(goodPaper())
	got := ingest(cert(1, good))
	if got.Post != PostNew || got.Status != StatusCounted || got.Counts[Math].TeacherID != 10 || got.Counts[English].TeacherID != 21 {
		t.Fatalf("counted: %+v", got)
	}
	first := got.ResultID
	// The same message read twice; the same sitting sent again.
	if got := ingest(cert(1, good)); !got.Before || got.ResultID != first {
		t.Errorf("read twice: %+v", got)
	}
	resaved := goodPaper()
	resaved.producer = "Microsoft: Print To PDF"
	if got := ingest(cert(2, fakePDF(resaved))); got.Post != PostAgain || got.ResultID != first {
		t.Errorf("again: %+v", got)
	}
	// A picture of it in the history, without the locator: the same sitting.
	pic := Certificate{Source: SourceImport, ChatID: chat, MessageID: 3, SenderID: 777, PostedAt: now, Name: "photo.jpg", Mime: "image/jpeg",
		Data: []byte("a picture"), Read: &Report{Name: "Testbek Sinovov", TestDate: d("2026-03-14"), Total: 1550, ReadingWriting: 750, Math: 800}}
	if got := ingest(pic); got.Post != PostAgain || got.ResultID != first {
		t.Errorf("a picture of it: %+v", got)
	}

	// From the bot, only College Board's own file counts.
	other := goodPaper()
	other.locator, other.producer = "4100000002", "Microsoft: Print To PDF"
	if got := ingest(cert(4, fakePDF(other))); got.Status != StatusRejected || got.Post != PostNew {
		t.Errorf("resaved from the bot: %+v", got)
	}
	// A student who joined after the test, and a name nobody has: the
	// Online department's, with no teacher (the account has none).
	late := goodPaper()
	late.name, late.locator = "Kechikkan Bola", "4100000003"
	if got := ingest(cert(5, fakePDF(late))); got.Status != StatusCounted || got.Match != Online ||
		got.Counts[Math].TeacherID != 0 || got.Counts[English].TeacherID != 0 || got.Counts[Math].OfficeName != "Online" ||
		got.Points[Math] != 2.5 || got.Points[English] != 3.5 {
		t.Errorf("joined later: %+v", got)
	}
	stranger := goodPaper()
	stranger.name, stranger.locator = "Begona Odam", "4100000004"
	if got := ingest(cert(6, fakePDF(stranger))); got.Status != StatusCounted || got.Match != Online || len(got.Counts) != 2 {
		t.Errorf("a stranger: %+v", got)
	}
	// Not a report.
	if got := ingest(cert(7, []byte("%PDF-1.4 nothing"))); got.Post != PostUnreadable {
		t.Errorf("unreadable: %+v", got)
	}

	// A picture with no name from the history: the sender's teacher, when
	// known; else a person decides.
	nameless := func(msg int64, math int, teacher *SenderTeacher) Ingested {
		return ingest(Certificate{Source: SourceImport, ChatID: chat, MessageID: msg, SenderID: 888, PostedAt: now, Name: "p.jpg",
			Mime: "image/jpeg", Data: []byte{byte(msg)}, Teacher: teacher,
			Read: &Report{TestDate: d("2026-03-14"), Total: 600 + math, ReadingWriting: 600, Math: math}})
	}
	if got := nameless(8, 780, &SenderTeacher{TeacherID: 10, Subject: Math}); got.Status != StatusCounted || got.Counts[Math].GroupID != 1 {
		t.Errorf("by the sender: %+v", got)
	}
	if got := nameless(9, 790, nil); got.Status != StatusReview {
		t.Errorf("no teacher known: %+v", got)
	}
	// A picture a person found edited.
	if got := ingest(Certificate{Source: SourceImport, ChatID: chat, MessageID: 10, PostedAt: now, Name: "f.jpg", Mime: "image/jpeg",
		Data: []byte("forged"), Problems: []string{"a range that doesn't fit"},
		Read: &Report{Name: "Testbek Sinovov", TestDate: d("2026-03-14"), Total: 1590, ReadingWriting: 790, Math: 800}}); got.Status != StatusRejected {
		t.Errorf("edited picture: %+v", got)
	}

	// The statistics: Testbek in both subjects, the nameless picture in
	// math, the two Online students in both with no teacher. Points: Math
	// 800 2.5, 780 1.5; Reading and Writing 750 3.5.
	ov, err := s.Stats(ctx, scope.Offices{All: true}, Period{})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Totals.Math != 4 || ov.Totals.English != 3 || ov.Totals.Teachers != 2 || ov.Totals.NoTeacher != 4 ||
		ov.Totals.Points != 19.5 || ov.Review != 1 {
		t.Errorf("stats: %+v review %d", ov.Totals, ov.Review)
	}
	// Ranked by points: Sanjar (math 800 and 780: 4), then Laziz (750: 3.5).
	if len(ov.Teachers) != 2 || ov.Teachers[0].ID != 10 || ov.Teachers[0].Points != 4 || ov.Teachers[0].MathPoints != 4 ||
		ov.Teachers[1].ID != 21 || ov.Teachers[1].Points != 3.5 || ov.Teachers[1].EnglishPoints != 3.5 {
		t.Errorf("rating: %+v", ov.Teachers)
	}
	if m := ov.Scores.Math; len(m) != 4 || m[0].Score != 770 || m[3].Points != 2.5 || m[3].Count != 3 {
		t.Errorf("math scores: %+v", m)
	}
	// Other points: Reading and Writing from 760, a point a score: the 750s
	// no longer count.
	if _, err := s.SavePoints(ctx, PointsTable{English: []PointRow{{760, 1}}, Math: []PointRow{{770, 1}}}, "boss"); err != nil {
		t.Fatal(err)
	}
	if ov, err := s.Stats(ctx, scope.Offices{All: true}, Period{}); err != nil || ov.Totals.English != 0 || ov.Totals.Math != 4 ||
		ov.Totals.Points != 4 || ov.Thresholds != (Thresholds{Math: 770, English: 760}) {
		t.Errorf("points: %+v %+v %v", ov.Totals, ov.Thresholds, err)
	}
	for _, bad := range []PointsTable{
		{English: []PointRow{{760, 1}}},
		{English: []PointRow{{765, 1}}, Math: []PointRow{{770, 1}}},
		{English: []PointRow{{760, 0}}, Math: []PointRow{{770, 1}}},
		{English: []PointRow{{760, 1.234}}, Math: []PointRow{{770, 1}}},
		{English: []PointRow{{760, 1}, {760, 2}}, Math: []PointRow{{770, 1}}},
	} {
		if _, err := s.SavePoints(ctx, bad, "boss"); err == nil {
			t.Errorf("points saved: %+v", bad)
		}
	}
	// A branch admin of another branch sees none of it.
	if ov, err := s.Stats(ctx, scope.Offices{IDs: []int32{99}}, Period{}); err != nil || ov.Totals.Math != 0 {
		t.Errorf("another branch: %+v %v", ov.Totals, err)
	}
	// The bands: every student of ours by their best, points or not
	// (Testbek and the two Online students 1550 with Math 800 and English
	// 750; the nameless picture 1380, credited in math at 780).
	ov, err = s.Stats(ctx, scope.Offices{All: true}, Period{From: d("2026-01-01"), To: d("2026-12-09")})
	if err != nil {
		t.Fatal(err)
	}
	b := ov.Bands
	if b.Students != 4 || b.Average != 1508 || b.Total[0].Count != 3 || b.Total[2].Count != 1 ||
		b.Math[0].Count != 3 || b.Math[1].Count != 1 || b.English[0].Count != 0 || b.English[1].Count != 3 {
		t.Errorf("bands: %+v", b)
	}
	// The same days a year earlier: nothing then.
	if c := ov.Compare; c == nil || c.From != "2025-01-01" || c.To != "2025-12-09" || c.Bands.Students != 0 || c.Totals.Math != 0 {
		t.Errorf("compare: %+v", c)
	}
	for _, tr := range ov.Teachers {
		if tr.Before == nil || *tr.Before != 0 {
			t.Errorf("teacher %d before: %v", tr.ID, tr.Before)
		}
	}
	if len(ov.Years) != 1 || ov.Years[0] != (Year{Year: 2026, Students: 4, Math: 4, Points: 4, Perfect: 3, Top: 3, Average: 1508}) {
		t.Errorf("years: %+v", ov.Years)
	}
	// All time: no comparison.
	if ov, err := s.Stats(ctx, scope.Offices{All: true}, Period{}); err != nil || ov.Compare != nil || ov.Teachers[0].Before != nil {
		t.Errorf("all time compares: %+v %v", ov.Compare, err)
	}
}

// An account's teacher, set by a person, takes its pictures with no name
// with it at once; Nobody sends them back to review.
func TestSenderTeacher(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	const sender = 888
	var ids []int64
	for msg := int64(1); msg <= 2; msg++ {
		got, err := s.Ingest(ctx, Certificate{Source: SourceImport, ChatID: -1002603006385, MessageID: msg, SenderID: sender, SenderName: "Xodim",
			PostedAt: now, Name: "p.jpg", Mime: "image/jpeg", Data: []byte{byte(msg)},
			Read: &Report{TestDate: d("2026-03-14"), Total: 1380 + int(msg)*10, ReadingWriting: 600, Math: 780 + int(msg)*10}})
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != StatusReview {
			t.Fatalf("no teacher known yet: %+v", got)
		}
		ids = append(ids, got.ResultID)
	}
	status := func(want string, teacher int32) {
		t.Helper()
		for _, id := range ids {
			d, err := s.Result(ctx, scope.Offices{All: true}, id)
			if err != nil {
				t.Fatal(err)
			}
			var math int32
			for _, c := range d.Credits {
				if c.Subject == string(Math) && c.TeacherID != nil {
					math = *c.TeacherID
				}
			}
			if d.Status != want || math != teacher {
				t.Errorf("result %d: %s, math credited to %d; want %s, %d", id, d.Status, math, want, teacher)
			}
		}
	}

	got, err := s.SetSender(ctx, sender, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Changed != 2 {
		t.Errorf("a teacher chosen: %d changed, want 2", got.Changed)
	}
	status(StatusCounted, 10)
	if n, err := s.Rematch(ctx); err != nil || n != 0 {
		t.Errorf("Match again after it: %d changed, %v", n, err)
	}
	status(StatusCounted, 10)

	if got, err = s.SetSender(ctx, sender, 0, false); err != nil || got.Changed != 2 {
		t.Fatalf("nobody: %+v, %v", got.Changed, err)
	}
	status(StatusReview, 0)
	// Worked out from the account's results: it has none with a name.
	if got, err = s.SetSender(ctx, sender, 0, true); err != nil || got.Changed != 0 {
		t.Fatalf("worked out: %+v, %v", got.Changed, err)
	}
	status(StatusReview, 0)
}

// A name HolliHop doesn't have is an Online student (spec 37.4): with no
// teacher while the account that sent it has none, the account's teacher's
// once it has one; HolliHop's own students still go by their groups, and a
// person's Not ours stays. The teachers here aren't in MakonBook's
// teachers (they left before it kept them): they still get portraits, and
// a merged record hands its portrait over.
func TestOnline(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	const sender = 555
	n := int64(0)
	send := func(name, locator string) Ingested {
		t.Helper()
		p := goodPaper()
		p.name, p.locator = name, locator
		n++
		got, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: n, SenderID: sender,
			SenderName: "Sanjar", PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: fakePDF(p)})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	ours := send("Testbek Sinovov", "4100000001")
	stranger := send("Begona Odam", "4100000002")
	late := send("Kechikkan Bola", "4100000005")    // in HolliHop, but joined after the test
	partly := send("Testbek Sinoyev", "4100000006") // only partly alike to Testbek Sinovov
	for _, got := range []Ingested{stranger, late, partly} {
		if got.Status != StatusCounted || got.Match != Online || got.Counts[Math].TeacherID != 0 || got.Counts[English].TeacherID != 0 {
			t.Fatalf("before: %+v", got)
		}
	}
	if ours.Match != Matched {
		t.Fatalf("ours: %+v", ours)
	}
	// Before the account has a teacher, a person marks a partly alike name
	// Not ours, and a matched one too.
	marked := send("Testbek Sinoyev", "4100000007")
	kept := send("Testbek Sinovov", "4100000008")
	for _, id := range []int64{marked.ResultID, kept.ResultID} {
		if _, err := s.SetStatus(ctx, scope.Offices{All: true}, id, StatusNotOurs, "", "office"); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := s.Rematch(ctx); err != nil || changed != 0 {
		t.Errorf("Match again with no teacher: %d changed, %v", changed, err)
	}

	// The office links the account to Sanjar (math): the stranger, the one
	// who joined later and the partly alike name count for him in math, the
	// other subject staying the department's; a person's Not ours stays.
	if got, err := s.SetSender(ctx, sender, 10, false); err != nil || got.Changed != 3 {
		t.Fatalf("linked: %+v %v", got.Changed, err)
	}
	for _, id := range []int64{late.ResultID, partly.ResultID} {
		if d, err := s.Result(ctx, scope.Offices{All: true}, id); err != nil || d.Status != StatusCounted || d.Match != string(Online) || d.ReviewedBy != "" {
			t.Errorf("result %d, linked: %+v %v", id, d.Item, err)
		}
	}
	for _, id := range []int64{marked.ResultID, kept.ResultID} {
		if d, err := s.Result(ctx, scope.Offices{All: true}, id); err != nil || d.Status != StatusNotOurs || d.ReviewedBy != "office" {
			t.Errorf("a person's Not ours: %+v %v", d.Item, err)
		}
	}
	d, err := s.Result(ctx, scope.Offices{All: true}, stranger.ResultID)
	if err != nil {
		t.Fatal(err)
	}
	credited := map[string]ItemCredit{}
	for _, c := range d.Credits {
		credited[c.Subject] = c
	}
	if m, e := credited[string(Math)], credited[string(English)]; d.Status != StatusCounted || d.Match != string(Online) ||
		m.TeacherID == nil || *m.TeacherID != 10 || m.OfficeName != "Online" || m.GroupName != "" ||
		e.TeacherID != nil || e.OfficeName != "Online" || !e.Reaches {
		t.Fatalf("online: %+v", d.Item)
	}
	// A new one from the account is online at once; HolliHop's student still
	// goes by their groups.
	if got := send("Yana Begona", "4100000003"); got.Status != StatusCounted || got.Match != Online || got.Counts[Math].TeacherID != 10 ||
		got.Counts[English].TeacherID != 0 {
		t.Errorf("new online: %+v", got)
	}
	if got := send("Testbek Sinovov", "4100000004"); got.Match != Matched || got.Counts[English].TeacherID != 21 {
		t.Errorf("HolliHop first: %+v", got)
	}
	if changed, err := s.Rematch(ctx); err != nil || changed != 0 {
		t.Errorf("Match again: %d changed, %v", changed, err)
	}
	// The same in the background, as the admin panel starts it.
	if run := s.RematchStatus(); run.State != RematchIdle {
		t.Errorf("before any: %+v", run)
	}
	s.StartRematch()
	var run RematchRun
	for range 400 {
		if run = s.RematchStatus(); run.State == RematchDone || run.State == RematchFailed {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if run.State != RematchDone || run.Total == 0 || run.Done != run.Total || run.Changed != 0 || run.FinishedAt == nil {
		t.Errorf("in the background: %+v", run)
	}

	// Portraits: Laziz (21) has results but no teachers row; his record is
	// then merged into Sanjar's, who has none: it goes with it.
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if to, err := s.SetPortrait(ctx, 21, b.Bytes()); err != nil || to != 21 {
		t.Fatalf("portrait: %d %v", to, err)
	}
	list, err := s.Portraits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "Laziz Ustoz" || list[0].PortraitURL == nil || !list[0].Credited || list[0].Employed {
		t.Fatalf("portraits: %+v", list)
	}
	if _, err := s.Merge(ctx, 21, 10, "boss"); err != nil {
		t.Fatal(err)
	}
	list, err = s.Portraits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != 10 || list[0].PortraitURL == nil {
		t.Fatalf("merged: %+v", list)
	}
	ov, err := s.Stats(ctx, scope.Offices{All: true}, Period{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Teachers) != 1 || ov.Teachers[0].ID != 10 || ov.Teachers[0].PhotoURL == nil || *ov.Teachers[0].PhotoURL != *list[0].PortraitURL {
		t.Errorf("board: %+v", ov.Teachers)
	}

}

// A teacher whose groups are all under a record merged into them teaches
// what that record taught: an account linked to them counts online.
func TestSenderMergedTeacher(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	s := NewService(pool, fakeHH{})
	s.now = func() time.Time { return now }
	if _, err := s.Merge(ctx, 10, 99, "boss"); err != nil { // Sanjar's groups are under 10; 99 has none
		t.Fatal(err)
	}
	p := goodPaper()
	p.name, p.locator = "Begona Odam", "4100000006"
	got, err := s.Ingest(ctx, Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: 1, SenderID: 777,
		SenderName: "Xuzayfa", PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: fakePDF(p)})
	if err != nil || got.Status != StatusCounted || got.Match != Online || got.Counts[Math].TeacherID != 0 {
		t.Fatalf("before: %+v %v", got, err)
	}
	if ch, err := s.SetSender(ctx, 777, 99, false); err != nil || ch.Changed != 1 {
		t.Fatalf("linked: %+v %v", ch, err)
	}
	d, err := s.Result(ctx, scope.Offices{All: true}, got.ResultID)
	if err != nil {
		t.Fatal(err)
	}
	var math *int32
	for _, c := range d.Credits {
		if c.Subject == string(Math) {
			math = c.TeacherID
		}
	}
	if d.Status != StatusCounted || d.Match != string(Online) || math == nil || *math != 99 {
		t.Errorf("online for 99: %+v", d)
	}
}
