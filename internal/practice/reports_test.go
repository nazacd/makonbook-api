package practice

import (
	"errors"
	"strings"
	"testing"
)

func TestReports(t *testing.T) {
	svc, pkg := published(t)
	ctx := t.Context()
	key := "answer_key_wrong"
	in := ReportInput{ID: "3f2b8a6e-1c4d-4e5f-9a0b-1c2d3e4f5a6b", QuestionRef: ref(pkg, "math", 1, 4), Kind: "question", Reason: &key,
		Text: "  B is right, not A. "}

	id, created, err := svc.SendReport(ctx, 11, in)
	if err != nil || !created || id != in.ID {
		t.Fatalf("send: %q %v %v", id, created, err)
	}
	if id, created, err := svc.SendReport(ctx, 11, in); err != nil || created || id != in.ID {
		t.Errorf("sent again: %q %v %v", id, created, err)
	}
	if _, _, err := svc.SendReport(ctx, 12, in); !errors.Is(err, ErrReportTaken) {
		t.Errorf("another student's id: %v", err)
	}

	bad, invalid := "boring", (*ReportError)(nil)
	for name, mod := range map[string]func(*ReportInput){
		"id":          func(in *ReportInput) { in.ID = "x" },
		"kind":        func(in *ReportInput) { in.Kind = "bug" },
		"reason":      func(in *ReportInput) { in.Reason = &bad },
		"too long":    func(in *ReportInput) { in.Text = strings.Repeat("a", MaxReportText+1) },
		"says naught": func(in *ReportInput) { in.Reason, in.Text = nil, "  " },
		"place":       func(in *ReportInput) { in.Position = 30 },
		"question":    func(in *ReportInput) { in.QuestionID = ref(pkg, "math", 1, 5).QuestionID },
	} {
		c := in
		c.ID = "7d1e2f3a-4b5c-4d6e-8f70-8192a3b4c5d6"
		mod(&c)
		if _, _, err := svc.SendReport(ctx, 12, c); !errors.As(err, &invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A technical problem, in the student's words only.
	tech := ReportInput{ID: "0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d", QuestionRef: ref(pkg, "english", 2, 1), Kind: "technical",
		Text: "The calculator didn't open."}
	if _, created, err := svc.SendReport(ctx, 12, tech); err != nil || !created {
		t.Fatalf("technical: %v %v", created, err)
	}

	open, err := svc.Reports(ctx, "open")
	if err != nil || len(open) != 2 || open[0].ID != tech.ID || open[1].Text != "B is right, not A." || open[1].TestTitle == "" ||
		open[1].Student.LastName != "Valiyev" || *open[1].Reason != key || open[1].ResolvedAt != nil || open[0].Reason != nil {
		t.Fatalf("open, newest first: %+v %v", open, err)
	}
	r, err := svc.SetReportStatus(ctx, in.ID, "resolved", "Boss B")
	if err != nil || r.Status != "resolved" || r.ResolvedAt == nil || *r.ResolvedBy != "Boss B" {
		t.Fatalf("resolve: %+v %v", r, err)
	}
	if again, err := svc.SetReportStatus(ctx, in.ID, "resolved", "Someone Else"); err != nil || *again.ResolvedBy != "Boss B" || !again.ResolvedAt.Equal(*r.ResolvedAt) {
		t.Errorf("resolved twice keeps the first: %+v %v", again, err)
	}
	if done, _ := svc.Reports(ctx, "resolved"); len(done) != 1 || done[0].ID != in.ID {
		t.Errorf("resolved: %+v", done)
	}
	if r, err := svc.SetReportStatus(ctx, in.ID, "open", "Boss B"); err != nil || r.Status != "open" || r.ResolvedAt != nil || r.ResolvedBy != nil {
		t.Errorf("reopen: %+v %v", r, err)
	}
	if _, err := svc.SetReportStatus(ctx, "9a8b7c6d-5e4f-4a3b-9c2d-1e0f9a8b7c6d", "resolved", "Boss B"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown report: %v", err)
	}
	if _, err := svc.SetReportStatus(ctx, in.ID, "closed", "Boss B"); !errors.As(err, &invalid) {
		t.Errorf("unknown status: %v", err)
	}
}

// A report from a set of bank questions names the set and the question, not
// a test and a place.
func TestSetReports(t *testing.T) {
	svc, pkg := published(t)
	ctx := t.Context()
	q1, q2, other := ref(pkg, "math", 1, 1).QuestionID, ref(pkg, "math", 1, 2).QuestionID, ref(pkg, "english", 1, 1).QuestionID
	var set, theirs string
	const add = `INSERT INTO roadmap_assessments (student_client_id, lesson_id, kind, question_ids) VALUES ($1, 'l1', 'level_check', $2::uuid[]) RETURNING id::text`
	if err := svc.pool.QueryRow(ctx, add, 11, []string{q1, q2}).Scan(&set); err != nil {
		t.Fatal(err)
	}
	if err := svc.pool.QueryRow(ctx, add, 12, []string{q1}).Scan(&theirs); err != nil {
		t.Fatal(err)
	}
	typo := "typo"
	in := SetReportInput{ID: "5c6d7e8f-9a0b-4c1d-8e2f-3a4b5c6d7e8f", QuestionID: q2, Kind: "question", Reason: &typo, Text: " x is missing "}

	id, created, err := svc.SendSetReport(ctx, 11, set, in)
	if err != nil || !created || id != in.ID {
		t.Fatalf("send: %q %v %v", id, created, err)
	}
	if _, created, err := svc.SendSetReport(ctx, 11, set, in); err != nil || created {
		t.Errorf("sent again: %v %v", created, err)
	}
	if _, _, err := svc.SendSetReport(ctx, 12, theirs, in); !errors.Is(err, ErrReportTaken) {
		t.Errorf("another student's id: %v", err)
	}
	fresh := in
	fresh.ID = "6d7e8f9a-0b1c-4d2e-9f3a-4b5c6d7e8f9a"
	if _, _, err := svc.SendSetReport(ctx, 12, set, fresh); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else's set: %v", err)
	}
	if _, _, err := svc.SendSetReport(ctx, 11, "nope", fresh); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such set: %v", err)
	}
	invalid := (*ReportError)(nil)
	for name, mod := range map[string]func(*SetReportInput){
		"not in the set": func(in *SetReportInput) { in.QuestionID = other },
		"no question":    func(in *SetReportInput) { in.QuestionID = "" },
		"kind":           func(in *SetReportInput) { in.Kind = "bug" },
		"says naught":    func(in *SetReportInput) { in.Reason, in.Text = nil, "" },
	} {
		c := fresh
		mod(&c)
		if _, _, err := svc.SendSetReport(ctx, 11, set, c); !errors.As(err, &invalid) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Next to a report from a test in the admins' list.
	key := "answer_key_wrong"
	if _, _, err := svc.SendReport(ctx, 11, ReportInput{ID: "7e8f9a0b-1c2d-4e3f-8a4b-5c6d7e8f9a0b", QuestionRef: ref(pkg, "math", 1, 4), Kind: "question", Reason: &key}); err != nil {
		t.Fatal(err)
	}
	open, err := svc.Reports(ctx, "open")
	if err != nil || len(open) != 2 {
		t.Fatalf("open: %+v %v", open, err)
	}
	fromTest, fromSet := open[0], open[1]
	if fromSet.ID != in.ID || fromSet.SetKind == nil || *fromSet.SetKind != "level_check" || fromSet.Test != nil || fromSet.Version != nil ||
		fromSet.Module != nil || fromSet.Position != nil || fromSet.Subject != "math" || fromSet.QuestionID != q2 || fromSet.TestTitle != "" || fromSet.Text != "x is missing" {
		t.Errorf("from a set: %+v", fromSet)
	}
	if fromTest.SetKind != nil || fromTest.Test == nil || *fromTest.Test != pkg.Code || fromTest.Position == nil || *fromTest.Position != 4 || fromTest.Version == nil {
		t.Errorf("from a test: %+v", fromTest)
	}
	// The set goes (a discarded practice set); the report stays.
	if _, err := svc.pool.Exec(ctx, `DELETE FROM roadmap_assessments WHERE id = $1`, set); err != nil {
		t.Fatal(err)
	}
	if r, err := svc.SetReportStatus(ctx, in.ID, "resolved", "Boss B"); err != nil || r.Status != "resolved" || *r.SetKind != "level_check" {
		t.Errorf("resolved after the set went: %+v %v", r, err)
	}
}
