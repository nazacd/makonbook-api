package ownhomework

import (
	"context"
	"fmt"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// allowed is the reader, asked only while the teacher allows it: a no is
// looked up before each request (spec 45.1), so it stops a reading under way.
type allowed struct {
	examtests.Reader
	check func(context.Context) (refused bool, err error)
}

// ask runs a request unless the teacher said no.
func ask[T any](ctx context.Context, a *allowed, request func() (T, examtests.Usage, error)) (T, examtests.Usage, error) {
	var none T
	no, err := a.check(ctx)
	if err != nil {
		return none, examtests.Usage{}, err
	}
	if no {
		return none, examtests.Usage{}, fmt.Errorf("%w: %w", examtests.ErrStop, permissions.ErrAIRefused)
	}
	return request()
}

func (a *allowed) Outline(ctx context.Context, pdf []byte, pages int, subject string) (examtests.Outline, examtests.Usage, error) {
	return ask(ctx, a, func() (examtests.Outline, examtests.Usage, error) { return a.Reader.Outline(ctx, pdf, pages, subject) })
}

func (a *allowed) Read(ctx context.Context, pdf []byte, in examtests.ReadInput) ([]examtests.ReadQuestion, examtests.Usage, error) {
	return ask(ctx, a, func() ([]examtests.ReadQuestion, examtests.Usage, error) { return a.Reader.Read(ctx, pdf, in) })
}

func (a *allowed) ReadKey(ctx context.Context, pdf []byte, modules []examtests.OutlineModule) ([]examtests.KeyAnswer, examtests.Usage, error) {
	return ask(ctx, a, func() ([]examtests.KeyAnswer, examtests.Usage, error) { return a.Reader.ReadKey(ctx, pdf, modules) })
}

func (a *allowed) Locate(ctx context.Context, page []byte, width, height int, figures []examtests.FigureAsk) ([]examtests.FigureBox, examtests.Usage, error) {
	return ask(ctx, a, func() ([]examtests.FigureBox, examtests.Usage, error) {
		return a.Reader.Locate(ctx, page, width, height, figures)
	})
}

// A homework's figures aren't redrawn (importOptions).
func (a *allowed) Redraw(context.Context, []byte, string) (string, examtests.Usage, error) {
	return "", examtests.Usage{}, examtests.ErrStop
}

func (a *allowed) Compare(context.Context, []byte, []byte) (bool, string, examtests.Usage, error) {
	return false, "", examtests.Usage{}, examtests.ErrStop
}

func (a *allowed) Solve(ctx context.Context, in examtests.SolveInput) (examtests.SolveOutput, examtests.Usage, error) {
	return ask(ctx, a, func() (examtests.SolveOutput, examtests.Usage, error) { return a.Reader.Solve(ctx, in) })
}
