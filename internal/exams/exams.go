// Package exams is the mid-term and final exams (spec 35). The office sets an
// exam for groups, each in its subject; a session is one sitting of a subject
// on paper, on a test variant kept for exams (the main sitting, then
// retakes); the examiners type each paper's answers into a sheet in the
// admin panel and check them; publishing a session writes its results into
// the term grades (spec 30) and tells the students; a student may ask once
// for a re-check, which the examiners answer.
package exams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/exams/examsdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// The rules that aren't the office's to set.
const (
	AppealDays    = 3  // a re-check is asked for within this many days of the results
	answerMax     = 12 // characters of one typed answer
	reasonMax     = 300
	appealMax     = 1000
	hourReminder  = 70 * time.Minute // "in an hour" goes out this long before the start
	defaultMinute = 70
)

// Seat statuses.
const (
	StatusPending  = "pending"
	StatusChecked  = "checked"
	StatusAbsent   = "absent"
	StatusLate     = "late"
	StatusAnnulled = "annulled"
)

var statuses = map[string]bool{StatusPending: true, StatusChecked: true, StatusAbsent: true, StatusLate: true, StatusAnnulled: true}

var (
	ErrNotFound  = errors.New("exams: not found")
	ErrForbidden = errors.New("exams: not yours")
)

// InputError is a request that can't be right as it stands (422 invalid_exam).
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// StateError is a request the exam's state doesn't allow now (409 Code).
type StateError struct{ Code, Message string }

func (e *StateError) Error() string { return e.Message }

// The codes of StateError.
const (
	CodeNotOver       = "exam_not_over"  // the sheet opens when the sitting ends
	CodePublished     = "exam_published" // published: corrections only
	CodeNotPublished  = "exam_not_published"
	CodeNotReady      = "exam_not_ready"    // can't be published yet; the message says why
	CodeTouched       = "exam_touched"      // answers are entered: the session stays
	CodeHasSessions   = "exam_has_sessions" // an exam with sittings can't be deleted
	CodeGroupSeated   = "exam_group_seated" // a group with seats stays in the exam
	CodeAppealClosed  = "appeal_closed"     // asked already, too late, or no result to re-check
	CodeAppealDone    = "appeal_answered"
	CodeVariantUsed   = "variant_used"     // a sitting uses the variant
	CodeVariantFresh  = "variant_not_new"  // published, or sharing questions with practice tests
	CodeVariantNoExam = "variant_not_exam" // the test isn't kept for exams
)

// Keys gives questions by id with their keys (practice.Service.BankQuestions).
type Keys func(ctx context.Context, ids []string) (map[string]practice.PackageQuestion, error)

// Service is the exams' rules.
type Service struct {
	pool     *pgxpool.Pool
	keys     Keys
	location *time.Location
	log      *slog.Logger
	now      func() time.Time
}

func NewService(pool *pgxpool.Pool, keys Keys, location *time.Location, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, keys: keys, location: location, log: log, now: time.Now}
}

// SetClock replaces the clock (tests).
func (s *Service) SetClock(now func() time.Time) { s.now = now }

