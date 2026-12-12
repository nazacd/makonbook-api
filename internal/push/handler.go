package push

import (
	"errors"
	"net/http"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Error codes of this package's endpoints (see api/openapi.yaml).
const (
	CodeInvalidToken = "invalid_push_token"
	CodeInvalid      = "invalid_push"
)

// ParentSession is a parent's session as the parents' handler knows it: the
// child it is for, and the phone.
type ParentSession struct {
	ID       int64
	Student  int32
	DeviceID string
}

// RequireParent wraps a handler so that only a parent's token reaches it.
type RequireParent func(next func(http.ResponseWriter, *http.Request, ParentSession)) http.HandlerFunc

type Handler struct {
	svc     *Service
	require func(http.HandlerFunc) http.HandlerFunc
	parent  RequireParent
}

// NewHandler: require lets a signed-in student or teacher through; parent a
// parent's session.
func NewHandler(svc *Service, require func(http.HandlerFunc) http.HandlerFunc, parent RequireParent) *Handler {
	return &Handler{svc: svc, require: require, parent: parent}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("PUT /v1/me/push-device", h.require(h.register))
	mux.HandleFunc("DELETE /v1/me/push-device", h.require(h.unregister))
	mux.HandleFunc("GET /v1/me/notification-settings", h.require(h.settings))
	mux.HandleFunc("PUT /v1/me/notification-settings", h.require(h.saveSettings))
	mux.HandleFunc("PUT /v1/parent/push-device", h.parent(h.parentRegister))
	mux.HandleFunc("DELETE /v1/parent/push-device", h.parent(h.parentUnregister))
	mux.HandleFunc("GET /v1/parent/notification-settings", h.parent(h.parentSettings))
	mux.HandleFunc("PUT /v1/parent/notification-settings", h.parent(h.parentSaveSettings))
	mux.HandleFunc("GET /v1/parent/notifications", h.parent(h.parentNotifications))
	mux.HandleFunc("PUT /v1/parent/notifications/read", h.parent(h.parentRead))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *Invalid
	switch {
	case errors.Is(err, ErrInvalidToken):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidToken, "that isn't an Expo push token")
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	default:
		httpx.Logger(r.Context()).Error("push: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "internal error")
	}
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var in Device
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if err := h.svc.RegisterPerson(r.Context(), p.SessionID, in); err != nil {
		h.fail(w, r, "register device", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) unregister(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if err := h.svc.UnregisterPerson(r.Context(), p.SessionID); err != nil {
		h.fail(w, r, "unregister device", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	out, err := h.svc.Settings(r.Context(), p.Kind, p.ID, "")
	if err != nil {
		h.fail(w, r, "settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) saveSettings(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	var in SettingsChange
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveSettings(r.Context(), p.Kind, p.ID, "", in)
	if err != nil {
		h.fail(w, r, "save settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) parentRegister(w http.ResponseWriter, r *http.Request, sess ParentSession) {
	var in Device
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if err := h.svc.RegisterParent(r.Context(), sess.ID, in); err != nil {
		h.fail(w, r, "register a parent's device", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) parentUnregister(w http.ResponseWriter, r *http.Request, sess ParentSession) {
	if err := h.svc.UnregisterParent(r.Context(), sess.ID); err != nil {
		h.fail(w, r, "unregister a parent's device", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) parentSettings(w http.ResponseWriter, r *http.Request, sess ParentSession) {
	out, err := h.svc.Settings(r.Context(), KindParent, sess.Student, sess.DeviceID)
	if err != nil {
		h.fail(w, r, "a parent's settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) parentSaveSettings(w http.ResponseWriter, r *http.Request, sess ParentSession) {
	var in SettingsChange
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveSettings(r.Context(), KindParent, sess.Student, sess.DeviceID, in)
	if err != nil {
		h.fail(w, r, "save a parent's settings", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) parentNotifications(w http.ResponseWriter, r *http.Request, sess ParentSession) {
	lang := r.URL.Query().Get("lang")
	if lang != "" && lang != "uz" && lang != "ru" && lang != "en" {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, `lang is "uz", "ru" or "en"`)
		return
	}
	items, unread, err := h.svc.ParentNotifications(r.Context(), sess.Student, sess.DeviceID, lang)
	if err != nil {
		h.fail(w, r, "a parent's notifications", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"items": items, "unread": unread})
}

func (h *Handler) parentRead(w http.ResponseWriter, r *http.Request, sess ParentSession) {
	var in struct {
		Upto int64 `json:"upto"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Upto <= 0 {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, `"upto" is the id of the newest notification read`)
		return
	}
	unread, err := h.svc.ParentRead(r.Context(), sess.Student, sess.DeviceID, in.Upto)
	if err != nil {
		h.fail(w, r, "a parent reads", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"unread": unread})
}
