package tutor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/admin"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// "Report this answer" (spec 44.5): a student says that something Mako told
// them is wrong or bad, once per answer. The panel shows the question, what
// the student asked and the answer, as they were; the rest of the
// conversation stays the student's alone (34.4).

// ReportsADay is how many answers a student may report in a day.
const ReportsADay = 30

// MaxReportNote bounds what a student writes with a report, in characters.
const MaxReportNote = 500

var reportReasons = []string{"wrong", "unclear", "offensive", "other"}

// ReportError is a report that can't be stored as it is.
type ReportError struct{ Reason string }

func (e *ReportError) Error() string { return e.Reason }

// ReportInput names one answer of Mako (a message of a conversation; the
// explanation of a homework mistake by its thread; a hint of a question; a
// remix) and says what is wrong with it.
type ReportInput struct {
	MessageID  int64  `json:"message_id"`
	ThreadID   string `json:"thread_id"`
	QuestionID string `json:"question_id"`
	Hint       int    `json:"hint"`
	RemixID    string `json:"remix_id"`
	Reason     string `json:"reason"`
	Note       string `json:"note"`
}

// target is the answer a report is about, and its words.
type target struct {
	key, kind         string
	question          pgtype.UUID
	course, item      pgtype.Text
	text              string // the question's words
	asked, answer, by string
}

// Report stores a student's report. created is false when they reported the
// answer before: the first report stays. ErrNotFound when the answer isn't
// one Mako gave them.
func (s *Service) Report(ctx context.Context, student int32, in ReportInput) (created bool, err error) {
	in.Note = strings.TrimSpace(in.Note)
	switch {
	case !slices.Contains(reportReasons, in.Reason):
		return false, &ReportError{"reason: wrong, unclear, offensive or other"}
	case utf8.RuneCountInString(in.Note) > MaxReportNote || strings.ContainsRune(in.Note, 0):
		return false, &ReportError{fmt.Sprintf("a note of at most %d characters", MaxReportNote)}
	}
	t, err := s.reported(ctx, student, in)
	if err != nil {
		return false, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		db := tutordb.New(tx)
		if err := db.LockReports(ctx, student); err != nil {
			return err
		}
		if had, err := db.HasReported(ctx, tutordb.HasReportedParams{Student: student, Target: t.key}); err != nil || had {
			return err
		}
		n, err := db.ReportsSince(ctx, tutordb.ReportsSinceParams{Student: student, Since: ts(s.midnight())})
		if err != nil {
			return err
		}
		if n >= ReportsADay {
			return ErrTooManyReports
		}
		rows, err := db.InsertReport(ctx, tutordb.InsertReportParams{Student: student, Target: t.key, Kind: t.kind, QuestionID: t.question,
			Course: t.course, CourseItem: t.item, Question: t.text, Asked: t.asked, Answer: t.answer, Model: t.by, Reason: in.Reason, Note: in.Note})
		created = rows == 1
		return err
	})
	return created && err == nil, err
}

// reported finds the answer a report names.
func (s *Service) reported(ctx context.Context, student int32, in ReportInput) (target, error) {
	named := 0
	for _, is := range []bool{in.MessageID != 0, in.ThreadID != "", in.QuestionID != "" || in.Hint != 0, in.RemixID != ""} {
		if is {
			named++
		}
	}
	if named != 1 {
		return target{}, &ReportError{"name one answer: message_id, thread_id, question_id with hint, or remix_id"}
	}
	db := tutordb.New(s.pool)
	switch {
	case in.ThreadID != "":
		id, ok := parseUUID(in.ThreadID)
		if !ok {
			return target{}, ErrNotFound
		}
		m, err := db.ExplanationID(ctx, tutordb.ExplanationIDParams{ThreadID: id, Student: student})
		if err != nil {
			return target{}, orNotFound(err)
		}
		return s.reportedMessage(ctx, student, m)
	case in.RemixID != "":
		// Whose it is matters, not whether they may ask Mako now.
		row, from, _, err := s.loadRemix(ctx, Who{Student: student, Enrolled: true}, in.RemixID)
		if err != nil {
			return target{}, err
		}
		var c RemixContent
		if err := json.Unmarshal(row.Content, &c); err != nil {
			return target{}, err
		}
		q := remixQuestion(c, from, in.RemixID)
		return target{key: "remix:" + uuidString(row.ID), kind: "remix", question: row.QuestionID, by: row.Model, text: wordsOf(from),
			answer: wordsOf(q) + "\n\nAnswer: " + c.Correct + "\n\n" + c.Explanation}, nil
	case in.MessageID != 0:
		return s.reportedMessage(ctx, student, in.MessageID)
	}
	q, err := s.question(ctx, in.QuestionID)
	if err != nil {
		return target{}, err
	}
	qid := mustUUID(in.QuestionID)
	// The hints students see now: those of the question's present version.
	row, err := db.GetGuide(ctx, tutordb.GetGuideParams{QuestionID: qid, Version: q.Version})
	if err != nil {
		return target{}, orNotFound(err)
	}
	var g Guide
	if err := json.Unmarshal(row.Guide, &g); err != nil {
		return target{}, err
	}
	if in.Hint < 1 || in.Hint > len(g.Hints) {
		return target{}, ErrNotFound
	}
	return target{key: fmt.Sprintf("hint:%s:%d", uuidString(qid), in.Hint), kind: "hint", question: qid, by: row.Model,
		text: wordsOf(q), answer: g.Hints[in.Hint-1]}, nil
}