// today is the school's date, as midnight UTC.
func (s *Service) today() time.Time {
	y, m, d := s.now().In(s.location).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Words ------------------------------------------------------------------------

var kindWords = map[string]string{"monthly": "Monthly exam", "midterm": "Mid-term exam", "final": "Final exam"}
var subjectWords = map[string]string{"english": "Reading and Writing", "math": "Math"}

// what names a sitting for people: "Mid-term exam, Math", "Final exam, Math retake".
func what(kind, subject string, retake bool) string {
	out := kindWords[kind] + ", " + subjectWords[subject]
	if retake {
		out += " retake"
	}
	return out
}

// Grading ------------------------------------------------------------------------

// KeyItem is one question of a sitting's paper, as its examiners check it.
type KeyItem struct {
	Number   int      `json:"number"`
	Module   int      `json:"module"`   // 1 or 2: where it is on the paper
	Type     string   `json:"type"`     // mcq | grid_in
	Correct  *string  `json:"correct"`  // the letter, for mcq
	Accepted []string `json:"accepted"` // every accepted form, for grid-in
}

// paper is a variant's questions of one subject, in the paper's order.
type paper []paperItem

// paperItem is a question of a paper and the module it is in.
type paperItem struct {
	practice.PackageQuestion
	module int
}

// paperOf reads the questions of test in subject, in order. ready: every one
// is approved (a key nobody checked doesn't grade a term).
func (s *Service) paperOf(ctx context.Context, q *examsdb.Queries, test pgtype.UUID, subject string) (paper, bool, error) {
	rows, err := q.SubjectQuestions(ctx, examsdb.SubjectQuestionsParams{TestID: test, Subject: subject})
	if err != nil {
		return nil, false, err
	}
	ids := make([]string, len(rows))
	ready := len(rows) > 0
	for i, r := range rows {
		ids[i] = uuidString(r.QuestionID)
		if r.Status != "approved" {
			ready = false
		}
	}
	byID, err := s.keys(ctx, ids)
	if err != nil {
		return nil, false, err
	}
	out := make(paper, 0, len(ids))
	for i, id := range ids {
		pq, ok := byID[id]
		if !ok {
			return nil, false, fmt.Errorf("exams: question %s is gone", id)
		}
		out = append(out, paperItem{PackageQuestion: pq, module: int(rows[i].Module)})
	}
	return out, ready, nil
}

func (p paper) key() []KeyItem {
	out := make([]KeyItem, len(p))
	for i, q := range p {
		out[i] = KeyItem{Number: i + 1, Module: q.module, Type: q.Type, Correct: q.Key, Accepted: q.Accepted}
		if out[i].Accepted == nil {
			out[i].Accepted = []string{}
		}
	}
	return out
}

// marks is "right", "wrong" or "skipped" for each question, and how many are right.
func (p paper) marks(answers map[string]string) ([]string, int) {
	out := make([]string, len(p))
	right := 0
	for i, q := range p {
		given := answers[strconv.Itoa(i+1)]
		switch {
		case given == "":
			out[i] = "skipped"
		case q.Correct(given):
			out[i] = "right"
			right++
		default:
			out[i] = "wrong"
		}
	}
	return out, right
}

// clean keeps the answers of questions 1…n, each trimmed and shortened; a
// single letter is upper case.
func clean(in map[string]string, n int) map[string]string {
	out := map[string]string{}
	for k, v := range in {
		num, err := strconv.Atoi(k)
		if err != nil || num < 1 || num > n || strconv.Itoa(num) != k {
			continue
		}
		v = strings.Join(strings.Fields(v), " ")
		if r := []rune(v); len(r) > answerMax {
			v = string(r[:answerMax])
		}
		if r := []rune(v); len(r) == 1 && ((r[0] >= 'a' && r[0] <= 'z') || (r[0] >= 'A' && r[0] <= 'Z')) {
			v = strings.ToUpper(v)
		}
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// Result is a scored paper.
type Result struct {
	Correct int `json:"correct"`
	Total   int `json:"total"`
	Percent int `json:"percent"`
	SAT     int `json:"sat"` // the section score this would be, on the practice tests' scale; a guide only
}

func resultOf(subject string, correct, total pgtype.Int2) *Result {
	if !correct.Valid || !total.Valid || total.Int16 <= 0 {
		return nil
	}
	c, t := int(correct.Int16), int(total.Int16)
	r := &Result{Correct: c, Total: t, Percent: int(math.Round(float64(c) * 100 / float64(t)))}
	if scale := practice.Scale(subject, t); c < len(scale) {
		r.SAT = scale[c]
	}
	return r
}

// scored: a pending or checked paper whose answers were typed.
func scored(status string, entered bool) bool {
	return entered && (status == StatusPending || status == StatusChecked)
}

// Helpers -------------------------------------------------------------------------

func answersOf(raw []byte) map[string]string {
	out := map[string]string{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func uuidString(u pgtype.UUID) string {
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return u, false
	}
	return u, u.Valid
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}

func optText(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func int2(n int) pgtype.Int2 { return pgtype.Int2{Int16: int16(n), Valid: true} } //nolint:gosec // a paper has at most a few dozen questions

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
