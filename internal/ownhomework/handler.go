package ownhomework

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// CodeMarkerUnavailable: typed maths can't be marked now.
const CodeMarkerUnavailable = "marker_unavailable"

// Handler is the teachers' API, and the panel's.
type Handler struct {
	svc     *Service
	require func(http.HandlerFunc) http.HandlerFunc
}

// NewHandler: require is auth's Require.
func NewHandler(svc *Service, require func(http.HandlerFunc) http.HandlerFunc) *Handler {
	return &Handler{svc: svc, require: require}
}

func (h *Handler) Register(mux *http.ServeMux) {
	const base = "/v1/teacher/homework"
	for pattern, fn := range map[string]func(http.ResponseWriter, *http.Request, int32){
		"GET " + base:                                            h.home,
		"POST " + base + "/uploads":                              h.startUpload,
		"PUT " + base + "/uploads/{key}/parts/{n}":               h.putPart,
		"POST " + base + "/uploads/{key}/finish":                 h.finishUpload,
		"GET " + base + "/sets":                                  h.sets,
		"GET " + base + "/sets/{id}":                             h.set,
		"PATCH " + base + "/sets/{id}":                           h.changeSet,
		"DELETE " + base + "/sets/{id}":                          h.deleteSet,
		"POST " + base + "/sets/{id}/retry":                      h.retry,
		"GET " + base + "/sets/{id}/file":                        h.file,
		"GET " + base + "/sets/{id}/pages/{n}":                   h.page,
		"GET " + base + "/sets/{id}/preview":                     h.preview,
		"GET " + base + "/sets/{id}/check":                       h.nextToCheck,
		"GET " + base + "/sets/{id}/questions":                   h.questions,
		"POST " + base + "/sets/{id}/questions":                  h.addQuestion,
		"PATCH " + base + "/sets/{id}/questions/{q}":             h.changeQuestion,
		"POST " + base + "/sets/{id}/questions/{q}/check":        h.check,
		"PUT " + base + "/sets/{id}/questions/{q}/figures":       h.putFigure,
		"POST " + base + "/sets/{id}/questions/{q}/figures/crop": h.cropFigure,
		"POST " + base + "/give":                                 h.give,
		"PUT " + base + "/lessons/{group}/{day}":                 h.answerLesson,
	} {
		mux.HandleFunc(pattern, h.require(h.teacher(fn)))
	}
}

// RegisterAdmin adds the panel's routes: homework is the homework right,
// costs homework_costs (the CEO and the IT moderator).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, homework, costs func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/homework/settings", homework(h.adminSettings))
	mux.HandleFunc("PUT /v1/admin/homework/settings", homework(h.adminSaveSettings))
	mux.HandleFunc("GET /v1/admin/homework/groups", homework(h.adminGroups))
	mux.HandleFunc("PUT /v1/admin/homework/groups/{id}/reminders", homework(h.adminReminders))
	mux.HandleFunc("GET /v1/admin/homework/usage", costs(h.adminUsage))
	mux.HandleFunc("GET /v1/admin/homework/imports", costs(h.adminImports))
	mux.HandleFunc("GET /v1/admin/homework/imports/{id}/failures", costs(h.adminFailures))
}

// teacher lets through teachers who teach a group.
func (h *Handler) teacher(next func(http.ResponseWriter, *http.Request, int32)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFrom(r.Context())
		if p.Kind != people.KindTeacher {
			httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers give homework")
			return
		}
		if err := h.svc.Teacher(r.Context(), p.ID); err != nil {
			if errors.Is(err, ErrForbidden) {
				httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "only teachers with a group give homework")
				return
			}
			h.fail(w, r, "teacher", err)
			return
		}
		next(w, r, p.ID)
	}
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *InputError
	var state *StateError
	switch {
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.As(err, &state):
		body := map[string]any{"code": state.Code, "message": state.Message, "request_id": httpx.RequestID(r.Context())}
		for k, v := range state.More {
			body[k] = v
		}
		httpx.WriteJSON(w, r, state.Status, map[string]any{"error": body})
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, r, http.StatusNotFound, httpx.CodeNotFound, "not found")
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrForbiddenSet):
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, err.Error())
	case errors.Is(err, permissions.ErrAIRefused):
		httpx.WriteError(w, r, http.StatusForbidden, permissions.CodeAINotAllowed, err.Error())
	case errors.Is(err, practice.ErrMarkerUnavailable):
		httpx.WriteError(w, r, http.StatusServiceUnavailable, CodeMarkerUnavailable, "typed maths can't be marked at the moment: try again in a minute")
	default:
		slog.ErrorContext(r.Context(), "teachers' homework: "+what, "err", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

// answer writes out, or the error.
func answer[T any](h *Handler, w http.ResponseWriter, r *http.Request, status int, what string, out T, err error) {
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, status, out)
}

