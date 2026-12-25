package rating

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
)

const (
	CodeEnrolledOnly  = "enrolled_only"
	CodeInvalidRating = "invalid_rating"
	CodeRatingClosed  = "rating_closed"
	CodeNotLessonDay  = "not_lesson_day"
	CodeInvalidDate   = "invalid_date"
	CodeWeeklyStarted = "weekly_started"
)

// Handler serves the student's rating page and the teachers' lesson sheets.
type Handler struct {
	svc      *Service
	location *time.Location
	now      func() time.Time
	// require lets in anyone signed in; requireContent also keeps out
	// registered students without a phone.
	require, requireContent func(http.HandlerFunc) http.HandlerFunc
}

func NewHandler(svc *Service, location *time.Location, require, requireContent func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc.WithLocation(location), location: location, now: time.Now, require: require, requireContent: requireContent}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/rating", h.requireContent(h.mine))
	mux.HandleFunc("GET /v1/teacher/rating/board", h.require(h.teacher(h.board)))
	mux.HandleFunc("GET /v1/teacher/rating/missed", h.require(h.teacher(h.missed)))
	mux.HandleFunc("GET /v1/teacher/groups/{id}/ratings", h.require(h.teacher(h.sheet)))
	mux.HandleFunc("PUT /v1/teacher/groups/{id}/ratings/{date}", h.require(h.teacher(h.save)))
	mux.HandleFunc("DELETE /v1/teacher/groups/{id}/ratings/{date}/{client_id}", h.require(h.teacher(h.remove)))
	// By the week, from the Monday the office sets (spec 29.12).
	mux.HandleFunc("GET /v1/teacher/rating/week", h.require(h.teacher(h.teacherWeek)))
	mux.HandleFunc("GET /v1/teacher/groups/{id}/week-ratings", h.require(h.teacher(h.weekSheet)))
	mux.HandleFunc("PUT /v1/teacher/groups/{id}/week-ratings/{week}", h.require(h.teacher(h.saveWeek)))
	mux.HandleFunc("DELETE /v1/teacher/groups/{id}/week-ratings/{week}/{client_id}", h.require(h.teacher(h.removeWeek)))
}

// SetClock sets the handler's clock (tests).
func (h *Handler) SetClock(now func() time.Time) { h.now, h.svc.now = now, now }

// today is the school's date, as midnight UTC.
func (h *Handler) today() time.Time {
	y, m, d := h.now().In(h.location).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func (h *Handler) teacher(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindTeacher {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers rate lessons")
			return
		}
		next(w, r, p.ID)
	}
}

// monthOf reads ?month=2026-12 (this month without it); false after answering 422.
func (h *Handler) monthOf(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	raw := r.URL.Query().Get("month")
	if raw == "" {
		return MonthOf(h.today()), true
	}
	m, err := time.Parse(monthLayout, raw)
	if err != nil {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidDate, "month is YYYY-MM")
		return time.Time{}, false
	}
	return m, true
}

