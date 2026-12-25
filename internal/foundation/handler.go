package foundation

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
)

// Error codes of the course (see api/openapi.yaml).
const (
	CodeEnrolledOnly       = "enrolled_only"
	CodeNoCourse           = "no_course"
	CodeLessonLocked       = "lesson_locked"
	CodeMarkerUnavailable  = "marker_unavailable"
	CodeNotMarkable        = "not_markable"
	CodeNoItems            = "no_items"
	CodeNoExtraPractice    = "no_extra_practice"
	CodeAttemptFinished    = "attempt_finished"
	CodeNotOwnPace         = "not_own_pace"
	CodeNotTest            = "not_a_test"
	CodeItemFinal          = "item_final"
	CodeSelfItem           = "self_item"
	CodeNotSelfItem        = "not_self_item"
	CodeInvalidAnswer      = "invalid_answer"
	CodeStudentsOnly       = "students_only"
	CodeNotFoundationGroup = "not_foundation_group" // on the Foundation course's own paths
	CodeNotCourseGroup     = "not_course_group"     // on /…/courses/{course}… paths
	// The lesson flow (spec 42.3).
	CodePlaceNotReady    = "place_not_ready"
	CodePlaceNotLearning = "place_not_learning"
	CodeExtraStopNotHere = "extra_stop_not_here"
	CodeNothingToUndo    = "nothing_to_undo"
	CodeFlowChanged      = "flow_changed"
	CodePositionRetired  = "position_retired"
	CodeReasonRequired   = "reason_required"
	// The homework rule (spec 43.1).
	CodeSimilarDone      = "similar_done"
	CodeSimilarOpen      = "similar_open"
	CodeTutorLimit       = "tutor_limit"
	CodeTutorBusy        = "tutor_busy"
	CodeTutorUnavailable = "tutor_unavailable"
)

// Handler is the apps' course API (spec 41, 42).
type Handler struct {
	svc *Service
	// require lets in anyone signed in; requireContent also keeps out
	// registered students without a phone (403 phone_required).
	require, requireContent func(http.HandlerFunc) http.HandlerFunc
}

// NewHandler: require is auth's Require, requireContent its RequireContent.
func NewHandler(svc *Service, require, requireContent func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, require: require, requireContent: requireContent}
}

