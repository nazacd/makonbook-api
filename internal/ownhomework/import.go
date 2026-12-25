package ownhomework

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/pdfpages"
	"github.com/nazacd/makonbook-api/internal/push"
)

// The worker's part: it reads the uploaded PDFs, each on its own, with the
// exam library's import (examtests.Importer), into the sets' own tables, and
// tells the teacher when a set can be checked, or why it couldn't be read.

const (
	maxAttempts = 4                // claims of one reading before it fails
	beatEvery   = 30 * time.Second // a reading silent for 3 minutes is taken again
	readWhole   = 60               // percent of a part's questions that must be read whole
)

// Options of a homework's import: figures as they were cut (a redraw costs
// three more requests and adds nothing on a phone), each question cut out of
// its page, answers as long as an expression.
var importOptions = examtests.Options{CutsOnly: true, QuestionCuts: true, MaxQuestions: maxQuestions, ReadWhole: readWhole, MaxAnswer: maxTyped, ReadOnce: true}

// ImportLoop reads what is uploaded until ctx ends.
func (s *Service) ImportLoop(ctx context.Context) {
	for ctx.Err() == nil {
		ran, err := s.RunNext(ctx)
		if err != nil && ctx.Err() == nil {
			s.log.Error("teachers' homework: reading", "err", err)
		}
		if ran {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

// RunNext reads the next PDF; false when there was none.
func (s *Service) RunNext(ctx context.Context) (bool, error) {
	if s.reader == nil || s.store == nil || s.tools == nil {
		return false, nil
	}
	q := s.q()
	job, err := q.ClaimImport(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	r, err := q.GetSet(ctx, job.SetID)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, q.FinishImport(ctx, ownhomeworkdb.FinishImportParams{ID: job.ID}) // deleted meanwhile
	}
	if err != nil {
		return true, err
	}
	if job.Attempts > maxAttempts {
		return true, s.failed(ctx, job.ID, r, errors.New("stopped several times"))
	}
	jctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		t := time.NewTicker(beatEvery)
		defer t.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-t.C:
				_ = q.BeatImport(jctx, job.ID)
			}
		}
	}()
	err = s.readSet(jctx, q, job, r)
	s.noteCost(ctx, job.ID, r.ID)
	if ctx.Err() != nil {
		return true, nil // shutting down: taken again after the restart
	}
	if err != nil {
		return true, s.failed(ctx, job.ID, r, err)
	}
	return true, s.finished(ctx, job.ID, r)
}

// noteCost logs what a reading cost, step by step.
func (s *Service) noteCost(ctx context.Context, job int64, set pgtype.UUID) {
	rows, err := s.q().ImportCost(ctx, job)
	if err != nil || len(rows) == 0 {
		return
	}
	args := []any{"set", uuidText(set)}
	var all int64
	for _, r := range rows {
		args = append(args, r.Step, dollars(r.CostMicro))
		all += r.CostMicro
	}
	s.log.Info("teachers' homework: what a reading cost, in dollars", append(args, "together", dollars(all))...)
}

