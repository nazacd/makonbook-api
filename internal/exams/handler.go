package exams

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

const (
	CodeInvalid      = "invalid_exam"
	CodeEnrolledOnly = "enrolled_only"
)

// Handler serves the exams to students, teachers and the admin panel.
type Handler struct {
	svc     *Service
	require func(http.HandlerFunc) http.HandlerFunc
}

func NewHandler(svc *Service, require func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, require: require}
}

// Register adds the students' and teachers' routes.
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/exams", h.require(h.student(h.mine)))
	mux.HandleFunc("GET /v1/me/exams/{id}", h.require(h.student(h.mineOne)))
	mux.HandleFunc("POST /v1/me/exams/{id}/appeal", h.require(h.student(h.appeal)))
	mux.HandleFunc("GET /v1/teacher/exam-sessions", h.require(h.teacher(h.sessions)))
	mux.HandleFunc("GET /v1/teacher/exam-sessions/{id}", h.require(h.teacher(h.sheet)))
	mux.HandleFunc("PUT /v1/teacher/exam-sessions/{id}/seats", h.require(h.teacher(h.saveSheet)))
	mux.HandleFunc("POST /v1/teacher/exam-sessions/{id}/checked", h.require(h.teacher(h.checkEntered)))
	mux.HandleFunc("POST /v1/teacher/exam-seats/{id}/correction", h.require(h.teacher(h.correct)))
	mux.HandleFunc("GET /v1/teacher/exam-appeals", h.require(h.teacher(h.appeals)))
	mux.HandleFunc("POST /v1/teacher/exam-appeals/{id}/keep", h.require(h.teacher(h.keep)))
}

// RegisterAdmin adds the admin panel's routes: require is the panel's
// Require, requireEditor its RequireEditor (variants are practice content).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, require, requireEditor func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/exams", require(h.adminExams))
	mux.HandleFunc("POST /v1/admin/exams", require(h.adminCreate))
	mux.HandleFunc("GET /v1/admin/exams/options", require(h.adminOptions))
	mux.HandleFunc("GET /v1/admin/exams/{id}", require(h.adminExam))
	mux.HandleFunc("PUT /v1/admin/exams/{id}", require(h.adminUpdate))
	mux.HandleFunc("DELETE /v1/admin/exams/{id}", require(h.adminDelete))
	mux.HandleFunc("POST /v1/admin/exams/{id}/sessions", require(h.adminAddSession))
	mux.HandleFunc("GET /v1/admin/exam-sessions/{id}", require(h.adminSession))
	mux.HandleFunc("PUT /v1/admin/exam-sessions/{id}", require(h.adminUpdateSession))
	mux.HandleFunc("DELETE /v1/admin/exam-sessions/{id}", require(h.adminDeleteSession))
	mux.HandleFunc("POST /v1/admin/exam-sessions/{id}/seats", require(h.adminAddSeats))
	mux.HandleFunc("PUT /v1/admin/exam-sessions/{id}/publication", require(h.adminPublish))
	mux.HandleFunc("DELETE /v1/admin/exam-sessions/{id}/publication", require(h.adminCancelPublish))
	mux.HandleFunc("GET /v1/admin/exam-variants", requireEditor(h.adminVariants))
	mux.HandleFunc("PUT /v1/admin/exam-variants/{code}", requireEditor(h.adminSetVariant))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *InputError
	var state *StateError
	switch {
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.As(err, &state):
		httpx.WriteError(w, r, http.StatusConflict, state.Code, state.Message)
	case errors.Is(err, ErrNotFound):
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
			httpx.WriteError(w, r, http.StatusForbidden, CodeEnrolledOnly, "exams are for SAT MAKON's students")
			return
		}
		next(w, r, p.ID)
	}
}

func (h *Handler) teacher(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindTeacher {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers check exam papers")
			return
		}
		next(w, r, p.ID)
	}
}

func seatID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return 0, false
	}
	return id, true
}

// Students ---------------------------------------------------------------------

func (h *Handler) mine(w http.ResponseWriter, r *http.Request, student int32) {
	out, err := h.svc.StudentExams(r.Context(), student)
	if err != nil {
		h.fail(w, r, "my exams", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"exams": out})
}

