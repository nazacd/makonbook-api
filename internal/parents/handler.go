package parents

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	gosync "sync"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// Error codes of parents' access (see api/openapi.yaml).
const (
	CodeInvalidCode   = "invalid_parent_code"
	CodeInvalidReport = "invalid_report"
	CodePaused        = "parent_sign_in_paused"
)

// Many wrong codes in an hour alert the admins (the limits: guard.go). One
// network alone can't reach alarmWrong: it has its own.
const (
	alarmWrong   = 50 // from anywhere
	alarmNetwork = 20 // from one network
	alarmLists   = 10 // networks named in the alert
)

type Handler struct {
	svc        *Service
	location   *time.Location
	requireMe  func(http.HandlerFunc) http.HandlerFunc // auth.Require: students' and teachers' tokens
	trustProxy bool
	guard      *guard
	log        *slog.Logger

	// seen is told that a child's parent used the app (spec 31).
	seen func(ctx context.Context, kind string, id int32)
	// rating answers a child's month of teachers' ratings (spec 29.11).
	rating func(w http.ResponseWriter, r *http.Request, student int32)

	mu        gosync.Mutex
	wrongHour time.Time      // the hour wrong codes are counted in
	wrong     map[string]int // wrong codes per network this hour
	alarmed   int            // what the admins were told this hour: 1 of one network, 2 of many wrong codes
}

// NewHandler: requireMe is auth's Require (for a student's own code).
func NewHandler(svc *Service, location *time.Location, requireMe func(http.HandlerFunc) http.HandlerFunc, trustProxy bool, log *slog.Logger) *Handler {
	return &Handler{
		svc: svc, location: location, requireMe: requireMe, trustProxy: trustProxy, log: log,
		guard: newGuard(), wrong: map[string]int{},
	}
}

// WithActivity has every request of a parent's session noted for the daily
// count of people who use the platform, by the child.
func (h *Handler) WithActivity(seen func(ctx context.Context, kind string, id int32)) *Handler {
	h.seen = seen
	return h
}

// WithRating adds GET /v1/parent/rating: the child's month as the student
// sees it, without the board.
func (h *Handler) WithRating(rating func(w http.ResponseWriter, r *http.Request, student int32)) *Handler {
	h.rating = rating
	return h
}

func (h *Handler) Register(mux *http.ServeMux) {
	if h.rating != nil {
		mux.HandleFunc("GET /v1/parent/rating", h.require(func(w http.ResponseWriter, r *http.Request, sess Session) {
			h.rating(w, r, sess.Student)
		}))
	}
	mux.HandleFunc("POST /v1/parent/login", h.login)
	mux.HandleFunc("POST /v1/parent/logout", h.require(h.logout))
	mux.HandleFunc("GET /v1/parent/child", h.require(h.child))
	mux.HandleFunc("GET /v1/parent/reports", h.require(h.reports))
	mux.HandleFunc("POST /v1/parent/reports", h.require(h.sendReport))
	mux.HandleFunc("GET /v1/me/parent-code", h.requireMe(h.myCode))
}

// require lets a parent's session through (never a student's or teacher's).
// Require lets another package's handler behind a parent's token (push
// notifications, spec 39).
func (h *Handler) Require(next func(http.ResponseWriter, *http.Request, Session)) http.HandlerFunc {
	return h.require(next)
}

func (h *Handler) require(next func(http.ResponseWriter, *http.Request, Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		sess, err := h.svc.Authenticate(r.Context(), strings.TrimSpace(token))
		if errors.Is(err, ErrUnauthenticated) {
			httpx.WriteError(w, r, http.StatusUnauthorized, httpx.CodeUnauthorized, "enter the child's code again")
			return
		}
		if err != nil {
			h.internal(w, r, "authenticate", err)
			return
		}
		if h.seen != nil {
			h.seen(r.Context(), "parent", sess.Student)
		}
		if sess.first {
			h.sawNetwork(r.Context(), sources(httpx.ClientIP(r, h.trustProxy))[0].key)
		}
		next(w, r, sess)
	}
}

