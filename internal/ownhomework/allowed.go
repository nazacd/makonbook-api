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
	models   sync.Map // those that answered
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

func (a *allowed) paid(cost int64) {
	a.mu.Lock()
	a.spent += cost
	a.mu.Unlock()
}

// About what a step costs at the default model's prices, in millionths of a
// dollar: what the PDF's own ceiling counts for it while it runs.
// docs/platform-spec.md 46.3 has the sums behind them.
const (
	aboutPage   = 14_000 // a page sent for the first time
	aboutRead   = 25_000 // the questions of one page
	aboutLocate = 15_000
	aboutSolve  = 9_000 // a question, with its solution or again
)

// The most tokens that are sent, for what a request may cost (hold).
const (
	sentAlways   = 3_000 // the words around
	sentPage     = 6_000 // a page of a PDF
	sentPicture  = 5_000
	sentQuestion = 1_500
	sentKey      = 40_000 // the PDF's answers, however many pages
)

// meter lets each request through while the month's money lasts, and writes
// down what it cost as soon as it is answered.
func (a *allowed) meter(step string, sent int64) examtests.Meter {
	return func(ctx context.Context, model string, room int64) (func(examtests.Usage, bool) error, error) {
		p := examtests.PriceOf(model, sent)
		most := int64(float64(sent)*max(p.In, p.Write) + float64(room)*p.Out)
		if err := a.s.hold(ctx, most); err != nil {
			return nil, stop(err)
		}
		return func(u examtests.Usage, answered bool) error {
			defer a.s.release(most)
			if u != (examtests.Usage{}) {
				// Written down also when the worker is stopping: it is paid for.
				a.paid(u.Cost)
				err := ownhomeworkdb.New(a.s.pool).AddCost(context.WithoutCancel(ctx), ownhomeworkdb.AddCostParams{ImportID: a.job, Month: date(a.s.month()), Step: step,
					TokensIn: u.In, TokensOut: u.Out, CostMicro: u.Cost})
				if err != nil {
					return stop(err) // no request without its cost written down
				}
			}
			if answered {
				a.answers(ctx, model)
			}
			return nil
		}, nil
	}
}

// ask runs a request unless the teacher said no or the money is used up.
func ask[T any](ctx context.Context, a *allowed, step string, about, sent int64, request func(ctx context.Context) (T, examtests.Usage, error)) (T, examtests.Usage, error) {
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
	defer a.paid(-about)
	out, u, err := request(examtests.WithMeter(examtests.WithFailed(ctx, func(e *examtests.RequestError) { a.failed(ctx, step, e, true) }), a.meter(step, sent)))
	if err != nil && ctx.Err() == nil && !errors.Is(err, examtests.ErrStop) {
		a.failed(ctx, step, err, !errors.Is(err, examtests.ErrOffice))
	}
	return out, u, err
}

// stop ends the reading there, to be tried again, where a failed request
// would only leave its questions to the teacher.
func stop(err error) error { return fmt.Errorf("%w: %w", examtests.ErrStop, err) }

// hold keeps back the most a request may cost, or says that the month's money
// is used up. One that doesn't fit waits for those running to end; alone it is
// sent while there is money at all. So the month's limit can be passed by one
// request, never by several. One worker reads all the PDFs, so what its
// requests hold is kept here.
func (s *Service) hold(ctx context.Context, most int64) error {
	for {
		freed, err := s.tryHold(ctx, most)
		if err != nil || freed == nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-freed:
		}
	}
}

// tryHold gives what to wait for when it doesn't fit now.
func (s *Service) tryHold(ctx context.Context, most int64) (<-chan struct{}, error) {
	s.heldMu.Lock()
	defer s.heldMu.Unlock()
	q := s.q()
	set, err := q.Settings(ctx)
	if err != nil {
		return nil, err
	}
	spent, err := q.SpentInMonth(ctx, date(s.month()))
	if err != nil {
		return nil, err
	}
	left := dollarsMicro(set.MonthDollars) - spent
	switch {
	case left <= 0:
		return nil, &failure{problemMonth}
	case s.held > 0 && s.held+most > left:
		if s.freed == nil {
			s.freed = make(chan struct{})
		}
		return s.freed, nil
	}
	s.held += most
	return nil, nil
}

func (s *Service) release(most int64) {
	s.heldMu.Lock()
	defer s.heldMu.Unlock()
	s.held -= most
	if s.freed != nil {
		close(s.freed)
		s.freed = nil
	}
}

func (a *allowed) Outline(ctx context.Context, pdf []byte, pages int, subject string) (examtests.Outline, examtests.Usage, error) {
	return ask(ctx, a, "outline", int64(pages)*aboutPage/5, sentAlways+int64(pages)*sentPage, func(ctx context.Context) (examtests.Outline, examtests.Usage, error) {
		return a.Reader.Outline(ctx, pdf, pages, subject)
	})
}

func (a *allowed) Read(ctx context.Context, pdf []byte, in examtests.ReadInput) ([]examtests.ReadQuestion, examtests.Usage, error) {
	about := int64(aboutRead)
	if in.Page == 1 && len(in.Numbers) == 0 {
		about += int64(in.Pages) * aboutPage
	}
	return ask(ctx, a, "read", about, 2*sentAlways+int64(in.Pages)*sentPage, func(ctx context.Context) ([]examtests.ReadQuestion, examtests.Usage, error) {
		return a.Reader.Read(ctx, pdf, in)
	})
}

func (a *allowed) Count(ctx context.Context, pdf []byte, in examtests.CountInput) ([]examtests.Listed, examtests.Usage, error) {
	step, about := "count", int64(aboutLocate)
	if in.Quick {
		step, about = "outline", int64(in.Pages)*aboutPage/5
	}
	return ask(ctx, a, step, about, sentAlways+int64(in.Pages)*sentPage, func(ctx context.Context) ([]examtests.Listed, examtests.Usage, error) {
		return a.many.Count(ctx, pdf, in)
	})
}

func (a *allowed) ReadKey(ctx context.Context, pdf []byte, modules []examtests.OutlineModule) ([]examtests.KeyAnswer, examtests.Usage, error) {
	return ask(ctx, a, "key", aboutRead, sentKey, func(ctx context.Context) ([]examtests.KeyAnswer, examtests.Usage, error) {
		return a.Reader.ReadKey(ctx, pdf, modules)
	})
}

func (a *allowed) Locate(ctx context.Context, page []byte, width, height int, figures []examtests.FigureAsk) ([]examtests.FigureBox, examtests.Usage, error) {
	return ask(ctx, a, "pictures", aboutLocate, sentAlways+sentPicture, func(ctx context.Context) ([]examtests.FigureBox, examtests.Usage, error) {
		return a.Reader.Locate(ctx, page, width, height, figures)
	})
}

func (a *allowed) SolveMany(ctx context.Context, in examtests.SolveManyInput) (map[int]examtests.SolveOutput, examtests.Usage, error) {
	step := "solve"
	if in.Again {
		step = "again"
	}
	sent := int64(sentAlways)
	for _, q := range in.Questions {
		sent += sentQuestion + int64(len(q.Figures))*sentPicture
	}
	return ask(ctx, a, step, int64(len(in.Questions))*aboutSolve, sent, func(ctx context.Context) (map[int]examtests.SolveOutput, examtests.Usage, error) {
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