func (h *Handler) mineOne(w http.ResponseWriter, r *http.Request, student int32) {
	id, ok := seatID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.StudentExam(r.Context(), student, id)
	if err != nil {
		h.fail(w, r, "my exam", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) appeal(w http.ResponseWriter, r *http.Request, student int32) {
	id, ok := seatID(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Appeal(r.Context(), student, id, in.Reason)
	if err != nil {
		h.fail(w, r, "exam re-check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// Teachers ---------------------------------------------------------------------

func (h *Handler) sessions(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.TeacherSessions(r.Context(), teacher)
	if err != nil {
		h.fail(w, r, "exam sessions", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"sessions": out})
}

func (h *Handler) sheet(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Sheet(r.Context(), teacher, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "exam sheet", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) saveSheet(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in struct {
		Seats []SeatInput `json:"seats"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveSheet(r.Context(), teacher, r.PathValue("id"), in.Seats)
	if err != nil {
		h.fail(w, r, "save exam sheet", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) checkEntered(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.CheckEntered(r.Context(), teacher, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "check exam papers", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) correct(w http.ResponseWriter, r *http.Request, teacher int32) {
	id, ok := seatID(w, r)
	if !ok {
		return
	}
	var in CorrectionInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Correct(r.Context(), teacher, id, in)
	if err != nil {
		h.fail(w, r, "correct exam paper", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) appeals(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Appeals(r.Context(), teacher)
	if err != nil {
		h.fail(w, r, "exam re-checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"appeals": out})
}

func (h *Handler) keep(w http.ResponseWriter, r *http.Request, teacher int32) {
	id, ok := seatID(w, r)
	if !ok {
		return
	}
	var in struct {
		Response string `json:"response"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if err := h.svc.KeepResult(r.Context(), teacher, id, in.Response); err != nil {
		h.fail(w, r, "answer exam re-check", err)
		return
	}
	out, err := h.svc.Appeals(r.Context(), teacher)
	if err != nil {
		h.fail(w, r, "exam re-checks", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"appeals": out})
}

// Admins -----------------------------------------------------------------------

func (h *Handler) adminExams(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Exams(r.Context(), p.Scope())
	if err != nil {
		h.fail(w, r, "exams", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"exams": out})
}

func (h *Handler) adminOptions(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Options(r.Context(), p.Scope())
	if err != nil {
		h.fail(w, r, "exam options", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminExam(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Exam(r.Context(), p.Scope(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "exam", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminCreate(w http.ResponseWriter, r *http.Request) {
	h.adminSave(w, r, "")
}

func (h *Handler) adminUpdate(w http.ResponseWriter, r *http.Request) {
	h.adminSave(w, r, r.PathValue("id"))
}

func (h *Handler) adminSave(w http.ResponseWriter, r *http.Request, id string) {
	var in ExamInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SaveExam(r.Context(), p.Scope(), p.Name, id, in)
	if err != nil {
		h.fail(w, r, "save exam", err)
		return
	}
	status := http.StatusOK
	if id == "" {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, r, status, out)
}

func (h *Handler) adminDelete(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.DeleteExam(r.Context(), p.Scope(), r.PathValue("id")); err != nil {
		h.fail(w, r, "delete exam", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminAddSession(w http.ResponseWriter, r *http.Request) {
	var in SessionInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.AddSession(r.Context(), p.Scope(), p.Name, r.PathValue("id"), in)
	if err != nil {
		h.fail(w, r, "add exam session", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, out)
}

func (h *Handler) adminSession(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SessionDetail(r.Context(), p.Scope(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "exam session", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminUpdateSession(w http.ResponseWriter, r *http.Request) {
	var in SessionInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.UpdateSession(r.Context(), p.Scope(), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, r, "update exam session", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminDeleteSession(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.DeleteSession(r.Context(), p.Scope(), r.PathValue("id")); err != nil {
		h.fail(w, r, "delete exam session", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) adminAddSeats(w http.ResponseWriter, r *http.Request) {
	var in struct {
		StudentIDs []int32 `json:"student_ids"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.AddSeats(r.Context(), p.Scope(), r.PathValue("id"), in.StudentIDs)
	if err != nil {
		h.fail(w, r, "add exam seats", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminPublish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		At *time.Time `json:"at"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Publish(r.Context(), p.Scope(), p.Name, r.PathValue("id"), in.At)
	if err != nil {
		h.fail(w, r, "publish exam session", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminCancelPublish(w http.ResponseWriter, r *http.Request) {
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.CancelPublish(r.Context(), p.Scope(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "cancel exam publication", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) adminVariants(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Variants(r.Context())
	if err != nil {
		h.fail(w, r, "exam variants", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"variants": out})
}

func (h *Handler) adminSetVariant(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Exam bool `json:"exam"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if err := h.svc.SetVariant(r.Context(), r.PathValue("code"), in.Exam); err != nil {
		h.fail(w, r, "set exam variant", err)
		return
	}
	h.adminVariants(w, r)
}
