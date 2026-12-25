package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
)

// CookieName holds the admin session. HttpOnly (the page's scripts can't read
// it), SameSite=Strict, Secure outside development.
const CookieName = "mb_admin"

// CSRFHeader must accompany every admin request that changes something. A
// page on another origin can't add a custom header without a CORS preflight,
// which this API never grants — so the cookie alone is never enough.
const CSRFHeader = "X-MakonBook-Admin"

// Error codes specific to the admin panel (see api/openapi.yaml).
//
//nolint:gosec // G101: these are error codes, not credentials
const (
	CodeInvalidCredentials = "invalid_credentials"
	CodeNotAdmin           = "not_admin"
	CodeSetupInvalid       = "setup_link_invalid"
	CodeWeakPassword       = "weak_password"
)

// Sign-in limits: per client IP, and per login name — the panel must not
// become a way to guess HolliHop passwords.
const (
	ipLimit    = 20
	loginLimit = 5
	window     = 15 * time.Minute
)

type Handler struct {
	svc        *Service
	panel      Panel
	trustProxy bool
	secure     bool
	byIP       *ratelimit.Limiter
	byLogin    *ratelimit.Limiter
}

// NewHandler: secureCookie should be true everywhere but local development
// over plain HTTP.
func NewHandler(svc *Service, panel Panel, trustProxy, secureCookie bool) *Handler {
	return &Handler{
		svc:        svc,
		panel:      panel,
		trustProxy: trustProxy,
		secure:     secureCookie,
		byIP:       ratelimit.New(ipLimit, window),
		byLogin:    ratelimit.New(loginLimit, window),
	}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/admin/login", h.login)
	mux.HandleFunc("POST /v1/admin/setup/check", h.setupCheck)
	mux.HandleFunc("POST /v1/admin/setup", h.setup)
	mux.HandleFunc("POST /v1/admin/logout", h.Require(h.logout))
	mux.HandleFunc("GET /v1/admin/me", h.Require(h.me))
	h.registerPanel(mux)
}

type ctxKey struct{}

// PrincipalFrom returns the signed-in admin of a request that passed Require.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Require lets signed-in admins through; changes also need the CSRF header.
func (h *Handler) Require(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(CSRFHeader) == "" {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "missing "+CSRFHeader+" header")
			return
		}
		c, _ := r.Cookie(CookieName)
		token := ""
		if c != nil {
			token = c.Value
		}
		p, err := h.svc.Authenticate(r.Context(), token)
		if errors.Is(err, ErrUnauthorized) {
			httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "sign in again")
			return
		}
		if err != nil {
			h.internal(w, r, "authenticate admin", err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, p)))
	}
}

// Guard wraps a handler: Require, and then a check.
type Guard = func(http.HandlerFunc) http.HandlerFunc

// Need is Require for those whose role has one of the rights (roles.go):
// every page of the panel asks for one, so a page that isn't in someone's
// panel refuses them too.
func (h *Handler) Need(rights ...Right) Guard {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return h.Require(func(w http.ResponseWriter, r *http.Request) {
			p, _ := PrincipalFrom(r.Context())
			if !slices.ContainsFunc(rights, p.Has) {
				httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "your role in the panel can't do this")
				return
			}
			next(w, r)
		})
	}
}

type loginRequest struct {
	// Kind: "hollihop" (the default) checks the login with HolliHop;
	// "satmakon" is a SATMAKON account's username (accounts.go).
	Kind     string `json:"kind"`
	Login    string `json:"login"`
	Password string `json:"password"`
}

// Sign-in kinds.
const (
	KindHolliHop = "hollihop"
	KindSATMAKON = "satmakon"
)

// Profile is what the panel shows about the signed-in admin.
type Profile struct {
	Name        string   `json:"name"`
	MemberType  string   `json:"member_type"`
	MemberID    int32    `json:"member_id"`
	Role        Role     `json:"role"`
	Rights      []Right  `json:"rights"`       // what the role may see and do, in the panel's order
	AllBranches bool     `json:"all_branches"` // every role but admin
	Offices     []Office `json:"offices"`      // the branches they can see
	// PhotoURL is their photo as an employee (spec 44), or their teacher
	// portrait (spec 37.10); Employee, who they are on the employees' list.
	PhotoURL *string     `json:"photo_url"`
	Employee *StaffEntry `json:"employee"`
}

