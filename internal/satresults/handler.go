package satresults

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

const (
	CodeInvalid = "invalid_sat_results"
	// CodeLoading: HolliHop is still being read; ask again in a moment.
	CodeLoading = "hollihop_loading"
	// A portrait that is too large, or isn't an image we keep (the same
	// codes as a profile photo's).
	CodePortraitTooLarge = "photo_too_large"
	CodeInvalidPortrait  = "invalid_photo"
)

// bookWait is how long a request waits for HolliHop to be read before it is
// told to ask again: within the server's 30 s write timeout.
const bookWait = 20 * time.Second

// Handler serves the results to the admin panel.
type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterAdmin adds the admin panel's routes: require guards the
// statistics and the results (by the reader's branches), settings the
// settings (points, merges, the bot's senders, portraits, Match again).
func (h *Handler) RegisterAdmin(mux *http.ServeMux, require, settings func(http.HandlerFunc) http.HandlerFunc) {
	// A request waits a little for HolliHop to be read, then answers
	// hollihop_loading and the read goes on.
	wait := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			next(w, r.WithContext(WaitAtMost(r.Context(), bookWait)))
		}
	}
	admin := func(next http.HandlerFunc) http.HandlerFunc { return require(wait(next)) }
	setting := func(next http.HandlerFunc) http.HandlerFunc { return settings(wait(next)) }
	mux.HandleFunc("GET /v1/admin/sat/stats", admin(h.stats))
	mux.HandleFunc("GET /v1/admin/sat/teachers/{id}", admin(h.teacher))
	mux.HandleFunc("GET /v1/admin/sat/bonuses", admin(h.bonuses))
	mux.HandleFunc("GET /v1/admin/sat/photos/{id}", admin(h.photo))
	mux.HandleFunc("GET /v1/admin/sat/results", admin(h.results))
	mux.HandleFunc("GET /v1/admin/sat/results/{id}", admin(h.result))
	mux.HandleFunc("GET /v1/admin/sat/results/{id}/file", admin(h.file))
	mux.HandleFunc("PUT /v1/admin/sat/results/{id}/student", admin(h.setStudent))
	mux.HandleFunc("PUT /v1/admin/sat/results/{id}/credits/{subject}", admin(h.setCredit))
	mux.HandleFunc("PUT /v1/admin/sat/results/{id}/status", admin(h.setStatus))
	mux.HandleFunc("GET /v1/admin/sat/students", admin(h.findStudents))
	mux.HandleFunc("GET /v1/admin/sat/improvements", admin(h.improvements))
	mux.HandleFunc("GET /v1/admin/sat/teachers", admin(h.findTeachers))
	mux.HandleFunc("GET /v1/admin/sat/settings", admin(h.settings))
	mux.HandleFunc("PUT /v1/admin/sat/settings/points", setting(h.savePoints))
	mux.HandleFunc("PUT /v1/admin/sat/settings/bonuses", setting(h.saveBonuses))
	mux.HandleFunc("PUT /v1/admin/sat/merges/{id}", setting(h.merge))
	mux.HandleFunc("DELETE /v1/admin/sat/merges/{id}", setting(h.unmerge))
	mux.HandleFunc("PUT /v1/admin/sat/senders/{id}", setting(h.setSender))
	// Match again reads HolliHop in the background, not in the request.
	mux.HandleFunc("POST /v1/admin/sat/rematch", settings(h.rematch))
	mux.HandleFunc("GET /v1/admin/sat/rematch", settings(h.rematchStatus))
	// Portraits don't need HolliHop.
	mux.HandleFunc("GET /v1/admin/sat/portraits", settings(h.portraits))
	mux.HandleFunc("PUT /v1/admin/sat/portraits/{id}", settings(h.setPortrait))
	mux.HandleFunc("DELETE /v1/admin/sat/portraits/{id}", settings(h.removePortrait))
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	var bad *InputError
	switch {
	case errors.As(err, &bad):
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, bad.Message)
	case errors.Is(err, ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		httpx.NotFound(w, r)
	case errors.Is(err, context.Canceled) && r.Context().Err() != nil:
		return // the admin went away: nobody to answer
	case errors.Is(err, ErrLoading):
		w.Header().Set("Retry-After", "5")
		httpx.WriteError(w, r, http.StatusServiceUnavailable, CodeLoading, "HolliHop is still being read: ask again in a moment")
	default:
		slog.ErrorContext(r.Context(), what, "error", err)
		httpx.WriteError(w, r, http.StatusInternalServerError, httpx.CodeInternal, "something went wrong")
	}
}

func (h *Handler) reply(w http.ResponseWriter, r *http.Request, what string, v any, err error) {
	if err != nil {
		h.fail(w, r, what, err)
		return
	}
	httpx.WriteJSON(w, r, http.StatusOK, v)
}

