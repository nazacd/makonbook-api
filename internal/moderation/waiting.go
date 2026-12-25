package moderation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/moderation/moderationdb"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Texts waiting for a person (spec 44.2). Someone who doesn't let the AI read
// what they write still changes their name, makes a cup or shares a deck: the
// text waits here, and someone in the panel accepts it or not. Whose text it
// is applies it (Decider); the writer of a name is told.

// Kinds of waiting texts.
const (
	WaitUsername  = "username"
	WaitFirstName = "first_name"
	WaitLastName  = "last_name"
	WaitCupName   = "cup_name"
	WaitDeck      = "deck"
)

// Waiting is a text that waits. Subject is the cup's or the deck's id.
type Waiting struct {
	Kind, Subject string
	PersonKind    string
	PersonID      int32
	Text          string
}

// Wait keeps a text for a person to read; one that waited in its place goes.
func Wait(ctx context.Context, db moderationdb.DBTX, w Waiting) error {
	if err := moderationdb.New(db).Wait(ctx, moderationdb.WaitParams{
		Kind: w.Kind, Subject: w.Subject, PersonKind: w.PersonKind, PersonID: w.PersonID, Body: w.Text,
	}); err != nil {
		return fmt.Errorf("a text waits: %w", err)
	}
	return nil
}

// Unwait forgets a waiting text of a person: they took another one, or it was
// decided elsewhere.
func Unwait(ctx context.Context, db moderationdb.DBTX, personKind string, personID int32, kind, subject string) error {
	return moderationdb.New(db).DropWaiting(ctx, moderationdb.DropWaitingParams{PersonKind: personKind, PersonID: personID, Kind: kind, Subject: subject})
}

// UnwaitSubject forgets what waits about a cup or a deck, whoever's it is.
func UnwaitSubject(ctx context.Context, db moderationdb.DBTX, kind, subject string) error {
	return moderationdb.New(db).DropWaitingSubject(ctx, moderationdb.DropWaitingSubjectParams{Kind: kind, Subject: subject})
}

// ChangeWaiting keeps a waiting text as it is now; nothing when none waits.
func ChangeWaiting(ctx context.Context, db moderationdb.DBTX, kind, subject, text string) error {
	return moderationdb.New(db).ChangeWaiting(ctx, moderationdb.ChangeWaitingParams{Kind: kind, Subject: subject, Body: text})
}

// MoveWaiting gives one account's waiting texts to the account it becomes
// (spec 21.4); where both have one, the other's stays.
func MoveWaiting(ctx context.Context, db moderationdb.DBTX, fromKind string, fromID int32, toKind string, toID int32) error {
	q := moderationdb.New(db)
	if err := q.MoveWaiting(ctx, moderationdb.MoveWaitingParams{ToKind: toKind, ToID: toID, FromKind: fromKind, FromID: fromID}); err != nil {
		return fmt.Errorf("move the waiting texts: %w", err)
	}
	return DropPersonWaiting(ctx, db, fromKind, fromID)
}

// DropPersonWaiting forgets a deleted account's waiting texts.
func DropPersonWaiting(ctx context.Context, db moderationdb.DBTX, kind string, id int32) error {
	if err := moderationdb.New(db).DropPersonWaiting(ctx, moderationdb.DropPersonWaitingParams{PersonKind: kind, PersonID: id}); err != nil {
		return fmt.Errorf("drop the waiting texts: %w", err)
	}
	return nil
}

// Names are the names of a person that wait; null: none does.
type Names struct {
	Username  *string `json:"username"`
	FirstName *string `json:"first_name"`
	LastName  *string `json:"last_name"`
}

// WaitingNames are a person's names that wait.
func WaitingNames(ctx context.Context, db moderationdb.DBTX, kind string, id int32) (Names, error) {
	rows, err := moderationdb.New(db).WaitingNames(ctx, moderationdb.WaitingNamesParams{PersonKind: kind, PersonID: id})
	if err != nil {
		return Names{}, fmt.Errorf("waiting names: %w", err)
	}
	var n Names
	for _, r := range rows {
		switch r.Kind {
		case WaitUsername:
			n.Username = &r.Body
		case WaitFirstName:
			n.FirstName = &r.Body
		case WaitLastName:
			n.LastName = &r.Body
		}
	}
	return n, nil
}

// The panel ---------------------------------------------------------------------

// ErrGone: what the text was for isn't there any more (a deleted deck). It no
// longer waits.
var ErrGone = errors.New("it isn't there any more")

// RefusedError: the text can't be accepted, and why (a username someone took).
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// Decider does what a decision about a waiting text means: an accepted name is
// set, a cup renamed, a deck shown.
type Decider func(ctx context.Context, w Waiting, accept bool) error

