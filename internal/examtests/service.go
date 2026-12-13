package examtests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/examtests/examtestsdb"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/platform/typeset"
)

// Errors a caller branches on.
var ErrNotFound = errors.New("examtests: not found")

// Codes of the conflicts (409).
const (
	CodeUsed       = "test_used"       // a sitting has it: nothing changes
	CodeBusy       = "test_busy"       // Claude is reading it or its PDFs are being made
	CodeIncomplete = "test_incomplete" // it can't be approved yet: the message says why
	CodeState      = "test_state"      // not in a state for this (e.g. approve a ready test)
	CodeImportOff  = "import_off"      // the server has no Claude key, bucket or typesetter
)

// InputError is a request that can't be right (422).
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// StateError is a request the test's state refuses (409).
type StateError struct{ Code, Message string }

func (e *StateError) Error() string { return e.Message }

// Limits.
const (
	MaxOriginalBytes = 40 << 20 // an uploaded PDF
	MaxOriginalPages = 160
	MaxFigureBytes   = 5 << 20 // a figure an examiner uploads
)

// Store is MakonBook's private uploads bucket, where a test's files are.
type Store interface {
	GetUpTo(ctx context.Context, key string, max int64) (r2.Object, error)
	Put(ctx context.Context, key string, body []byte, contentType string) error
	Delete(ctx context.Context, key string) error
}

// Bank reads SAT MAKON's bucket: the figures of the old variants' questions.
type Bank interface {
	Get(ctx context.Context, key string) (r2.Object, error)
}

// Service is the library.
type Service struct {
	pool    *pgxpool.Pool
	store   Store
	bank    Bank
	typeset *typeset.Client
	reader  Reader // Claude, for imports; nil: no imports
	log     *slog.Logger
	now     func() time.Time
}

// NewService: store, bank and ts may be nil (no files, no bank figures, no
// PDFs); imports also need WithReader.
func NewService(pool *pgxpool.Pool, store Store, bank Bank, ts *typeset.Client, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{pool: pool, store: store, bank: bank, typeset: ts, log: log, now: time.Now}
}

// WithReader lets the library import PDFs with Claude.
func (s *Service) WithReader(r Reader) *Service {
	s.reader = r
	return s
}

func (s *Service) canBuild() bool { return s.store != nil && s.typeset != nil && s.typeset.URL != "" }

// CanImport says whether an upload would be read.
func (s *Service) CanImport() bool { return s.canBuild() && s.reader != nil }

// What the panel shows -----------------------------------------------------------

// Counts of a test's questions.
type Counts struct {
	Questions int `json:"questions"`
	Checked   int `json:"checked"` // an examiner looked
	Flagged   int `json:"flagged"` // with a flag, not yet checked
}

// UsedBy is the sitting a test is sat in.
type UsedBy struct {
	SessionID string `json:"session_id"`
	Exam      string `json:"exam"`
}

// Files of a test, and whether the PDFs are as the content is now.
type Files struct {
	Original      bool       `json:"original"`
	OriginalName  *string    `json:"original_name"`
	OriginalPages *int       `json:"original_pages"`
	Booklet       bool       `json:"booklet"`
	Key           bool       `json:"key"`
	Stale         bool       `json:"stale"` // the PDFs are older than the questions (they are remade shortly)
	BuiltAt       *time.Time `json:"built_at"`
	BuildError    *string    `json:"build_error"`
	Revision      int        `json:"revision"`
}

// Job is the background work on a test: an import or making the PDFs.
type Job struct {
	Kind       string     `json:"kind"` // import | build
	Step       string     `json:"step"`
	Done       int        `json:"done"`
	Total      int        `json:"total"`
	Open       bool       `json:"open"`
	Error      *string    `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// Summary is a test in the list.
type Summary struct {
	ID         string     `json:"id"`
	Code       string     `json:"code"`
	Title      string     `json:"title"`
	Subject    string     `json:"subject"`
	Level      string     `json:"level"`
	Kinds      []string   `json:"kinds"`
	Source     string     `json:"source"` // import | variant
	State      string     `json:"state"`  // importing | failed | review | ready
	UsedBy     *UsedBy    `json:"used_by"`
	Counts     Counts     `json:"counts"`
	Files      Files      `json:"files"`
	Job        *Job       `json:"job"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ApprovedBy *string    `json:"approved_by"`
	ApprovedAt *time.Time `json:"approved_at"`
}

// Detail is a test with its questions.
type Detail struct {
	Summary
	Modules   []Module   `json:"modules"`
	Note      string     `json:"note"`
	Questions []Question `json:"questions"`
}

