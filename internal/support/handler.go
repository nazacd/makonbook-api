package support

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

const (
	CodeInvalid      = "invalid_support"
	CodeEnrolledOnly = "enrolled_only"
	CodeNotSupport   = "not_support_teacher"
)

// Handler serves the support lessons to students, support teachers and the
// admin panel.
type Handler struct {
	svc     *Service
	require func(http.HandlerFunc) http.HandlerFunc
}

func NewHandler(svc *Service, require func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, require: require}
}

// Register adds the students' and the support teachers' routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/support", h.require(h.student(h.view)))
	mux.HandleFunc("POST /v1/me/support/requests", h.require(h.student(h.request)))
	mux.HandleFunc("POST /v1/me/support/requests/{id}/cancel", h.require(h.student(h.cancel)))
	mux.HandleFunc("POST /v1/me/support/requests/{id}/rating", h.require(h.student(h.rate)))
	mux.HandleFunc("GET /v1/teacher/support", h.require(h.teacher(h.planner)))
	mux.HandleFunc("PUT /v1/teacher/support/profile", h.require(h.teacher(h.saveProfile)))
	mux.HandleFunc("PUT /v1/teacher/support/hours", h.require(h.teacher(h.saveHours)))
	mux.HandleFunc("POST /v1/teacher/support/sessions", h.require(h.teacher(h.plan)))
	mux.HandleFunc("PUT /v1/teacher/support/sessions/{id}", h.require(h.teacher(h.changeSession)))
	mux.HandleFunc("POST /v1/teacher/support/sessions/{id}/done", h.require(h.teacher(h.completeSession)))
	mux.HandleFunc("POST /v1/teacher/support/sessions/{id}/cancel", h.require(h.teacher(h.cancelSession)))
	mux.HandleFunc("POST /v1/teacher/support/requests/{id}/cancel", h.require(h.teacher(h.cancelRequest)))
	mux.HandleFunc("PUT /v1/teacher/support/requests/{id}/missed", h.require(h.teacher(h.setMissed)))
	h.registerBookings(mux)
}

