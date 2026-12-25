// Package permissions keeps what a person answered once in the app: whether
// what they write may go to the AI company behind Mako and the check of chat
// (spec 44.1), and which edition of the Arena chat's rules they accepted
// (44.3). Nobody who wasn't asked is held to anything: the web and older apps
// don't ask.
package permissions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nazacd/makonbook-api/internal/permissions/permissionsdb"
)

// ErrAIRefused: the person doesn't want what they write to go to the AI.
var ErrAIRefused = errors.New("you chose not to let the AI read what you write; you can change this in your settings")

// CodeAINotAllowed is ErrAIRefused's code (403; see api/openapi.yaml).
const CodeAINotAllowed = "ai_not_allowed"

// AI is a person's answer about the AI; Allowed is nil until they are asked.
type AI struct {
	Allowed    *bool      `json:"allowed"`
	AnsweredAt *time.Time `json:"answered_at"`
}

// ChatRules is the latest edition of the chat's rules a person accepted; nil: none.
type ChatRules struct {
	Version    *int32     `json:"version"`
	AcceptedAt *time.Time `json:"accepted_at"`
}

// Of is what a person answered.
func Of(ctx context.Context, db permissionsdb.DBTX, kind string, id int32) (AI, ChatRules, error) {
	rows, err := permissionsdb.New(db).Answers(ctx, permissionsdb.AnswersParams{PersonKind: kind, PersonID: id})
	if err != nil {
		return AI{}, ChatRules{}, fmt.Errorf("permissions: %w", err)
	}
	var ai AI
	var rules ChatRules
	for _, r := range rows {
		at := r.AnsweredAt.Time.UTC()
		if r.What == "ai" {
			ai = AI{Allowed: &r.Allowed, AnsweredAt: &at}
		} else {
			rules = ChatRules{Version: &r.Version, AcceptedAt: &at}
		}
	}
	return ai, rules, nil
}

// SetAI stores a person's answer about the AI.
func SetAI(ctx context.Context, db permissionsdb.DBTX, kind string, id int32, allowed bool) error {
	return permissionsdb.New(db).SetAI(ctx, permissionsdb.SetAIParams{PersonKind: kind, PersonID: id, Allowed: allowed})
}

// AcceptChatRules stores that a person accepted an edition of the chat's rules.
func AcceptChatRules(ctx context.Context, db permissionsdb.DBTX, kind string, id, version int32) error {
	return permissionsdb.New(db).AcceptChatRules(ctx, permissionsdb.AcceptChatRulesParams{PersonKind: kind, PersonID: id, Version: version})
}

// AIRefused: the person said no. Not asked is not a no.
func AIRefused(ctx context.Context, db permissionsdb.DBTX, kind string, id int32) (bool, error) {
	return permissionsdb.New(db).AIRefused(ctx, permissionsdb.AIRefusedParams{PersonKind: kind, PersonID: id})
}

// AIRefusedAmong are those of the given people who said no.
func AIRefusedAmong(ctx context.Context, db permissionsdb.DBTX, kind string, ids []int32) (map[int32]bool, error) {
	if len(ids) == 0 {
		return map[int32]bool{}, nil
	}
	rows, err := permissionsdb.New(db).AIRefusedAmong(ctx, permissionsdb.AIRefusedAmongParams{PersonKind: kind, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("permissions: %w", err)
	}
	out := make(map[int32]bool, len(rows))
	for _, id := range rows {
		out[id] = true
	}
	return out, nil
}

// Move gives one account's answers, and its texts waiting for a person, to the
// account it is folded into (spec 21.4), inside the caller's transaction. A no
// stays a no, whichever of the two said it. Enrolling and joining an office
// account to its card move them by the database's triggers (00097).
func Move(ctx context.Context, db permissionsdb.DBTX, fromKind string, fromID int32, toKind string, toID int32) error {
	if err := permissionsdb.New(db).MoveAnswers(ctx, permissionsdb.MoveAnswersParams{ToKind: toKind, ToID: toID, FromKind: fromKind, FromID: fromID}); err != nil {
		return fmt.Errorf("move the permissions: %w", err)
	}
	return nil
}

// Delete forgets a deleted account's answers.
func Delete(ctx context.Context, db permissionsdb.DBTX, kind string, id int32) error {
	if err := permissionsdb.New(db).DeleteAnswers(ctx, permissionsdb.DeleteAnswersParams{PersonKind: kind, PersonID: id}); err != nil {
		return fmt.Errorf("delete the permissions: %w", err)
	}
	return nil
}