func summaryOf(r examtestsdb.ListTestsRow, job *Job) Summary {
	out := Summary{ID: uuidString(r.ID), Code: r.Code, Title: r.Title, Subject: r.Subject, Level: r.Level, Kinds: r.Kinds,
		Source: r.Source, State: r.State, Counts: Counts{Questions: int(r.Questions), Checked: int(r.Checked), Flagged: int(r.Flagged)},
		Job: job, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt.Time.UTC(), ApprovedBy: textPtr(r.ApprovedBy), ApprovedAt: timePtr(r.ApprovedAt)}
	if out.Kinds == nil {
		out.Kinds = []string{}
	}
	if r.SessionID.Valid {
		out.UsedBy = &UsedBy{SessionID: uuidString(r.SessionID), Exam: r.SessionExam.String}
	}
	out.Files = Files{Original: r.OriginalFile.Valid, OriginalName: textPtr(r.OriginalName), Booklet: r.BookletFile.Valid, Key: r.KeyFile.Valid,
		Stale: !r.BuiltRevision.Valid || r.BuiltRevision.Int32 != r.Revision, BuiltAt: timePtr(r.BuiltAt), BuildError: textPtr(r.BuildError),
		Revision: int(r.Revision)}
	if r.OriginalPages.Valid {
		n := int(r.OriginalPages.Int32)
		out.Files.OriginalPages = &n
	}
	return out
}

func jobOf(j examtestsdb.ExamTestJob) *Job {
	return &Job{Kind: j.Kind, Step: j.Step, Done: int(j.Done), Total: int(j.Total), Open: !j.FinishedAt.Valid, Error: textPtr(j.Error),
		CreatedAt: j.CreatedAt.Time.UTC(), FinishedAt: timePtr(j.FinishedAt)}
}

// Tests lists the library, newest first.
func (s *Service) Tests(ctx context.Context) ([]Summary, error) {
	q := examtestsdb.New(s.pool)
	rows, err := q.ListTests(ctx)
	if err != nil {
		return nil, err
	}
	open, err := q.OpenJobs(ctx)
	if err != nil {
		return nil, err
	}
	jobs := map[string]*Job{}
	for _, j := range open {
		jobs[uuidString(j.TestID)] = jobOf(j)
	}
	out := make([]Summary, 0, len(rows))
	for _, r := range rows {
		job := jobs[uuidString(r.ID)]
		if job == nil && r.State == StateFailed {
			if j, err := q.LastJob(ctx, r.ID); err == nil {
				job = jobOf(j)
			}
		}
		out = append(out, summaryOf(r, job))
	}
	return out, nil
}

// Test is one test with its questions.
func (s *Service) Test(ctx context.Context, id string) (Detail, error) {
	u, ok := parseUUID(id)
	if !ok {
		return Detail{}, ErrNotFound
	}
	q := examtestsdb.New(s.pool)
	r, err := q.GetTest(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, ErrNotFound
	}
	if err != nil {
		return Detail{}, err
	}
	var job *Job
	if j, err := q.LastJob(ctx, u); err == nil && (!j.FinishedAt.Valid || j.Error.Valid) {
		job = jobOf(j)
	}
	out := Detail{Summary: summaryOf(examtestsdb.ListTestsRow(r), job), Note: r.Note}
	if err := json.Unmarshal(r.Modules, &out.Modules); err != nil || out.Modules == nil {
		out.Modules = []Module{}
	}
	if out.Questions, err = s.questions(ctx, q, u); err != nil {
		return Detail{}, err
	}
	return out, nil
}

func (s *Service) questions(ctx context.Context, q *examtestsdb.Queries, id pgtype.UUID) ([]Question, error) {
	rows, err := q.Questions(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]Question, 0, len(rows))
	for _, r := range rows {
		out = append(out, questionOf(r))
	}
	return out, nil
}

func questionOf(r examtestsdb.ExamTestQuestion) Question {
	q := Question{Number: int(r.Number), Module: int(r.Module), Type: r.Type, Passage: textPtr(r.Passage), Stem: r.Stem,
		Correct: textPtr(r.Correct), Accepted: r.Accepted, Explanation: r.Explanation, Domain: r.Domain, Skill: r.Skill,
		Difficulty: textPtr(r.Difficulty), SourceKey: textPtr(r.SourceKey), Flags: r.Flags, CheckedBy: textPtr(r.CheckedBy),
		CheckedAt: timePtr(r.CheckedAt)}
	if len(r.Choices) > 0 {
		_ = json.Unmarshal(r.Choices, &q.Choices)
	}
	_ = json.Unmarshal(r.Figures, &q.Figures)
	_ = json.Unmarshal(r.Solves, &q.Solves)
	if q.Figures == nil {
		q.Figures = []Figure{}
	}
	if q.Solves == nil {
		q.Solves = []Solve{}
	}
	if q.Flags == nil {
		q.Flags = []string{}
	}
	if r.Page.Valid {
		p := int(r.Page.Int32)
		q.Page = &p
	}
	return q
}

