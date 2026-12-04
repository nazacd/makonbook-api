package practice

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/practice/practicedb"
)

// Why ApproveTest leaves a question for an editor.
const (
	leftNoFix     = "The AI found a problem and has no fix for it yet."
	leftPerson    = "The AI says a person must step in: "
	leftCantApply = "The AI's fix can't be applied whole."
	leftInvalid   = "It fails the checks: "
)

// TestApproval is what ApproveTest did with a test's questions.
type TestApproval struct {
	Approved int        `json:"approved"` // approved now
	Fixed    int        `json:"fixed"`    // of those, the ones whose AI fix was applied first
	Left     []LeftSlot `json:"left"`     // still in review, in the test's order
}

// LeftSlot is a question ApproveTest left in review, and why.
type LeftSlot struct {
	ID       string `json:"id"`
	Subject  string `json:"subject"`
	Module   int16  `json:"module"`
	Position int16  `json:"position"`
	Reason   string `json:"reason"`
}

// ApproveTest does an editor's "Apply fix, Save, Approve" for every question
// of the test that is still in review, in by's name. A question nobody has
// edited (version 1) first gets the AI's fix from this test's review: the fix
// step's, else the first review's proposed one; the fix is a version of its
// own (by the AI review), so the history shows it and an editor can undo it.
// A question somebody already edited is approved as it stands. Each question
// passes the checks a save does, in a transaction of its own.
//
// Left in review, with the reason: a red or yellow question the AI has no
// fix for, one where the fix step asks for a person, a fix that can't be
// applied whole, and a question that fails the checks. ErrNotFound if there
// is no such test.
func (s *Service) ApproveTest(ctx context.Context, code, by string) (TestApproval, error) {
	out := TestApproval{Left: []LeftSlot{}}
	db := practicedb.New(s.pool)
	t, err := db.GetTestByCode(ctx, code)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	slots, err := db.TestSlots(ctx, t.ID)
	if err != nil {
		return out, err
	}
	for _, sl := range slots {
		if sl.Status == "approved" {
			continue
		}
		var fixed, approved bool
		var left string
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			fixed, approved, left = false, false, ""
			q := practicedb.New(tx)
			cur, err := q.LockQuestion(ctx, sl.ID)
			if err != nil {
				return err
			}
			if cur.Status == "approved" { // by someone else meanwhile
				return nil
			}
			e, err := editOf(cur)
			if err != nil {
				return err
			}
			if cur.Version == 1 {
				reviews, err := q.QuestionReviews(ctx, sl.ID)
				if err != nil {
					return err
				}
				if e, fixed, left, err = aiFixed(e, cur, reviews, t.Code); err != nil || left != "" {
					return err
				}
			} else {
				e.normalize(cur.Type)
				if bad := e.Validate(cur.Subject, cur.Type); len(bad) > 0 {
					return &InvalidError{Fields: bad}
				}
			}
			if fixed {
				if err := save(ctx, q, cur, e, "ai_fix", AIFixer); err != nil {
					return err
				}
			}
			approved = true
			return q.ApproveQuestion(ctx, practicedb.ApproveQuestionParams{ID: cur.ID, ApprovedBy: optText(by)})
		})
		var invalid *InvalidError
		if errors.As(err, &invalid) {
			fixed, approved, left, err = false, false, leftInvalid+invalidFields(invalid)+".", nil
		}
		if err != nil {
			return out, err
		}
		switch {
		case left != "":
			out.Left = append(out.Left, LeftSlot{
				ID: uuidString(sl.ID), Subject: sl.Subject, Module: sl.Module, Position: sl.Position, Reason: left,
			})
		case approved:
			out.Approved++
			if fixed {
				out.Fixed++
			}
		}
	}
	return out, nil
}

// aiFixed is an unedited question with the AI's fix from test's review (else
// its first review) applied and checked. fixed: the fix changes something;
// left: why the question can't be approved unseen.
func aiFixed(e Edit, cur practicedb.Question, reviews []practicedb.QuestionReviewsRow, test string) (Edit, bool, string, error) {
	var rec struct {
		reviewFields
		ProposedFix json.RawMessage `json:"proposed_fix"`
	}
	if len(reviews) > 0 {
		raw := reviews[0].Record
		for _, r := range reviews {
			if r.Code == test {
				raw = r.Record
			}
		}
		if err := json.Unmarshal(raw, &rec); err != nil {
			return e, false, "", err
		}
	}
	var proposed map[string]json.RawMessage
	_ = json.Unmarshal(rec.ProposedFix, &proposed) // null, or not a set of fields: no proposed fix
	switch {
	case rec.Fix != nil:
		if rec.Fix.NeedsPerson != nil && strings.TrimSpace(*rec.Fix.NeedsPerson) != "" {
			return e, false, leftPerson + strings.TrimSpace(*rec.Fix.NeedsPerson), nil
		}
		if len(rec.Fix.Changes) > 0 && !applyFix(&e, cur.Type, rec.Fix.Changes) {
			return e, false, leftCantApply, nil
		}
		if len(rec.Fix.Changes) > 0 {
			e.Figures = placedFigures(e, rec.Fix.Figures)
		}
	case len(proposed) > 0:
		if !applyFix(&e, cur.Type, proposed) {
			return e, false, leftCantApply, nil
		}
	case cur.AiRisk.String == "red" || cur.AiRisk.String == "yellow":
		return e, false, leftNoFix, nil
	}
	fixed := (rec.Fix != nil && len(rec.Fix.Changes) > 0) || (rec.Fix == nil && len(proposed) > 0)
	e.normalize(cur.Type)
	if bad := e.Validate(cur.Subject, cur.Type); len(bad) > 0 {
		return e, false, "", &InvalidError{Fields: bad}
	}
	return e, fixed, "", nil
}
