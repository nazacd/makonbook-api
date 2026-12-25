package tutor

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/demo"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Error codes (see api/openapi.yaml).
const (
	CodeEnrolledOnly = "enrolled_only"
	CodeOff          = "tutor_off"
	CodeLimit        = "tutor_limit"
	CodeBusy         = "tutor_busy"
	CodeUnavailable  = "tutor_unavailable"
	CodeNotRemixable = "not_remixable"
	CodeRemixFailed  = "remix_failed"
	CodeInvalidTutor = "invalid_tutor"
	CodeRemixLimit   = "remix_limit"
)

// Handler serves Mako to students.
type Handler struct {
	s              *Service
	requireContent func(http.HandlerFunc) http.HandlerFunc
}

// NewHandler: requireContent is auth's (a signed-in student with a phone).
func NewHandler(s *Service, requireContent func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{s: s, requireContent: requireContent}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/tutor", h.requireContent(h.status))
	mux.HandleFunc("GET /v1/me/tutor/questions/{id}", h.requireContent(h.open))
	mux.HandleFunc("POST /v1/me/tutor/questions/{id}/hints", h.requireContent(h.hints))
	mux.HandleFunc("POST /v1/me/tutor/questions/{id}/remix", h.requireContent(h.remix))
	mux.HandleFunc("POST /v1/me/tutor/messages", h.requireContent(h.send))
	mux.HandleFunc("GET /v1/me/tutor/threads/{id}", h.requireContent(h.thread))
	mux.HandleFunc("POST /v1/me/tutor/reports", h.requireContent(h.report))
	mux.HandleFunc("GET /v1/me/tutor/remixes/{id}", h.requireContent(h.getRemix))
	mux.HandleFunc("POST /v1/me/tutor/remixes/{id}/check", h.requireContent(h.checkRemix))
}

func whoOf(r *http.Request) Who {
	p, _ := auth.PrincipalFrom(r.Context())
	student := p.Kind == people.KindStudent
	return Who{Student: p.ID, Enrolled: student && !p.Registered, Unlimited: student && p.ID == demo.StudentID}
}

