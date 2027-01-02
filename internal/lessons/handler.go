package lessons

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Handler serves the teacher's lesson list.
type Handler struct {
	svc      *Service
	location *time.Location
	require  func(http.HandlerFunc) http.HandlerFunc
	now      func() time.Time
	attached func(ctx context.Context, teacher int32, day time.Time) ([]Attached, error)
}

// NewHandler: require is auth's Require middleware.
func NewHandler(svc *Service, location *time.Location, require func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, location: location, require: require, now: time.Now}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/teacher/lessons", h.require(h.teacherLessons))
}

type lessonsResponse struct {
	Date    string   `json:"date"`
	Lessons []Lesson `json:"lessons"`
	// Attached: a support teacher's only, the lessons of the teachers they
	// are attached to.
	Attached *[]Attached `json:"attached,omitempty"`
}

// WithAttached adds the lessons of a support teacher's teachers: f answers
// nil for a teacher who isn't one (homework.Service.AttachedLessons).
func (h *Handler) WithAttached(f func(ctx context.Context, teacher int32, day time.Time) ([]Attached, error)) *Handler {
	h.attached = f
	return h
}

var errBadDate = errors.New("date must be YYYY-MM-DD")

func (h *Handler) teacherLessons(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Kind != people.KindTeacher {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers have lessons to run")
		return
	}
	day, err := h.day(r.URL.Query().Get("date"))
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
		return
	}
	lessons, err := h.svc.TeacherLessons(r.Context(), p.ID, day)
	if err != nil {
		httpx.Logger(r.Context()).Error("teacher lessons", slog.Any("err", err))
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
		return
	}
	out := lessonsResponse{Date: day.Format(time.DateOnly), Lessons: lessons}
	if h.attached != nil {
		attached, err := h.attached(r.Context(), p.ID, day)
		if err != nil {
			httpx.Logger(r.Context()).Error("attached teachers' lessons", slog.Any("err", err))
			httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
			return
		}
		if attached != nil {
			out.Attached = &attached
		}
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// day parses ?date=, defaulting to today in the school's time zone.
func (h *Handler) day(s string) (time.Time, error) {
	if s == "" {
		y, m, d := h.now().In(h.location).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, errBadDate
	}
	return t, nil
}