// Import ---------------------------------------------------------------------------

// ImportInput is what comes with an uploaded PDF.
type ImportInput struct {
	Subject string
	Title   string
	Level   string
	Kinds   []string
	Name    string // the file's name
}

// Import stores an uploaded PDF as a new test and queues Claude's reading of
// it (the worker runs it). The test is "importing" until it is read.
func (s *Service) Import(ctx context.Context, by string, in ImportInput, pdf []byte) (Detail, error) {
	if !s.CanImport() {
		return Detail{}, &StateError{CodeImportOff, "importing needs Claude, the bucket and the typesetter, and this server has not all of them"}
	}
	if subjectWords[in.Subject] == "" {
		return Detail{}, &InputError{"the subject is english or math"}
	}
	if len(pdf) > MaxOriginalBytes {
		return Detail{}, &InputError{fmt.Sprintf("the PDF is larger than %d MB", MaxOriginalBytes>>20)}
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return Detail{}, &InputError{"only a PDF can be imported"}
	}
	if err := checkKinds(in.Kinds); err != nil {
		return Detail{}, err
	}
	pages, err := s.typeset.Pages(ctx, pdf)
	if err != nil {
		var ce *typeset.CompileError
		if errors.As(err, &ce) {
			return Detail{}, &InputError{"this PDF can't be read: is it damaged or protected by a password?"}
		}
		return Detail{}, err
	}
	if pages > MaxOriginalPages {
		return Detail{}, &InputError{fmt.Sprintf("the PDF has %d pages: at most %d can be imported", pages, MaxOriginalPages)}
	}
	name := cleanName(in.Name)
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = strings.TrimSuffix(name, path.Ext(name))
	}
	if title == "" {
		title = "Imported test"
	}
	title = clip(title, 120)
	level := clip(strings.TrimSpace(in.Level), 40)
	var id pgtype.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examtestsdb.New(tx)
		n, err := q.NextNumber(ctx)
		if err != nil {
			return err
		}
		code := map[string]string{"math": "M", "english": "RW"}[in.Subject] + "-" + strconv.FormatInt(n, 10)
		if id, err = q.InsertTest(ctx, examtestsdb.InsertTestParams{Code: code, Title: title, Subject: in.Subject, Level: level,
			Kinds: kindsOf(in.Kinds), CreatedBy: by, OriginalName: pgtype.Text{String: name, Valid: name != ""}}); err != nil {
			return err
		}
		key := fileKey(id, "original.pdf")
		if err := s.store.Put(ctx, key, pdf, "application/pdf"); err != nil {
			return err
		}
		if err := q.SetOriginal(ctx, examtestsdb.SetOriginalParams{ID: id, OriginalFile: pgtype.Text{String: key, Valid: true},
			OriginalPages: pgtype.Int4{Int32: int32(pages), Valid: true}}); err != nil { //nolint:gosec // at most MaxOriginalPages
			return err
		}
		_, err = q.InsertJob(ctx, examtestsdb.InsertJobParams{TestID: id, Kind: "import", CreatedBy: by, Data: []byte("{}")})
		return err
	})
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, uuidString(id))
}

// Retry runs a failed import again from where it stopped.
func (s *Service) Retry(ctx context.Context, id string) (Detail, error) {
	if !s.CanImport() {
		return Detail{}, &StateError{CodeImportOff, "importing needs Claude, the bucket and the typesetter, and this server has not all of them"}
	}
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		if t.State != StateFailed {
			return &StateError{CodeState, "only a failed import can be tried again"}
		}
		j, err := q.LastJob(ctx, t.ID)
		if err != nil {
			return err
		}
		if j.Kind != "import" {
			return &StateError{CodeState, "only a failed import can be tried again"}
		}
		if err := q.ReopenJob(ctx, j.ID); err != nil {
			return err
		}
		return q.SetState(ctx, examtestsdb.SetStateParams{ID: t.ID, State: StateImporting})
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// Changes --------------------------------------------------------------------------

// change runs fn on the test, locked. A test a sitting has is never changed;
// one with a job running isn't either, unless busyOK.
func (s *Service) change(ctx context.Context, id string, fn func(*examtestsdb.Queries, examtestsdb.LockTestRow) error, busyOK bool) error {
	u, ok := parseUUID(id)
	if !ok {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examtestsdb.New(tx)
		t, err := q.LockTest(ctx, u)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if t.Used {
			return &StateError{CodeUsed, t.Code + " is sat in a sitting: it can't change any more."}
		}
		if !busyOK {
			if t.State == StateImporting {
				return &StateError{CodeBusy, "Claude is still reading " + t.Code + "."}
			}
			if j, err := q.OpenJob(ctx, u); err == nil && j.Kind == "import" {
				return &StateError{CodeBusy, "Claude is still reading " + t.Code + "."}
			}
		}
		return fn(q, t)
	})
}