// RegisterAdmin adds the admin panel's routes: teachers guards the support
// teachers', lessons the support lessons', topics the topics' changes; the
// topics are read with any of them.
func (h *Handler) RegisterAdmin(mux *http.ServeMux, teachers, lessons, topics, anyOf func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/support/teachers", teachers(h.adminTeachers))
	mux.HandleFunc("POST /v1/admin/support/teachers", teachers(h.adminAdd))
	mux.HandleFunc("GET /v1/admin/support/candidates", teachers(h.adminCandidates))
	mux.HandleFunc("GET /v1/admin/support/teachers/{id}", teachers(h.adminTeacher))
	mux.HandleFunc("PUT /v1/admin/support/teachers/{id}", teachers(h.adminChange))
	mux.HandleFunc("DELETE /v1/admin/support/teachers/{id}", teachers(h.adminRemove))
	mux.HandleFunc("PUT /v1/admin/support/teachers/{id}/hours", teachers(h.adminHours))
	mux.HandleFunc("PUT /v1/admin/support/teachers/{id}/portrait", teachers(h.adminPortrait))
	mux.HandleFunc("DELETE /v1/admin/support/teachers/{id}/portrait", teachers(h.adminRemovePortrait))
	mux.HandleFunc("POST /v1/admin/support/accounts", teachers(h.adminCreateAccount))
	mux.HandleFunc("PUT /v1/admin/support/teachers/{id}/account", teachers(h.adminChangeAccount))
	mux.HandleFunc("POST /v1/admin/support/teachers/{id}/off", teachers(h.adminOff))
	mux.HandleFunc("POST /v1/admin/support/teachers/{id}/on", teachers(h.adminOn))
	mux.HandleFunc("GET /v1/admin/support/same-phone", teachers(h.adminSamePhone))
	mux.HandleFunc("POST /v1/admin/support/same-phone/{id}/join", teachers(h.adminJoin))
	mux.HandleFunc("POST /v1/admin/support/same-phone/{id}/leave", teachers(h.adminLeaveApart))
	mux.HandleFunc("GET /v1/admin/support/topics", anyOf(h.adminTopics))
	mux.HandleFunc("POST /v1/admin/support/topics", topics(h.adminAddTopic))
	mux.HandleFunc("PUT /v1/admin/support/topics/{id}", topics(h.adminChangeTopic))
	mux.HandleFunc("GET /v1/admin/support/lessons", lessons(h.adminLessons))
	mux.HandleFunc("POST /v1/admin/support/sessions/{id}/cancel", lessons(h.adminCancelSession))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *InputError
	var state *StateError
	var phone *PhoneError
	var off *OffError
	var slot *SlotError
	var full *FullError
	switch {
	case errors.Is(err, postgres.ErrBusy):
		httpx.WriteBusy(w, r)
	case errors.As(err, &slot):
		failSlot(w, r, slot)
	case errors.As(err, &full):
		failFull(w, r, full)
	case errors.As(err, &phone):
		httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": phone.Code, "message": phone.Message, "teacher": phone.Teacher, "request_id": httpx.RequestID(r.Context())}})
	case errors.As(err, &off):
		httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": CodeConfirm, "message": off.Error(), "sessions": off.Sessions, "waiting": off.Waiting, "teachers": off.Teachers,
			"request_id": httpx.RequestID(r.Context())}})
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.As(err, &state):
		httpx.WriteError(w, r, http.StatusConflict, state.Code, state.Message)
	case errors.Is(err, satresults.ErrPortraitTooLarge):
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, satresults.CodePortraitTooLarge, err.Error())
	case errors.Is(err, satresults.ErrInvalidPortrait):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, satresults.CodeInvalidPortrait, err.Error())
	case errors.Is(err, ErrAskManager):
		httpx.WriteError(w, r, http.StatusForbidden, CodeAskManager, err.Error())
	case errors.Is(err, ErrNotFound), errors.Is(err, pgx.ErrNoRows): // no rows: gone at the same moment
		httpx.NotFound(w, r)
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not yours to change")
	default:
		slog.ErrorContext(r.Context(), what, "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

func (h *Handler) student(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindStudent {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a student")
			return
		}
		if p.Registered {
			httpx.WriteError(w, r, http.StatusForbidden, CodeEnrolledOnly, "support lessons are for SAT MAKON's students")
			return
		}
		next(w, r, p.ID)
	}
}

// teacher lets in the support teachers (403 not_support_teacher for the
// other teachers).
func (h *Handler) teacher(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindTeacher {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "not a teacher")
			return
		}
		ok, err := h.svc.IsSupportTeacher(r.Context(), p.ID)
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

// Students ---------------------------------------------------------------------