// WaitingHandler is the panel's list of texts that wait.
type WaitingHandler struct {
	pool     *pgxpool.Pool
	log      *slog.Logger
	deciders map[string]Decider // by kind
	by       func(context.Context) string
}

// NewWaitingHandler: by names the admin of a request, for the log.
func NewWaitingHandler(pool *pgxpool.Pool, log *slog.Logger, by func(context.Context) string) *WaitingHandler {
	if log == nil {
		log = slog.Default()
	}
	return &WaitingHandler{pool: pool, log: log, deciders: map[string]Decider{}, by: by}
}

// Decides says who does what is decided about texts of these kinds.
func (h *WaitingHandler) Decides(d Decider, kinds ...string) *WaitingHandler {
	for _, k := range kinds {
		h.deciders[k] = d
	}
	return h
}

// Register serves the list to those with the right for it.
func (h *WaitingHandler) Register(mux *http.ServeMux, require func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/waiting-texts", require(h.list))
	mux.HandleFunc("POST /v1/admin/waiting-texts/{id}/decide", require(h.decide))
}

// waitingText is a waiting text as the panel shows it.
type waitingText struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	Person    struct {
		Kind      string `json:"kind"`
		ID        int32  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	} `json:"person"`
}

func (h *WaitingHandler) list(w http.ResponseWriter, r *http.Request) {
	rows, err := moderationdb.New(h.pool).ListWaiting(r.Context())
	if err != nil {
		h.internal(w, r, "waiting texts", err)
		return
	}
	out := make([]waitingText, 0, len(rows))
	for _, row := range rows {
		t := waitingText{ID: row.ID, Kind: row.Kind, Text: row.Body, CreatedAt: row.CreatedAt.Time.UTC()}
		t.Person.Kind, t.Person.ID, t.Person.FirstName, t.Person.LastName = row.PersonKind, row.PersonID, row.FirstName, row.LastName
		out = append(out, t)
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"texts": out})
}

func (h *WaitingHandler) decide(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		Accept *bool  `json:"accept"`
		Text   string `json:"text"` // as it was read: it may have changed since
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Accept == nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "accept: true or false")
		return
	}
	ctx := r.Context()
	q := moderationdb.New(h.pool)
	row, err := q.GetWaiting(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "this was decided already, or its writer took it back")
		return
	}
	if err != nil {
		h.internal(w, r, "waiting text", err)
		return
	}
	if row.Body != in.Text {
		httpx.WriteError(w, r, http.StatusConflict, "version_conflict", "its writer changed it meanwhile; read it again")
		return
	}
	wt := Waiting{Kind: row.Kind, Subject: row.Subject, PersonKind: row.PersonKind, PersonID: row.PersonID, Text: row.Body}
	if d := h.deciders[row.Kind]; d != nil {
		err = d(ctx, wt, *in.Accept)
	}
	var refused *RefusedError
	switch {
	case errors.As(err, &refused):
		httpx.WriteError(w, r, http.StatusConflict, "not_possible", refused.Reason)
		return
	case err != nil && !errors.Is(err, ErrGone):
		h.internal(w, r, "decide a waiting text", err)
		return
	}
	n, err := q.TakeWaiting(ctx, moderationdb.TakeWaitingParams{ID: id, Body: row.Body})
	if err != nil {
		h.internal(w, r, "decide a waiting text", err)
		return
	}
	if n == 1 {
		h.log.InfoContext(ctx, "moderation: a waiting text was decided", "kind", row.Kind, "id", id, "accepted", *in.Accept, "by", h.by(ctx))
		h.tell(ctx, q, wt, *in.Accept)
	}
	w.WriteHeader(http.StatusNoContent)
}

// tell lets the writer of a name know what was decided.
func (h *WaitingHandler) tell(ctx context.Context, q *moderationdb.Queries, w Waiting, accepted bool) {
	what := map[string]string{WaitUsername: "username", WaitFirstName: "first name", WaitLastName: "last name", WaitCupName: "cup name"}[w.Kind]
	if what == "" {
		return // a deck says so itself
	}
	title, body := "Your new "+what+" is on", "Our team looked at “"+w.Text+"”. Other people see it now."
	if !accepted {
		title, body = "Please choose another "+what, "Our team looked at “"+w.Text+"” and it doesn't fit our rules. You can choose another one at any time."
	}
	if err := q.TellWriter(ctx, moderationdb.TellWriterParams{PersonKind: w.PersonKind, PersonID: w.PersonID, Title: title, Body: strings.TrimSpace(body)}); err != nil {
		h.log.ErrorContext(ctx, "moderation: tell a writer", "err", err)
	}
}

func (h *WaitingHandler) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	httpx.Logger(r.Context()).Error(what, slog.Any("err", err))
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "internal error")
}
