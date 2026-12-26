package ownhomework

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/pdfpages"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/push"
)

// The worker's part: it reads the uploaded PDFs, each on its own, with the
// exam library's import (examtests.Importer), into the sets' own tables, and
// tells the teacher when a set can be checked, or why it couldn't be read.

const (
	maxAttempts = 4                // claims of one reading before it fails
	beatEvery   = 30 * time.Second // a reading silent for 3 minutes is taken again
	jobTime     = 40 * time.Minute // a reading that takes longer makes room for others, and goes on
	readWhole   = 60               // percent of a part's questions that must be read whole
)

// Options of a homework's import: figures as they were cut (a redraw costs
// three more requests and adds nothing on a phone), each question cut out of
// its page, answers as long as an expression.
var importOptions = examtests.Options{CutsOnly: true, QuestionCuts: true, MaxQuestions: maxQuestions, ReadWhole: readWhole, MaxAnswer: maxTyped}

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
	// Whatever is in a file, it costs one job and no more than this.
	jctx, cancel := context.WithTimeout(ctx, jobTime)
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
		if code := waitFor(err); code != "" {
			if waits, err := s.wait(ctx, job.ID, code, err); waits || err != nil {
				return true, err
			}
		}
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
	store := watched{s.store}
	b := &setBook{s: s, store: store, q: q, r: r, job: job.ID}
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
		n := pgtype.Int4{Int32: int32(min(pages, math.MaxInt32)), Valid: true} //nolint:gosec // checked
		if err := q.SetPages(ctx, ownhomeworkdb.SetPagesParams{ID: r.ID, Pages: n}); err != nil {
			return err
		}
		if pages > int(set.MaxPages) {
			return &failure{problemPages}
		}
		if err := q.ImportPages(ctx, ownhomeworkdb.ImportPagesParams{ID: job.ID, Pages: n.Int32}); err != nil {
			return err
		}
		b.r.Pages = n
		// Let in by a guess at its pages: now they are known.
		left, err := s.moneyLeft(ctx, q, set, job.ID)
		if err != nil {
			return err
		}
		if left < 0 {
			return &failure{problemMonth}
		}
	}
	reader := &allowed{Reader: s.reader, many: s.reader, s: s, teacher: r.TeacherID, job: job.ID, set: r.ID, pages: b.Pages()}
	costs, err := q.ImportCost(ctx, job.ID)
	if err != nil {
		return err
	}
	for _, c := range costs {
		reader.spent += c.CostMicro
	}
	if job.BusyWaits >= secondPauses {
		ctx = examtests.GiveUpSecond(ctx)
	}
	imp := &examtests.Importer{Store: store, Tools: s.tools, Reader: reader, Many: reader, Counter: reader, Log: s.log, Options: importOptions,
		Same: func(a, b string) bool { return s.equal(ctx, a, b) }}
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
	return problemStopped
}

