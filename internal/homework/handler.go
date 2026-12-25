package homework

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
)

// CodeInvalid is a request that can't be right.
const CodeInvalid = "invalid_homework_check"

// Handler serves the check to support teachers, the group's teachers,
// students and the admin panel.
type Handler struct {
	svc       *Service
	require   func(http.HandlerFunc) http.HandlerFunc
	isSupport func(ctx context.Context, teacher int32) (bool, error)
}

// NewHandler: require is auth's Require; isSupport says who is a support
// teacher (the support lessons' IsSupportTeacher).
func NewHandler(svc *Service, require func(http.HandlerFunc) http.HandlerFunc, isSupport func(context.Context, int32) (bool, error)) *Handler {
	return &Handler{svc: svc, require: require, isSupport: isSupport}
}

// Register adds the support teachers', teachers' and students' routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/teacher/homework-checks", h.require(h.support(h.today)))
	mux.HandleFunc("GET /v1/teacher/homework-checks/{check}", h.require(h.support(h.check)))
	mux.HandleFunc("PUT /v1/teacher/homework-checks/{check}/marks/{student}", h.require(h.support(h.mark)))
	mux.HandleFunc("POST /v1/teacher/homework-checks/{check}/take-back", h.require(h.support(h.takeBack)))
	mux.HandleFunc("POST /v1/teacher/homework-checks/{check}/finish", h.require(h.support(h.finish)))
	mux.HandleFunc("GET /v1/teacher/groups/{id}/homework-checks", h.require(h.groupChecks))
	mux.HandleFunc("GET /v1/me/homework-checks", h.require(h.mine))
}

// RegisterParent adds the parents' route: require gives a live parent
// session's child (internal/parents).
func (h *Handler) RegisterParent(mux *http.ServeMux, require func(func(w http.ResponseWriter, r *http.Request, child int32)) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/parent/homework-checks", require(h.parent))
}

// RegisterAdmin adds the panel's routes, behind the support right.
func (h *Handler) RegisterAdmin(mux *http.ServeMux, support func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/support/teachers/{id}/attached", support(h.adminAttached))
	mux.HandleFunc("POST /v1/admin/support/teachers/{id}/attached", support(h.adminAttach))
	mux.HandleFunc("DELETE /v1/admin/support/teachers/{id}/attached/{teacher}", support(h.adminDetach))
	mux.HandleFunc("GET /v1/admin/support/attach-candidates", support(h.adminCandidates))
	mux.HandleFunc("GET /v1/admin/support/clashes", support(h.adminClashes))
	mux.HandleFunc("GET /v1/admin/homework/checks", support(h.adminChecks))
	mux.HandleFunc("GET /v1/admin/homework/checks/{check}", support(h.adminCheck))
	mux.HandleFunc("GET /v1/admin/homework/alerts", support(h.adminAlerts))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *InputError
	var state *StateError
	var clash *ClashError
	var unmarked *UnmarkedError
	switch {
	case errors.Is(err, postgres.ErrBusy):
		httpx.WriteBusy(w, r)
	case errors.As(err, &unmarked):
		httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": CodeUnmarked, "message": unmarked.Error(), "unmarked": unmarked.Unmarked, "request_id": httpx.RequestID(r.Context())}})
	case errors.As(err, &clash):
		httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": CodeLessonClash, "message": clash.Error(), "overlaps": clash.Overlaps, "request_id": httpx.RequestID(r.Context())}})
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.As(err, &state):
		httpx.WriteError(w, r, http.StatusConflict, state.Code, state.Message)
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not your group")
	default:
		slog.ErrorContext(r.Context(), "homework: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

// support lets in support teachers (403 not_support_teacher for the other
// teachers, 403 forbidden for anyone else).
func (h *Handler) support(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindTeacher {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a teacher")
			return
		}
		ok, err := h.isSupport(r.Context(), p.ID)
		if err != nil {
			h.fail(w, r, "support teacher", err)
			return
		}
		if !ok {
			httpx.WriteError(w, r, http.StatusForbidden, CodeNotSupport, "the office hasn't made you a support teacher")
			return
		}
		next(w, r, p.ID)
	}
}

// day reads ?day=YYYY-MM-DD (zero: today); false after a 422.
func day(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	v := r.URL.Query().Get("day")
	if v == "" {
		return time.Time{}, true
	}
	d, err := time.Parse(time.DateOnly, v)
	if err != nil {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalid, "a day is YYYY-MM-DD", map[string]string{"day": "YYYY-MM-DD"})
		return time.Time{}, false
	}
	return d, true
}

func pathInt(w http.ResponseWriter, r *http.Request, name string) (int32, bool) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return 0, false
	}
	return int32(n), true
}

// Support teachers ----------------------------------------------------------------