// period reads from, to (dates) and the place: dept, region and office.
func period(w http.ResponseWriter, r *http.Request) (Period, bool) {
	var p Period
	q := r.URL.Query()
	for _, f := range []struct {
		name string
		to   *time.Time
	}{{"from", &p.From}, {"to", &p.To}} {
		if v := q.Get(f.name); v != "" {
			d, err := time.Parse(time.DateOnly, v)
			if err != nil {
				httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, f.name+" is a date (2006-01-02)")
				return p, false
			}
			*f.to = d
		}
	}
	f, err := places.ParseFilter(q)
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
		return p, false
	}
	p.Place = f
	return p, true
}

func pathID(w http.ResponseWriter, r *http.Request, bits int) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, bits)
	if err != nil || id == 0 {
		httpx.NotFound(w, r)
		return 0, false
	}
	return id, true
}

func (h *Handler) stats(w http.ResponseWriter, r *http.Request) {
	p, ok := period(w, r)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Stats(r.Context(), pr.Scope(), p)
	h.reply(w, r, "sat stats", out, err)
}

// bonuses is one SAT date's bonuses (spec 37.11): date (the newest when
// left out) and the place.
func (h *Handler) bonuses(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var day time.Time
	if v := q.Get("date"); v != "" {
		d, err := time.Parse(time.DateOnly, v)
		if err != nil {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "date is a date (2006-01-02)")
			return
		}
		day = d
	}
	f, err := places.ParseFilter(q)
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, err.Error())
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Bonuses(r.Context(), pr.Scope(), day, f)
	h.reply(w, r, "sat bonuses", out, err)
}

func (h *Handler) teacher(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 32)
	if !ok {
		return
	}
	p, ok := period(w, r)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Teacher(r.Context(), pr.Scope(), int32(id), p) //nolint:gosec // parsed as 32 bits
	h.reply(w, r, "sat teacher", out, err)
}

func (h *Handler) photo(w http.ResponseWriter, r *http.Request) {
	p, err := db.New(h.svc.pool).Photo(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, "sat photo", err)
		return
	}
	w.Header().Set("Content-Type", p.ContentType)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(p.Data)
}

func (h *Handler) portraits(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Portraits(r.Context())
	h.reply(w, r, "sat portraits", map[string]any{"teachers": out}, err)
}

// setPortrait takes the portrait as the raw body (JPEG, PNG or WebP, at most
// 512 KB); its bytes decide what it is.
func (h *Handler) setPortrait(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 32)
	if !ok {
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxPortraitBytes+1))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || len(data) > maxPortraitBytes {
		httpx.WriteError(w, r, http.StatusRequestEntityTooLarge, CodePortraitTooLarge, ErrPortraitTooLarge.Error())
		return
	}
	if err != nil {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "couldn't read the portrait")
		return
	}
	_, err = h.svc.SetPortrait(r.Context(), int32(id), data) //nolint:gosec // parsed as 32 bits
	if errors.Is(err, ErrInvalidPortrait) {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidPortrait, err.Error())
		return
	}
	if err != nil {
		h.fail(w, r, "sat portrait", err)
		return
	}
	h.portraits(w, r)
}

func (h *Handler) removePortrait(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 32)
	if !ok {
		return
	}
	if err := h.svc.RemovePortrait(r.Context(), int32(id)); err != nil { //nolint:gosec // parsed as 32 bits
		h.fail(w, r, "sat portrait", err)
		return
	}
	h.portraits(w, r)
}

func (h *Handler) results(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, ok := pageParam(w, r)
	if !ok {
		return
	}
	teacher, ok := teacherParam(w, r)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Results(r.Context(), pr.Scope(),
		ListFilter{Status: q.Get("status"), View: q.Get("view"), Teacher: teacher, Query: q.Get("q")}, page)
	h.reply(w, r, "sat results", out, err)
}

func (h *Handler) improvements(w http.ResponseWriter, r *http.Request) {
	page, ok := pageParam(w, r)
	if !ok {
		return
	}
	teacher, ok := teacherParam(w, r)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Improvements(r.Context(), pr.Scope(), teacher, r.URL.Query().Get("q"), page)
	h.reply(w, r, "sat improvements", out, err)
}

// pageParam is a list's page, from 0.
func pageParam(w http.ResponseWriter, r *http.Request) (int, bool) {
	v := r.URL.Query().Get("page")
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "page is a number from 0")
		return 0, false
	}
	return n, true
}

// teacherParam is the teacher a list is kept to: none (0), or a HolliHop
// teacher's id.
func teacherParam(w http.ResponseWriter, r *http.Request) (int32, bool) {
	v := r.URL.Query().Get("teacher")
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(v, 10, 32)
	if err != nil || n <= 0 {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "teacher is a teacher's id")
		return 0, false
	}
	return int32(n), true
}

