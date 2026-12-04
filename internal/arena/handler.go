package arena

import (
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Error codes (see api/openapi.yaml).
const (
	CodeInMatch       = "in_match"
	CodeInvalidArena  = "invalid_arena"
	CodeNoQuestions   = "no_questions"
	CodeNotYourMatch  = "not_your_match"
	CodeMatchOver     = "match_over"
	CodeQuestionShut  = "question_closed"
	CodeAnswered      = "already_answered"
	CodeInvalidChoice = "invalid_choice"
	CodeNotOver       = "match_not_over"
)

// Handler serves the Arena.
type Handler struct {
	e              *Engine
	requireContent func(http.HandlerFunc) http.HandlerFunc
	players        sync.Map // "kind:id" -> player id
}

// NewHandler: requireContent is auth's (signed in, and a registered student
// has a phone).
func NewHandler(e *Engine, requireContent func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{e: e, requireContent: requireContent}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/arena/me", h.requireContent(h.with(h.me)))
	mux.HandleFunc("PUT /v1/arena/me/settings", h.requireContent(h.with(h.saveSettings)))
	mux.HandleFunc("GET /v1/arena/stream", h.requireContent(h.with(h.stream)))
	mux.HandleFunc("GET /v1/arena/topics", h.requireContent(h.with(h.topics)))
	mux.HandleFunc("GET /v1/arena/queue", h.requireContent(h.with(h.queueStatus)))
	mux.HandleFunc("POST /v1/arena/queue", h.requireContent(h.with(h.joinQueue)))
	mux.HandleFunc("DELETE /v1/arena/queue", h.requireContent(h.with(h.leaveQueue)))
	mux.HandleFunc("GET /v1/arena/bots", h.requireContent(h.with(h.bots)))
	mux.HandleFunc("POST /v1/arena/bots/{code}/play", h.requireContent(h.with(h.playBot)))
	mux.HandleFunc("GET /v1/arena/matches/{id}", h.requireContent(h.with(h.match)))
	mux.HandleFunc("POST /v1/arena/matches/{id}/answer", h.requireContent(h.with(h.answer)))
	mux.HandleFunc("POST /v1/arena/matches/{id}/resign", h.requireContent(h.with(h.resign)))
	mux.HandleFunc("GET /v1/arena/matches/{id}/review", h.requireContent(h.with(h.review)))
	mux.HandleFunc("GET /v1/arena/players/{id}", h.requireContent(h.with(h.profile)))
	mux.HandleFunc("GET /v1/arena/players/{id}/matches", h.requireContent(h.with(h.history)))
	mux.HandleFunc("GET /v1/arena/leaderboard", h.requireContent(h.with(h.leaderboard)))
}

// with finds (or makes) the signed-in person's player.
func (h *Handler) with(next func(http.ResponseWriter, *http.Request, arenadb.ArenaPlayer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		key := p.Kind + ":" + strconv.Itoa(int(p.ID))
		var player arenadb.ArenaPlayer
		var err error
		if id, ok := h.players.Load(key); ok {
			player, err = arenadb.New(h.e.pool).GetPlayer(r.Context(), id.(int64))
		} else {
			player, err = h.e.Player(r.Context(), p.Kind, p.ID)
			if err == nil {
				h.players.Store(key, player.ID)
			}
		}
		if err != nil {
			h.fail(w, r, "player", err)
			return
		}
		next(w, r, player)
	}
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var invalid *InvalidError
	var inMatch *InMatchError
	switch {
	case errors.As(err, &invalid):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidArena, invalid.Reason)
	case errors.As(err, &inMatch):
		httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{
			"error":    map[string]string{"code": CodeInMatch, "message": "you are in a match being played", "request_id": httpx.RequestID(r.Context())},
			"match_id": inMatch.MatchID,
		})
	case errors.Is(err, ErrNoQuestions):
		httpx.WriteError(w, r, http.StatusConflict, CodeNoQuestions, "no questions for those topics")
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrNoPlayer):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
	case errors.Is(err, ErrNotYours):
		httpx.WriteError(w, r, http.StatusForbidden, CodeNotYourMatch, "you don't play in this match")
	case errors.Is(err, ErrFinished):
		httpx.WriteError(w, r, http.StatusConflict, CodeMatchOver, "the match is over")
	case errors.Is(err, ErrNotNow):
		httpx.WriteError(w, r, http.StatusConflict, CodeQuestionShut, "that question isn't open")
	case errors.Is(err, ErrAnswered):
		httpx.WriteError(w, r, http.StatusConflict, CodeAnswered, "already answered")
	case errors.Is(err, ErrInvalidChoice):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidChoice, "not one of the choices")
	case errors.Is(err, ErrNotOver):
		httpx.WriteError(w, r, http.StatusConflict, CodeNotOver, "the match is still being played")
	default:
		httpx.Logger(r.Context()).Error("arena: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	me, err := h.e.Me(r.Context(), p)
	if err != nil {
		h.fail(w, r, "me", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, me)
}

func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	var in Settings
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	s, err := h.e.SaveSettings(r.Context(), p.ID, in)
	if err != nil {
		h.fail(w, r, "settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, s)
}

// Topic is a skill of the bank with how many duel questions it has.
type Topic struct {
	Domain    string `json:"domain"`
	Skill     string `json:"skill"`
	Questions int    `json:"questions"`
}

func (h *Handler) topics(w http.ResponseWriter, r *http.Request, _ arenadb.ArenaPlayer) {
	subject := r.URL.Query().Get("subject")
	if subject != "math" && subject != "english" {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidArena, "subject is math or english")
		return
	}
	rows, err := arenadb.New(h.e.pool).Topics(r.Context(), subject)
	if err != nil {
		h.fail(w, r, "topics", err)
		return
	}
	out := make([]Topic, 0, len(rows))
	for _, t := range rows {
		out = append(out, Topic{Domain: t.Domain, Skill: t.Skill, Questions: int(t.N)})
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"subject": subject, "topics": out})
}

