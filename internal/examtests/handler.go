package examtests

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
)

// CodeInvalid answers a request that can't be right.
const CodeInvalid = "invalid_test"

// Handler serves the library to the admin panel.
type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Register adds the routes, all behind exams (examiners, the CEO, the IT
// moderator): nobody else reads a test.
func (h *Handler) Register(mux *http.ServeMux, exams func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/exam-tests", exams(h.list))
	mux.HandleFunc("POST /v1/admin/exam-tests", exams(h.upload))
	mux.HandleFunc("GET /v1/admin/exam-tests/{id}", exams(h.get))
	mux.HandleFunc("PUT /v1/admin/exam-tests/{id}", exams(h.saveMeta))
	mux.HandleFunc("DELETE /v1/admin/exam-tests/{id}", exams(h.delete))
	mux.HandleFunc("POST /v1/admin/exam-tests/{id}/retry", exams(h.retry))
	mux.HandleFunc("POST /v1/admin/exam-tests/{id}/build", exams(h.build))
	mux.HandleFunc("POST /v1/admin/exam-tests/{id}/approve", exams(h.approve))
	mux.HandleFunc("POST /v1/admin/exam-tests/{id}/reopen", exams(h.reopen))
	mux.HandleFunc("GET /v1/admin/exam-tests/{id}/files/{kind}", exams(h.file))
	mux.HandleFunc("POST /v1/admin/exam-tests/{id}/questions", exams(h.addQuestion))
	mux.HandleFunc("PUT /v1/admin/exam-tests/{id}/questions/{n}", exams(h.saveQuestion))
	mux.HandleFunc("DELETE /v1/admin/exam-tests/{id}/questions/{n}", exams(h.deleteQuestion))
	mux.HandleFunc("PUT /v1/admin/exam-tests/{id}/questions/{n}/checked", exams(h.check))
	mux.HandleFunc("GET /v1/admin/exam-tests/{id}/questions/{n}/figures/{name}", exams(h.figure))
	mux.HandleFunc("PUT /v1/admin/exam-tests/{id}/questions/{n}/figures/{name}", exams(h.replaceFigure))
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
	default:
		slog.ErrorContext(r.Context(), what, "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

func by(r *http.Request) string {
	p, _ := admin.PrincipalFrom(r.Context())
	return p.Name
}

func number(w http.ResponseWriter, r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	if err != nil || n < 1 || n > 1000 {
		httpx.NotFound(w, r)
		return 0, false
	}
	return n, true
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Tests(r.Context())
	if err != nil {
		h.fail(w, r, "exam tests", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"tests": out, "can_import": h.svc.CanImport()})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Test(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// upload takes the PDF as the body; the rest is in the query.
func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxOriginalBytes+1))
	if err != nil {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodeInvalid, "the PDF is larger than 40 MB")
		return
	}
	qv := r.URL.Query()
	var kinds []string
	for _, k := range strings.Split(qv.Get("kinds"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			kinds = append(kinds, k)
		}
	}
	in := ImportInput{Subject: qv.Get("subject"), Title: qv.Get("title"), Level: qv.Get("level"), Kinds: kinds, Name: qv.Get("name")}
	out, err := h.svc.Import(r.Context(), by(r), in, body)
	if err != nil {
		h.fail(w, r, "import exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, out)
}

func (h *Handler) saveMeta(w http.ResponseWriter, r *http.Request) {
	var in MetaInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveMeta(r.Context(), r.PathValue("id"), in)
	if err != nil {
		h.fail(w, r, "save exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Delete(r.Context(), r.PathValue("id")); err != nil {
		h.fail(w, r, "delete exam test", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) retry(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Retry(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "retry exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) build(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Build(r.Context(), by(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "build exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Approve(r.Context(), by(r), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "approve exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) reopen(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Reopen(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "reopen exam test", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) addQuestion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		QuestionInput
		Number int `json:"number"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.AddQuestion(r.Context(), by(r), r.PathValue("id"), in.Number, in.QuestionInput)
	if err != nil {
		h.fail(w, r, "add exam test question", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusCreated, out)
}

func (h *Handler) saveQuestion(w http.ResponseWriter, r *http.Request) {
	n, ok := number(w, r)
	if !ok {
		return
	}
	var in QuestionInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.SaveQuestion(r.Context(), by(r), r.PathValue("id"), n, in)
	if err != nil {
		h.fail(w, r, "save exam test question", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) deleteQuestion(w http.ResponseWriter, r *http.Request) {
	n, ok := number(w, r)
	if !ok {
		return
	}
	out, err := h.svc.DeleteQuestion(r.Context(), r.PathValue("id"), n)
	if err != nil {
		h.fail(w, r, "delete exam test question", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	n, ok := number(w, r)
	if !ok {
		return
	}
	var in struct {
		Checked bool `json:"checked"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	out, err := h.svc.Check(r.Context(), by(r), r.PathValue("id"), n, in.Checked)
	if err != nil {
		h.fail(w, r, "check exam test question", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

func (h *Handler) replaceFigure(w http.ResponseWriter, r *http.Request) {
	n, ok := number(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxFigureBytes+1))
	if err != nil {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodeInvalid, "a figure is up to 5 MB")
		return
	}
	ctype, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	out, err := h.svc.ReplaceFigure(r.Context(), by(r), r.PathValue("id"), n, r.PathValue("name"), ctype, body)
	if err != nil {
		h.fail(w, r, "replace exam test figure", err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, out)
}

// file serves a test's PDF: inline to look at, ?download=1 to keep.
func (h *Handler) file(w http.ResponseWriter, r *http.Request) {
	f, err := h.svc.PDF(r.Context(), r.PathValue("id"), r.PathValue("kind"))
	if err != nil {
		h.fail(w, r, "exam test file", err)
		return
	}
	h.serve(w, r, f)
}

func (h *Handler) figure(w http.ResponseWriter, r *http.Request) {
	n, ok := number(w, r)
	if !ok {
		return
	}
	f, err := h.svc.FigureFile(r.Context(), r.PathValue("id"), n, r.PathValue("name"), r.URL.Query().Get("v"))
	if err != nil {
		h.fail(w, r, "exam test figure", err)
		return
	}
	h.serve(w, r, f)
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request, f File) {
	disposition := "inline"
	if r.URL.Query().Get("download") != "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", f.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
	w.Header().Set("ETag", f.ETag)
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.Body))
}