// Register adds the routes: every course's under /v1/me/courses/{course}…,
// /v1/teacher/courses/{course}… and /v1/teacher/groups/{id}/courses/{course}…,
// and the same for the Foundation course under its first paths,
// /v1/me/foundation…, /v1/teacher/foundation… and
// /v1/teacher/groups/{id}/foundation… (the released apps use them).
func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/courses", h.requireContent(h.courses))
	for _, base := range []struct{ me, teacher, group string }{
		{"/v1/me/foundation", "/v1/teacher/foundation", "/v1/teacher/groups/{id}/foundation"},
		{"/v1/me/courses/{course}", "/v1/teacher/courses/{course}", "/v1/teacher/groups/{id}/courses/{course}"},
	} {
		me, teacher, group := base.me, base.teacher, base.group
		mux.HandleFunc("GET "+me, h.requireContent(h.course))
		mux.HandleFunc("GET "+me+"/lessons/{lesson}", h.requireContent(h.lesson))
		mux.HandleFunc("GET "+me+"/lessons/{lesson}/items/{item}/reveal", h.requireContent(h.reveal))
		mux.HandleFunc("GET "+me+"/extra-stops/{stop}", h.requireContent(h.extraStop))
		// The homework rule (spec 43.1): a lesson's mistakes, revised.
		mux.HandleFunc("GET "+me+"/lessons/{lesson}/homework", h.requireContent(h.homework))
		mux.HandleFunc("POST "+me+"/lessons/{lesson}/homework/mistakes/{item}/solution", h.requireContent(h.solution))
		mux.HandleFunc("POST "+me+"/lessons/{lesson}/homework/mistakes/{item}/mako", h.requireContent(h.mako))
		mux.HandleFunc("POST "+me+"/lessons/{lesson}/homework/mistakes/{item}/similar", h.requireContent(h.similar))
		mux.HandleFunc("GET "+teacher+"/lessons/{lesson}", h.require(h.teacherLesson))
		// Practice and marking (spec 41.7–41.9, 42.5).
		mux.HandleFunc("POST "+me+"/preview", h.requireContent(h.preview))
		mux.HandleFunc("POST "+me+"/lessons/{lesson}/items/{item}/check", h.requireContent(h.try))
		mux.HandleFunc("POST "+me+"/attempts", h.requireContent(h.start))
		mux.HandleFunc("GET "+me+"/attempts/{attempt}", h.requireContent(h.attempt))
		mux.HandleFunc("POST "+me+"/attempts/{attempt}/items/{item}/check", h.requireContent(h.check))
		mux.HandleFunc("POST "+me+"/attempts/{attempt}/items/{item}/self", h.requireContent(h.self))
		mux.HandleFunc("PUT "+me+"/attempts/{attempt}/answers", h.requireContent(h.saveAnswers))
		mux.HandleFunc("POST "+me+"/attempts/{attempt}/submit", h.requireContent(h.submit))
		// Teachers (spec 41.11, 42.3).
		mux.HandleFunc("GET "+teacher+"/today", h.require(h.today))
		mux.HandleFunc("GET "+group, h.require(h.group))
		mux.HandleFunc("PUT "+group+"/position", h.require(h.setPosition))
		mux.HandleFunc("GET "+group+"/students/{student}", h.require(h.student))
		mux.HandleFunc("POST "+group+"/due-dates", h.require(h.setDue))
		mux.HandleFunc("DELETE "+group+"/due-dates/{due}", h.require(h.deleteDue))
		mux.HandleFunc("GET "+group+"/flow", h.require(h.flow))
		mux.HandleFunc("POST "+group+"/flow/start", h.require(h.startPlace))
		mux.HandleFunc("POST "+group+"/flow/done", h.require(h.donePlace))
		mux.HandleFunc("POST "+group+"/flow/extra-stops", h.require(h.addExtraStop))
		mux.HandleFunc("POST "+group+"/flow/undo", h.require(h.undo))
		mux.HandleFunc("POST "+group+"/flow/lesson/preview", h.require(h.previewLesson))
		mux.HandleFunc("POST "+group+"/flow/lesson", h.require(h.setLesson))
		mux.HandleFunc("GET "+group+"/extra-stops/{stop}", h.require(h.teacherExtraStop))
	}
}

// courseOf is the course a request is for: the path's, or the Foundation
// course on its first paths.
func courseOf(r *http.Request) string {
	if c := r.PathValue("course"); c != "" {
		return c
	}
	return CourseID
}

func who(r *http.Request) Who {
	p, _ := auth.PrincipalFrom(r.Context())
	return Who{Kind: p.Kind, ID: p.ID, Registered: p.Registered}
}

func (h *Handler) courses(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Courses(r.Context(), who(r))
	if err != nil {
		h.fail(w, r, "courses", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"courses": out})
}

