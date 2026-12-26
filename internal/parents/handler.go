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

	"github.com/nazacd/makonbook-api/internal/attendance"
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

// When the admins are told of wrong codes (the limits: guard.go). Who only
// mistyped signs in a moment later, and theirs are forgotten in every count
// (rightCode): a dozen left over in ten minutes, from several networks, is
// somebody who guesses. The others are for who does it slowly, or from one
// network. On a busy day more parents are between a mistype and their next
// try, so every two children whose parents just signed in raise each by one.
const (
	alarmQuick    = 12 // not followed by a right one from the same phone,
	alarmIn       = 10 * time.Minute
	alarmNetworks = 3  // from so many networks at least
	alarmWrong    = 50 // in an hour, from anywhere
	alarmNetwork  = 20 // in an hour, from one network
	alarmLists    = 10 // networks named in the alert
)

// wrongTry is a wrong code of the last hour.
type wrongTry struct {
	at        time.Time
	ip, phone string
}

type Handler struct {
	svc        *Service
	location   *time.Location
	requireMe  func(http.HandlerFunc) http.HandlerFunc // auth.Require: students' and teachers' tokens
	trustProxy bool
	guard      *guard
	networks   *Networks
	log        *slog.Logger

	// seen is told that a child's parent used the app (spec 31).
	seen func(ctx context.Context, kind string, id int32)
	// rating answers a child's month of teachers' ratings (spec 29.11).
	rating func(w http.ResponseWriter, r *http.Request, student int32)

	mu        gosync.Mutex
	wrong     []wrongTry          // the last hour's, but those a right one followed
	right     map[int32]time.Time // the children whose parents signed in in the last hour
	alarmed   int                 // what the admins were told last: 1 of one network, 2 of several
	alarmedAt time.Time
}

