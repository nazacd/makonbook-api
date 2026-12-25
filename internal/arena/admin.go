package arena

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// The office's side of the Arena's moderation (spec 33.4), in the admin
// panel: the reports with what the check made of them, the messages taken
// down, and who is muted. Everything the check did can be undone here.

// AdminPerson is a player as the office sees them: their full name.
type AdminPerson struct {
	PlayerID int64   `json:"player_id"`
	Name     string  `json:"name"`
	Username *string `json:"username"`
	Kind     string  `json:"kind"` // student, teacher
	PersonID int32   `json:"person_id"`
}

// AdminMessage is a chat message as the office sees it.
type AdminMessage struct {
	ID         int64        `json:"id"`
	Where      string       `json:"where"` // global, match, direct
	Author     *AdminPerson `json:"author"`
	Body       string       `json:"body"`
	CreatedAt  time.Time    `json:"created_at"`
	Review     string       `json:"review"` // none, pending, ok, removed
	Category   *string      `json:"category"`
	Reason     *string      `json:"reason"`
	RemovedBy  *string      `json:"removed_by"` // ai, office
	ReviewedAt *time.Time   `json:"reviewed_at"`
	Deleted    bool         `json:"deleted"` // by its writer
}

// AdminCup is a reported cup.
type AdminCup struct {
	ID     string `json:"id"`
	Code   string `json:"code"`
	Name   string `json:"name"`
	Public bool   `json:"public"`
	Status string `json:"status"`
}

// AdminReport is a report with what it is about.
type AdminReport struct {
	ID         int64         `json:"id"`
	CreatedAt  time.Time     `json:"created_at"`
	Kind       string        `json:"kind"`
	Target     string        `json:"target"`
	Reason     string        `json:"reason"`
	Note       string        `json:"note"`
	Reporter   *AdminPerson  `json:"reporter"`
	Message    *AdminMessage `json:"message"`
	Player     *AdminPerson  `json:"player"`
	Cup        *AdminCup     `json:"cup"`
	AI         *ReportAI     `json:"ai"`
	ResolvedAt *time.Time    `json:"resolved_at"`
	ResolvedBy *string       `json:"resolved_by"`
}

// AdminMute is a player who can't write for now.
type AdminMute struct {
	Player AdminPerson `json:"player"`
	Until  time.Time   `json:"until"`
}

// ModerationState is the check's setting and the office's queue, for the
// panel's header.
type ModerationState struct {
	On          bool   `json:"on"`
	Model       string `json:"model"`
	OpenReports int    `json:"open_reports"`
	Muted       int    `json:"muted"`
	Waiting     int    `json:"waiting"` // texts waiting for a person (spec 45.2)
}