// StaffEntry is a panel member as the school's employees' list has them.
type StaffEntry struct {
	Name     string `json:"name"`
	Position string `json:"position"` // the list's, else HolliHop's
	Office   string `json:"office"`
	Phone    string `json:"phone"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(CSRFHeader) == "" {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "missing "+CSRFHeader+" header")
		return
	}
	var req loginRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.Kind == "" {
		req.Kind = KindHolliHop
	}
	if req.Kind != KindHolliHop && req.Kind != KindSATMAKON {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "kind is hollihop or satmakon")
		return
	}
	if req.Login == "" || req.Password == "" || len(req.Login) > 100 || len(req.Password) > 256 {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "login and password are required")
		return
	}
	now := time.Now()
	if !h.byIP.Allow(httpx.ClientIP(r, h.trustProxy), now) || !h.byLogin.Allow(req.Kind+":"+strings.ToLower(strings.TrimSpace(req.Login)), now) {
		w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
		httpx.WriteError(w, r, http.StatusTooManyRequests, httpx.CodeRateLimited, "too many sign-in attempts; try again in 15 minutes")
		return
	}

	var token string
	var p Principal
	var err error
	if req.Kind == KindSATMAKON {
		token, p, err = h.svc.LoginAccount(r.Context(), req.Login, req.Password)
	} else {
		token, p, err = h.svc.Login(r.Context(), req.Login, req.Password)
	}
	switch {
	case errors.Is(err, ErrBadCredentials), errors.Is(err, ErrBadAccount):
		httpx.WriteError(w, r, http.StatusUnauthorized, CodeInvalidCredentials, err.Error())
		return
	case errors.Is(err, ErrNotAdmin):
		httpx.WriteError(w, r, http.StatusForbidden, CodeNotAdmin, ErrNotAdmin.Error()+"; ask a manager, the CEO or the IT moderator")
		return
	case errors.Is(err, ErrUnavailable):
		httpx.Logger(r.Context()).Warn("admin sign-in: HolliHop unavailable", slog.Any("err", err))
		httpx.WriteError(w, r, http.StatusServiceUnavailable, httpx.CodeUnavailable, ErrUnavailable.Error())
		return
	case err != nil:
		h.internal(w, r, "admin sign-in", err)
		return
	}
	httpx.Logger(r.Context()).Info("admin signed in", slog.String("member_type", p.MemberType), slog.Int("member_id", int(p.MemberID)))
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is off only for local development over plain HTTP
		Name: CookieName, Value: token, Path: "/", MaxAge: int(SessionTTL.Seconds()),
		HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteStrictMode,
	})
	h.writeProfile(w, r, p)
}

type setupRequest struct {
	Token    string `json:"token"`
	Password string `json:"password"`
}

// SetupInfo is whom a working setup link is for.
type SetupInfo struct {
	Username  string     `json:"username"`
	Name      string     `json:"name"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"` // while the link works
}

// setupStart checks what every setup request needs (no session: the link is
// the proof) and reads it.
func (h *Handler) setupStart(w http.ResponseWriter, r *http.Request) (setupRequest, bool) {
	var req setupRequest
	if r.Header.Get(CSRFHeader) == "" {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "missing "+CSRFHeader+" header")
		return req, false
	}
	if !httpx.DecodeJSON(w, r, &req) {
		return req, false
	}
	if !h.byIP.Allow(httpx.ClientIP(r, h.trustProxy), time.Now()) {
		w.Header().Set("Retry-After", strconv.Itoa(int(window.Seconds())))
		httpx.WriteError(w, r, http.StatusTooManyRequests, httpx.CodeRateLimited, "too many attempts; try again in 15 minutes")
		return req, false
	}
	if req.Token == "" || len(req.Token) > 100 {
		httpx.WriteError(w, r, http.StatusGone, CodeSetupInvalid, ErrSetupInvalid.Error())
		return req, false
	}
	return req, true
}

// setupCheck says whom a setup link is for, before they choose a password.
func (h *Handler) setupCheck(w http.ResponseWriter, r *http.Request) {
	req, ok := h.setupStart(w, r)
	if !ok {
		return
	}
	a, err := h.svc.SetupAccount(r.Context(), req.Token)
	if h.setupError(w, r, err) {
		return
	}
	until := a.SetupExpiresAt.Time
	httpx.WriteJSON(w, r, http.StatusOK, SetupInfo{Username: a.Username, Name: a.Name, ExpiresAt: &until})
}

// setup sets a SATMAKON account's password from its setup link.
func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	req, ok := h.setupStart(w, r)
	if !ok {
		return
	}
	if len(req.Password) > 1024 {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeWeakPassword, ErrWeakPassword.Error())
		return
	}
	a, err := h.svc.SetPassword(r.Context(), req.Token, req.Password)
	if h.setupError(w, r, err) {
		return
	}
	httpx.Logger(r.Context()).Info("admin account password set", slog.Int("account", int(a.ID)))
	httpx.WriteJSON(w, r, http.StatusOK, SetupInfo{Username: a.Username, Name: a.Name})
}

func (h *Handler) setupError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, ErrSetupInvalid):
		httpx.WriteError(w, r, http.StatusGone, CodeSetupInvalid, err.Error())
	case errors.Is(err, ErrWeakPassword):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeWeakPassword, err.Error())
	default:
		h.internal(w, r, "admin account setup", err)
	}
	return true
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(CookieName); err == nil {
		if err := h.svc.Logout(r.Context(), c.Value); err != nil {
			h.internal(w, r, "admin sign-out", err)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: as above
		Name: CookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: h.secure, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	h.writeProfile(w, r, p)
}

func (h *Handler) writeProfile(w http.ResponseWriter, r *http.Request, p Principal) {
	all, err := h.svc.Offices(r.Context())
	if err != nil {
		h.internal(w, r, "offices", err)
		return
	}
	offices := []Office{}
	for _, o := range all {
		if p.CanSeeOffice(o.ID) {
			offices = append(offices, o)
		}
	}
	photo, entry, err := h.svc.StaffEntry(r.Context(), p)
	if err != nil {
		h.internal(w, r, "staff entry", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, Profile{
		Name: p.Name, MemberType: p.MemberType, MemberID: p.MemberID, Role: p.Role, Rights: p.Role.Rights(),
		AllBranches: p.Scope().All, Offices: offices, PhotoURL: photo, Employee: entry,
	})
}

func (h *Handler) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	httpx.Logger(r.Context()).Error(what, slog.Any("err", err))
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "internal error")
}
