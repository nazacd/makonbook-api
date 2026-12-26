package parentpages

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/parents"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// CodeInvalidDate: not a month the diary has.
const CodeInvalidDate = "invalid_date"

// require wraps a handler behind a parent's token (parents.Handler).
type require func(next func(http.ResponseWriter, *http.Request, parents.Session)) http.HandlerFunc

// Register adds the pages, behind signedIn.
func (s *Service) Register(mux *http.ServeMux, signedIn require) {
	mux.HandleFunc("GET /v1/parent/home", signedIn(func(w http.ResponseWriter, r *http.Request, sess parents.Session) {
		out, err := s.Home(r.Context(), sess)
		answer(w, r, "home", out, err)
	}))
	mux.HandleFunc("GET /v1/parent/diary", signedIn(s.diary))
	// The versions of the app before the pages read this one.
	mux.HandleFunc("GET /v1/parent/attendance", signedIn(func(w http.ResponseWriter, r *http.Request, sess parents.Session) {
		groups, err := s.Attendance(r.Context(), sess.Student)
		today := s.homework.SchoolDay()
		answer(w, r, "attendance", map[string]any{"from": today.AddDate(0, 0, -attendance.RecordsBackFull).Format(dayLayout), "to": today.Format(dayLayout), "groups": groups}, err)
	}))
	mux.HandleFunc("GET /v1/parent/grades", signedIn(func(w http.ResponseWriter, r *http.Request, sess parents.Session) {
		out, err := s.Grades(r.Context(), sess.Student)
		answer(w, r, "grades", out, err)
	}))
	mux.HandleFunc("GET /v1/parent/teachers", signedIn(func(w http.ResponseWriter, r *http.Request, sess parents.Session) {
		out, err := s.Teachers(r.Context(), sess.Student)
		answer(w, r, "teachers", out, err)
	}))
}

func (s *Service) diary(w http.ResponseWriter, r *http.Request, sess parents.Session) {
	var month time.Time
	err := error(nil)
	if raw := r.URL.Query().Get("month"); raw != "" {
		if month, err = time.Parse(monthLayout, raw); err != nil {
			err = ErrMonth
		}
	}
	var out Diary
	if err == nil {
		out, err = s.Diary(r.Context(), sess.Student, month)
	}
	if errors.Is(err, ErrMonth) {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidDate, "month is YYYY-MM, one of the last six")
		return
	}
	answer(w, r, "diary", out, err)
}

func answer(w http.ResponseWriter, r *http.Request, what string, out any, err error) {
	if err != nil {
		slog.ErrorContext(r.Context(), "parents' pages: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
		return
	}
	// A child's records and teachers' numbers: not for a cache on the way.
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, r, http.StatusOK, out)
}
