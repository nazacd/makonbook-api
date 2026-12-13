package examtests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nazacd/makonbook-api/internal/examtests/examtestsdb"
	"github.com/nazacd/makonbook-api/internal/platform/typeset"
)

// The PDFs: the booklet with its answer sheet at the end and the key with
// the solutions, laid out in LaTeX and compiled by the typesetter.

// build makes a test's PDFs from its content as it is now and stores them.
// A compile error is kept on the test (the examiner sees it), not retried.
func (s *Service) build(ctx context.Context, job examtestsdb.ExamTestJob) error {
	q := examtestsdb.New(s.pool)
	t, err := q.GetTest(ctx, job.TestID)
	if err != nil {
		return err
	}
	qs, err := s.questions(ctx, q, t.ID)
	if err != nil {
		return err
	}
	var modules []Module
	_ = json.Unmarshal(t.Modules, &modules)
	booklet, key, err := s.makePDFs(ctx, Doc{Code: t.Code, Title: t.Title, Subject: t.Subject, Modules: modules, Qs: qs,
		Stamp: fmt.Sprintf("%s-%d", t.Code, t.Revision)})
	var ce *typeset.CompileError
	if errors.As(err, &ce) {
		msg := ce.Message
		if line := texError(ce.Log); line != "" {
			msg += ": " + line
		}
		return q.SetBuildError(ctx, examtestsdb.SetBuildErrorParams{ID: t.ID, BuildError: textArg(&msg), Revision: t.Revision})
	}
	if err != nil {
		return err
	}
	bk, kk := fileKey(t.ID, "booklet.pdf"), fileKey(t.ID, "key.pdf")
	if err := s.store.Put(ctx, bk, booklet, "application/pdf"); err != nil {
		return err
	}
	if err := s.store.Put(ctx, kk, key, "application/pdf"); err != nil {
		return err
	}
	return q.SetBuilt(ctx, examtestsdb.SetBuiltParams{ID: t.ID, BookletFile: textArg(&bk), KeyFile: textArg(&kk), Revision: t.Revision})
}

// makePDFs compiles the booklet and the key, with each question's figures.
func (s *Service) makePDFs(ctx context.Context, d Doc) ([]byte, []byte, error) {
	files := map[string][]byte{"shield.svg": shieldSVG}
	d.Figs = map[int]FigureFiles{}
	for _, x := range d.Qs {
		for i, f := range x.Figures {
			if f.Key == "" {
				continue
			}
			body, _, err := s.figureBytes(ctx, f.Bank, f.Key)
			if errors.Is(err, ErrNotFound) {
				continue // drawn as "[figure missing]"
			}
			if err != nil {
				return nil, nil, err
			}
			kind := f.Kind
			if kind == "jpeg" {
				kind = "jpg"
			}
			if kind != "svg" && kind != "png" && kind != "jpg" {
				continue // gif, webp: pdflatex can't include them
			}
			if kind == "svg" {
				if body, err = SanitizeSVG(body); err != nil {
					continue
				}
			}
			name := fmt.Sprintf("q%dfig%d", x.Number, i+1)
			files[name+"."+kind] = body
			included := name + "." + kind
			if kind == "svg" {
				included = name + ".pdf" // the typesetter turns an SVG into a PDF
			}
			if d.Figs[x.Number] == nil {
				d.Figs[x.Number] = FigureFiles{}
			}
			d.Figs[x.Number]["fig:"+f.Name] = included
			d.Figs[x.Number]["r2:"+f.Name] = included
			if f.Bank {
				d.Figs[x.Number]["r2:"+f.Key] = included
			}
		}
	}
	compile := func(name, tex string) ([]byte, error) {
		all := make(map[string][]byte, len(files)+1)
		for k, v := range files {
			all[k] = v
		}
		all[name] = []byte(tex)
		return s.typeset.Compile(ctx, name, all)
	}
	booklet, err := compile("booklet.tex", Booklet(d))
	if err != nil {
		return nil, nil, err
	}
	key, err := compile("key.tex", Key(d))
	if err != nil {
		return nil, nil, err
	}
	return booklet, key, nil
}

// texError is the first error line of a LaTeX log ("file:line: message").
func texError(log string) string {
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, "!") || strings.Contains(line, ".tex:") {
			return clip(strings.TrimSpace(line), 300)
		}
	}
	return ""
}
