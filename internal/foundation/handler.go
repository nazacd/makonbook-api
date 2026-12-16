package foundation

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
)

// Error codes of the course (see api/openapi.yaml).
const (
	CodeEnrolledOnly       = "enrolled_only"
	CodeNoCourse           = "no_course"
	CodeLessonLocked       = "lesson_locked"
	CodeMarkerUnavailable  = "marker_unavailable"
	CodeNotMarkable        = "not_markable"
	CodeNoItems            = "no_items"
	CodeNoExtraPractice    = "no_extra_practice"
	CodeAttemptFinished    = "attempt_finished"
	CodeNotOwnPace         = "not_own_pace"
	CodeNotTest            = "not_a_test"
	CodeItemFinal          = "item_final"
	CodeSelfItem           = "self_item"
	CodeNotSelfItem        = "not_self_item"
	CodeInvalidAnswer      = "invalid_answer"
	CodeStudentsOnly       = "students_only"
	CodeNotFoundationGroup = "not_foundation_group"
)

// Previews a person may ask for in a minute: the web asks as they type
// (debounced), so this only stops a runaway client.
const previewsPerMinute = 120

// Handler is the apps' Foundation course API.
type Handler struct {
	svc *Service
	// require lets in anyone signed in; requireContent also keeps out
	// registered students without a phone (403 phone_required).
	require, requireContent func(http.HandlerFunc) http.HandlerFunc
	previews                *ratelimit.Limiter
}

// NewHandler: require is auth's Require, requireContent its RequireContent.
func NewHandler(svc *Service, require, requireContent func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, require: require, requireContent: requireContent, previews: ratelimit.New(previewsPerMinute, time.Minute)}
}

