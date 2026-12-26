package examtests

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests/examtestsdb"
)

// The exam library's import: the Importer's steps into the library's tables,
// then the PDFs.

// importer reads PDFs for the library.
func (s *Service) importer() *Importer {
	return &Importer{Store: s.store, Tools: s.typeset, Reader: s.reader, Log: s.log}
}

func (s *Service) runImport(ctx context.Context, job examtestsdb.ExamTestJob) error {
	q := examtestsdb.New(s.pool)
	t, err := q.GetTest(ctx, job.TestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // deleted while it was read
	}
	if err != nil {
		return err
	}
	b := &testBook{s: s, q: q, t: t, job: job.ID, data: job.Data}
	if err := s.importer().Run(ctx, b, job.Data); err != nil {
		return err
	}
	// The PDFs; then an examiner reviews it.
	save := func(step string, done int) error {
		return b.Save(ctx, Progress{Step: step, Done: done, Total: 1, Data: b.data})
	}
	if err := save("build", 0); err != nil {
		return err
	}
	if err := q.Touch(ctx, t.ID); err != nil {
		return err
	}
	if err := s.build(ctx, job); err != nil {
		return err
	}
	if err := save("done", 1); err != nil {
		return err
	}
	return q.SetState(ctx, examtestsdb.SetStateParams{ID: t.ID, State: StateReview})
}

// testBook is a library test as an import's Book.
type testBook struct {
	s    *Service
	q    *examtestsdb.Queries
	t    examtestsdb.GetTestRow
	job  int64
	data []byte // the last saved
}

func (b *testBook) Subject() string { return b.t.Subject }
func (b *testBook) Pages() int      { return int(b.t.OriginalPages.Int32) }

func (b *testBook) Original(ctx context.Context) ([]byte, error) {
	if !b.t.OriginalFile.Valid {
		return nil, &ImportError{Code: ImportNoFile, Message: "the original PDF is missing"}
	}
	obj, err := b.s.store.GetUpTo(ctx, b.t.OriginalFile.String, MaxOriginalBytes)
	return obj.Body, err
}

func (b *testBook) Put(ctx context.Context, name string, body []byte, contentType string) (string, error) {
	key := fileKey(b.t.ID, name)
	return key, b.s.store.Put(ctx, key, body, contentType)
}

func saveJob(job int64, p Progress) examtestsdb.SaveJobParams {
	return examtestsdb.SaveJobParams{ID: job, Step: p.Step, Done: int32(p.Done), Total: int32(p.Total), Data: p.Data, //nolint:gosec // small
		TokensIn: p.Usage.In, TokensOut: p.Usage.Out}
}

func (b *testBook) Save(ctx context.Context, p Progress) error {
	b.data = p.Data
	return b.q.SaveJob(ctx, saveJob(b.job, p))
}

func (b *testBook) SetModules(ctx context.Context, modules []Module) error {
	raw, _ := json.Marshal(modules)
	return b.q.SetModules(ctx, examtestsdb.SetModulesParams{ID: b.t.ID, Modules: raw})
}

func (b *testBook) AddModule(ctx context.Context, before int, numbered func(first int) []Question, p Progress) error {
	b.data = p.Data
	return pgx.BeginFunc(ctx, b.s.pool, func(tx pgx.Tx) error {
		q := examtestsdb.New(tx)
		existing, err := q.Questions(ctx, b.t.ID)
		if err != nil {
			return err
		}
		next := 1
		for _, x := range existing {
			if int(x.Module) <= before {
				next = int(x.Number) + 1
			} else if err := q.DeleteQuestion(ctx, examtestsdb.DeleteQuestionParams{TestID: b.t.ID, Number: x.Number}); err != nil {
				return err // a half-read module from before a restart
			}
		}
		for _, x := range numbered(next) {
			if err := q.InsertQuestion(ctx, questionRow(b.t.ID, x)); err != nil {
				return err
			}
		}
		return q.SaveJob(ctx, saveJob(b.job, p))
	})
}

// questionRow is a question that was read as a row.
func questionRow(id pgtype.UUID, x Question) examtestsdb.InsertQuestionParams {
	p := questionParams(id, x.Number, QuestionInput{Module: x.Module, Type: x.Type, Passage: x.Passage, Stem: x.Stem, Choices: x.Choices,
		Accepted: x.Accepted, Explanation: x.Explanation}, x.Figures)
	p.Flags = x.Flags
	if x.Page != nil {
		p.Page = pgtype.Int4{Int32: int32(*x.Page), Valid: true} //nolint:gosec // small
	}
	return p
}

func (b *testBook) Questions(ctx context.Context) ([]Question, error) {
	return b.s.questions(ctx, b.q, b.t.ID)
}

func (b *testBook) Question(ctx context.Context, number int) (Question, error) {
	row, err := b.q.Question(ctx, examtestsdb.QuestionParams{TestID: b.t.ID, Number: int16(number)}) //nolint:gosec // small
	if err != nil {
		return Question{}, err
	}
	return questionOf(row), nil
}

func (b *testBook) SetSourceKey(ctx context.Context, number int, answer string) error {
	return b.q.SetSourceKey(ctx, examtestsdb.SetSourceKeyParams{TestID: b.t.ID, Number: int16(number), SourceKey: textArg(&answer)}) //nolint:gosec // small
}

func (b *testBook) SetFigures(ctx context.Context, x Question) error {
	raw, _ := json.Marshal(x.Figures)
	return b.q.SetFiguresAndFlags(ctx, examtestsdb.SetFiguresAndFlagsParams{TestID: b.t.ID, Number: int16(x.Number), Figures: raw, Flags: x.Flags}) //nolint:gosec // small
}

func (b *testBook) AddSolve(ctx context.Context, number int, sv Solve) error {
	raw, _ := json.Marshal(sv)
	return b.q.AddSolve(ctx, examtestsdb.AddSolveParams{TestID: b.t.ID, Number: int16(number), Solve: raw}) //nolint:gosec // small
}

func (b *testBook) SetOutcome(ctx context.Context, number int, o Outcome) error {
	p := outcomeRow(o)
	p.TestID, p.Number = b.t.ID, int16(number) //nolint:gosec // small
	return b.q.SetOutcome(ctx, p)
}

func outcomeRow(o Outcome) examtestsdb.SetOutcomeParams {
	return examtestsdb.SetOutcomeParams{Flags: o.Flags, Explanation: o.Explanation, Domain: o.Domain, Skill: o.Skill,
		Correct: textArg(o.Correct), Accepted: o.Accepted, Difficulty: textArg(o.Difficulty)}
}

// The light pictures are homework's (QuestionCuts); a test with a few
// questions fewer than the PDF seems to have shows it by its count.
func (b *testBook) SetPage(context.Context, int, string) error                       { return nil }
func (b *testBook) Short(context.Context, int, int, []string, []string, []int) error { return nil }