// failed ends a reading with what went wrong.
func (s *Service) failed(ctx context.Context, job int64, r ownhomeworkdb.HomeworkSet, cause error) error {
	code := problemOf(cause)
	// The reader's own words can quote the page: the log says only which
	// problem it was, unless it is one of ours.
	msg := code
	if code == problemStopped {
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
		now.Problem = text(code)
		p, err := problemOfSet(ctx, q, now)
		if err != nil {
			return err
		}
		return s.tell(ctx, tx, now, job, "Couldn't read "+now.Title, p.Message+" "+p.WhatToDo)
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
		if now.Note != "" && !strings.HasPrefix(now.Note, onlySkipped) {
			title, body = "Ready to check: "+now.Title, now.Note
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
	s     *Service
	store Store
	q     *ownhomeworkdb.Queries
	r     ownhomeworkdb.HomeworkSet
	job   int64
	pdf   []byte
	put   sync.Once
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
	obj, err := b.store.GetUpTo(ctx, b.r.File.String, 41<<20)
	if errors.Is(err, r2.ErrNotFound) {
		return nil, &examtests.ImportError{Code: examtests.ImportNoFile, Message: "the PDF is missing"}
	}
	b.pdf = obj.Body
	return obj.Body, err
}

// Put stores a picture with its size in its name (picture).
func (b *setBook) Put(ctx context.Context, name string, body []byte, contentType string) (string, error) {
	if w, h := pictureSize(body); w > 0 {
		name = sizedName(name, w, h)
	}
	key := fileKey(b.r.ID, name)
	if err := b.store.Put(ctx, key, body, contentType); err != nil {
		return key, err
	}
	b.put.Do(func() { // the storage works
		if err := b.q.OfficeOver(ctx, []string{waitStorage}); err != nil {
			b.s.log.Error("teachers' homework: the storage's end not noted", "err", err)
		}
	})
	return key, nil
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
			row := ownhomeworkdb.InsertQuestionParams{SetID: b.r.ID, Number: int16(x.Number), Label: x.Label, Module: int16(x.Module), Type: x.Type, //nolint:gosec // small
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
	out := examtests.Question{Number: int(r.Number), Label: r.Label, Module: int(r.Module), Type: r.Type, Passage: textPtr(r.Passage), Stem: r.Stem,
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
	order, err := b.orderOf(ctx, number, &o)
	if err != nil {
		return err
	}
	return b.q.SetOutcome(ctx, ownhomeworkdb.SetOutcomeParams{ListOrder: text(order), SetID: b.r.ID, Number: int16(number), Correct: textArg(o.Correct), Accepted: o.Accepted, //nolint:gosec // small
		Explanation: o.Explanation, Domain: o.Domain, Skill: o.Skill, Difficulty: textArg(o.Difficulty), Flags: o.Flags})
}

// orderOf decides how a list answer is compared; where that isn't sure, the
// teacher is asked.
func (b *setBook) orderOf(ctx context.Context, number int, o *examtests.Outcome) (string, error) {
	if len(o.Accepted) == 0 {
		return "", nil
	}
	x, err := b.Question(ctx, number)
	if err != nil {
		return "", err
	}
	asks := x.Stem
	if x.Passage != nil {
		asks = *x.Passage + "\n" + asks
	}
	order, sure := decideOrder(asks, o.Accepted[0], x.Solves)
	if !sure {
		o.Flags = append(slices.DeleteFunc(slices.Clone(o.Flags), func(f string) bool { return f == flagOrder }), flagOrder)
	}
	return order, nil
}

func (b *setBook) Short(ctx context.Context, read, seen int, missing, skipped []string, gone []int) error {
	note := lostNote(gone)
	if read < seen {
		note = strings.TrimSpace(note + " " + shortNote(read, seen, missing))
	}
	if len(skipped) > 0 {
		note = strings.TrimSpace(note + " " + skippedNote(skipped))
	}
	return b.q.SetNote(ctx, ownhomeworkdb.SetNoteParams{ID: b.r.ID, Note: note})
}

// lostNote tells which pages couldn't be read at all.
func lostNote(pages []int) string {
	if len(pages) == 0 {
		return ""
	}
	named := make([]string, len(pages))
	for i, p := range pages {
		named[i] = strconv.Itoa(p)
	}
	if len(named) == 1 {
		return "Page " + named[0] + " couldn't be read. Look at it and copy its questions in."
	}
	return "Pages " + strings.Join(named[:len(named)-1], ", ") + " and " + named[len(named)-1] + " couldn't be read. Look at them and copy their questions in."
}

// onlySkipped: a note after which nothing has to be done.
const onlySkipped = "The PDF seems to have no "

// skippedNote says which numbers the sheet's row leaves out. Nobody saw them,
// so they are most likely left out on purpose, and nothing has to be done.
func skippedNote(labels []string) string {
	if len(labels) > 8 {
		labels = append(slices.Clone(labels[:8]), "others")
	}
	if len(labels) == 1 {
		return "The PDF seems to have no question " + labels[0] + "."
	}
	return "The PDF seems to have no questions " + strings.Join(labels[:len(labels)-1], ", ") + " and " + labels[len(labels)-1] + "."
}

// seemsToHave begins a note about questions that are missing.
const seemsToHave = "The PDF seems to have "

// shortNote tells the teacher which questions weren't read: each has its
// place in the set, to be copied in or left out.
func shortNote(read, seen int, missing []string) string {
	const most = 8
	var named []string
	for _, l := range missing {
		if l != "" && !slices.Contains(named, l) {
			named = append(named, l)
		}
	}
	other := max(0, len(missing)-len(named))
	if len(named) > most {
		named, other = named[:most], other+len(named)-most
	}
	which := ""
	switch {
	case len(named) > 0 && other > 0:
		which = strings.Join(named, ", ") + " and " + strconv.Itoa(other) + " more are missing"
	case len(named) == 1:
		which = named[0] + " is missing"
	case len(named) > 1:
		which = strings.Join(named[:len(named)-1], ", ") + " and " + named[len(named)-1] + " are missing"
	case seen-read == 1:
		return fmt.Sprintf(seemsToHave+"%s, we read %d. Look at the pages and copy the other one in, or leave it out.", questionsOf(seen), read)
	default:
		return fmt.Sprintf(seemsToHave+"%s, we read %d. Look at the pages and copy the others in, or leave them out.", questionsOf(seen), read)
	}
	return fmt.Sprintf(seemsToHave+"%s, we read %d: %s. Look at the pages and copy them in, or leave them out.", questionsOf(seen), read, which)
}

func pictureSize(body []byte) (w, h int) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

var _ examtests.Book = (*setBook)(nil)