func (h *Handler) today(w http.ResponseWriter, r *http.Request, support int32) {
	d, ok := day(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Today(r.Context(), support, d)
	if err != nil {
		h.fail(w, r, "today's checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) check(w http.ResponseWriter, r *http.Request, support int32) {
	out, err := h.svc.Check(r.Context(), support, r.PathValue("check"))
	if err != nil {
		h.fail(w, r, "check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) mark(w http.ResponseWriter, r *http.Request, support int32) {
	student, ok := pathInt(w, r, "student")
	if !ok {
		return
	}
	var in struct {
		Done *bool `json:"done"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Done == nil {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalid, "done is true or false", map[string]string{"done": "true or false"})
		return
	}
	out, err := h.svc.Mark(r.Context(), support, r.PathValue("check"), student, *in.Done)
	if err != nil {
		h.fail(w, r, "mark", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) takeBack(w http.ResponseWriter, r *http.Request, support int32) {
	var in struct {
		ClientID int32 `json:"client_id"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.ClientID == 0 {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalid, "name the last mark's student", map[string]string{"client_id": "the student of the last mark"})
		return
	}
	out, err := h.svc.TakeBack(r.Context(), support, r.PathValue("check"), in.ClientID)
	if err != nil {
		h.fail(w, r, "take back", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) finish(w http.ResponseWriter, r *http.Request, support int32) {
	var in struct {
		Confirm bool `json:"confirm"` // finish with students unmarked
	}
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) { // the body is optional
		return
	}
	out, err := h.svc.Finish(r.Context(), support, r.PathValue("check"), in.Confirm)
	if err != nil {
		h.fail(w, r, "finish", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// Teachers and students ----------------------------------------------------------------

func (h *Handler) groupChecks(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Kind != people.KindTeacher {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a teacher")
		return
	}
	group, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	out, err := h.svc.GroupChecks(r.Context(), p.ID, group)
	if err != nil {
		h.fail(w, r, "group checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"checks": out})
}

func (h *Handler) mine(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Kind != people.KindStudent {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a student")
		return
	}
	out, err := h.svc.StudentMarks(r.Context(), p.ID)
	if err != nil {
		h.fail(w, r, "my checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"marks": out})
}

func (h *Handler) parent(w http.ResponseWriter, r *http.Request, child int32) {
	out, err := h.svc.ParentChecks(r.Context(), child)
	if err != nil {
		h.fail(w, r, "a child's checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"checks": out})
}

// The admin panel ---------------------------------------------------------------------

func (h *Handler) adminAttached(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Attached(r.Context(), p.Scope(), id)
	if err != nil {
		h.fail(w, r, "attached", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"teachers": out})
}

func (h *Handler) adminAttach(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	var in struct {
		TeacherID int32 `json:"teacher_id"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.TeacherID == 0 {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalid, "choose a teacher", map[string]string{"teacher_id": "choose a teacher"})
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Attach(r.Context(), p.Scope(), p.Name, id, in.TeacherID)
	if err != nil {
		h.fail(w, r, "attach", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"teachers": out})
}

func (h *Handler) adminDetach(w http.ResponseWriter, r *http.Request) {
	id, ok := pathInt(w, r, "id")
	if !ok {
		return
	}
	teacher, ok := pathInt(w, r, "teacher")
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Detach(r.Context(), p.Scope(), p.Name, id, teacher)
	if err != nil {
		h.fail(w, r, "detach", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"teachers": out})
}

func (h *Handler) adminCandidates(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Candidates(r.Context(), p.Scope(), r.URL.Query().Get("q"))
	if err != nil {
		h.fail(w, r, "attach candidates", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"teachers": out})
}

func (h *Handler) adminClashes(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Clashes(r.Context(), p.Scope())
	if err != nil {
		h.fail(w, r, "clashes", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"clashes": out})
}

// office reads ?office_id= (nil: every branch of the admin's).
func office(w http.ResponseWriter, r *http.Request) (*int32, bool) {
	v := r.URL.Query().Get("office_id")
	if v == "" {
		return nil, true
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalid, "office_id is a number", map[string]string{"office_id": "a number"})
		return nil, false
	}
	id := int32(n)
	return &id, true
}

func (h *Handler) adminChecks(w http.ResponseWriter, r *http.Request) {
	d, ok := day(w, r)
	if !ok {
		return
	}
	o, ok := office(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.AdminChecks(r.Context(), p.Scope(), d, o)
	if err != nil {
		h.fail(w, r, "admin checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"checks": out})
}

func (h *Handler) adminCheck(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.AdminCheck(r.Context(), p.Scope(), r.PathValue("check"))
	if err != nil {
		h.fail(w, r, "admin check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminAlerts(w http.ResponseWriter, r *http.Request) {
	d, ok := day(w, r)
	if !ok {
		return
	}
	o, ok := office(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Alerts(r.Context(), p.Scope(), d, o)
	if err != nil {
		h.fail(w, r, "admin alerts", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"alerts": out})
}