func (s *Service) reportedMessage(ctx context.Context, student int32, id int64) (target, error) {
	db := tutordb.New(s.pool)
	m, err := db.AnswerToReport(ctx, tutordb.AnswerToReportParams{ID: id, Student: student})
	if err != nil {
		return target{}, orNotFound(err)
	}
	t := target{key: messageTarget(m.ID), kind: "message", question: m.QuestionID, course: m.Course, item: m.CourseItem,
		asked: m.Asked, answer: m.Body, by: m.Model}
	switch {
	case m.CourseItem.Valid:
		t.kind = "explanation"
		raw, err := db.CourseItemText(ctx, tutordb.CourseItemTextParams{Course: m.Course.String, Item: m.CourseItem.String})
		if errors.Is(err, pgx.ErrNoRows) { // not in the course any more: its id says which it was
			t.text = m.CourseItem.String
			return t, nil
		}
		if err != nil {
			return target{}, err
		}
		t.text = courseWords(raw)
	case m.RemixID.Valid:
		row, err := db.GetRemix(ctx, m.RemixID)
		if err != nil {
			return target{}, orNotFound(err)
		}
		var c RemixContent
		if err := json.Unmarshal(row.Content, &c); err != nil {
			return target{}, err
		}
		t.text = wordsOf(remixQuestion(c, Question{}, ""))
	default:
		q, err := s.question(ctx, uuidString(m.QuestionID))
		if errors.Is(err, ErrNotFound) {
			t.text = "(this question is no longer in the bank)"
			return t, nil
		}
		if err != nil {
			return target{}, err
		}
		t.text = wordsOf(q)
	}
	return t, nil
}

// wordsOf is a question as a person reads it: the passage, the stem, the choices.
func wordsOf(q Question) string {
	var parts []string
	if q.Passage != nil && *q.Passage != "" {
		parts = append(parts, *q.Passage)
	}
	parts = append(parts, q.Stem)
	var lines []string
	for _, l := range []string{"A", "B", "C", "D"} {
		if c, ok := q.Choices[l]; ok {
			lines = append(lines, l+") "+c)
		}
	}
	if len(lines) > 0 {
		parts = append(parts, strings.Join(lines, "\n"))
	}
	return strings.TrimSpace(strings.Join(parts, "\n\n"))
}