// MetaInput is a test's details.
type MetaInput struct {
	Code    string   `json:"code"`
	Title   string   `json:"title"`
	Subject string   `json:"subject"`
	Level   string   `json:"level"`
	Kinds   []string `json:"kinds"`
	Modules []Module `json:"modules"`
	Note    string   `json:"note"`
}

var codePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,23}$`)

// SaveMeta changes a test's details. A ready test stays approved: its PDFs
// are remade.
func (s *Service) SaveMeta(ctx context.Context, id string, in MetaInput) (Detail, error) {
	in.Code, in.Title, in.Level = strings.TrimSpace(in.Code), strings.TrimSpace(in.Title), strings.TrimSpace(in.Level)
	switch {
	case !codePattern.MatchString(in.Code):
		return Detail{}, &InputError{"the code is up to 24 letters, digits, - or _"}
	case in.Title == "" || len([]rune(in.Title)) > 120:
		return Detail{}, &InputError{"the title is 1 to 120 characters"}
	case subjectWords[in.Subject] == "":
		return Detail{}, &InputError{"the subject is english or math"}
	case len([]rune(in.Level)) > 40:
		return Detail{}, &InputError{"the level is up to 40 characters"}
	case len([]rune(in.Note)) > 2000:
		return Detail{}, &InputError{"the note is up to 2000 characters"}
	case len(in.Modules) > 9:
		return Detail{}, &InputError{"a test has at most 9 modules"}
	}
	if err := checkKinds(in.Kinds); err != nil {
		return Detail{}, err
	}
	for i := range in.Modules {
		m := &in.Modules[i]
		m.Title, m.Directions = strings.TrimSpace(m.Title), strings.TrimSpace(m.Directions)
		if len([]rune(m.Title)) > 80 || len([]rune(m.Directions)) > 4000 || m.Minutes < 0 || m.Minutes > 300 {
			return Detail{}, &InputError{fmt.Sprintf("module %d: a title up to 80 characters, directions up to 4000, 0 to 300 minutes", i+1)}
		}
	}
	modules, _ := json.Marshal(in.Modules)
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		taken, err := q.CodeTaken(ctx, examtestsdb.CodeTakenParams{Code: in.Code, ID: t.ID})
		if err != nil {
			return err
		}
		if taken {
			return &InputError{"another test has the code " + in.Code}
		}
		qs, err := q.Questions(ctx, t.ID)
		if err != nil {
			return err
		}
		for _, x := range qs {
			if len(in.Modules) > 0 && int(x.Module) > len(in.Modules) {
				return &InputError{fmt.Sprintf("question %d is in module %d: keep that module or move the question first", x.Number, x.Module)}
			}
		}
		if len(qs) > 0 && in.Subject != t.Subject {
			return &InputError{"a test with questions keeps its subject"}
		}
		if err := q.UpdateMeta(ctx, examtestsdb.UpdateMetaParams{ID: t.ID, Code: in.Code, Title: in.Title, Subject: in.Subject,
			Level: in.Level, Kinds: kindsOf(in.Kinds), Modules: modules, Note: in.Note}); err != nil {
			return err
		}
		return q.Touch(ctx, t.ID)
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// FigureInput is how an examiner keeps a question's figure: its words for
// the blind, and the redrawn one or the cut from the original.
type FigureInput struct {
	Name string `json:"name"`
	Alt  string `json:"alt"`
	Use  string `json:"use"` // redrawn | cut | "" (as it is)
}

// QuestionInput is a question as an examiner writes it.
type QuestionInput struct {
	Module      int               `json:"module"`
	Type        string            `json:"type"`
	Passage     *string           `json:"passage"`
	Stem        string            `json:"stem"`
	Choices     map[string]string `json:"choices"`
	Correct     *string           `json:"correct"`
	Accepted    []string          `json:"accepted"`
	Explanation string            `json:"explanation"`
	Domain      string            `json:"domain"`
	Skill       string            `json:"skill"`
	Difficulty  *string           `json:"difficulty"`
	Figures     []FigureInput     `json:"figures"`
}

var choiceLetters = []string{"A", "B", "C", "D"}

func (in *QuestionInput) check(modules int) error {
	if modules == 0 {
		modules = 9
	}
	in.Stem = strings.TrimSpace(in.Stem)
	switch {
	case in.Module < 1 || in.Module > modules:
		return &InputError{fmt.Sprintf("the module is 1 to %d", modules)}
	case in.Stem == "" || len(in.Stem) > 20000:
		return &InputError{"the question is 1 to 20000 characters"}
	case in.Passage != nil && len(*in.Passage) > 20000:
		return &InputError{"the passage is up to 20000 characters"}
	case len(in.Explanation) > 20000:
		return &InputError{"the explanation is up to 20000 characters"}
	case len(in.Domain) > 120 || len(in.Skill) > 120:
		return &InputError{"the domain and skill are up to 120 characters"}
	case in.Difficulty != nil && !slices.Contains([]string{"easy", "medium", "hard"}, *in.Difficulty):
		return &InputError{"the difficulty is easy, medium or hard"}
	}
	if in.Passage != nil && strings.TrimSpace(*in.Passage) == "" {
		in.Passage = nil
	}
	switch in.Type {
	case "mcq":
		in.Accepted = nil
		for k, v := range in.Choices {
			if !slices.Contains(choiceLetters, k) || strings.TrimSpace(v) == "" || len(v) > 4000 {
				return &InputError{"choices are A to D, each 1 to 4000 characters"}
			}
		}
		if len(in.Choices) < 2 {
			return &InputError{"a question with choices has at least two"}
		}
		if in.Correct != nil {
			c := strings.ToUpper(strings.TrimSpace(*in.Correct))
			if _, ok := in.Choices[c]; !ok {
				return &InputError{"the answer is one of the choices"}
			}
			in.Correct = &c
		}
	case "grid_in":
		in.Choices, in.Correct = nil, nil
		var acc []string
		for _, a := range in.Accepted {
			a = strings.TrimSpace(a)
			if a == "" {
				continue
			}
			if len(a) > 12 {
				return &InputError{"a written answer is up to 12 characters"}
			}
			acc = append(acc, a)
		}
		if len(acc) > 10 {
			return &InputError{"at most 10 accepted answers"}
		}
		in.Accepted = acc
	default:
		return &InputError{"the type is mcq or grid_in"}
	}
	return nil
}

// answered says whether the question has its answer.
func answered(q Question) bool {
	if q.Type == "mcq" {
		return q.Correct != nil && q.Choices[*q.Correct] != ""
	}
	return len(q.Accepted) > 0
}

func moduleCount(raw []byte) int {
	var ms []Module
	_ = json.Unmarshal(raw, &ms)
	return len(ms)
}

// keepFigures applies an examiner's choices to a question's figures.
func keepFigures(have []Figure, in []FigureInput) []Figure {
	byName := map[string]FigureInput{}
	for _, f := range in {
		byName[f.Name] = f
	}
	out := make([]Figure, 0, len(have))
	for _, f := range have {
		if c, ok := byName[f.Name]; ok {
			f.Alt = clip(strings.TrimSpace(c.Alt), 500)
			switch {
			case c.Use == "redrawn" && f.Redrawn != "":
				f.Key, f.Kind = f.Redrawn, "svg"
			case c.Use == "cut" && f.Cut != "":
				f.Key, f.Kind = f.Cut, "png"
			}
		}
		out = append(out, f)
	}
	return out
}

func questionParams(id pgtype.UUID, n int, in QuestionInput, figures []Figure) examtestsdb.InsertQuestionParams {
	var choices []byte
	if in.Choices != nil {
		choices, _ = json.Marshal(in.Choices)
	}
	figs, _ := json.Marshal(figures)
	if in.Type == "grid_in" && in.Accepted == nil {
		in.Accepted = []string{} // not answered yet
	}
	return examtestsdb.InsertQuestionParams{TestID: id, Number: int16(n), Module: int16(in.Module), Type: in.Type, //nolint:gosec // checked
		Passage: textArg(in.Passage), Stem: in.Stem, Choices: choices, Figures: figs, Correct: textArg(in.Correct), Accepted: in.Accepted,
		Explanation: in.Explanation, Domain: in.Domain, Skill: in.Skill, Difficulty: textArg(in.Difficulty), Solves: []byte("[]"), Flags: []string{}}
}

// editsContent marks the content changed: the PDFs are remade, and a ready
// test goes back to review (its questions are no longer what was approved).
func editsContent(ctx context.Context, q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
	if t.State == StateReady {
		if err := q.SetState(ctx, examtestsdb.SetStateParams{ID: t.ID, State: StateReview}); err != nil {
			return err
		}
	}
	return q.Touch(ctx, t.ID)
}

// SaveQuestion changes a question; the examiner has checked it.
func (s *Service) SaveQuestion(ctx context.Context, by, id string, number int, in QuestionInput) (Detail, error) {
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		if err := in.check(moduleCount(t.Modules)); err != nil {
			return err
		}
		row, err := q.Question(ctx, examtestsdb.QuestionParams{TestID: t.ID, Number: int16(number)}) //nolint:gosec // small
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		p := questionParams(t.ID, number, in, keepFigures(questionOf(row).Figures, in.Figures))
		if err := q.UpdateQuestion(ctx, examtestsdb.UpdateQuestionParams{TestID: t.ID, Number: p.Number, Module: p.Module, Type: p.Type,
			Passage: p.Passage, Stem: p.Stem, Choices: p.Choices, Figures: p.Figures, Correct: p.Correct, Accepted: p.Accepted,
			Explanation: p.Explanation, Domain: p.Domain, Skill: p.Skill, Difficulty: p.Difficulty,
			CheckedBy: pgtype.Text{String: by, Valid: true}}); err != nil {
			return err
		}
		return editsContent(ctx, q, t)
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// AddQuestion puts a new question at number (the ones from there move up);
// 0 or past the end adds it last.
func (s *Service) AddQuestion(ctx context.Context, by, id string, number int, in QuestionInput) (Detail, error) {
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		if err := in.check(moduleCount(t.Modules)); err != nil {
			return err
		}
		qs, err := q.Questions(ctx, t.ID)
		if err != nil {
			return err
		}
		if len(qs) >= 300 {
			return &InputError{"a test has at most 300 questions"}
		}
		if number < 1 || number > len(qs) {
			number = len(qs) + 1
		} else {
			if err := q.ShiftQuestions(ctx, examtestsdb.ShiftQuestionsParams{TestID: t.ID, First: int16(number)}); err != nil { //nolint:gosec // small
				return err
			}
			if err := q.UnshiftQuestions(ctx, examtestsdb.UnshiftQuestionsParams{TestID: t.ID, By: 1}); err != nil {
				return err
			}
		}
		if err := q.InsertQuestion(ctx, questionParams(t.ID, number, in, []Figure{})); err != nil {
			return err
		}
		if err := q.SetChecked(ctx, examtestsdb.SetCheckedParams{TestID: t.ID, Number: int16(number), CheckedBy: pgtype.Text{String: by, Valid: true}}); err != nil { //nolint:gosec // small
			return err
		}
		return editsContent(ctx, q, t)
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// DeleteQuestion takes a question out; the later ones move down.
func (s *Service) DeleteQuestion(ctx context.Context, id string, number int) (Detail, error) {
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		n := int16(number) //nolint:gosec // small
		if _, err := q.Question(ctx, examtestsdb.QuestionParams{TestID: t.ID, Number: n}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if err := q.DeleteQuestion(ctx, examtestsdb.DeleteQuestionParams{TestID: t.ID, Number: n}); err != nil {
			return err
		}
		if err := q.ShiftQuestions(ctx, examtestsdb.ShiftQuestionsParams{TestID: t.ID, First: n + 1}); err != nil {
			return err
		}
		if err := q.UnshiftQuestions(ctx, examtestsdb.UnshiftQuestionsParams{TestID: t.ID, By: -1}); err != nil {
			return err
		}
		return editsContent(ctx, q, t)
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// Check marks a question looked at by the examiner (or not, unchecked).
func (s *Service) Check(ctx context.Context, by, id string, number int, checked bool) (Detail, error) {
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		n := int16(number) //nolint:gosec // small
		if _, err := q.Question(ctx, examtestsdb.QuestionParams{TestID: t.ID, Number: n}); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		who := pgtype.Text{String: by, Valid: checked}
		return q.SetChecked(ctx, examtestsdb.SetCheckedParams{TestID: t.ID, Number: n, CheckedBy: who})
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// figureKinds are the pictures an examiner can put in place of a figure.
var figureKinds = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/svg+xml": "svg"}

// ReplaceFigure puts an examiner's picture in place of a question's figure.
func (s *Service) ReplaceFigure(ctx context.Context, by, id string, number int, name, contentType string, body []byte) (Detail, error) {
	if s.store == nil {
		return Detail{}, &StateError{CodeImportOff, "this server has no bucket for the library's files"}
	}
	kind := figureKinds[contentType]
	switch {
	case kind == "":
		return Detail{}, &InputError{"a figure is a PNG, a JPEG or an SVG"}
	case len(body) == 0 || len(body) > MaxFigureBytes:
		return Detail{}, &InputError{fmt.Sprintf("a figure is up to %d MB", MaxFigureBytes>>20)}
	}
	if kind == "svg" {
		clean, err := SanitizeSVG(body)
		if err != nil {
			return Detail{}, &InputError{"this SVG can't be read"}
		}
		body = clean
	}
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		n := int16(number) //nolint:gosec // small
		row, err := q.Question(ctx, examtestsdb.QuestionParams{TestID: t.ID, Number: n})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		figs := questionOf(row).Figures
		i := slices.IndexFunc(figs, func(f Figure) bool { return f.Name == name })
		if i < 0 {
			return ErrNotFound
		}
		key := fileKey(t.ID, fmt.Sprintf("fig/q%d-%s-%d.%s", number, safeName(name), s.now().UnixMilli(), kind))
		if err := s.store.Put(ctx, key, body, contentType); err != nil {
			return err
		}
		figs[i].Key, figs[i].Kind, figs[i].Bank = key, kind, false
		raw, _ := json.Marshal(figs)
		if err := q.SetFigures(ctx, examtestsdb.SetFiguresParams{TestID: t.ID, Number: n, Figures: raw}); err != nil {
			return err
		}
		if err := q.SetChecked(ctx, examtestsdb.SetCheckedParams{TestID: t.ID, Number: n, CheckedBy: pgtype.Text{String: by, Valid: true}}); err != nil {
			return err
		}
		return editsContent(ctx, q, t)
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// Build queues making the PDFs now.
func (s *Service) Build(ctx context.Context, by, id string) (Detail, error) {
	if !s.canBuild() {
		return Detail{}, &StateError{CodeImportOff, "making the PDFs needs the bucket and the typesetter, and this server has not both"}
	}
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		if t.State != StateReview && t.State != StateReady {
			return &StateError{CodeState, "the PDFs are made once the test is read"}
		}
		if _, err := q.OpenJob(ctx, t.ID); err == nil {
			return nil // already on its way
		}
		_, err := q.InsertJob(ctx, examtestsdb.InsertJobParams{TestID: t.ID, Kind: "build", CreatedBy: by, Data: []byte("{}")})
		return err
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// Approve makes a test ready for sittings: every question answered, every
// flagged one checked, its PDFs made from the questions as they are.
func (s *Service) Approve(ctx context.Context, by, id string) (Detail, error) {
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		if t.State != StateReview {
			return &StateError{CodeState, t.Code + " isn't waiting for approval"}
		}
		if _, err := q.OpenJob(ctx, t.ID); err == nil {
			return &StateError{CodeBusy, "its PDFs are being made: approve it in a moment"}
		}
		qs, err := s.questions(ctx, q, t.ID)
		if err != nil {
			return err
		}
		if len(qs) == 0 {
			return &StateError{CodeIncomplete, t.Code + " has no questions."}
		}
		for _, x := range qs {
			if !answered(x) {
				return &StateError{CodeIncomplete, fmt.Sprintf("Question %d has no answer.", x.Number)}
			}
			if len(x.Flags) > 0 && x.CheckedAt == nil {
				return &StateError{CodeIncomplete, fmt.Sprintf("Question %d is flagged and not checked yet.", x.Number)}
			}
		}
		switch {
		case t.BuildError.Valid && t.TriedRevision.Valid && t.TriedRevision.Int32 == t.Revision:
			return &StateError{CodeIncomplete, "The PDFs couldn't be made: fix what the error says first."}
		case !t.BookletFile.Valid || !t.BuiltRevision.Valid || t.BuiltRevision.Int32 != t.Revision:
			return &StateError{CodeIncomplete, "The PDFs are older than the questions: make them again first."}
		}
		return q.SetState(ctx, examtestsdb.SetStateParams{ID: t.ID, State: StateReady, ApprovedBy: pgtype.Text{String: by, Valid: true}})
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// Reopen takes the approval back: the test is in review again.
func (s *Service) Reopen(ctx context.Context, id string) (Detail, error) {
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		if t.State != StateReady {
			return &StateError{CodeState, t.Code + " isn't approved"}
		}
		return q.SetState(ctx, examtestsdb.SetStateParams{ID: t.ID, State: StateReview})
	}, false)
	if err != nil {
		return Detail{}, err
	}
	return s.Test(ctx, id)
}

// Delete removes a test no sitting has, with its files.
func (s *Service) Delete(ctx context.Context, id string) error {
	var keys []string
	err := s.change(ctx, id, func(q *examtestsdb.Queries, t examtestsdb.LockTestRow) error {
		for _, k := range []pgtype.Text{t.OriginalFile, t.BookletFile, t.KeyFile} {
			if k.Valid {
				keys = append(keys, k.String)
			}
		}
		qs, err := s.questions(ctx, q, t.ID)
		if err != nil {
			return err
		}
		for _, x := range qs {
			for _, f := range x.Figures {
				for _, k := range []string{f.Key, f.Cut, f.Redrawn} {
					if k != "" && !f.Bank && strings.HasPrefix(k, fileKey(t.ID, "")) {
						keys = append(keys, k)
					}
				}
			}
		}
		return q.DeleteTest(ctx, t.ID)
	}, true)
	if err != nil {
		return err
	}
	if s.store != nil {
		slices.Sort(keys)
		for _, k := range slices.Compact(keys) {
			if err := s.store.Delete(ctx, k); err != nil {
				s.log.WarnContext(ctx, "exam test file left in the bucket", "key", k, "error", err)
			}
		}
	}
	return nil
}

// Files -----------------------------------------------------------------------------

// File is a PDF or a figure to serve.
type File struct {
	Body        []byte
	ContentType string
	Name        string // for Content-Disposition
	ETag        string
}

// PDF is one of a test's PDFs: original, booklet or key.
func (s *Service) PDF(ctx context.Context, id, kind string) (File, error) {
	u, ok := parseUUID(id)
	if !ok || s.store == nil {
		return File{}, ErrNotFound
	}
	q := examtestsdb.New(s.pool)
	t, err := q.GetTest(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, err
	}
	var key pgtype.Text
	name := t.Code + " "
	switch kind {
	case "original":
		key, name = t.OriginalFile, name+"original"
	case "booklet":
		key, name = t.BookletFile, name+"booklet"
	case "key":
		key, name = t.KeyFile, name+"key"
	default:
		return File{}, ErrNotFound
	}
	if !key.Valid {
		return File{}, ErrNotFound
	}
	obj, err := s.store.GetUpTo(ctx, key.String, MaxOriginalBytes)
	if errors.Is(err, r2.ErrNotFound) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, err
	}
	etag := fmt.Sprintf(`"%s-%s"`, kind, key.String)
	if kind != "original" {
		etag = fmt.Sprintf(`"%s-%d"`, kind, t.BuiltRevision.Int32)
	}
	return File{Body: obj.Body, ContentType: "application/pdf", Name: name + ".pdf", ETag: etag}, nil
}

// FigureFile is a question's figure: as shown (""), its cut from the
// original or Claude's redraw.
func (s *Service) FigureFile(ctx context.Context, id string, number int, name, which string) (File, error) {
	u, ok := parseUUID(id)
	if !ok {
		return File{}, ErrNotFound
	}
	row, err := examtestsdb.New(s.pool).Question(ctx, examtestsdb.QuestionParams{TestID: u, Number: int16(number)}) //nolint:gosec // small
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, err
	}
	for _, f := range questionOf(row).Figures {
		if f.Name != name {
			continue
		}
		key, kind := f.Key, f.Kind
		switch which {
		case "cut":
			key, kind = f.Cut, "png"
		case "redrawn":
			key, kind = f.Redrawn, "svg"
		}
		if key == "" {
			return File{}, ErrNotFound
		}
		body, ctype, err := s.figureBytes(ctx, f.Bank && which == "", key)
		if err != nil {
			return File{}, err
		}
		if ctype == "" {
			ctype = contentTypes[kind]
		}
		return File{Body: body, ContentType: ctype, Name: path.Base(key), ETag: `"` + key + `"`}, nil
	}
	return File{}, ErrNotFound
}

var contentTypes = map[string]string{"svg": "image/svg+xml", "png": "image/png", "jpg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}

func (s *Service) figureBytes(ctx context.Context, bank bool, key string) ([]byte, string, error) {
	var obj r2.Object
	var err error
	switch {
	case bank && s.bank != nil:
		obj, err = s.bank.Get(ctx, key)
	case !bank && s.store != nil:
		obj, err = s.store.GetUpTo(ctx, key, MaxFigureBytes*2)
	default:
		return nil, "", ErrNotFound
	}
	if errors.Is(err, r2.ErrNotFound) {
		return nil, "", ErrNotFound
	}
	return obj.Body, obj.ContentType, err
}

// Helpers ---------------------------------------------------------------------------

var subjectWords = map[string]string{"english": "Reading and Writing", "math": "Math"}

func checkKinds(kinds []string) error {
	for _, k := range kinds {
		if !slices.Contains([]string{"monthly", "midterm", "final"}, k) {
			return &InputError{"the kinds are monthly, midterm and final"}
		}
	}
	return nil
}

func kindsOf(kinds []string) []string {
	out := []string{}
	for _, k := range []string{"monthly", "midterm", "final"} {
		if slices.Contains(kinds, k) {
			out = append(out, k)
		}
	}
	return out
}

func fileKey(id pgtype.UUID, name string) string { return "exam-tests/" + uuidString(id) + "/" + name }

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

func safeName(s string) string {
	s = unsafeName.ReplaceAllString(s, "-")
	if len(s) > 40 {
		s = s[:40]
	}
	return strings.Trim(s, "-")
}

func cleanName(s string) string {
	s = path.Base(strings.ReplaceAll(strings.TrimSpace(s), "\\", "/"))
	if s == "." || s == "/" {
		return ""
	}
	return clip(strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s), 120)
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func uuidString(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil || !u.Valid {
		return pgtype.UUID{}, false
	}
	return u, true
}

func textPtr(t pgtype.Text) *string {
	if !t.Valid {
		return nil
	}
	return &t.String
}

func textArg(s *string) pgtype.Text {
	if s == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: *s, Valid: true}
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}