func (h *Handler) view(w http.ResponseWriter, r *http.Request, student int32) {
	out, err := h.svc.StudentView(r.Context(), student)
	if err != nil {
		h.fail(w, r, "support", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) request(w http.ResponseWriter, r *http.Request, student int32) {
	var in RequestInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Request(r.Context(), student, in)
	if err != nil {
		h.fail(w, r, "support request", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, out)
}

type reasonInput struct {
	Reason string `json:"reason"`
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request, student int32) {
	var in reasonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Cancel(r.Context(), student, r.PathValue("id"), in.Reason)
	if err != nil {
		h.fail(w, r, "cancel support request", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) rate(w http.ResponseWriter, r *http.Request, student int32) {
	var in RateInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Rate(r.Context(), student, r.PathValue("id"), in)
	if err != nil {
		h.fail(w, r, "rate support lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// Support teachers ---------------------------------------------------------------

func (h *Handler) planner(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Planner(r.Context(), teacher)
	h.planned(w, r, "support planner", out, err)
}

func (h *Handler) planned(w http.ResponseWriter, r *http.Request, what string, out Planner, err error) {
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) saveProfile(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in OwnProfile
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveOwnProfile(r.Context(), teacher, in)
	h.planned(w, r, "support profile", out, err)
}

type hoursInput struct {
	Hours []Window `json:"hours"`
}

func (h *Handler) saveHours(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in hoursInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveOwnHours(r.Context(), teacher, in.Hours)
	h.planned(w, r, "support hours", out, err)
}

func (h *Handler) plan(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in PlanInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Plan(r.Context(), teacher, in)
	if err != nil {
		h.fail(w, r, "plan support session", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, out)
}

func (h *Handler) changeSession(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in SessionChange
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.ChangeSession(r.Context(), teacher, r.PathValue("id"), in)
	h.planned(w, r, "change support session", out, err)
}

func (h *Handler) completeSession(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.CompleteSession(r.Context(), teacher, r.PathValue("id"))
	h.planned(w, r, "close support session", out, err)
}

func (h *Handler) cancelSession(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in reasonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.CancelSession(r.Context(), teacher, r.PathValue("id"), in.Reason)
	h.planned(w, r, "cancel support session", out, err)
}

func (h *Handler) cancelRequest(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in reasonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.CancelRequest(r.Context(), teacher, r.PathValue("id"), in.Reason)
	h.planned(w, r, "cancel support request", out, err)
}

func (h *Handler) setMissed(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in struct {
		Missed bool `json:"missed"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SetMissed(r.Context(), teacher, r.PathValue("id"), in.Missed)
	h.planned(w, r, "support no-show", out, err)
}

// Admins ---------------------------------------------------------------------------

// teacherID: accounts made in the panel have ids below zero.
func teacherID(w http.ResponseWriter, r *http.Request) (int32, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil || id == 0 {
		httpx.NotFound(w, r)
		return 0, false
	}
	return int32(id), true
}

func (h *Handler) adminTeachers(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Teachers(r.Context(), p.Scope())
	if err != nil {
		h.fail(w, r, "support teachers", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"teachers": out})
}

func (h *Handler) adminCandidates(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Candidates(r.Context(), p.Scope(), r.URL.Query().Get("q"))
	if err != nil {
		h.fail(w, r, "support candidates", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminTeacher(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Teacher(r.Context(), p.Scope(), id)
	h.adminDetail(w, r, "support teacher", http.StatusOK, out, err)
}

func (h *Handler) adminDetail(w http.ResponseWriter, r *http.Request, what string, status int, out AdminTeacherDetail, err error) {
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, status, out)
}

func (h *Handler) adminAdd(w http.ResponseWriter, r *http.Request) {
	var in TeacherInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.AddTeacher(r.Context(), p.Scope(), p.Name, in)
	h.adminDetail(w, r, "add support teacher", http.StatusCreated, out, err)
}

func (h *Handler) adminChange(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	var in TeacherInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.ChangeTeacher(r.Context(), p.Scope(), p.Name, id, in)
	h.adminDetail(w, r, "change support teacher", http.StatusOK, out, err)
}

func (h *Handler) adminHours(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	var in hoursInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SetHours(r.Context(), p.Scope(), p.Name, id, in.Hours)
	h.adminDetail(w, r, "support teacher hours", http.StatusOK, out, err)
}

// adminPortrait takes the public photo as the raw body (JPEG, PNG or WebP, at
// most 512 KB); its bytes decide what it is.
func (h *Handler) adminPortrait(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, satresults.MaxPortraitBytes+1))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		h.fail(w, r, "support portrait", satresults.ErrPortraitTooLarge)
		return
	case err != nil:
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "couldn't read the photo")
		return
	case len(data) == 0:
		h.fail(w, r, "support portrait", satresults.ErrInvalidPortrait)
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SetPortrait(r.Context(), p.Scope(), p.Name, id, data)
	h.adminDetail(w, r, "support portrait", http.StatusOK, out, err)
}

func (h *Handler) adminRemovePortrait(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SetPortrait(r.Context(), p.Scope(), p.Name, id, nil)
	h.adminDetail(w, r, "support portrait", http.StatusOK, out, err)
}

func (h *Handler) adminRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.RemoveTeacher(r.Context(), p.Scope(), p.Name, id); err != nil {
		h.fail(w, r, "remove support teacher", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func makerOf(p admin.Principal) Maker { return Maker{Name: p.Name, Type: p.MemberType, ID: p.MemberID} }

func (h *Handler) adminCreateAccount(w http.ResponseWriter, r *http.Request) {
	var in NewAccountInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.CreateAccount(r.Context(), p.Scope(), makerOf(p), in)
	h.adminDetail(w, r, "make a support teacher's account", http.StatusCreated, out, err)
}

func (h *Handler) adminChangeAccount(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	var in AccountInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.ChangeAccount(r.Context(), p.Scope(), makerOf(p), id, in)
	h.adminDetail(w, r, "change a support teacher's account", http.StatusOK, out, err)
}

func (h *Handler) adminOff(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SwitchOff(r.Context(), p.Scope(), p.Name, id, in.Confirm, in.Reason)
	h.adminDetail(w, r, "switch a support teacher off", http.StatusOK, out, err)
}

func (h *Handler) adminOn(w http.ResponseWriter, r *http.Request) {
	id, ok := teacherID(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SwitchOn(r.Context(), p.Scope(), p.Name, id)
	h.adminDetail(w, r, "switch a support teacher on", http.StatusOK, out, err)
}

func (h *Handler) adminSamePhone(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SamePhones(r.Context(), p.Scope())
	h.pairsOut(w, r, "accounts with a HolliHop number", out, err)
}

func (h *Handler) pairsOut(w http.ResponseWriter, r *http.Request, what string, out []SamePhone, err error) {
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"pairs": out})
}

func pairID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func (h *Handler) adminJoin(w http.ResponseWriter, r *http.Request) {
	id, ok := pairID(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	teacher, err := h.svc.Join(r.Context(), p.Scope(), p.Name, id)
	if err != nil {
		h.fail(w, r, "join an account to HolliHop's teacher", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"teacher_id": teacher})
}

func (h *Handler) adminLeaveApart(w http.ResponseWriter, r *http.Request) {
	id, ok := pairID(w, r)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.LeaveApart(r.Context(), p.Scope(), p.Name, id)
	h.pairsOut(w, r, "leave two people apart", out, err)
}

func (h *Handler) adminTopics(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Topics(r.Context())
	h.topicsOut(w, r, out, err)
}

func (h *Handler) topicsOut(w http.ResponseWriter, r *http.Request, out []AdminTopic, err error) {
	if err != nil {
		h.fail(w, r, "support topics", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"topics": out})
}

func (h *Handler) adminAddTopic(w http.ResponseWriter, r *http.Request) {
	h.saveTopic(w, r, 0)
}

func (h *Handler) adminChangeTopic(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		httpx.NotFound(w, r)
		return
	}
	h.saveTopic(w, r, id)
}

func (h *Handler) saveTopic(w http.ResponseWriter, r *http.Request, id int64) {
	var in TopicInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SaveTopic(r.Context(), p.Scope(), id, in)
	h.topicsOut(w, r, out, err)
}

func (h *Handler) adminLessons(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	day := func(v string, fallback time.Time) (time.Time, bool) {
		if v == "" {
			return fallback, true
		}
		d, err := time.ParseInLocation("2006-01-02", v, h.svc.location)
		return d, err == nil
	}
	now := h.svc.now().In(h.svc.location)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, h.svc.location)
	from, ok1 := day(r.URL.Query().Get("from"), today.AddDate(0, 0, -7))
	to, ok2 := day(r.URL.Query().Get("to"), today.AddDate(0, 0, 30))
	if !ok1 || !ok2 || to.Before(from) || to.Sub(from) > 400*24*time.Hour {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, "from and to are dates like 2026-12-01, a year apart at most")
		return
	}
	var teacher int32
	if v := r.URL.Query().Get("teacher"); v != "" {
		id, err := strconv.ParseInt(v, 10, 32)
		if err != nil {
			httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, "teacher is a teacher's id")
			return
		}
		teacher = int32(id)
	}
	out, err := h.svc.Lessons(r.Context(), p.Scope(), from, to.AddDate(0, 0, 1), teacher)
	if err != nil {
		h.fail(w, r, "support lessons", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminCancelSession(w http.ResponseWriter, r *http.Request) {
	var in reasonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.AdminCancelSession(r.Context(), p.Scope(), r.PathValue("id"), in.Reason); err != nil {
		h.fail(w, r, "cancel support session", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