// Status is whether Mako is here for the reader, and their day's allowance.
type Status struct {
	// Available: set up on the server, the reader is enrolled, and didn't say
	// no to the AI.
	Available bool `json:"available"`
	// Permission is the reader's answer about the AI; null: not asked yet.
	Permission *bool `json:"permission"`
	Left       int   `json:"left"`
	Limit      int   `json:"limit"`
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	who := whoOf(r)
	ai, err := h.s.permission(r.Context(), r)
	if err != nil {
		h.fail(w, r, "tutor status", err)
		return
	}
	out := Status{Available: h.s.On() && who.Enrolled && (ai == nil || *ai), Permission: ai, Limit: h.s.DailyLimit}
	if out.Available {
		left, err := h.s.Left(r.Context(), who)
		if err != nil {
			h.fail(w, r, "tutor status", err)
			return
		}
		out.Left = left
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) open(w http.ResponseWriter, r *http.Request) {
	out, err := h.s.Open(r.Context(), whoOf(r), r.PathValue("id"), r.URL.Query().Get("assessment_id"))
	if err != nil {
		h.fail(w, r, "tutor open", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) hints(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AssessmentID string `json:"assessment_id"`
		N            int    `json:"n"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	hints, err := h.s.Hints(r.Context(), whoOf(r), r.PathValue("id"), in.AssessmentID, in.N)
	if err != nil {
		h.fail(w, r, "tutor hints", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"hints": hints, "total": 3})
}

func (h *Handler) thread(w http.ResponseWriter, r *http.Request) {
	out, err := h.s.Thread(r.Context(), whoOf(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "tutor thread", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// send is POST /v1/me/tutor/messages: Mako's answer as server-sent events
// (thread, then delta as the words come, then done; error if it fails after
// the first event). Anything that fails before the first event is a plain
// JSON error.
func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	var in SendInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	rc := http.NewResponseController(w)
	started := false
	start := func() {
		if started {
			return
		}
		started = true
		_ = rc.SetWriteDeadline(time.Time{})
		hd := w.Header()
		hd.Set("Content-Type", "text/event-stream")
		hd.Set("Cache-Control", "no-cache, no-transform")
		hd.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
	}
	write := func(kind string, data any) {
		start()
		b, _ := json.Marshal(data)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, b)
		_ = rc.Flush()
	}
	out, err := h.s.Send(r.Context(), whoOf(r), in, Events{
		Thread: func(id string) { write("thread", map[string]string{"thread_id": id}) },
		Text:   func(d string) { write("delta", map[string]string{"text": d}) },
	})
	if err != nil {
		if !started {
			h.fail(w, r, "tutor send", err)
			return
		}
		code, msg, _ := describe(err)
		if code == httpx.CodeInternal {
			httpx.Logger(r.Context()).Error("tutor send", slog.Any("err", err))
		}
		write("error", map[string]string{"code": code, "message": msg})
		return
	}
	write("done", out)
}

func (h *Handler) remix(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AssessmentID string `json:"assessment_id"`
		Difficulty   string `json:"difficulty"`
	}
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.s.Remix(r.Context(), whoOf(r), r.PathValue("id"), in.AssessmentID, in.Difficulty)
	if err != nil {
		h.fail(w, r, "tutor remix", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) getRemix(w http.ResponseWriter, r *http.Request) {
	out, err := h.s.GetRemix(r.Context(), whoOf(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "tutor remix", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) checkRemix(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Answer string `json:"answer"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.s.CheckRemix(r.Context(), whoOf(r), r.PathValue("id"), in.Answer)
	if err != nil {
		h.fail(w, r, "tutor check remix", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// describe maps an error to its code, wording and status.
func describe(err error) (string, string, int) {
	switch {
	case errors.Is(err, ErrNotEnrolled):
		return CodeEnrolledOnly, "Mako helps SAT MAKON's students", http.StatusForbidden
	case errors.Is(err, permissions.ErrAIRefused):
		return permissions.CodeAINotAllowed, err.Error(), http.StatusForbidden
	case errors.Is(err, ErrOff):
		return CodeOff, "Mako isn't here while this is being taken", http.StatusForbidden
	case errors.Is(err, ErrNotFound):
		return httpx.CodeNotFound, "not found", http.StatusNotFound
	case errors.Is(err, ErrLimit):
		return CodeLimit, "today's questions to Mako are used up", http.StatusTooManyRequests
	case errors.Is(err, ErrBusy):
		return CodeBusy, "Mako is very busy today; try again tomorrow", http.StatusTooManyRequests
	case errors.Is(err, ErrUnavailable):
		return CodeUnavailable, "Mako isn't available right now", http.StatusServiceUnavailable
	case errors.Is(err, ErrNotRemixable):
		return CodeNotRemixable, "a question with a figure can't be remixed", http.StatusUnprocessableEntity
	case errors.Is(err, ErrRemixFailed):
		return CodeRemixFailed, "the remix didn't come out right; try again", http.StatusServiceUnavailable
	case errors.Is(err, ErrInvalidMessage):
		return CodeInvalidTutor, "a message of 1 to 600 characters", http.StatusUnprocessableEntity
	case errors.Is(err, ErrInvalidLevel):
		return CodeInvalidTutor, "difficulty: easier, same or harder", http.StatusUnprocessableEntity
	case errors.Is(err, ErrTooManyReports):
		return httpx.CodeRateLimited, "you reported many answers today; try again tomorrow", http.StatusTooManyRequests
	case errors.Is(err, ErrRemixLimit):
		return CodeRemixLimit, "your new remixes are used up for now", http.StatusTooManyRequests
	}
	return httpx.CodeInternal, "something went wrong", http.StatusInternalServerError
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	code, msg, status := describe(err)
	if status >= http.StatusInternalServerError { // a 503 too: what the model said is in err
		httpx.Logger(r.Context()).Error(what, slog.Any("err", err))
	}
	if code == CodeLimit || code == httpx.CodeRateLimited {
		w.Header().Set("Retry-After", strconv.Itoa(int(time.Until(h.s.midnight().Add(24*time.Hour)).Seconds())))
	}
	if le := (*RemixLimitError)(nil); errors.As(err, &le) {
		w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(le.Next).Seconds()), 1)))
	}
	httpx.WriteError(w, r, status, code, msg)
}
