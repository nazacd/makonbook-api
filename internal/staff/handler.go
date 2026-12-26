package staff

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/satresults"
	db "github.com/nazacd/makonbook-api/internal/staff/staffdb"
)

// Error codes.
const (
	CodeInvalid       = "invalid_employee"
	CodeLinked        = "employee_linked"
	CodePhotoTooLarge = "photo_too_large"
	CodeInvalidPhoto  = "invalid_photo"
)

const maxPhotoBytes = 512 << 10

// Handler serves the Employees page of the admin panel.
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterAdmin adds the employees behind need (the staff right), and their
// photos for anyone signed in to the panel (the profile shows their own).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, need, signedIn func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/employees", need(h.list))
	mux.HandleFunc("POST /v1/admin/employees", need(h.create))
	mux.HandleFunc("GET /v1/admin/employees/people", need(h.find))
	mux.HandleFunc("PUT /v1/admin/employees/{id}", need(h.update))
	mux.HandleFunc("DELETE /v1/admin/employees/{id}", need(h.delete))
	mux.HandleFunc("PUT /v1/admin/employees/{id}/photo", need(h.setPhoto))
	mux.HandleFunc("DELETE /v1/admin/employees/{id}/photo", need(h.removePhoto))
	mux.HandleFunc("DELETE /v1/admin/teachers/{id}/telegram-username", need(h.removeTelegram))
	mux.HandleFunc("GET /v1/admin/photos/{id}", signedIn(h.photo))
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request, v any, err error) {
	var bad *InputError
	var linked *LinkedError
	switch {
	case err == nil:
		httpx.WriteJSON(w, r, http.StatusOK, v)
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.As(err, &linked):
		httpx.WriteError(w, r, http.StatusConflict, CodeLinked, linked.Message)
	case errors.Is(err, satresults.ErrPortraitTooLarge):
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodePhotoTooLarge, err.Error())
	case errors.Is(err, satresults.ErrInvalidPortrait):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidPhoto, err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.NotFound(w, r)
	case errors.Is(err, ErrUnavailable):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeUnavailable, ErrUnavailable.Error())
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		return // the admin went away
	default:
		slog.ErrorContext(r.Context(), "employees", "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

func pathID(w http.ResponseWriter, r *http.Request) (int32, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id <= 0 {
		httpx.NotFound(w, r)
		return 0, false
	}
	return int32(id), true
}

func by(r *http.Request) string {
	p, _ := admin.PrincipalFrom(r.Context())
	return p.Name
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.List(r.Context())
	h.reply(w, r, out, err)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Create(r.Context(), by(r), in)
	h.reply(w, r, out, err)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in Input
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Update(r.Context(), by(r), id, in)
	h.reply(w, r, out, err)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		h.reply(w, r, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) find(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Find(r.Context(), r.URL.Query().Get("q"))
	h.reply(w, r, out, err)
}

// setPhoto takes the photo as the raw body (JPEG, PNG or WebP, at most
// 512 KB); its bytes decide what it is.
func (h *Handler) setPhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPhotoBytes+1))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || len(data) > maxPhotoBytes {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodePhotoTooLarge, satresults.ErrPortraitTooLarge.Error())
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "couldn't read the photo")
		return
	}
	out, err := h.svc.SetPhoto(r.Context(), by(r), id, data)
	h.reply(w, r, out, err)
}

func (h *Handler) removePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.RemovePhoto(r.Context(), by(r), id)
	h.reply(w, r, out, err)
}

func (h *Handler) removeTelegram(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := h.svc.RemoveTelegram(r.Context(), by(r), id); err != nil {
		h.reply(w, r, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// photo serves a photo on the panel's origin: an employee's, a teacher's
// portrait. Photos are public at /v1/photos/{id} too; a new one gets a new
// id, so each can be cached for long.
func (h *Handler) photo(w http.ResponseWriter, r *http.Request) {
	p, err := db.New(h.svc.pool).Photo(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.NotFound(w, r)
		return
	}
	if err != nil {
		h.reply(w, r, nil, err)
		return
	}
	w.Header().Set("Content-Type", p.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(p.Data)
}