func (h *Handler) queueStatus(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	httpx.WriteJSON(w, r, http.StatusOK, h.e.queueStatus(p.ID))
}

func (h *Handler) joinQueue(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	var in QueueInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.BestOf == 0 {
		in.BestOf = 1
	}
	spec := MatchSpec{Subject: in.Subject, Format: in.Format, BestOf: in.BestOf, Topics: in.Topics}
	if err := spec.check(); err != nil {
		h.fail(w, r, "queue", err)
		return
	}
	if in.Format == FormatCustom {
		h.fail(w, r, "queue", &InvalidError{"the queue plays bullet, blitz or rapid"})
		return
	}
	if m := h.e.matchOf(p.ID); m != "" {
		h.fail(w, r, "queue", &InMatchError{MatchID: m})
		return
	}
	if in.Topics == nil {
		in.Topics = []string{}
	}
	rating, err := h.e.rating(r.Context(), p.ID, in.Subject)
	if err != nil {
		h.fail(w, r, "queue", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, h.e.joinQueue(p.ID, in, int(rating.Rating)))
}

func (h *Handler) leaveQueue(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	h.e.leaveQueue(p.ID)
	httpx.WriteJSON(w, r, http.StatusOK, QueueStatus{})
}

func (h *Handler) bots(w http.ResponseWriter, r *http.Request, _ arenadb.ArenaPlayer) {
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"bots": Bots})
}

// PlayInput is a match against a bot, or (later) a friend.
type PlayInput struct {
	Subject   string   `json:"subject"`
	Format    string   `json:"format"`
	Questions int      `json:"questions"`
	Seconds   int      `json:"seconds"`
	BestOf    int      `json:"best_of"`
	Topics    []string `json:"topics"`
}

func (h *Handler) playBot(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	b, ok := BotByCode(r.PathValue("code"))
	if !ok {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such bot")
		return
	}
	var in PlayInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.BestOf == 0 {
		in.BestOf = 1
	}
	h.e.leaveQueue(p.ID)
	l, err := h.e.Start(r.Context(), MatchSpec{
		Subject: in.Subject, Format: in.Format, Questions: in.Questions, Seconds: in.Seconds, BestOf: in.BestOf, Topics: in.Topics,
		Kind: KindBot, Public: p.ShowLive, Seats: [2]SeatSpec{{Player: p.ID}, {Bot: &b}},
	})
	if err != nil {
		h.fail(w, r, "play a bot", err)
		return
	}
	v, err := h.e.Match(r.Context(), p.ID, l.id)
	if err != nil {
		h.fail(w, r, "play a bot", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, v)
}

func (h *Handler) match(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	v, err := h.e.Match(r.Context(), p.ID, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "match", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, v)
}

// AnswerInput is a choice for the open question, named by its game and
// place so a late answer can't land on the next one.
type AnswerInput struct {
	Game   int    `json:"game"`
	Index  int    `json:"index"`
	Choice string `json:"choice"`
}

func (h *Handler) answer(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	var in AnswerInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	v, err := h.e.Answer(p.ID, r.PathValue("id"), in.Game, in.Index, in.Choice)
	if err != nil {
		h.fail(w, r, "answer", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, v)
}

func (h *Handler) resign(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	v, err := h.e.Resign(p.ID, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "resign", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, v)
}

func (h *Handler) review(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	rv, err := h.e.Review(r.Context(), p.ID, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "review", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, rv)
}

// playerID reads {id}: a player's id, or "me".
func playerID(r *http.Request, me int64) (int64, bool) {
	s := r.PathValue("id")
	if s == "me" {
		return me, true
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0
}

func (h *Handler) profile(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	id, ok := playerID(r, p.ID)
	if !ok {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such player")
		return
	}
	pr, err := h.e.Profile(r.Context(), p.ID, id)
	if err != nil {
		h.fail(w, r, "profile", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, pr)
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	id, ok := playerID(r, p.ID)
	if !ok {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "no such player")
		return
	}
	before := h.e.now().Add(time.Minute)
	if s := r.URL.Query().Get("before"); s != "" {
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "before is a time (RFC 3339)")
			return
		}
		before = t
	}
	list, err := h.e.Matches(r.Context(), id, before)
	if err != nil {
		h.fail(w, r, "history", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"matches": list})
}

func (h *Handler) leaderboard(w http.ResponseWriter, r *http.Request, p arenadb.ArenaPlayer) {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	bq := BoardQuery{Subject: q.Get("subject"), Search: q.Get("q"), Offset: offset}
	if q.Get("scope") == "friends" {
		friends, err := h.e.friendIDs(r.Context(), p.ID)
		if err != nil {
			h.fail(w, r, "leaderboard", err)
			return
		}
		bq.Only = append(friends, p.ID)
	}
	b, err := h.e.Board(r.Context(), p.ID, bq)
	if err != nil {
		h.fail(w, r, "leaderboard", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, b)
}
