package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nazacd/makonbook-api/internal/auth/authdb"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
)

// What a person answers once in the app (spec 44): whether the AI may read
// what they write, and the chat's rules; and their names, which wait for a
// person while the AI may not read them.

// WithAIAllowed is told of a student who lets the AI read what they write
// again after a no, inside the transaction that stores it (the courses keep
// homework done meanwhile as done).
func (s *Service) WithAIAllowed(f func(ctx context.Context, tx pgx.Tx, student int32) error) *Service {
	s.aiAllowed = f
	return s
}

// SetAIPermission stores whether the AI may read what a person writes.
func (s *Service) SetAIPermission(ctx context.Context, pr Principal, allowed bool) error {
	return postgres.InTx(ctx, s.db, func(tx pgx.Tx) error {
		id, err := holdPerson(ctx, tx, pr.Kind, pr.ID)
		if err != nil {
			return err
		}
		if allowed && pr.Kind == people.KindStudent && s.aiAllowed != nil {
			refused, err := permissions.AIRefused(ctx, tx, pr.Kind, id)
			if err != nil {
				return err
			}
			if refused {
				if err := s.aiAllowed(ctx, tx, id); err != nil {
					return err
				}
			}
		}
		return permissions.SetAI(ctx, tx, pr.Kind, id, allowed)
	})
}

// AcceptChatRules stores the edition of the chat's rules a person accepted.
func (s *Service) AcceptChatRules(ctx context.Context, pr Principal, version int32) error {
	return postgres.InTx(ctx, s.db, func(tx pgx.Tx) error {
		id, err := holdPerson(ctx, tx, pr.Kind, pr.ID)
		if err != nil {
			return err
		}
		return permissions.AcceptChatRules(ctx, tx, pr.Kind, id, version)
	})
}

// DecideName is the office's word on a name that waited (moderation.Decider):
// accepted, the person has it.
func (s *Service) DecideName(ctx context.Context, w moderation.Waiting, accept bool) error {
	if !accept {
		return nil
	}
	if w.Kind != moderation.WaitUsername {
		err := s.people.SetName(ctx, w.PersonKind, w.PersonID, w.Kind == moderation.WaitFirstName, &w.Text)
		if errors.Is(err, people.ErrNotFound) {
			return moderation.ErrGone
		}
		return err
	}
	err := s.write(ctx, w.PersonKind, w.PersonID, func(q *authdb.Queries, id int32) error {
		return q.SetUsername(ctx, authdb.SetUsernameParams{PersonKind: w.PersonKind, PersonID: id, Username: pgText(w.Text)})
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return &moderation.RefusedError{Reason: "someone else has this username now; refuse it, and they are asked to choose another"}
	}
	if err != nil {
		return fmt.Errorf("set username: %w", err)
	}
	return nil
}

// waitName keeps a name for a person to read; the one in use stays meanwhile.
func (s *Service) waitName(ctx context.Context, kind string, id int32, what, value string) error {
	return moderation.Wait(ctx, s.db, moderation.Waiting{Kind: what, PersonKind: kind, PersonID: id, Text: value})
}

func (h *Handler) setAIPermission(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var req struct {
		Allowed *bool `json:"allowed"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Allowed == nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "allowed: true or false")
		return
	}
	if err := h.svc.SetAIPermission(r.Context(), p, *req.Allowed); err != nil {
		h.internal(w, r, "set the permission for AI", err)
		return
	}
	h.me(w, r)
}

// maxRulesVersion is far above any edition of the rules an app will have.
const maxRulesVersion = 1000

func (h *Handler) acceptChatRules(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	var req struct {
		Version int32 `json:"version"`
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Version < 1 || req.Version > maxRulesVersion {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "version: the number of the rules the app shows, from 1")
		return
	}
	if err := h.svc.AcceptChatRules(r.Context(), p, req.Version); err != nil {
		h.internal(w, r, "accept the chat's rules", err)
		return
	}
	h.me(w, r)
}