// NewHandler: requireMe is auth's Require (for a student's own code).
func NewHandler(svc *Service, location *time.Location, requireMe func(http.HandlerFunc) http.HandlerFunc, trustProxy bool, log *slog.Logger) *Handler {
	return &Handler{
		svc: svc, location: location, requireMe: requireMe, trustProxy: trustProxy, log: log,
		guard: newGuard(), right: map[int32]time.Time{}, networks: NewNetworks(svc, trustProxy, log),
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

// WithNetworks shares the networks teachers and admins use the platform from.
func (h *Handler) WithNetworks(n *Networks) *Handler {
	h.networks = n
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
	mux.HandleFunc("GET /v1/parent/attendance", h.require(h.attendanceTable))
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
		if sess.settled {
			h.networks.Saw(r)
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
	if until, err := h.svc.Paused(r.Context(), ip, req.DeviceID, h.guard.wrongToday(ip, now)); err != nil || until != nil {
		try.undo()
		if err != nil {
			h.internal(w, r, "sign-in paused", err)
			return
		}
		phone, err := h.svc.SchoolPhone(r.Context()) // for a new parent to call
		if err != nil {
			h.internal(w, r, "the school's phone", err)
			return
		}
		httpx.WriteJSON(w, r, http.StatusForbidden, map[string]any{"error": map[string]any{"code": CodePaused, "until": until, "school": map[string]any{"phone": phone}, "request_id": httpx.RequestID(r.Context()),
			"message": "new phones can't sign in just now: try again later, or call the school"}})
		return
	}
	token, child, err := h.svc.Login(r.Context(), req.Code, req.DeviceID)
	switch {
	case errors.Is(err, ErrBadCode):
		h.wrongCode(r.Context(), ip, req.DeviceID, now)
		httpx.WriteError(w, r, http.StatusUnauthorized, CodeInvalidCode, "no student has this code")
	case err != nil:
		try.undo()
		h.internal(w, r, "login", err)
	default:
		try.right(child.ClientID)
		h.rightCode(req.DeviceID, child.ClientID, now)
		h.networks.saw(r.Context(), ip, false)
		httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"token": token, "child": child})
	}
}

// rightCode forgets what a phone mistyped before, now that it got in for a child.
func (h *Handler) rightCode(phone string, child int32, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.wrong = slices.DeleteFunc(h.wrong, func(w wrongTry) bool { return w.phone == phone })
	maps.DeleteFunc(h.right, func(_ int32, at time.Time) bool { return !at.After(now.Add(-time.Hour)) })
	h.right[child] = now
}

// wrongCode counts a wrong code, and tells the admins as soon as somebody seems
// to be guessing, with what they can do: once an hour of one network, and once
// of several.
func (h *Handler) wrongCode(ctx context.Context, ip, phone string, now time.Time) {
	h.mu.Lock()
	h.wrong = append(slices.DeleteFunc(h.wrong, func(w wrongTry) bool { return !w.at.After(now.Add(-time.Hour)) }), wrongTry{now, ip, phone})
	hour, quick, minutes := map[string]int{}, map[string]int{}, 0
	for _, w := range h.wrong {
		hour[w.ip]++
		if w.at.After(now.Add(-alarmIn)) {
			quick[w.ip]++
			minutes++
		}
	}
	busyHour, busyNow := 0, 0 // children whose parents signed in, half of them
	for _, at := range h.right {
		if at.After(now.Add(-time.Hour)) {
			busyHour++
		}
		if at.After(now.Add(-alarmIn)) {
			busyNow++
		}
	}
	busyHour, busyNow = busyHour/2, busyNow/2
	level, what := 0, ""
	switch {
	case minutes >= alarmQuick+busyNow && len(quick) >= alarmNetworks:
		level, what = 2, fmt.Sprintf("%d wrong codes in %d minutes from %d networks (most: %s)", minutes, int(alarmIn.Minutes()), len(quick), most(quick))
	case len(h.wrong) >= alarmWrong+busyHour:
		level, what = 2, fmt.Sprintf("%d wrong codes this hour from %d networks (most: %s)", len(h.wrong), len(hour), most(hour))
	case hour[ip] >= alarmNetwork+busyHour:
		level, what = 1, fmt.Sprintf("%d wrong codes this hour from one network, %s", hour[ip], ip)
	}
	if now.Sub(h.alarmedAt) >= time.Hour {
		h.alarmed = 0
	}
	tell := level > h.alarmed
	if tell {
		h.alarmed, h.alarmedAt = level, now
	}
	h.mu.Unlock()
	if !tell {
		return
	}
	h.log.Warn("parents: many wrong codes", "level", level)
	msg := "⚠️ Parent codes: " + what + ".\n\n" +
		"Is it a busy day? If many parents are signing in just now (a new version of the app, a parents' meeting), wait: they mistype, get in, and are no longer counted. If not, somebody is probably guessing the children's codes.\n\n" +
		"Then press “Only phones and networks used before” in the admin panel → Parents. Parents who are signed in don't notice. New parents can then sign in only at the school or where parents used the app before; the others wait until it goes off by itself."
	if h.svc.adminURL != "" {
		msg += "\n" + strings.TrimRight(h.svc.adminURL, "/") + "/parents"
	}
	_ = h.svc.notifier.Notify(ctx, msg)
}

// most names the networks with the most, "10.0.0.1 (7), …".
func most(by map[string]int) string {
	keys := slices.SortedFunc(maps.Keys(by), func(a, b string) int { return cmp.Or(cmp.Compare(by[b], by[a]), cmp.Compare(a, b)) })
	keys = keys[:min(len(keys), alarmLists)]
	for i, k := range keys {
		keys[i] = fmt.Sprintf("%s (%d)", k, by[k])
	}
	return strings.Join(keys, ", ")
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

// attendanceTable is the child's attendance, in the shape of the student's
// own (GET /v1/me/attendance).
func (h *Handler) attendanceTable(w http.ResponseWriter, r *http.Request, sess Session) {
	today := h.today()
	groups, err := h.svc.Attendance(r.Context(), sess, today)
	if err != nil {
		h.internal(w, r, "attendance", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{
		"from":   today.AddDate(0, 0, -attendance.RecordsBackFull).Format(time.DateOnly),
		"to":     today.Format(time.DateOnly),
		"groups": groups,
	})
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