// readSet runs the import's steps.
func (s *Service) readSet(ctx context.Context, q *ownhomeworkdb.Queries, job ownhomeworkdb.HomeworkImport, r ownhomeworkdb.HomeworkSet) error {
	b := &setBook{s: s, q: q, r: r, job: job.ID}
	if job.Step == "queued" || job.Step == "count" {
		// The pages, counted by what will draw them (the upload's look is a
		// quick one, and may not have told).
		body, err := b.Original(ctx)
		if err != nil {
			return err
		}
		if err := b.Save(ctx, examtests.Progress{Step: "count", Total: 1, Data: job.Data}); err != nil {
			return err
		}
		pages, err := s.tools.Pages(ctx, body)
		if err != nil {
			return err
		}
		set, err := q.Settings(ctx)
		if err != nil {
			return err
		}
		if pages > int(set.MaxPages) {
			return &failure{"too_many_pages"}
		}
		n := pgtype.Int4{Int32: int32(pages), Valid: true} //nolint:gosec // checked
		if err := q.SetPages(ctx, ownhomeworkdb.SetPagesParams{ID: r.ID, Pages: n}); err != nil {
			return err
		}
		if err := q.ImportPages(ctx, ownhomeworkdb.ImportPagesParams{ID: job.ID, Pages: n.Int32}); err != nil {
			return err
		}
		b.r.Pages = n
	}
	reader := &allowed{Reader: s.reader, many: s.many, s: s, teacher: r.TeacherID, job: job.ID}
	imp := &examtests.Importer{Store: s.store, Tools: s.tools, Reader: reader, Many: reader, Log: s.log, Options: importOptions,
		Same: func(a, b string) bool {
			same, err := s.same(ctx, a, b)
			return err == nil && same
		}}
	return imp.Run(ctx, b, job.Data)
}

// failure is a problem by its code.
type failure struct{ code string }

func (e *failure) Error() string { return e.code }

// problemOf is what the teacher is told of what went wrong.
func problemOf(err error) string {
	var known *failure
	var imp *examtests.ImportError
	switch {
	case errors.As(err, &known):
		return known.code
	case errors.Is(err, permissions.ErrAIRefused):
		return permissions.CodeAINotAllowed
	case errors.Is(err, pdfpages.ErrBadPDF):
		return "unreadable"
	case errors.As(err, &imp):
		switch imp.Code {
		case examtests.ImportNoTest:
			return "no_questions"
		case examtests.ImportTooMany:
			return "too_many_questions"
		case examtests.ImportUnread:
			return "unclear"
		case examtests.ImportNoFile:
			return "unreadable"
		}
	}
	return "stopped"
}

// failed ends a reading with what went wrong.
func (s *Service) failed(ctx context.Context, job int64, r ownhomeworkdb.HomeworkSet, cause error) error {
	code := problemOf(cause)
	// The reader's own words can quote the page: the log says only which
	// problem it was, unless it is one of ours.
	msg := code
	if code == "stopped" {
		msg = clip(cause.Error(), 300)
	}
	s.log.Warn("teachers' homework: a PDF wasn't read", "set", uuidText(r.ID), "problem", code, "err", msg)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		now, err := q.LockSetByID(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return q.FinishImport(ctx, ownhomeworkdb.FinishImportParams{ID: job})
		}
		if err != nil {
			return err
		}
		if err := q.FinishImport(ctx, ownhomeworkdb.FinishImportParams{ID: job, Error: text(msg)}); err != nil {
			return err
		}
		if err := q.SetState(ctx, ownhomeworkdb.SetStateParams{ID: r.ID, State: dbFailed, Problem: text(code)}); err != nil {
			return err
		}
		return s.tell(ctx, tx, now, job, "Couldn't read "+now.Title, problems[code].Message+" "+problems[code].WhatToDo)
	})
}

// finished opens a set for checking and tells the teacher.
func (s *Service) finished(ctx context.Context, job int64, r ownhomeworkdb.HomeworkSet) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		now, err := q.LockSetByID(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return q.FinishImport(ctx, ownhomeworkdb.FinishImportParams{ID: job})
		}
		if err != nil {
			return err
		}
		if err := q.FinishImport(ctx, ownhomeworkdb.FinishImportParams{ID: job}); err != nil {
			return err
		}
		if err := q.SetState(ctx, ownhomeworkdb.SetStateParams{ID: r.ID, State: dbRead}); err != nil {
			return err
		}
		counts, err := q.SetCounts(ctx, []pgtype.UUID{r.ID})
		if err != nil {
			return err
		}
		if len(counts) == 0 {
			return nil
		}
		c := counts[0]
		title, body := "Ready to give: "+now.Title, questionsOf(int(c.Questions))+", all answered."
		if c.ToCheck > 0 {
			title, body = "Ready to check: "+now.Title, questionsOf(int(c.Questions))+", "+strconv.Itoa(int(c.ToCheck))+" to look at."
		}
		return s.tell(ctx, tx, now, job, title, body)
	})
}

