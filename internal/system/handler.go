// Package system serves endpoints about the service itself: health checks and
// the public app configuration (minimum supported app version).
package system

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Store reads app settings. Satisfied by *systemdb.Queries.
type Store interface {
	GetAppSetting(ctx context.Context, key string) ([]byte, error)
}

// Pinger checks database connectivity. Satisfied by *pgxpool.Pool.
type Pinger interface {
	Ping(ctx context.Context) error
}

type Handler struct {
	store  Store
	db     Pinger
	signIn SignIn
	push   bool

	contactEmail, privacyURL string
}

// SignIn is which ways in the app config offers (spec 21).
type SignIn struct {
	Signup   bool // sign-up (an email code or Google, then an SMS code)
	Reset    bool // password reset by SMS code
	Email    bool // sign-up can start with an email code
	Google   bool // Google sign-in
	Telegram bool // Telegram sign-in
	Apple    bool // Sign in with Apple (the phone app on iPhones)
	// WebOrigin is the web app's origin, where Google's and Telegram's
	// sign-in come back ("" when neither is on). The phone app starts
	// Google's sign-in there, since its state is a cookie of that origin.
	WebOrigin string
}

// WithPush says the server sends push notifications (spec 39): the phone app
// asks for permission and registers only then.
func (h *Handler) WithPush(on bool) *Handler {
	h.push = on
	return h
}

// WithPages says which contact address and privacy policy the app shows (spec
// 45.4); an empty one is left out.
func (h *Handler) WithPages(contactEmail, privacyURL string) *Handler {
	h.contactEmail, h.privacyURL = contactEmail, privacyURL
	return h
}

func NewHandler(store Store, db Pinger) *Handler {
	return &Handler{store: store, db: db}
}

// WithSignIn says which ways in the app config offers.
func (h *Handler) WithSignIn(s SignIn) *Handler {
	h.signIn = s
	return h
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("GET /readyz", h.ready)
	mux.HandleFunc("GET /v1/app/config", h.appConfig)
}

// health reports that the process is up. It never touches dependencies, so a
// database outage doesn't get the container restarted in a loop.
func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

// ready reports whether the service can serve traffic (database reachable).
func (h *Handler) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.db.Ping(ctx); err != nil {
		httpx.Logger(r.Context()).Warn("readiness check failed", slog.Any("err", err))
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeUnavailable, "database unavailable")
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

// MinAppVersion is the oldest app version allowed per platform. Older apps
// show an "update the app" screen (spec D15).
type MinAppVersion struct {
	Android string `json:"android"`
	IOS     string `json:"ios"`
}

type AppConfig struct {
	MinAppVersion MinAppVersion `json:"min_app_version"`
	// Signup: people can sign up (an email code or Google, then an SMS
	// code). Reset: they can reset their password with an SMS code. Email:
	// sign-up can start with an email. Google: Google sign-in.
	Signup   bool `json:"signup"`
	Reset    bool `json:"reset"`
	Email    bool `json:"email"`
	Google   bool `json:"google"`
	Telegram bool `json:"telegram"`
	Apple    bool `json:"apple"`
	// WebOrigin: the web app's origin ("" when neither Google nor Telegram
	// is on). The phone app opens Google's sign-in on it.
	WebOrigin string `json:"web_origin"`
	// Push: the server sends push notifications; a phone registers for them
	// (spec 39). False: it must not ask for permission.
	Push bool `json:"push"`
	// ContactEmail is the address in the app's rules and privacy pages;
	// absent: none is set. PrivacyURL is the privacy policy.
	ContactEmail string `json:"contact_email,omitempty"`
	PrivacyURL   string `json:"privacy_url,omitempty"`
}

func (h *Handler) appConfig(w http.ResponseWriter, r *http.Request) {
	raw, err := h.store.GetAppSetting(r.Context(), "min_app_version")
	if err != nil {
		httpx.Logger(r.Context()).Error("load min_app_version", slog.Any("err", err))
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "internal error")
		return
	}

	cfg := AppConfig{Signup: h.signIn.Signup, Reset: h.signIn.Reset, Email: h.signIn.Email, Google: h.signIn.Google, Telegram: h.signIn.Telegram,
		Apple: h.signIn.Apple, WebOrigin: h.signIn.WebOrigin, Push: h.push,
		ContactEmail: h.contactEmail, PrivacyURL: h.privacyURL}
	if err := json.Unmarshal(raw, &cfg.MinAppVersion); err != nil {
		httpx.Logger(r.Context()).Error("decode min_app_version", slog.Any("err", err))
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "internal error")
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, cfg)
}