func (h *Handler) dayOf(w http.ResponseWriter, r *http.Request, raw string) (time.Time, bool) {
	d, err := time.Parse(dayLayout, raw)
	if err != nil {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidDate, "date is YYYY-MM-DD")
		return time.Time{}, false
	}
	return d, true
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Kind != people.KindStudent {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a student")
		return
	}
	if p.Registered {
		httpx.WriteError(w, r, http.StatusForbidden, CodeEnrolledOnly, "the rating is for SAT MAKON's students")
		return
	}
	month, ok := h.monthOf(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Mine(r.Context(), p.ID, month, h.today())
	if err != nil {
		h.fail(w, r, "my rating", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) board(w http.ResponseWriter, r *http.Request, _ int32) {
	month, ok := h.monthOf(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Board(r.Context(), month)
	if err != nil {
		h.fail(w, r, "rating board", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) missed(w http.ResponseWriter, r *http.Request, teacher int32) {
	month, ok := h.monthOf(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Missed(r.Context(), teacher, month)
	if err != nil {
		h.fail(w, r, "missed ratings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// ForParent answers a child's month for the parents' API (spec 12): the
// student's own view without the board.
func (h *Handler) ForParent(w http.ResponseWriter, r *http.Request, student int32) {
	month, ok := h.monthOf(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Mine(r.Context(), student, month, h.today())
	if err != nil {
		h.fail(w, r, "a child's rating", err)
		return
	}
	// A parent sees their child, not the other children.
	out.Board = []BoardRow{}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) group(w http.ResponseWriter, r *http.Request) (int32, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		httpx.NotFound(w, r)
		return 0, false
	}
	return int32(id), true
}

func (h *Handler) sheet(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	today := h.today()
	day := today
	if raw := r.URL.Query().Get("date"); raw != "" {
		if day, ok = h.dayOf(w, r, raw); !ok {
			return
		}
	}
	out, err := h.svc.Sheet(r.Context(), teacher, group, day, today)
	if err != nil {
		h.fail(w, r, "rating sheet", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) save(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.dayOf(w, r, r.PathValue("date"))
	if !ok {
		return
	}
	var in struct {
		Ratings []Input `json:"ratings"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Save(r.Context(), teacher, group, day, h.today(), in.Ratings)
	if err != nil {
		h.fail(w, r, "save ratings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) remove(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.dayOf(w, r, r.PathValue("date"))
	if !ok {
		return
	}
	student, err := strconv.ParseInt(r.PathValue("client_id"), 10, 32)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	if err := h.svc.Remove(r.Context(), teacher, group, day, h.today(), int32(student)); err != nil {
		h.fail(w, r, "remove rating", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// weekQuery reads ?week= (any day of it; this week without it).
func (h *Handler) weekQuery(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	if raw := r.URL.Query().Get("week"); raw != "" {
		return h.dayOf(w, r, raw)
	}
	return h.today(), true
}

func (h *Handler) teacherWeek(w http.ResponseWriter, r *http.Request, teacher int32) {
	day, ok := h.weekQuery(w, r)
	if !ok {
		return
	}
	out, err := h.svc.TeacherWeek(r.Context(), teacher, day, h.now())
	if err != nil {
		h.fail(w, r, "week of ratings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) weekSheet(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.weekQuery(w, r)
	if !ok {
		return
	}
	out, err := h.svc.WeekSheet(r.Context(), teacher, group, day, h.now())
	if err != nil {
		h.fail(w, r, "week rating sheet", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) saveWeek(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.dayOf(w, r, r.PathValue("week"))
	if !ok {
		return
	}
	var in struct {
		SentAt  *time.Time  `json:"sent_at"`
		Ratings []WeekInput `json:"ratings"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveWeek(r.Context(), teacher, group, day, h.now(), in.SentAt, in.Ratings)
	if err != nil {
		h.fail(w, r, "save week ratings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) removeWeek(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, ok := h.group(w, r)
	if !ok {
		return
	}
	day, ok := h.dayOf(w, r, r.PathValue("week"))
	if !ok {
		return
	}
	student, err := strconv.ParseInt(r.PathValue("client_id"), 10, 32)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	if err := h.svc.RemoveWeek(r.Context(), teacher, group, day, h.now(), int32(student)); err != nil {
		h.fail(w, r, "remove week rating", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *InputError
	switch {
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidRating, bad.Message)
	case errors.Is(err, ErrNotFound):
		httpx.NotFound(w, r)
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not your group")
	case errors.Is(err, ErrWeeklyOff):
		httpx.WriteError(w, r, http.StatusConflict, CodeWeeklyOff, "this week is rated by lesson, not as a week")
	case errors.Is(err, ErrWeeklyStarted):
		httpx.WriteError(w, r, http.StatusConflict, CodeWeeklyStarted, "weekly ratings have begun: the Monday can't be changed any more")
	case errors.Is(err, postgres.ErrBusy):
		httpx.WriteBusy(w, r)
	case errors.Is(err, ErrClosed):
		httpx.WriteError(w, r, http.StatusConflict, CodeRatingClosed, "this lesson's time to be rated is over, or hasn't come")
	case errors.Is(err, ErrNotLesson):
		httpx.WriteError(w, r, http.StatusConflict, CodeNotLessonDay, "the group has no lesson on that day")
	default:
		slog.ErrorContext(r.Context(), what, "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}