// questionsOf is "1 question" or "20 questions".
func questionsOf(n int) string {
	if n == 1 {
		return "1 question"
	}
	return strconv.Itoa(n) + " questions"
}

func (s *Service) tell(ctx context.Context, tx pgx.Tx, r ownhomeworkdb.HomeworkSet, job int64, title, body string) error {
	_, err := push.Notify(ctx, tx, push.Notice{PersonKind: push.KindTeacher, PersonID: r.TeacherID, Kind: "homework", Category: push.CatTeaching,
		Title: title, Body: body, Link: "/homework?set=" + uuidText(r.ID), Collapse: "homework-set:" + uuidText(r.ID),
		Dedup: fmt.Sprintf("homework-set:%d:%d", job, s.now().Unix()), Expires: s.now().Add(48 * time.Hour)})
	return err
}

// setBook is a set as an import's Book.
type setBook struct {
	s   *Service
	q   *ownhomeworkdb.Queries
	r   ownhomeworkdb.HomeworkSet
	job int64
	pdf []byte
}

func (b *setBook) Subject() string { return b.r.Subject }
func (b *setBook) Pages() int      { return int(b.r.Pages.Int32) }

func (b *setBook) Original(ctx context.Context) ([]byte, error) {
	if b.pdf != nil {
		return b.pdf, nil
	}
	if !b.r.File.Valid {
		return nil, &examtests.ImportError{Code: examtests.ImportNoFile, Message: "the PDF is missing"}
	}
	obj, err := b.s.store.GetUpTo(ctx, b.r.File.String, 41<<20)
	b.pdf = obj.Body
	return obj.Body, err
}

// Put stores a picture with its size in its name (picture).
func (b *setBook) Put(ctx context.Context, name string, body []byte, contentType string) (string, error) {
	if w, h := pictureSize(body); w > 0 {
		name = sizedName(name, w, h)
	}
	key := fileKey(b.r.ID, name)
	return key, b.s.store.Put(ctx, key, body, contentType)
}

// save is an import's progress; what its requests used is kept with each of
// them (allowed).
func (b *setBook) save(p examtests.Progress) ownhomeworkdb.SaveImportParams {
	return ownhomeworkdb.SaveImportParams{ID: b.job, Step: p.Step, Done: int32(p.Done), Total: int32(p.Total), Data: p.Data} //nolint:gosec // small
}

func (b *setBook) Save(ctx context.Context, p examtests.Progress) error {
	return b.q.SaveImport(ctx, b.save(p))
}

// SetModules: a homework has no parts of its own; each question says where
// it is.
func (b *setBook) SetModules(context.Context, []examtests.Module) error { return nil }

func (b *setBook) AddModule(ctx context.Context, before int, numbered func(first int) []examtests.Question, p examtests.Progress) error {
	return pgx.BeginFunc(ctx, b.s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		if err := q.DropModulesAfter(ctx, ownhomeworkdb.DropModulesAfterParams{SetID: b.r.ID, Before: int16(before)}); err != nil { //nolint:gosec // small
			return err
		}
		last, err := q.LastNumber(ctx, b.r.ID)
		if err != nil {
			return err
		}
		for _, x := range numbered(int(last) + 1) {
			row := ownhomeworkdb.InsertQuestionParams{SetID: b.r.ID, Number: int16(x.Number), Module: int16(x.Module), Type: x.Type, //nolint:gosec // small
				Passage: textArg(x.Passage), Stem: x.Stem, Figures: mustJSON(x.Figures), Accepted: x.Accepted, Flags: x.Flags,
				Unclear: strings.TrimPrefix(x.Explanation, examtests.UnclearNote)}
			if x.Type == "mcq" {
				row.Choices, row.Accepted = mustJSON(x.Choices), nil
			}
			if x.Page != nil {
				row.Page = pgtype.Int4{Int32: int32(*x.Page), Valid: true} //nolint:gosec // small
			}
			if _, err := q.InsertQuestion(ctx, row); err != nil {
				return err
			}
		}
		return q.SaveImport(ctx, b.save(p))
	})
}