// Register adds the routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/foundation", h.requireContent(h.course))
	mux.HandleFunc("GET /v1/me/foundation/lessons/{lesson}", h.requireContent(h.lesson))
	mux.HandleFunc("GET /v1/me/foundation/lessons/{lesson}/items/{item}/reveal", h.requireContent(h.reveal))
	mux.HandleFunc("GET /v1/teacher/foundation/lessons/{lesson}", h.require(h.teacherLesson))
	// Practice and marking (spec 41.7–41.9).
	mux.HandleFunc("POST /v1/me/foundation/preview", h.requireContent(h.preview))
	mux.HandleFunc("POST /v1/me/foundation/lessons/{lesson}/items/{item}/check", h.requireContent(h.try))
	mux.HandleFunc("POST /v1/me/foundation/attempts", h.requireContent(h.start))
	mux.HandleFunc("GET /v1/me/foundation/attempts/{id}", h.requireContent(h.attempt))
	mux.HandleFunc("POST /v1/me/foundation/attempts/{id}/items/{item}/check", h.requireContent(h.check))
	mux.HandleFunc("POST /v1/me/foundation/attempts/{id}/items/{item}/self", h.requireContent(h.self))
	mux.HandleFunc("PUT /v1/me/foundation/attempts/{id}/answers", h.requireContent(h.saveAnswers))
	mux.HandleFunc("POST /v1/me/foundation/attempts/{id}/submit", h.requireContent(h.submit))
	// Teachers (spec 41.10–41.11).
	mux.HandleFunc("GET /v1/teacher/foundation/today", h.require(h.today))
	mux.HandleFunc("GET /v1/teacher/groups/{id}/foundation", h.require(h.group))
	mux.HandleFunc("PUT /v1/teacher/groups/{id}/foundation/position", h.require(h.setPosition))
	mux.HandleFunc("GET /v1/teacher/groups/{id}/foundation/students/{student}", h.require(h.student))
	mux.HandleFunc("POST /v1/teacher/groups/{id}/foundation/due-dates", h.require(h.setDue))
	mux.HandleFunc("DELETE /v1/teacher/groups/{id}/foundation/due-dates/{due}", h.require(h.deleteDue))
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
	var locked *LockedError
	var answer *AnswerError
	conflict := func(code string) { httpx.WriteError(w, r, http.StatusConflict, code, err.Error()) }
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
	case errors.Is(err, ErrNoCourse):
		httpx.WriteError(w, r, http.StatusNotFound, CodeNoCourse, err.Error())
	case errors.Is(err, ErrEnrolledOnly):
		httpx.WriteError(w, r, http.StatusForbidden, CodeEnrolledOnly, err.Error())
	case errors.As(err, &locked):
		code := CodeLessonLocked
		if locked.Lock == LockEnrolledOnly {
			code = CodeEnrolledOnly
		}
		httpx.WriteError(w, r, http.StatusForbidden, code, err.Error())
	case errors.As(err, &answer):
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, err.Error(), answer.Fields)
	case errors.Is(err, marker.ErrUnavailable):
		slog.WarnContext(r.Context(), "foundation: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusServiceUnavailable, CodeMarkerUnavailable,
			"answers can't be checked just now; what you typed is kept, try again in a minute")
	case errors.Is(err, ErrStudentsOnly):
		httpx.WriteError(w, r, http.StatusForbidden, CodeStudentsOnly, err.Error())
	case errors.Is(err, ErrTeachersOnly), errors.Is(err, ErrNotYourGroup):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, err.Error())
	case errors.Is(err, ErrNotFoundationGroup):
		conflict(CodeNotFoundationGroup)
	case errors.Is(err, ErrBadKind):
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, err.Error(), map[string]string{"kind": "unknown practice kind"})
	case errors.Is(err, ErrNotMarkable):
		conflict(CodeNotMarkable)
	case errors.Is(err, ErrNoItems):
		conflict(CodeNoItems)
	case errors.Is(err, ErrNoExtraPractice):
		conflict(CodeNoExtraPractice)
	case errors.Is(err, ErrFinished):
		conflict(CodeAttemptFinished)
	case errors.Is(err, ErrNotOwnPace):
		conflict(CodeNotOwnPace)
	case errors.Is(err, ErrNotTest):
		conflict(CodeNotTest)
	case errors.Is(err, ErrItemFinal):
		conflict(CodeItemFinal)
	case errors.Is(err, ErrSelfItem):
		conflict(CodeSelfItem)
	case errors.Is(err, ErrNotSelfItem):
		conflict(CodeNotSelfItem)
	default:
		slog.ErrorContext(r.Context(), "foundation: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

// Practice ---------------------------------------------------------------------

func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	me := who(r)
	if !h.previews.Allow(fmt.Sprintf("%s:%d", me.Kind, me.ID), time.Now()) {
		w.Header().Set("Retry-After", "60")
		httpx.WriteError(w, r, http.StatusTooManyRequests, httpx.CodeRateLimited, "too many previews; wait a minute")
		return
	}
	var in struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Preview(r.Context(), in.Kind, in.Text)
	if err != nil {
		h.fail(w, r, "preview", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

type partsBody struct {
	Parts []string `json:"parts"`
}

func (h *Handler) try(w http.ResponseWriter, r *http.Request) {
	var in partsBody
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Try(r.Context(), who(r), r.PathValue("lesson"), r.PathValue("item"), in.Parts)
	if err != nil {
		h.fail(w, r, "your turn", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind  string `json:"kind"`
		Place string `json:"place"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Start(r.Context(), who(r), in.Kind, in.Place)
	if err != nil {
		h.fail(w, r, "start", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) attempt(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Attempt(r.Context(), who(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "attempt", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	var in partsBody
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Check(r.Context(), who(r), r.PathValue("id"), r.PathValue("item"), in.Parts)
	if err != nil {
		h.fail(w, r, "check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) self(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Right *bool `json:"right"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Right == nil {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, "say whether you got it", map[string]string{"right": "true or false"})
		return
	}
	out, err := h.svc.SelfCheck(r.Context(), who(r), r.PathValue("id"), r.PathValue("item"), *in.Right)
	if err != nil {
		h.fail(w, r, "self check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) saveAnswers(w http.ResponseWriter, r *http.Request) {
	var in Answers
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveAnswers(r.Context(), who(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, r, "save answers", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	var in Answers
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Submit(r.Context(), who(r), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, r, "submit", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// Teachers -----------------------------------------------------------------------

func groupID(w http.ResponseWriter, r *http.Request) (int32, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return 0, false
	}
	return int32(id), true
}

func (h *Handler) today(w http.ResponseWriter, r *http.Request) {
	groups, err := h.svc.Today(r.Context(), who(r))
	if err != nil {
		h.fail(w, r, "today", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"date": h.svc.today().Format(time.DateOnly), "groups": groups})
}

func (h *Handler) group(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Group(r.Context(), who(r), id)
	if err != nil {
		h.fail(w, r, "group", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) setPosition(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	var in struct {
		Lesson int `json:"lesson"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SetPosition(r.Context(), who(r), id, in.Lesson)
	if err != nil {
		h.fail(w, r, "set position", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) student(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	student, err := strconv.ParseInt(r.PathValue("student"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return
	}
	out, err := h.svc.Student(r.Context(), who(r), id, int32(student))
	if err != nil {
		h.fail(w, r, "student work", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) setDue(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	var in DueInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SetDue(r.Context(), who(r), id, in)
	if err != nil {
		h.fail(w, r, "set due date", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) deleteDue(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	if err := h.svc.DeleteDue(r.Context(), who(r), id, r.PathValue("due")); err != nil {
		h.fail(w, r, "delete due date", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