func (h *Handler) course(w http.ResponseWriter, r *http.Request) {
	m, err := h.svc.Map(r.Context(), who(r), courseOf(r))
	if err != nil {
		h.fail(w, r, "course", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, m)
}

func (h *Handler) lesson(w http.ResponseWriter, r *http.Request) {
	d, err := h.svc.Lesson(r.Context(), who(r), courseOf(r), r.PathValue("lesson"), false)
	if err != nil {
		h.fail(w, r, "lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, d)
}

func (h *Handler) reveal(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.Reveal(r.Context(), who(r), courseOf(r), r.PathValue("lesson"), r.PathValue("item"))
	if err != nil {
		h.fail(w, r, "reveal", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

func (h *Handler) extraStop(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.StudentStop(r.Context(), who(r), courseOf(r), r.PathValue("stop"))
	if err != nil {
		h.fail(w, r, "extra stop", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

// The homework rule (spec 43.1) ----------------------------------------------

func (h *Handler) homework(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.Homework(r.Context(), who(r), courseOf(r), r.PathValue("lesson"))
	if err != nil {
		h.fail(w, r, "homework", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

func (h *Handler) solution(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.OpenSolution(r.Context(), who(r), courseOf(r), r.PathValue("lesson"), r.PathValue("item"))
	if err != nil {
		h.fail(w, r, "homework solution", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

// makoAnswerFor is how long the Mako endpoint may take: he can be slow, and
// the server cuts other answers at 30 seconds.
const makoAnswerFor = 58 * time.Second

func (h *Handler) mako(w http.ResponseWriter, r *http.Request) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(makoAnswerFor))
	x, err := h.svc.Explain(r.Context(), who(r), courseOf(r), r.PathValue("lesson"), r.PathValue("item"))
	if err != nil {
		h.fail(w, r, "homework mako", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

func (h *Handler) similar(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.Similar(r.Context(), who(r), courseOf(r), r.PathValue("lesson"), r.PathValue("item"))
	if err != nil {
		h.fail(w, r, "homework similar", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, x)
}

// teacherLesson is a lesson with the teacher's notes and every answer:
// teachers only.
func (h *Handler) teacherLesson(w http.ResponseWriter, r *http.Request) {
	me := who(r)
	if me.Kind != people.KindTeacher {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers see the teacher's lesson")
		return
	}
	d, err := h.svc.Lesson(r.Context(), me, courseOf(r), r.PathValue("lesson"), true)
	if err != nil {
		h.fail(w, r, "teacher lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, d)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var locked *LockedError
	var answer *AnswerError
	var openSimilar *SimilarOpenError
	var limit *TutorLimitError
	conflict := func(code string) { httpx.WriteError(w, r, http.StatusConflict, code, err.Error()) }
	switch {
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
	case errors.Is(err, ErrNoCourse):
		httpx.WriteError(w, r, http.StatusNotFound, CodeNoCourse, err.Error())
	case errors.Is(err, ErrEnrolledOnly):
		httpx.WriteError(w, r, http.StatusForbidden, CodeEnrolledOnly, err.Error())
	case errors.As(err, &locked):
		code := CodeLessonLocked
		if locked.Lock == LockEnrolledOnly {
			code = CodeEnrolledOnly
		}
		// fields.lock says why: enrolled_only, not_started or previous_lesson.
		httpx.WriteFieldErrors(w, r, http.StatusForbidden, code, err.Error(), map[string]string{"lock": locked.Lock})
	case errors.As(err, &answer):
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, err.Error(), answer.Fields)
	case errors.Is(err, ErrTooManyMarks), errors.Is(err, ErrTooManyPreviews):
		w.Header().Set("Retry-After", "60")
		httpx.WriteError(w, r, http.StatusTooManyRequests, httpx.CodeRateLimited, err.Error())
	case errors.Is(err, marker.ErrUnavailable):
		slog.WarnContext(r.Context(), "foundation: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusServiceUnavailable, CodeMarkerUnavailable,
			"answers can't be checked just now; what you typed is kept, try again in a minute")
	case errors.Is(err, permissions.ErrAIRefused):
		httpx.WriteError(w, r, http.StatusForbidden, permissions.CodeAINotAllowed, permissions.ErrAIRefused.Error())
	case errors.Is(err, ErrStudentsOnly):
		httpx.WriteError(w, r, http.StatusForbidden, CodeStudentsOnly, err.Error())
	case errors.Is(err, ErrTeachersOnly), errors.Is(err, ErrNotYourGroup):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, err.Error())
	case errors.Is(err, ErrNotFoundationGroup):
		if r.PathValue("course") != "" {
			conflict(CodeNotCourseGroup)
		} else {
			conflict(CodeNotFoundationGroup)
		}
	case errors.Is(err, ErrPlaceNotReady):
		conflict(CodePlaceNotReady)
	case errors.Is(err, ErrPlaceNotLearning):
		conflict(CodePlaceNotLearning)
	case errors.Is(err, ErrExtraStopNotHere):
		conflict(CodeExtraStopNotHere)
	case errors.Is(err, ErrNothingToUndo):
		conflict(CodeNothingToUndo)
	case errors.Is(err, ErrFlowChanged):
		conflict(CodeFlowChanged)
	case errors.Is(err, ErrReasonRequired):
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeReasonRequired, err.Error(), map[string]string{"reason": "why the group moves this far"})
	case errors.Is(err, ErrPositionRetired):
		httpx.WriteError(w, r, http.StatusGone, CodePositionRetired, err.Error())
	case errors.Is(err, ErrBadKind):
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, err.Error(), map[string]string{"kind": "unknown practice kind"})
	case errors.Is(err, ErrNotMarkable):
		conflict(CodeNotMarkable)
	case errors.Is(err, ErrNoItems):
		conflict(CodeNoItems)
	case errors.Is(err, ErrNoExtraPractice):
		conflict(CodeNoExtraPractice)
	case errors.Is(err, ErrFinished):
		conflict(CodeAttemptFinished)
	case errors.Is(err, ErrNotOwnPace):
		conflict(CodeNotOwnPace)
	case errors.Is(err, ErrNotTest):
		conflict(CodeNotTest)
	case errors.Is(err, ErrItemFinal):
		conflict(CodeItemFinal)
	case errors.Is(err, ErrSelfItem):
		conflict(CodeSelfItem)
	case errors.Is(err, ErrNotSelfItem):
		conflict(CodeNotSelfItem)
	case errors.Is(err, ErrSimilarDone):
		conflict(CodeSimilarDone)
	case errors.As(err, &openSimilar):
		httpx.WriteJSON(w, r, http.StatusConflict, map[string]any{"error": map[string]any{
			"code": CodeSimilarOpen, "message": openSimilar.Error(), "attempt_id": openSimilar.Attempt, "kind": openSimilar.Kind,
			"place": openSimilar.Place, "request_id": httpx.RequestID(r.Context())}})
	case errors.As(err, &limit):
		w.Header().Set("Retry-After", strconv.Itoa(max(int(time.Until(limit.Next).Seconds()), 1)))
		httpx.WriteJSON(w, r, http.StatusTooManyRequests, map[string]any{"error": map[string]any{
			"code": CodeTutorLimit, "message": limit.Error() + "; you can go on from " + limit.Next.Format("2 January, 15:04"),
			"next_at": limit.Next, "request_id": httpx.RequestID(r.Context())}})
	case errors.Is(err, ErrTutorUnavailable):
		// The fixed text: what went wrong at the provider is for the log only.
		slog.WarnContext(r.Context(), "foundation: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusServiceUnavailable, CodeTutorUnavailable, ErrTutorUnavailable.Error())
	default:
		slog.ErrorContext(r.Context(), "foundation: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

// Practice ---------------------------------------------------------------------

func (h *Handler) preview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Preview(r.Context(), who(r), in.Kind, in.Text)
	if err != nil {
		h.fail(w, r, "preview", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

type partsBody struct {
	Parts []string `json:"parts"`
}

func (h *Handler) try(w http.ResponseWriter, r *http.Request) {
	var in partsBody
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Try(r.Context(), who(r), courseOf(r), r.PathValue("lesson"), r.PathValue("item"), in.Parts)
	if err != nil {
		h.fail(w, r, "your turn", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind  string `json:"kind"`
		Place string `json:"place"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Start(r.Context(), who(r), courseOf(r), in.Kind, in.Place)
	if err != nil {
		h.fail(w, r, "start", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) attempt(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Attempt(r.Context(), who(r), courseOf(r), r.PathValue("attempt"))
	if err != nil {
		h.fail(w, r, "attempt", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	var in partsBody
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Check(r.Context(), who(r), courseOf(r), r.PathValue("attempt"), r.PathValue("item"), in.Parts)
	if err != nil {
		h.fail(w, r, "check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) self(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Right *bool `json:"right"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Right == nil {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, "say whether you got it", map[string]string{"right": "true or false"})
		return
	}
	out, err := h.svc.SelfCheck(r.Context(), who(r), courseOf(r), r.PathValue("attempt"), r.PathValue("item"), *in.Right)
	if err != nil {
		h.fail(w, r, "self check", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) saveAnswers(w http.ResponseWriter, r *http.Request) {
	var in Answers
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveAnswers(r.Context(), who(r), courseOf(r), r.PathValue("attempt"), in)
	if err != nil {
		h.fail(w, r, "save answers", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	var in Answers
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Submit(r.Context(), who(r), courseOf(r), r.PathValue("attempt"), in)
	if err != nil {
		h.fail(w, r, "submit", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// Teachers -----------------------------------------------------------------------

func groupID(w http.ResponseWriter, r *http.Request) (int32, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return 0, false
	}
	return int32(id), true
}

func (h *Handler) today(w http.ResponseWriter, r *http.Request) {
	groups, err := h.svc.Today(r.Context(), who(r), courseOf(r))
	if err != nil {
		h.fail(w, r, "today", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"date": h.svc.today().Format(time.DateOnly), "groups": groups})
}

func (h *Handler) group(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Group(r.Context(), who(r), id, courseOf(r))
	if err != nil {
		h.fail(w, r, "group", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// setPosition is the old one-tap "Today: lesson N" (41.10), retired by the
// lesson flow: 410 position_retired for a teacher of the group.
func (h *Handler) setPosition(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	if _, err := h.svc.Flow(r.Context(), who(r), id, courseOf(r)); err != nil {
		h.fail(w, r, "set position", err)
		return
	}
	h.fail(w, r, "set position", ErrPositionRetired)
}

func (h *Handler) student(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	student, err := strconv.ParseInt(r.PathValue("student"), 10, 32)
	if err != nil {
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
		return
	}
	out, err := h.svc.Student(r.Context(), who(r), id, courseOf(r), int32(student))
	if err != nil {
		h.fail(w, r, "student work", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) setDue(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	var in DueInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SetDue(r.Context(), who(r), id, courseOf(r), in)
	if err != nil {
		h.fail(w, r, "set due date", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) deleteDue(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	if err := h.svc.DeleteDue(r.Context(), who(r), id, courseOf(r), r.PathValue("due")); err != nil {
		h.fail(w, r, "delete due date", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// The lesson flow (spec 42.3) ----------------------------------------------------

func (h *Handler) flow(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.Flow(r.Context(), who(r), id, courseOf(r))
	if err != nil {
		h.fail(w, r, "flow", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// placeBody names the place an action is for: what the teacher saw, so a
// second tap or another teacher's action in between is refused.
type placeBody struct {
	Place string `json:"place"`
}

func (h *Handler) placeAction(w http.ResponseWriter, r *http.Request, what string,
	act func(ctx context.Context, who Who, groupID int32, course, place string) (*FlowView, error)) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	var in placeBody
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Place == "" {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, "name the place", map[string]string{"place": "a lesson or extra stop id"})
		return
	}
	out, err := act(r.Context(), who(r), id, courseOf(r), in.Place)
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) startPlace(w http.ResponseWriter, r *http.Request) {
	h.placeAction(w, r, "start learning", h.svc.StartPlace)
}

func (h *Handler) donePlace(w http.ResponseWriter, r *http.Request) {
	h.placeAction(w, r, "confirm done", h.svc.DonePlace)
}

func (h *Handler) addExtraStop(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	var in struct {
		After string `json:"after"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.After == "" {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, "name the place it follows", map[string]string{"after": "a lesson or extra stop id"})
		return
	}
	out, err := h.svc.AddExtraStop(r.Context(), who(r), id, courseOf(r), in.After)
	if err != nil {
		h.fail(w, r, "add extra stop", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) undo(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	var in struct {
		Action *int64 `json:"action"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Action == nil {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, "name the action to undo", map[string]string{"action": "next.undo.id"})
		return
	}
	out, err := h.svc.Undo(r.Context(), who(r), id, courseOf(r), *in.Action)
	if err != nil {
		h.fail(w, r, "undo", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) lessonInput(w http.ResponseWriter, r *http.Request) (int32, LessonInput, bool) {
	id, ok := groupID(w, r)
	if !ok {
		return 0, LessonInput{}, false
	}
	var in LessonInput
	if !httpx.DecodeJSON(w, r, &in) {
		return 0, in, false
	}
	if in.Lesson == "" {
		httpx.WriteFieldErrors(w, r, http.StatusUnprocessableEntity, CodeInvalidAnswer, "name the lesson", map[string]string{"lesson": "a lesson id"})
		return 0, in, false
	}
	return id, in, true
}

func (h *Handler) previewLesson(w http.ResponseWriter, r *http.Request) {
	id, in, ok := h.lessonInput(w, r)
	if !ok {
		return
	}
	out, err := h.svc.PreviewLesson(r.Context(), who(r), id, courseOf(r), in)
	if err != nil {
		h.fail(w, r, "preview lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) setLesson(w http.ResponseWriter, r *http.Request) {
	id, in, ok := h.lessonInput(w, r)
	if !ok {
		return
	}
	out, err := h.svc.SetLesson(r.Context(), who(r), id, courseOf(r), in)
	if err != nil {
		h.fail(w, r, "set lesson", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) teacherExtraStop(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(w, r)
	if !ok {
		return
	}
	out, err := h.svc.ExtraStop(r.Context(), who(r), id, courseOf(r), r.PathValue("stop"))
	if err != nil {
		h.fail(w, r, "extra stop", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}