// courseWords is the same for a course's exercise.
func courseWords(raw json.RawMessage) string {
	var it struct {
		Text    string `json:"text"`
		Problem string `json:"problem"`
		Choices []struct {
			Letter string `json:"letter"`
			Text   string `json:"text"`
		} `json:"choices"`
	}
	_ = json.Unmarshal(raw, &it)
	lines := []string{it.Text, it.Problem}
	for _, c := range it.Choices {
		lines = append(lines, c.Letter+") "+c.Text)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func messageTarget(id int64) string { return "message:" + strconv.FormatInt(id, 10) }

// markReported says which of Mako's messages the student has reported.
func (s *Service) markReported(ctx context.Context, who Who, messages []Message) error {
	var keys []string
	for _, m := range messages {
		if m.Role == "mako" {
			keys = append(keys, messageTarget(m.ID))
		}
	}
	if len(keys) == 0 {
		return nil
	}
	had, err := tutordb.New(s.pool).ReportedTargets(ctx, tutordb.ReportedTargetsParams{Student: who.Student, Targets: keys})
	if err != nil {
		return err
	}
	for i := range messages {
		messages[i].Reported = slices.Contains(had, messageTarget(messages[i].ID))
	}
	return nil
}

func orNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (h *Handler) report(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFrom(r.Context())
	if p.Kind != people.KindStudent {
		h.fail(w, r, "tutor report", ErrNotEnrolled)
		return
	}
	var in ReportInput
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	created, err := h.s.Report(r.Context(), p.ID, in)
	var bad *ReportError
	if errors.As(err, &bad) {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidTutor, bad.Reason)
		return
	}
	if err != nil {
		h.fail(w, r, "tutor report", err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, r, status, map[string]bool{"reported": true})
}

// permission is what the reader answered about the AI; nil: not asked yet.
func (s *Service) permission(ctx context.Context, r *http.Request) (*bool, error) {
	p, _ := auth.PrincipalFrom(r.Context())
	ai, _, err := permissions.Of(ctx, s.pool, p.Kind, p.ID)
	return ai.Allowed, err
}

// The panel ---------------------------------------------------------------------

// AdminReport is a reported answer as the panel shows it.
type AdminReport struct {
	ID         int64      `json:"id"`
	Kind       string     `json:"kind"`        // message, explanation, hint, remix
	QuestionID *string    `json:"question_id"` // the bank's question; null for a course's exercise
	Course     *string    `json:"course"`
	CourseItem *string    `json:"course_item"`
	Question   string     `json:"question"`
	Asked      string     `json:"asked"` // "" when the student typed nothing (a hint, a remix)
	Answer     string     `json:"answer"`
	Reason     string     `json:"reason"`
	Note       string     `json:"note"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
	ResolvedBy *string    `json:"resolved_by"`
	Student    struct {
		ID        int32  `json:"id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	} `json:"student"`
}

func adminReport(r tutordb.TutorReport, first, last string) AdminReport {
	a := AdminReport{ID: r.ID, Kind: r.Kind, Question: r.Question, Asked: r.Asked, Answer: r.Answer, Reason: r.Reason, Note: r.Note,
		Status: r.Status, CreatedAt: r.CreatedAt.Time.UTC()}
	if r.QuestionID.Valid {
		id := uuidString(r.QuestionID)
		a.QuestionID = &id
	}
	for _, f := range []struct {
		from pgtype.Text
		to   **string
	}{{r.Course, &a.Course}, {r.CourseItem, &a.CourseItem}, {r.ResolvedBy, &a.ResolvedBy}} {
		if f.from.Valid {
			*f.to = &f.from.String
		}
	}
	if r.ResolvedAt.Valid {
		at := r.ResolvedAt.Time.UTC()
		a.ResolvedAt = &at
	}
	a.Student.ID, a.Student.FirstName, a.Student.LastName = r.StudentClientID, first, last
	return a
}

// RegisterAdmin serves the reports to those with the right for them.
func (h *Handler) RegisterAdmin(mux *http.ServeMux, require func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /v1/admin/tutor/reports", require(h.adminReports))
	mux.HandleFunc("PUT /v1/admin/tutor/reports/{id}", require(h.adminReportStatus))
}

// adminPage is how many reports a page of the panel's list has.
const adminPage = 100

func (h *Handler) adminReports(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "open"
	}
	if status != "open" && status != "resolved" {
		httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "status: open or resolved")
		return
	}
	before := int64(math.MaxInt64)
	if v := r.URL.Query().Get("before"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			httpx.WriteError(w, r, http.StatusBadRequest, httpx.CodeBadRequest, "before: a report's id")
			return
		}
		before = n
	}
	rows, err := tutordb.New(h.s.pool).AdminReports(r.Context(), tutordb.AdminReportsParams{Status: status, Before: before, Lim: adminPage + 1})
	if err != nil {
		h.fail(w, r, "tutor reports", err)
		return
	}
	more := len(rows) > adminPage
	out := make([]AdminReport, 0, len(rows))
	for _, row := range rows[:min(len(rows), adminPage)] {
		out = append(out, adminReport(row.TutorReport, row.FirstName, row.LastName))
	}
	httpx.WriteJSON(w, r, http.StatusOK, map[string]any{"reports": out, "more": more})
}

func (h *Handler) adminReportStatus(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.NotFound(w, r)
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !httpx.DecodeJSON(w, r, &in) {
		return
	}
	if in.Status != "open" && in.Status != "resolved" {
		httpx.WriteError(w, r, http.StatusUnprocessableEntity, CodeInvalidTutor, "status: open or resolved")
		return
	}
	p, _ := admin.PrincipalFrom(r.Context())
	db := tutordb.New(h.s.pool)
	if err := db.SetReportStatus(r.Context(), tutordb.SetReportStatusParams{ID: id, Status: in.Status, By: p.Name}); err != nil {
		h.fail(w, r, "tutor report status", err)
		return
	}
	row, err := db.AdminReport(r.Context(), id)
	if err != nil {
		h.fail(w, r, "tutor report status", orNotFound(err))
		return
	}
	h.s.log.InfoContext(r.Context(), "tutor: a reported answer", slog.Int64("id", id), slog.String("status", in.Status), slog.String("by", p.Name))
	httpx.WriteJSON(w, r, http.StatusOK, adminReport(row.TutorReport, row.FirstName, row.LastName))
}