func (e *Engine) adminPeople(ctx context.Context, ids []int64) (map[int64]*AdminPerson, error) {
	out := map[int64]*AdminPerson{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := arenadb.New(e.pool).PlayerCards(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		p := &AdminPerson{PlayerID: r.ID, Name: strings.TrimSpace(r.FirstName + " " + r.LastName), Kind: r.PersonKind, PersonID: r.PersonID}
		if r.Username.Valid && r.Username.String != "" {
			u := r.Username.String
			p.Username = &u
		}
		if !r.Present {
			p.Name = "(account gone)"
		}
		out[r.ID] = p
	}
	return out, nil
}

func adminMessage(m arenadb.ArenaMessage, people map[int64]*AdminPerson) *AdminMessage {
	out := &AdminMessage{
		ID: m.ID, Where: where(channelOf(m.Channel)), Body: m.Body, CreatedAt: m.CreatedAt.Time, Review: m.Review,
		Category: textPtr(m.ReviewCategory), Reason: textPtr(m.ReviewReason), RemovedBy: textPtr(m.RemovedBy), Deleted: m.DeletedAt.Valid,
	}
	if m.ReviewedAt.Valid {
		t := m.ReviewedAt.Time
		out.ReviewedAt = &t
	}
	if m.PlayerID.Valid {
		out.Author = people[m.PlayerID.Int64]
	}
	return out
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

// ModerationState is the check's setting and how much waits for the office.
func (e *Engine) ModerationState(ctx context.Context) (ModerationState, error) {
	q := arenadb.New(e.pool)
	n, err := q.CountOpenReports(ctx)
	if err != nil {
		return ModerationState{}, err
	}
	muted, err := q.MutedPlayers(ctx)
	if err != nil {
		return ModerationState{}, err
	}
	waiting, err := moderation.CountWaiting(ctx, e.pool)
	if err != nil {
		return ModerationState{}, err
	}
	return ModerationState{On: e.mod.On(), Model: e.mod.Model(), OpenReports: int(n), Muted: len(muted), Waiting: waiting}, nil
}

// AdminReports are the open reports (oldest first) or the closed ones
// (newest first), each with what it is about.
func (e *Engine) AdminReports(ctx context.Context, closed bool) ([]AdminReport, error) {
	q := arenadb.New(e.pool)
	var rows []arenadb.ArenaReport
	var err error
	if closed {
		rows, err = q.ClosedReports(ctx, 100)
	} else {
		rows, err = q.OpenReports(ctx, 200)
	}
	if err != nil {
		return nil, err
	}
	out := make([]AdminReport, 0, len(rows))
	for _, r := range rows {
		a, err := e.adminReport(ctx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (e *Engine) adminReport(ctx context.Context, r arenadb.ArenaReport) (AdminReport, error) {
	q := arenadb.New(e.pool)
	out := AdminReport{ID: r.ID, CreatedAt: r.CreatedAt.Time, Kind: r.Kind, Target: r.Target, Reason: r.Reason, Note: r.Note, ResolvedBy: textPtr(r.ResolvedBy)}
	if r.ResolvedAt.Valid {
		t := r.ResolvedAt.Time
		out.ResolvedAt = &t
	}
	if len(r.Ai) > 0 {
		var ai ReportAI
		if json.Unmarshal(r.Ai, &ai) == nil {
			out.AI = &ai
		}
	}
	ids := []int64{}
	if r.Reporter.Valid {
		ids = append(ids, r.Reporter.Int64)
	}
	var msg *arenadb.ArenaMessage
	switch r.Kind {
	case "message":
		if id, err := strconv.ParseInt(r.Target, 10, 64); err == nil {
			m, err := q.GetMessage(ctx, id)
			if err == nil {
				msg = &m
				if m.PlayerID.Valid {
					ids = append(ids, m.PlayerID.Int64)
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return AdminReport{}, err
			}
		}
	case "player":
		if id, err := strconv.ParseInt(r.Target, 10, 64); err == nil {
			ids = append(ids, id)
		}
	case "cup":
		if uid, ok := parseUUID(r.Target); ok {
			c, err := q.GetCup(ctx, uid)
			if err == nil {
				out.Cup = &AdminCup{ID: r.Target, Code: c.Code, Name: c.Name, Public: c.Public, Status: c.Status}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return AdminReport{}, err
			}
		}
	}
	people, err := e.adminPeople(ctx, ids)
	if err != nil {
		return AdminReport{}, err
	}
	if r.Reporter.Valid {
		out.Reporter = people[r.Reporter.Int64]
	}
	if msg != nil {
		out.Message = adminMessage(*msg, people)
	}
	if r.Kind == "player" {
		if id, err := strconv.ParseInt(r.Target, 10, 64); err == nil {
			out.Player = people[id]
		}
	}
	return out, nil
}

// CloseReport closes a report for the office; undo first puts back what the
// check took down (the message, or the cup's name).
func (e *Engine) CloseReport(ctx context.Context, id int64, by string, undo bool) (AdminReport, error) {
	q := arenadb.New(e.pool)
	r, err := q.GetReport(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminReport{}, ErrNotFound
	}
	if err != nil {
		return AdminReport{}, err
	}
	var ai *ReportAI
	if len(r.Ai) > 0 {
		var a ReportAI
		if json.Unmarshal(r.Ai, &a) == nil {
			ai = &a
		}
	}
	p := arenadb.CloseReportParams{ID: id, ResolvedBy: text(by)}
	if undo && ai != nil {
		switch ai.Action {
		case "removed":
			if mid, err := strconv.ParseInt(r.Target, 10, 64); err == nil {
				if _, err := e.RestoreMessage(ctx, mid); err != nil && !errors.Is(err, ErrNotFound) {
					return AdminReport{}, err
				}
			}
		case "renamed":
			if uid, ok := parseUUID(r.Target); ok {
				cup, err := q.GetCup(ctx, uid)
				if err != nil {
					return AdminReport{}, err
				}
				listed := ai.Listed != nil && *ai.Listed
				if err := e.renameCup(ctx, cup, ai.Before, listed); err != nil {
					return AdminReport{}, err
				}
			}
		}
		ai.Action = "undone"
		b, _ := json.Marshal(ai)
		p.Ai = b
	}
	row, err := q.CloseReport(ctx, p)
	if err != nil {
		return AdminReport{}, err
	}
	return e.adminReport(ctx, row)
}

// RemovedMessages are the messages taken down in the last days, newest first.
func (e *Engine) RemovedMessages(ctx context.Context, days int) ([]AdminMessage, error) {
	if days <= 0 || days > 90 {
		days = 14
	}
	rows, err := arenadb.New(e.pool).RemovedMessages(ctx, arenadb.RemovedMessagesParams{Since: ts(e.now().AddDate(0, 0, -days)), Lim: 300})
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, r := range rows {
		ids = append(ids, r.PlayerID.Int64)
	}
	people, err := e.adminPeople(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]AdminMessage, 0, len(rows))
	for _, r := range rows {
		out = append(out, *adminMessage(r, people))
	}
	return out, nil
}

// RemoveMessage takes a message down for the office (and counts it against
// its writer).
func (e *Engine) RemoveMessage(ctx context.Context, id int64, reason string) (AdminMessage, error) {
	if strings.TrimSpace(reason) == "" {
		reason = "Taken down by the office."
	}
	row, err := arenadb.New(e.pool).RemoveMessage(ctx, arenadb.RemoveMessageParams{ID: id, Category: text("other"), Reason: text(reason), RemovedBy: text("office")})
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminMessage{}, ErrNotFound
	}
	if err != nil {
		return AdminMessage{}, err
	}
	if err := e.deliverAll(ctx, row, channelOf(row.Channel)); err != nil {
		e.log.Error("arena: deliver a removal", "err", err)
	}
	e.strike(ctx, row.PlayerID.Int64)
	return e.adminMessageOf(ctx, row)
}

// RestoreMessage puts a message taken down back, for everyone.
func (e *Engine) RestoreMessage(ctx context.Context, id int64) (AdminMessage, error) {
	row, err := arenadb.New(e.pool).RestoreMessage(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminMessage{}, ErrNotFound
	}
	if err != nil {
		return AdminMessage{}, err
	}
	if err := e.deliverAll(ctx, row, channelOf(row.Channel)); err != nil {
		e.log.Error("arena: deliver a restored message", "err", err)
	}
	return e.adminMessageOf(ctx, row)
}

func (e *Engine) adminMessageOf(ctx context.Context, row arenadb.ArenaMessage) (AdminMessage, error) {
	people, err := e.adminPeople(ctx, []int64{row.PlayerID.Int64})
	if err != nil {
		return AdminMessage{}, err
	}
	return *adminMessage(row, people), nil
}

// Mutes are the players who can't write now.
func (e *Engine) Mutes(ctx context.Context) ([]AdminMute, error) {
	rows, err := arenadb.New(e.pool).MutedPlayers(ctx)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	people, err := e.adminPeople(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]AdminMute, 0, len(rows))
	for _, r := range rows {
		if p := people[r.ID]; p != nil {
			out = append(out, AdminMute{Player: *p, Until: r.MutedUntil.Time})
		}
	}
	return out, nil
}

// Unmute lets a player write again.
func (e *Engine) Unmute(ctx context.Context, player int64) error {
	return arenadb.New(e.pool).UnmutePlayer(ctx, player)
}

// RegisterAdmin adds the office's routes; require is the admin panel's guard
// for Arena moderation.
func (h *Handler) RegisterAdmin(mux *http.ServeMux, require func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/arena/moderation", require(h.adminState))
	mux.HandleFunc("GET /v1/admin/arena/reports", require(h.adminReports))
	mux.HandleFunc("POST /v1/admin/arena/reports/{id}/close", require(h.adminCloseReport))
	mux.HandleFunc("GET /v1/admin/arena/removed", require(h.adminRemoved))
	mux.HandleFunc("POST /v1/admin/arena/messages/{id}/remove", require(h.adminRemove))
	mux.HandleFunc("POST /v1/admin/arena/messages/{id}/restore", require(h.adminRestore))
	mux.HandleFunc("GET /v1/admin/arena/mutes", require(h.adminMutes))
	mux.HandleFunc("DELETE /v1/admin/arena/mutes/{id}", require(h.adminUnmute))
}

func (h *Handler) adminState(w http.ResponseWriter, r *http.Request) {
	st, err := h.e.ModerationState(r.Context())
	if err != nil {
		h.fail(w, r, "moderation state", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, st)
}

func (h *Handler) adminReports(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status != "" && status != "open" && status != "closed" {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidArena, "status is open or closed")
		return
	}
	list, err := h.e.AdminReports(r.Context(), status == "closed")
	if err != nil {
		h.fail(w, r, "reports", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"reports": list})
}

func (h *Handler) adminCloseReport(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		Undo bool `json:"undo"`
	}
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.e.CloseReport(r.Context(), id, p.Name, in.Undo)
	if err != nil {
		h.fail(w, r, "close a report", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminRemoved(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	list, err := h.e.RemovedMessages(r.Context(), days)
	if err != nil {
		h.fail(w, r, "removed messages", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"messages": list})
}

func (h *Handler) adminRemove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.e.RemoveMessage(r.Context(), id, in.Reason)
	if err != nil {
		h.fail(w, r, "remove a message", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminRestore(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	out, err := h.e.RestoreMessage(r.Context(), id)
	if err != nil {
		h.fail(w, r, "restore a message", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminMutes(w http.ResponseWriter, r *http.Request) {
	list, err := h.e.Mutes(r.Context())
	if err != nil {
		h.fail(w, r, "mutes", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"mutes": list})
}

func (h *Handler) adminUnmute(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	if err := h.e.Unmute(r.Context(), id); err != nil {
		h.fail(w, r, "unmute", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
