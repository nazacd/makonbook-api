package school

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

const (
	CodeInvalid = "invalid_school_stats"
	// CodeLoading: HolliHop is still being read; ask again in a moment (the
	// same code as the SAT results').
	CodeLoading = "hollihop_loading"
)

// readWait is how long a request waits for HolliHop to be read before it is
// told to ask again: within the server's 30 s write timeout.
const readWait = 20 * time.Second

// Handler serves the statistics to the admin panel.
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterAdmin adds the statistics, behind the school right (spec 13.1).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, super func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/school", super(h.stats))
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	year := 0
	if v := q.Get("year"); v != "" {
		y, err := strconv.Atoi(v)
		if err != nil {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "year is a number")
			return
		}
		year = y
	}
	place, err := places.ParseFilter(q)
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
		return
	}
	out, err := h.svc.Stats(WaitAtMost(r.Context(), readWait), year, place)
	var bad *InputError
	switch {
	case err == nil:
		httpx.WriteJSON(w, r, http.StatusOK, out)
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		return // the admin went away
	case errors.Is(err, ErrLoading):
		w.Header().Set("Retry-After", "5")
		httpx.WriteError(w, r, http.StatusServiceUnavailable, CodeLoading, "HolliHop is still being read: ask again in a moment")
	default:
		slog.ErrorContext(r.Context(), "school stats", "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}