func (h *Handler) result(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 64)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Result(r.Context(), pr.Scope(), id)
	h.reply(w, r, "sat result", out, err)
}

func (h *Handler) file(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 64)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	name, typ, data, err := h.svc.File(r.Context(), pr.Scope(), id)
	if err != nil {
		h.fail(w, r, "sat result file", err)
		return
	}
	switch typ {
	case "application/pdf", "image/jpeg", "image/png", "image/webp":
	default:
		typ = "application/octet-stream"
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	_, _ = w.Write(data) //nolint:gosec // G705: a fixed type, nosniff and a sandbox policy: nothing in it runs
}

func (h *Handler) setStudent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 64)
	if !ok {
		return
	}
	var in struct {
		StudentID int32 `json:"student_id"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.StudentID <= 0 {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, "choose a student")
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SetStudent(r.Context(), pr.Scope(), id, in.StudentID, pr.Name)
	h.reply(w, r, "sat set student", out, err)
}

func (h *Handler) setCredit(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 64)
	if !ok {
		return
	}
	var in struct {
		TeacherID      *int32    `json:"teacher_id"`
		OfficeID       *int32    `json:"office_id"`
		Shares         []ShareIn `json:"shares"`
		BonusTeacherID int32     `json:"bonus_teacher_id"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	teacher, office := int32(0), int32(0)
	if in.TeacherID != nil {
		teacher = *in.TeacherID
	}
	if in.OfficeID != nil {
		office = *in.OfficeID
	}
	bad := teacher < 0 || office < 0 || len(in.Shares) > maxShares || in.BonusTeacherID < 0
	for _, sh := range in.Shares {
		bad = bad || sh.TeacherID < 0 || sh.OfficeID < 0
	}
	if bad {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, "teacher_id and office_id are ids, and a subject is split between 5 teachers at most")
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SetCredit(r.Context(), pr.Scope(), id, Subject(r.PathValue("subject")), teacher, office, in.Shares, in.BonusTeacherID, pr.Name)
	h.reply(w, r, "sat set credit", out, err)
}

func (h *Handler) setStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 64)
	if !ok {
		return
	}
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SetStatus(r.Context(), pr.Scope(), id, in.Status, in.Note, pr.Name)
	h.reply(w, r, "sat set status", out, err)
}

func (h *Handler) findStudents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	day := time.Now()
	if v := q.Get("date"); v != "" {
		d, err := time.Parse(time.DateOnly, v)
		if err != nil {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "date is a date (2006-01-02)")
			return
		}
		day = d
	}
	out, err := h.svc.FindStudents(r.Context(), q.Get("q"), day)
	h.reply(w, r, "sat find students", map[string]any{"students": out}, err)
}

func (h *Handler) findTeachers(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.FindTeachers(r.Context(), r.URL.Query().Get("q"))
	h.reply(w, r, "sat find teachers", map[string]any{"teachers": out}, err)
}

func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Settings(r.Context())
	h.reply(w, r, "sat settings", out, err)
}

func (h *Handler) savePoints(w http.ResponseWriter, r *http.Request) {
	var in PointsTable
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SavePoints(r.Context(), in, pr.Name)
	h.reply(w, r, "sat points", out, err)
}

func (h *Handler) saveBonuses(w http.ResponseWriter, r *http.Request) {
	var in BonusTable
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.SaveBonuses(r.Context(), in, pr.Name)
	h.reply(w, r, "sat bonuses table", out, err)
}

func (h *Handler) merge(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 32)
	if !ok {
		return
	}
	var in struct {
		IntoID int32 `json:"into_id"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.IntoID <= 0 {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalid, "choose the teacher to merge into")
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Merge(r.Context(), int32(id), in.IntoID, pr.Name) //nolint:gosec // parsed as 32 bits
	h.reply(w, r, "sat merge", out, err)
}

func (h *Handler) unmerge(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, 32)
	if !ok {
		return
	}
	pr, _ := admin.PrincipalFrom(r.Context())
	out, err := h.svc.Merge(r.Context(), int32(id), 0, pr.Name) //nolint:gosec // parsed as 32 bits
	h.reply(w, r, "sat unmerge", out, err)
}

func (h *Handler) setSender(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		TeacherID *int32 `json:"teacher_id"`
		Learn     bool   `json:"learn"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	teacher := int32(0)
	if in.TeacherID != nil {
		teacher = *in.TeacherID
	}
	out, err := h.svc.SetSender(r.Context(), id, teacher, in.Learn)
	h.reply(w, r, "sat sender", out, err)
}

// rematch starts Match again, or answers the one under way.
func (h *Handler) rematch(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, r, http.StatusAccepted, h.svc.StartRematch())
}

func (h *Handler) rematchStatus(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, r, http.StatusOK, h.svc.RematchStatus())
}
