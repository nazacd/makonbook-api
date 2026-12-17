package places

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

const CodeInvalid = "invalid_places"

// Handler serves the Branches page of the admin panel.
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterAdmin adds the places, behind the school right (spec 13.1).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, need func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/places", need(h.list))
	mux.HandleFunc("PUT /v1/admin/places/offices/{id}", need(h.place))
	mux.HandleFunc("POST /v1/admin/places/regions", need(h.addRegion))
	mux.HandleFunc("PUT /v1/admin/places/regions/{id}", need(h.renameRegion))
	mux.HandleFunc("DELETE /v1/admin/places/regions/{id}", need(h.deleteRegion))
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request, v Listing, err error) {
	var bad *InputError
	switch {
	case err == nil:
		httpx.WriteJSON(w, r, http.StatusOK, v)
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.Is(err, ErrNotFound):
		httpx.NotFound(w, r)
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		return // the admin went away
	default:
		slog.ErrorContext(r.Context(), "places", "error", err)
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

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.List(r.Context())
	h.reply(w, r, out, err)
}

func (h *Handler) place(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Department string `json:"department"`
		RegionID   *int32 `json:"region_id"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	region := int32(0)
	if in.RegionID != nil {
		region = *in.RegionID
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.PlaceOffice(r.Context(), id, in.Department, region, pr.Name)
	h.reply(w, r, out, err)
}

func (h *Handler) addRegion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.AddRegion(r.Context(), in.Name)
	h.reply(w, r, out, err)
}

func (h *Handler) renameRegion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.RenameRegion(r.Context(), id, in.Name)
	h.reply(w, r, out, err)
}

func (h *Handler) deleteRegion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.DeleteRegion(r.Context(), id)
	h.reply(w, r, out, err)
}