// intParam reads a whole number of the query or path; missing is fallback.
func intParam(w http.ResponseWriter, r *http.Request, name, raw string, fallback, low, high int) (int, bool) {
	if raw == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < low || n > high {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, name+" must be a number from "+strconv.Itoa(low)+" to "+strconv.Itoa(high))
		return 0, false
	}
	return n, true
}

const maxInt32 = 1<<31 - 1

func (h *Handler) home(w http.ResponseWriter, r *http.Request, teacher int32) {
	v := r.URL.Query()
	group, ok := intParam(w, r, "group_id", v.Get("group_id"), 0, -maxInt32, maxInt32)
	if !ok {
		return
	}
	out, err := h.svc.Home(r.Context(), teacher, int32(group), v.Get("set_id")) //nolint:gosec // bounded
	answer(h, w, r, http.StatusOK, "home", out, err)
}

func (h *Handler) startUpload(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in UploadInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.StartUpload(r.Context(), teacher, in)
	answer(h, w, r, http.StatusOK, "start upload", out, err)
}

func (h *Handler) putPart(w http.ResponseWriter, r *http.Request, teacher int32) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	// A slow connection has two minutes for a part, not the server's usual
	// half (a failed part is sent again).
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(2 * time.Minute))
	_ = rc.SetWriteDeadline(time.Now().Add(150 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, PartSize))
	if err != nil {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodeInvalid, "a part has at most 524288 bytes")
		return
	}
	out, err := h.svc.PutPart(r.Context(), teacher, r.PathValue("key"), n, body)
	answer(h, w, r, http.StatusOK, "put part", out, err)
}

func (h *Handler) finishUpload(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in struct {
		Again bool `json:"again"`
	}
	if r.ContentLength != 0 && !httpx.DecodeJSON(w, r, &in) { // the body is optional
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute)) // the file goes to the bucket
	out, made, err := h.svc.FinishUpload(r.Context(), teacher, r.PathValue("key"), in.Again)
	status := http.StatusOK
	if made {
		status = http.StatusCreated
	}
	answer(h, w, r, status, "finish upload", out, err)
}

func (h *Handler) sets(w http.ResponseWriter, r *http.Request, teacher int32) {
	v := r.URL.Query()
	offset, ok := intParam(w, r, "offset", v.Get("offset"), 0, 0, 1_000_000)
	if !ok {
		return
	}
	limit, ok := intParam(w, r, "limit", v.Get("limit"), 20, 1, 50)
	if !ok {
		return
	}
	sets, total, err := h.svc.Sets(r.Context(), teacher, v.Get("q"), v.Get("archived") == "true", int32(offset), int32(limit)) //nolint:gosec // bounded
	answer(h, w, r, http.StatusOK, "sets", map[string]any{"sets": sets, "total": total}, err)
}

func (h *Handler) set(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Set(r.Context(), teacher, r.PathValue("id"))
	answer(h, w, r, http.StatusOK, "set", out, err)
}

func (h *Handler) changeSet(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in SetChange
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.ChangeSet(r.Context(), teacher, r.PathValue("id"), in)
	answer(h, w, r, http.StatusOK, "change set", out, err)
}

