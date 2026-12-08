package practice

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/practice/practicedb"
)

// ReportFixer is the name on the versions the AI makes when the teachers'
// group agrees a student's report is genuine (spec 9.6).
const ReportFixer = "AI fix of a reported issue"

// ApplyReportFix applies the AI's fix of a reported issue to the question, as
// the version the group voted on, at once: a new version by ReportFixer. An
// approved question stays approved (approvedBy), so the next publish carries
// the fix to students. changes is in the AI review's fix format
// ({"stem": "…"}, {"choices.B": "…"}, {"key": "C"}, {"accepted": […]},
// {"passage": "…"}, {"explanation": "…"}). It returns the new version and
// the content before the fix. ErrConflict if the question changed since the
// vote; *InvalidError if the fix names fields the question doesn't have or
// leaves it failing the checks a save runs.
func (s *Service) ApplyReportFix(ctx context.Context, id string, version int32, changes map[string]json.RawMessage, approvedBy string) (int32, Edit, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return 0, Edit{}, ErrNotFound
	}
	var before Edit
	var next int32
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := practicedb.New(tx)
		cur, err := q.LockQuestion(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if cur.Version != version {
			return ErrConflict
		}
		e, err := editOf(cur)
		if err != nil {
			return err
		}
		before = e
		before.Choices = copyChoices(e.Choices)
		before.Accepted = append([]string(nil), e.Accepted...)
		if !applyFix(&e, cur.Type, changes) {
			return &InvalidError{Fields: map[string]string{"fix": "the fix names fields this question doesn't have"}}
		}
		if err := save(ctx, q, cur, e, "report_fix", ReportFixer); err != nil {
			return err
		}
		next = cur.Version + 1
		if cur.Status == "approved" {
			return q.ApproveQuestion(ctx, practicedb.ApproveQuestionParams{ID: uid, ApprovedBy: optText(approvedBy)})
		}
		return nil
	})
	if err != nil {
		return 0, Edit{}, err
	}
	return next, before, nil
}
