package ownhomework

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// allowed is the reader of one import, asked only while its teacher allows
// it (a no is looked up before each request, spec 45.1, so it stops a
// reading under way) and while the month's money lasts (46.10). What each
// request cost is written down as soon as it is answered.
type allowed struct {
	examtests.Reader
	many    Reader
	s       *Service
	teacher int32
	job     int64

	// What the PDF may cost, all its tries together, and what it did (pdfMost).
	set   pgtype.UUID
	pages int
	mu    sync.Mutex
	spent int64

	answered sync.Once
	enough   atomic.Bool
}

// errEnough: the PDF used what it may cost. What isn't done yet is done
// without, and the teacher sees what is missing.
var errEnough = errors.New("this PDF used what it may cost")

// keep adds to what the PDF costs, unless that passes its ceiling.
func (a *allowed) keep(ctx context.Context, about int64) error {
	questions, err := a.s.q().LastNumber(ctx, a.set)
	if err != nil {
		return stop(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.spent+about > int64(float64(pdfMost(a.pages, int(questions)))*a.dearer()) {
		return errEnough
	}
	a.spent += about
	return nil
}

// dearer is how much more the model costs than the usual one.
func (a *allowed) dearer() float64 { return max(1, examtests.PriceOf(a.Model(), 0).Out/10) }

func (a *allowed) paid(about, cost int64) {
	a.mu.Lock()
	a.spent += cost - about
	a.mu.Unlock()
}

// About what a request costs at the default model's prices, in millionths of
// a dollar: held back while it runs, so that several at once don't pass the
// ceiling together. docs/platform-spec.md 46.3 has the sums behind them.
const (
	aboutPage   = 14_000 // a page sent for the first time
	aboutRead   = 25_000 // the questions of one page
	aboutLocate = 15_000
	aboutSolve  = 9_000 // a question, with its solution or again
)

// ask runs a request unless the teacher said no or the money is used up.
func ask[T any](ctx context.Context, a *allowed, step string, about int64, request func(ctx context.Context) (T, examtests.Usage, error)) (T, examtests.Usage, error) {
	var none T
	no, err := refusedAI(ctx, a.s.pool, a.teacher)
	if err != nil {
		return none, examtests.Usage{}, stop(err)
	}
	if no {
		return none, examtests.Usage{}, stop(permissions.ErrAIRefused)
	}
	// A dearer model holds back more.
	about = int64(float64(about) * a.dearer())
	if err := a.keep(ctx, about); err != nil {
		if errors.Is(err, errEnough) {
			a.failed(ctx, step, err, true)
		}
		return none, examtests.Usage{}, err
	}
	cost := int64(0)
	defer func() { a.paid(about, cost) }()
	if err := a.s.hold(ctx, about); err != nil {
		return none, examtests.Usage{}, stop(err)
	}
	defer a.s.release(about)
	out, u, err := request(examtests.WithFailed(ctx, func(e *examtests.RequestError) { a.failed(ctx, step, e, true) }))
	cost = u.Cost
	if u != (examtests.Usage{}) {
		// Written down also when the worker is stopping: it is paid for.
		e := ownhomeworkdb.New(a.s.pool).AddCost(context.WithoutCancel(ctx), ownhomeworkdb.AddCostParams{ImportID: a.job, Month: date(a.s.month()), Step: step,
			TokensIn: u.In, TokensOut: u.Out, CostMicro: u.Cost})
		if e != nil {
			return none, u, stop(e) // no request without its cost written down
		}
	}
	if err != nil && ctx.Err() == nil {
		a.failed(ctx, step, err, !errors.Is(err, examtests.ErrOffice))
	}
	if err == nil {
		a.answers(ctx)
	}
	return out, u, err
}

// stop ends the reading there, to be tried again, where a failed request
// would only leave its questions to the teacher.
func stop(err error) error { return fmt.Errorf("%w: %w", examtests.ErrStop, err) }

// hold keeps back what a request may cost, or says that the month's money is
// used up. One worker reads all the PDFs, so what its requests hold is kept
// here.
func (s *Service) hold(ctx context.Context, about int64) error {
	s.heldMu.Lock()
	defer s.heldMu.Unlock()
	q := s.q()
	set, err := q.Settings(ctx)
	if err != nil {
		return err
	}
	spent, err := q.SpentInMonth(ctx, date(s.month()))
	if err != nil {
		return err
	}
	if spent+s.held+about > dollarsMicro(set.MonthDollars) {
		return &failure{problemMonth}
	}
	s.held += about
	return nil
}

func (s *Service) release(about int64) {
	s.heldMu.Lock()
	s.held -= about
	s.heldMu.Unlock()
}

func (a *allowed) Outline(ctx context.Context, pdf []byte, pages int, subject string) (examtests.Outline, examtests.Usage, error) {
	return ask(ctx, a, "outline", int64(pages)*aboutPage/5, func(ctx context.Context) (examtests.Outline, examtests.Usage, error) {
		return a.Reader.Outline(ctx, pdf, pages, subject)
	})
}

func (a *allowed) Read(ctx context.Context, pdf []byte, in examtests.ReadInput) ([]examtests.ReadQuestion, examtests.Usage, error) {
	about := int64(aboutRead)
	if in.Page == 1 && len(in.Numbers) == 0 {
		about += int64(in.Pages) * aboutPage
	}
	return ask(ctx, a, "read", about, func(ctx context.Context) ([]examtests.ReadQuestion, examtests.Usage, error) {
		return a.Reader.Read(ctx, pdf, in)
	})
}

func (a *allowed) Count(ctx context.Context, pdf []byte, in examtests.CountInput) ([]examtests.Listed, examtests.Usage, error) {
	step, about := "count", int64(aboutLocate)
	if in.Quick {
		step, about = "outline", int64(in.Pages)*aboutPage/5
	}
	return ask(ctx, a, step, about, func(ctx context.Context) ([]examtests.Listed, examtests.Usage, error) {
		return a.many.Count(ctx, pdf, in)
	})
}

func (a *allowed) ReadKey(ctx context.Context, pdf []byte, modules []examtests.OutlineModule) ([]examtests.KeyAnswer, examtests.Usage, error) {
	return ask(ctx, a, "key", aboutRead, func(ctx context.Context) ([]examtests.KeyAnswer, examtests.Usage, error) {
		return a.Reader.ReadKey(ctx, pdf, modules)
	})
}

func (a *allowed) Locate(ctx context.Context, page []byte, width, height int, figures []examtests.FigureAsk) ([]examtests.FigureBox, examtests.Usage, error) {
	return ask(ctx, a, "pictures", aboutLocate, func(ctx context.Context) ([]examtests.FigureBox, examtests.Usage, error) {
		return a.Reader.Locate(ctx, page, width, height, figures)
	})
}

func (a *allowed) SolveMany(ctx context.Context, in examtests.SolveManyInput) (map[int]examtests.SolveOutput, examtests.Usage, error) {
	step := "solve"
	if in.Again {
		step = "again"
	}
	return ask(ctx, a, step, int64(len(in.Questions))*aboutSolve, func(ctx context.Context) (map[int]examtests.SolveOutput, examtests.Usage, error) {
		return a.many.SolveMany(ctx, in)
	})
}

// A homework's figures aren't redrawn (importOptions), and its questions are
// solved several at once.
var errNotAsked = errors.New("a homework's import doesn't ask this")

func (a *allowed) Redraw(context.Context, []byte, string) (string, examtests.Usage, error) {
	return "", examtests.Usage{}, errNotAsked
}

func (a *allowed) Compare(context.Context, []byte, []byte) (bool, string, examtests.Usage, error) {
	return false, "", examtests.Usage{}, errNotAsked
}

func (a *allowed) Solve(context.Context, examtests.SolveInput) (examtests.SolveOutput, examtests.Usage, error) {
	return examtests.SolveOutput{}, examtests.Usage{}, errNotAsked
}