func (h *Handler) today() time.Time {
	y, m, d := time.Now().In(h.location).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

type loginRequest struct {
	Code     string `json:"code"`
	DeviceID string `json:"device_id"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	if req.DeviceID == "" || len(req.DeviceID) > 100 || len(req.Code) > 20 {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "code and device_id are required")
		return
	}
	from, now := sources(httpx.ClientIP(r, h.trustProxy)), time.Now()
	ip := from[0].key
	try, wait := h.guard.begin(from, req.DeviceID, now)
	if try == nil {
		minutes := int(math.Ceil(wait.Minutes()))
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		httpx.WriteError(w, r, http.StatusTooManyRequests, httpx.CodeRateLimited, fmt.Sprintf("too many wrong codes, try again in %d min", minutes))
		return
	}
	// Before the code is looked at: the answer says nothing of it.
	if until, err := h.svc.Paused(r.Context(), ip, req.DeviceID); err != nil || until != nil {
		try.undo()
		if err != nil {
			h.internal(w, r, "sign-in paused", err)
			return
		}
		httpx.WriteJSON(w, r, http.StatusForbidden, map[string]any{"error": map[string]any{"code": CodePaused, "until": until, "request_id": httpx.RequestID(r.Context()),
			"message": "new phones can't sign in just now: try again later, or call the school"}})
		return
	}
	token, child, err := h.svc.Login(r.Context(), req.Code, req.DeviceID)
	switch {
	case errors.Is(err, ErrBadCode):
		h.wrongCode(r.Context(), ip, now)
		httpx.WriteError(w, r, http.StatusUnauthorized, CodeInvalidCode, "no student has this code")
	case err != nil:
		try.undo()
		h.internal(w, r, "login", err)
	default:
		try.right(child.ClientID)
		h.sawNetwork(r.Context(), ip)
		httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"token": token, "child": child})
	}
}

// sawNetwork remembers a network parents use (for KnownOnly); nobody waits or
// is refused for it.
func (h *Handler) sawNetwork(ctx context.Context, network string) {
	if err := h.svc.sawNetwork(ctx, network); err != nil {
		h.log.ErrorContext(ctx, "parents: remember a network", "err", err)
	}
}

// wrongCode counts a wrong code; past alarmWrong in an hour, or alarmNetwork
// from one network, the admins are told once of each, with the networks most of
// them came from and what they can do.
func (h *Handler) wrongCode(ctx context.Context, ip string, now time.Time) {
	h.mu.Lock()
	hour := now.Truncate(time.Hour)
	if !hour.Equal(h.wrongHour) {
		h.wrongHour, h.wrong, h.alarmed = hour, map[string]int{}, 0
	}
	h.wrong[ip]++
	total := 0
	for _, n := range h.wrong {
		total += n
	}
	level := 0
	if total >= alarmWrong {
		level = 2
	} else if h.wrong[ip] >= alarmNetwork {
		level = 1
	}
	alarm := level > h.alarmed
	var top []string
	networks := len(h.wrong)
	if alarm {
		h.alarmed = level
		top = slices.SortedFunc(maps.Keys(h.wrong), func(a, b string) int {
			return cmp.Or(cmp.Compare(h.wrong[b], h.wrong[a]), cmp.Compare(a, b))
		})
		for i, k := range top {
			top[i] = fmt.Sprintf("%s (%d)", k, h.wrong[k])
		}
	}
	h.mu.Unlock()
	if !alarm {
		return
	}
	h.log.Warn("parents: many wrong codes", "count", total, "networks", networks)
	msg := fmt.Sprintf("⚠️ Parent codes: %d wrong codes this hour, from %d networks. Somebody may be guessing the children's codes. Most from: %s.", total, networks,
		strings.Join(top[:min(len(top), alarmLists)], ", "))
	msg += "\n\nParents who are signed in don't notice, and right codes work. If it isn't parents at the school who mistype, you can stop it: admin panel → Parents → " +
		"“Only phones and networks used before”, for some hours."
	if h.svc.adminURL != "" {
		msg += "\n" + strings.TrimRight(h.svc.adminURL, "/") + "/parents"
	}
	_ = h.svc.notifier.Notify(ctx, msg)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request, sess Session) {
	if err := h.svc.Logout(r.Context(), sess); err != nil {
		h.internal(w, r, "logout", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) child(w http.ResponseWriter, r *http.Request, sess Session) {
	v, err := h.svc.Child(r.Context(), sess, h.today())
	if err != nil {
		h.internal(w, r, "child", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, v)
}

func (h *Handler) reports(w http.ResponseWriter, r *http.Request, sess Session) {
	list, err := h.svc.Reports(r.Context(), sess)
	if err != nil {
		h.internal(w, r, "reports", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"reports": list})
}

type reportRequest struct {
	GroupID *int32 `json:"group_id"`
	Message string `json:"message"`
	Lang    string `json:"lang"`
}

func (h *Handler) sendReport(w http.ResponseWriter, r *http.Request, sess Session) {
	var req reportRequest
	if !httpx.DecodeJSON(w, r, &req) {
		return
	}
	rep, err := h.svc.SendReport(r.Context(), sess, req.GroupID, req.Message, req.Lang, h.today())
	var bad *InvalidError
	switch {
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidReport, bad.Reason)
	case err != nil:
		h.internal(w, r, "report", err)
	default:
		httpx.WriteJSON(w, r, http.StatusCreated, rep)
	}
}

// myCode is a student's parent code, to give to their parents.
func (h *Handler) myCode(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Kind != people.KindStudent {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only students have a parent code")
		return
	}
	code, err := h.svc.Code(r.Context(), p.ID)
	if err != nil {
		h.internal(w, r, "code", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]string{"code": code})
}

func (h *Handler) internal(w http.ResponseWriter, r *http.Request, what string, err error) {
	h.log.ErrorContext(r.Context(), "parents: "+what, "err", err)
	httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
}