func question(r ownhomeworkdb.HomeworkSetQuestion) examtests.Question {
	x := read(r)
	out := examtests.Question{Number: int(r.Number), Module: int(r.Module), Type: r.Type, Passage: textPtr(r.Passage), Stem: r.Stem,
		Choices: x.choices, Figures: x.figures, Correct: textPtr(r.Correct), Accepted: r.Accepted, Explanation: r.Explanation, Domain: r.Domain,
		Skill: r.Skill, Difficulty: textPtr(r.Difficulty), SourceKey: textPtr(r.SourceKey), Solves: x.solves, Flags: r.Flags, Cut: r.Cut.String}
	if r.Page.Valid {
		n := int(r.Page.Int32)
		out.Page = &n
	}
	return out
}

func (b *setBook) Questions(ctx context.Context) ([]examtests.Question, error) {
	rows, err := b.q.Questions(ctx, b.r.ID)
	if err != nil {
		return nil, err
	}
	out := make([]examtests.Question, 0, len(rows))
	for _, r := range rows {
		out = append(out, question(r))
	}
	return out, nil
}

func (b *setBook) Question(ctx context.Context, number int) (examtests.Question, error) {
	r, err := b.q.QuestionByNumber(ctx, ownhomeworkdb.QuestionByNumberParams{SetID: b.r.ID, Number: int16(number)}) //nolint:gosec // small
	if err != nil {
		return examtests.Question{}, err
	}
	return question(r), nil
}

func (b *setBook) SetSourceKey(ctx context.Context, number int, answer string) error {
	return b.q.SetSourceKey(ctx, ownhomeworkdb.SetSourceKeyParams{SetID: b.r.ID, Number: int16(number), SourceKey: text(answer)}) //nolint:gosec // small
}

func (b *setBook) SetFigures(ctx context.Context, x examtests.Question) error {
	return b.q.SetFigures(ctx, ownhomeworkdb.SetFiguresParams{SetID: b.r.ID, Number: int16(x.Number), Figures: mustJSON(x.Figures), //nolint:gosec // small
		Flags: x.Flags, Cut: text(x.Cut)})
}

func (b *setBook) SetPage(ctx context.Context, page int, key string) error {
	return b.q.SetPageFile(ctx, ownhomeworkdb.SetPageFileParams{ID: b.r.ID, Page: strconv.Itoa(page), File: key})
}

func (b *setBook) AddSolve(ctx context.Context, number int, sv examtests.Solve) error {
	return b.q.AddSolve(ctx, ownhomeworkdb.AddSolveParams{SetID: b.r.ID, Number: int16(number), Solve: mustJSON(sv)}) //nolint:gosec // small
}

func (b *setBook) SetOutcome(ctx context.Context, number int, o examtests.Outcome) error {
	return b.q.SetOutcome(ctx, ownhomeworkdb.SetOutcomeParams{SetID: b.r.ID, Number: int16(number), Correct: textArg(o.Correct), Accepted: o.Accepted, //nolint:gosec // small
		Explanation: o.Explanation, Domain: o.Domain, Skill: o.Skill, Difficulty: textArg(o.Difficulty), Flags: o.Flags})
}

func (b *setBook) Short(ctx context.Context, read, seen int) error {
	return b.q.SetNote(ctx, ownhomeworkdb.SetNoteParams{ID: b.r.ID,
		Note: fmt.Sprintf("We read %s; the PDF seems to have %d. Look through the pages, and add what is missing.", questionsOf(read), seen)})
}

func pictureSize(body []byte) (w, h int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

var _ examtests.Book = (*setBook)(nil)
