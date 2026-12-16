package foundation

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Error codes of the course (see api/openapi.yaml).
const (
	CodeEnrolledOnly = "enrolled_only"
	CodeNoCourse     = "no_course"
)

// Handler is the apps' Foundation course API.
type Handler struct {
	svc *Service
	// require lets in anyone signed in; requireContent also keeps out
	// registered students without a phone (403 phone_required).
	require, requireContent func(http.HandlerFunc) http.HandlerFunc
}

// NewHandler: require is auth's Require, requireContent its RequireContent.
func NewHandler(svc *Service, require, requireContent func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, require: require, requireContent: requireContent}
}

// Register adds the routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/foundation", h.requireContent(h.course))
	mux.HandleFunc("GET /v1/me/foundation/lessons/{lesson}", h.requireContent(h.lesson))
	mux.HandleFunc("GET /v1/me/foundation/lessons/{lesson}/items/{item}/reveal", h.requireContent(h.reveal))
	mux.HandleFunc("GET /v1/teacher/foundation/lessons/{lesson}", h.require(h.teacherLesson))
}

func who(r *http.Request) Who {
	p, _ := auth.PrincipalFrom(r.Context())
	return Who{Kind: p.Kind, ID: p.ID, Registered: p.Registered}
}

func (h *Handler) course(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.Map(r.Context(), who(r))
	if err != nil {
		h.fail(w, r, "course", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, m)
}

func (h *Handler) lesson(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Lesson(r.Context(), who(r), r.PathValue("lesson"), false)
	if err != nil {
		h.fail(w, r, "lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, d)
}

func (h *Handler) reveal(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.Reveal(r.Context(), who(r), r.PathValue("lesson"), r.PathValue("item"))
	if err != nil {
		h.fail(w, r, "reveal", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

// teacherLesson is a lesson with the teacher's notes and every answer:
// teachers only.
func (h *Handler) teacherLesson(w http.ResponseWriter, r *http.Request) {
	me := who(r)
	if me.Kind != people.KindTeacher {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers see the teacher's lesson")
		return
	}
	d, err := h.svc.Lesson(r.Context(), me, r.PathValue("lesson"), true)
	if err != nil {
		h.fail(w, r, "teacher lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, d)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
	case errors.Is(err, ErrNoCourse):
		httpx.WriteError(w, r, http.StatusNotFound, CodeNoCourse, err.Error())
	case errors.Is(err, ErrEnrolledOnly):
		httpx.WriteError(w, r, http.StatusForbidden, CodeEnrolledOnly, err.Error())
	default:
		slog.ErrorContext(r.Context(), "foundation: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}