func (h *Handler) deleteSet(w http.ResponseWriter, r *http.Request, teacher int32) {
	if err := h.svc.DeleteSet(r.Context(), teacher, r.PathValue("id")); err != nil {
		h.fail(w, r, "delete set", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) retry(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Retry(r.Context(), teacher, r.PathValue("id"))
	answer(h, w, r, http.StatusOK, "retry", out, err)
}

func (h *Handler) file(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.File(r.Context(), teacher, r.PathValue("id"))
	answer(h, w, r, http.StatusOK, "file", out, err)
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request, teacher int32) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	out, err := h.svc.Page(r.Context(), teacher, r.PathValue("id"), n)
	answer(h, w, r, http.StatusOK, "page", out, err)
}

func (h *Handler) preview(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Preview(r.Context(), teacher, r.PathValue("id"))
	answer(h, w, r, http.StatusOK, "preview", out, err)
}

func (h *Handler) nextToCheck(w http.ResponseWriter, r *http.Request, teacher int32) {
	after, ok := intParam(w, r, "after", r.URL.Query().Get("after"), 0, 0, 10_000)
	if !ok {
		return
	}
	out, err := h.svc.NextToCheck(r.Context(), teacher, r.PathValue("id"), after)
	answer(h, w, r, http.StatusOK, "next to check", out, err)
}

func (h *Handler) questions(w http.ResponseWriter, r *http.Request, teacher int32) {
	out, err := h.svc.Questions(r.Context(), teacher, r.PathValue("id"))
	answer(h, w, r, http.StatusOK, "questions", out, err)
}

func (h *Handler) addQuestion(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in struct {
		Fields
		After *int `json:"after"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.AddQuestion(r.Context(), teacher, r.PathValue("id"), in.After, in.Fields)
	answer(h, w, r, http.StatusCreated, "add question", out, err)
}

func (h *Handler) changeQuestion(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in Fields
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.ChangeQuestion(r.Context(), teacher, r.PathValue("id"), r.PathValue("q"), in)
	answer(h, w, r, http.StatusOK, "change question", out, err)
}

func (h *Handler) check(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in Tap
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.CheckQuestion(r.Context(), teacher, r.PathValue("id"), r.PathValue("q"), in)
	answer(h, w, r, http.StatusOK, "check question", out, err)
}

func (h *Handler) putFigure(w http.ResponseWriter, r *http.Request, teacher int32) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxPicture))
	if err != nil {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodeInvalid, "The picture is up to 900 KB: make it smaller first.")
		return
	}
	out, err := h.svc.PutFigure(r.Context(), teacher, r.PathValue("id"), r.PathValue("q"), r.URL.Query().Get("key"), body)
	answer(h, w, r, http.StatusOK, "put figure", out, err)
}

func (h *Handler) cropFigure(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in Crop
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.CropFigure(r.Context(), teacher, r.PathValue("id"), r.PathValue("q"), in)
	answer(h, w, r, http.StatusOK, "crop figure", out, err)
}

func (h *Handler) give(w http.ResponseWriter, r *http.Request, teacher int32) {
	var in GiveInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Give(r.Context(), teacher, in)
	answer(h, w, r, http.StatusOK, "give", map[string]any{"results": out}, err)
}

func (h *Handler) answerLesson(w http.ResponseWriter, r *http.Request, teacher int32) {
	group, err := strconv.ParseInt(r.PathValue("group"), 10, 32)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	day, err := time.Parse(time.DateOnly, r.PathValue("day"))
	if err != nil {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, "the day is written 2027-01-11")
		return
	}
	var in struct {
		Answer *string `json:"answer"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	a := ""
	if in.Answer != nil {
		a = *in.Answer
	}
	out, err := h.svc.AnswerLesson(r.Context(), teacher, int32(group), day, a)
	answer(h, w, r, http.StatusOK, "answer lesson", out, err)
}

// The panel -------------------------------------------------------------------------------

func (h *Handler) adminSettings(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Settings(r.Context())
	answer(h, w, r, http.StatusOK, "settings", out, err)
}

// adminSaveSettings: the reminders for every branch are the whole school's
// (not a branch admin's), the import's limits the homework_costs right's.
func (h *Handler) adminSaveSettings(w http.ResponseWriter, r *http.Request) {
	var in SettingsChange
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if !p.Scope().All || (in.Costs() && !p.Has(admin.RightHomeworkCosts)) {
		httpx.WriteError(w, r, http.StatusForbidden, httpx.CodeForbidden, "you may not change this")
		return
	}
	out, err := h.svc.SaveSettings(r.Context(), p.Name, in)
	answer(h, w, r, http.StatusOK, "save settings", out, err)
}

func (h *Handler) adminGroups(w http.ResponseWriter, r *http.Request) {
	v := r.URL.Query()
	office, ok := intParam(w, r, "office_id", v.Get("office_id"), 0, -maxInt32, maxInt32)
	if !ok {
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.OfficeGroups(r.Context(), p.Scope(), int32(office), v.Get("all") != "true") //nolint:gosec // bounded
	answer(h, w, r, http.StatusOK, "groups", map[string]any{"groups": out}, err)
}

func (h *Handler) adminReminders(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 32)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.On == nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, `send "on": true or false`)
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	if err := h.svc.SetReminders(r.Context(), p.Scope(), p.Name, int32(id), *in.On); err != nil {
		h.fail(w, r, "group reminders", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// before is the id a list goes on before; 0: from the latest.
func before(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	return max(n, 0)
}

func (h *Handler) adminImports(w http.ResponseWriter, r *http.Request) {
	problems, err := h.svc.OfficeProblems(r.Context())
	if err != nil {
		h.fail(w, r, "imports", err)
		return
	}
	imports, more, err := h.svc.Imports(r.Context(), before(r))
	answer(h, w, r, http.StatusOK, "imports", map[string]any{"problems": problems, "imports": imports, "more": more}, err)
}

func (h *Handler) adminFailures(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	failures, more, err := h.svc.Failures(r.Context(), id, before(r))
	answer(h, w, r, http.StatusOK, "failed requests", map[string]any{"failures": failures, "more": more}, err)
}

func (h *Handler) adminUsage(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Usage(r.Context())
	answer(h, w, r, http.StatusOK, "usage", map[string]any{"usage": out}, err)
}
