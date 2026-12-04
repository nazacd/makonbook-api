package practice

import (
	"errors"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

func TestApproveTest(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	svc := NewService(pool, nil)
	fix := func(changes map[string]any) map[string]any {
		return map[string]any{"kinds": []string{"corrected"}, "changes": changes, "note": "x"}
	}
	day := review(t, "DAY 5", func(subject string, module, n int, rec map[string]any) {
		if subject != "math" || module != 1 {
			return
		}
		switch n {
		case 1: // red, with a fix that also changes the key
			rec["risk"], rec["fix"] = "red", fix(map[string]any{"stem": "Fixed red?", "key": "C"})
		case 2: // the fix step hasn't run and nothing was proposed
			rec["risk"] = "yellow"
		case 3: // only the first review's proposed fix
			rec["risk"], rec["proposed_fix"] = "yellow", map[string]any{"stem": "Proposed fix?"}
		case 4:
			rec["risk"], rec["fix"] = "red", map[string]any{"kinds": []string{}, "changes": map[string]any{}, "needs_person": "Replace the photo.", "note": "x"}
		case 5: // the fixed question fails the checks
			rec["risk"], rec["fix"] = "yellow", fix(map[string]any{"stem": " "})
		case 6: // a field a multiple-choice question doesn't have
			rec["risk"], rec["fix"] = "yellow", fix(map[string]any{"accepted": []string{"4"}})
		case 7: // nothing to change: approved as it is
			rec["risk"], rec["fix"] = "yellow", map[string]any{"kinds": []string{}, "changes": map[string]any{}, "note": "x"}
		case 8: // an editor's own version: the fix isn't applied over it
			rec["risk"], rec["fix"] = "red", fix(map[string]any{"stem": "Not applied?"})
		case 9: // a grid-in whose fix changes the accepted answers
			rec["type"], rec["choices"], rec["key"], rec["accepted"] = "grid_in", nil, "3", []string{"3"}
			rec["risk"], rec["fix"] = "red", fix(map[string]any{"accepted": []string{"4", "4.0"}})
		}
	})
	if _, err := (Importer{Pool: pool}).Import(ctx, load(t, day), false); err != nil {
		t.Fatal(err)
	}
	idOf := func(n string) string {
		t.Helper()
		var id string
		err := pool.QueryRow(ctx, `SELECT r.question_id::text FROM question_ai_reviews r WHERE r.qid = $1`, "math-m1-"+n).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	edited, err := svc.Question(ctx, idOf("08"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, edited.ID, "Editor", Edit{
		BaseVersion: 1, Stem: "The editor's own?", Choices: edited.Choices, Correct: deref(edited.Correct),
		Explanation: edited.Explanation, Domain: edited.Domain, Skill: edited.Skill, Difficulty: deref(edited.Difficulty),
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.ApproveTest(ctx, "DAY99", "Boss"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown test: %v", err)
	}
	res, err := svc.ApproveTest(ctx, "DAY5", "Boss")
	if err != nil {
		t.Fatal(err)
	}
	if res.Approved != 5 || res.Fixed != 3 {
		t.Errorf("approved %d, fixed %d; want 5 and 3", res.Approved, res.Fixed)
	}
	left := map[int16]string{}
	for _, l := range res.Left {
		if l.Subject != "math" || l.Module != 1 {
			t.Errorf("left %+v", l)
		}
		left[l.Position] = l.Reason
	}
	want := map[int16]string{2: leftNoFix, 4: leftPerson + "Replace the photo.", 5: leftInvalid + "stem.", 6: leftCantApply}
	if len(left) != len(want) {
		t.Errorf("left: %v", left)
	}
	for pos, w := range want {
		if left[pos] != w {
			t.Errorf("question %d: %q, want %q", pos, left[pos], w)
		}
	}

	type row struct {
		status, stem, by, source string
		version                  int32
	}
	get := func(n string) row {
		t.Helper()
		var r row
		err := pool.QueryRow(ctx, `
			SELECT q.status, q.stem, coalesce(q.approved_by, ''), q.version,
			       (SELECT source FROM question_versions v WHERE v.question_id = q.id ORDER BY version DESC LIMIT 1)
			FROM questions q WHERE q.id = $1`, idOf(n)).Scan(&r.status, &r.stem, &r.by, &r.version, &r.source)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	for n, w := range map[string]row{
		"01": {"approved", "Fixed red?", "Boss", "ai_fix", 2},
		"03": {"approved", "Proposed fix?", "Boss", "ai_fix", 2},
		"07": {"approved", "Question math-m1-07 of DAY 5?", "Boss", "import", 1},
		"08": {"approved", "The editor's own?", "Boss", "editor", 2},
		"02": {"review", "Question math-m1-02 of DAY 5?", "", "import", 1},
		"05": {"review", "Question math-m1-05 of DAY 5?", "", "import", 1},
	} {
		if got := get(n); got != w {
			t.Errorf("question %s: %+v, want %+v", n, got, w)
		}
	}
	q1, err := svc.Question(ctx, idOf("01"))
	if err != nil {
		t.Fatal(err)
	}
	if deref(q1.Correct) != "C" {
		t.Errorf("question 1's key: %v", q1.Correct)
	}
	q9, err := svc.Question(ctx, idOf("09"))
	if err != nil {
		t.Fatal(err)
	}
	if q9.Status != "approved" || strings.Join(q9.Accepted, ",") != "4,4.0" {
		t.Errorf("question 9: %s %v", q9.Status, q9.Accepted)
	}

	// Again: nothing new to approve, the same four are still left.
	again, err := svc.ApproveTest(ctx, "DAY5", "Boss")
	if err != nil {
		t.Fatal(err)
	}
	if again.Approved != 0 || again.Fixed != 0 || len(again.Left) != 4 {
		t.Errorf("second run: %+v", again)
	}
	sum, err := svc.Test(ctx, "DAY5")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Approved != sum.Questions-4 || sum.Open {
		t.Errorf("the test: %d of %d approved, open %v", sum.Approved, sum.Questions, sum.Open)
	}
}
