// Package pdfpages reads PDFs people upload, inside this process: how many
// pages, a page as a picture, a range of pages as a PDF. It is PDFium
// compiled to WebAssembly, run by wazero: the PDF is read in a sandbox with
// no files, no network and a ceiling on its memory and time. So a teacher's
// homework (spec 44) can be read with no typesetter on the server; with one,
// Tools uses it (it is a container of its own, with the memory for it).
package pdfpages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"

	"github.com/nazacd/makonbook-api/internal/platform/typeset"
)

// ErrBadPDF: the file can't be opened: damaged, or behind a password.
var ErrBadPDF = errors.New("the PDF can't be read")

const (
	memoryPages = 6400             // of 64 KB: 400 MB for the sandbox at most
	opTime      = 90 * time.Second // one page drawn, or a range cut out
	maxPixels   = 12e6             // a page is never drawn larger (an A4 at 300 dpi has 8.7 million)
	idleFor     = 2 * time.Minute  // then the sandbox and its memory go
)

// Builtin is the sandbox: started when first needed, let go when idle. One
// thing at a time.
type Builtin struct {
	mu     sync.Mutex
	pool   pdfium.Pool
	inst   pdfium.Pdfium
	cancel context.CancelFunc
	idle   *time.Timer
	cache  wazero.CompilationCache // keeps the compiled module between starts (tests)
}

func (b *Builtin) start() error {
	if b.inst != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	config := wazero.NewRuntimeConfig().WithCloseOnContextDone(true).WithMemoryLimitPages(memoryPages).
		WithCoreFeatures(api.CoreFeaturesV2 | experimental.CoreFeaturesExceptionHandling)
	if b.cache != nil {
		config = config.WithCompilationCache(b.cache)
	}
	pool, err := webassembly.Init(webassembly.Config{Context: ctx, MaxIdle: 1, MaxTotal: 1,
		// The default would let the sandbox see the whole disk.
		FSConfig: wazero.NewFSConfig(),
		Stdout:   io.Discard, Stderr: io.Discard, RuntimeConfig: config})
	if err != nil {
		cancel()
		return fmt.Errorf("pdfpages: %w", err)
	}
	inst, err := pool.GetInstance(time.Minute)
	if err != nil {
		cancel()
		_ = pool.Close()
		return fmt.Errorf("pdfpages: %w", err)
	}
	b.pool, b.inst, b.cancel = pool, inst, cancel
	return nil
}

func (b *Builtin) stop() {
	if b.inst == nil {
		return
	}
	b.cancel()
	_ = b.pool.Close()
	b.pool, b.inst, b.cancel = nil, nil, nil
}

// Close lets the sandbox go now.
func (b *Builtin) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stop()
}

// with opens the PDF and calls fn; what takes too long, or breaks the
// sandbox, ends it (the next call starts a new one).
func (b *Builtin) with(ctx context.Context, pdf []byte, fn func(p pdfium.Pdfium, doc references.FPDF_DOCUMENT) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := b.start(); err != nil {
		return err
	}
	if b.idle != nil {
		b.idle.Stop()
	}
	defer func() { b.idle = time.AfterFunc(idleFor, b.Close) }()
	timer := time.AfterFunc(opTime, b.cancel)
	defer timer.Stop()
	stopWatching := context.AfterFunc(ctx, b.cancel)
	defer stopWatching()

	doc, err := b.inst.OpenDocument(&requests.OpenDocument{File: &pdf})
	if err != nil {
		b.stop() // whatever it was, the next PDF gets a clean one
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %w", ErrBadPDF, err)
	}
	if err := fn(b.inst, doc.Document); err != nil {
		b.stop()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	if _, err := b.inst.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document}); err != nil {
		b.stop()
	}
	return nil
}

// Pages counts a PDF's pages.
func (b *Builtin) Pages(ctx context.Context, pdf []byte) (int, error) {
	n := 0
	err := b.with(ctx, pdf, func(p pdfium.Pdfium, doc references.FPDF_DOCUMENT) error {
		r, err := p.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc})
		if err != nil {
			return fmt.Errorf("%w: %w", ErrBadPDF, err)
		}
		n = r.PageCount
		return nil
	})
	return n, err
}

// Render draws pages (numbered from 1) as PNGs at dpi; a page too large for
// that is drawn smaller.
func (b *Builtin) Render(ctx context.Context, pdf []byte, pages []int, dpi int) (map[int][]byte, error) {
	out := map[int][]byte{}
	for _, n := range pages {
		err := b.with(ctx, pdf, func(p pdfium.Pdfium, doc references.FPDF_DOCUMENT) error {
			page := requests.Page{ByIndex: &requests.PageByIndex{Document: doc, Index: n - 1}}
			size, err := p.GetPageSize(&requests.GetPageSize{Page: page})
			if err != nil {
				return fmt.Errorf("%w: page %d: %w", ErrBadPDF, n, err)
			}
			at := dpi
			for at > 10 && size.Width*size.Height/(72*72)*float64(at)*float64(at) > maxPixels {
				at = at * 9 / 10
			}
			if size.Width*size.Height/(72*72)*float64(at)*float64(at) > maxPixels {
				return fmt.Errorf("%w: page %d is too large", ErrBadPDF, n)
			}
			r, err := p.RenderPageInDPI(&requests.RenderPageInDPI{DPI: at, Page: page})
			if err != nil {
				return fmt.Errorf("%w: page %d: %w", ErrBadPDF, n, err)
			}
			defer r.Cleanup()
			var body bytes.Buffer
			if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&body, r.Result.RenderedImage); err != nil {
				return err
			}
			out[n] = body.Bytes()
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Extract cuts pages first to last out of a PDF.
func (b *Builtin) Extract(ctx context.Context, pdf []byte, first, last int) ([]byte, error) {
	var out bytes.Buffer
	err := b.with(ctx, pdf, func(p pdfium.Pdfium, doc references.FPDF_DOCUMENT) error {
		part, err := p.FPDF_CreateNewDocument(&requests.FPDF_CreateNewDocument{})
		if err != nil {
			return err
		}
		pages := fmt.Sprintf("%d-%d", first, last)
		if _, err := p.FPDF_ImportPages(&requests.FPDF_ImportPages{Source: doc, Destination: part.Document, PageRange: &pages}); err != nil {
			return fmt.Errorf("%w: pages %s: %w", ErrBadPDF, pages, err)
		}
		if _, err := p.FPDF_SaveAsCopy(&requests.FPDF_SaveAsCopy{Document: part.Document, FileWriter: &out}); err != nil {
			return err
		}
		_, err = p.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: part.Document})
		return err
	})
	return out.Bytes(), err
}

// SVG: the sandbox draws no SVG.
func (b *Builtin) SVG(context.Context, []byte, int) ([]byte, error) { return nil, typeset.ErrOff }

// Tools reads PDFs with the typesetter while it is there, and with the
// sandbox when it isn't set up or doesn't answer.
type Tools struct {
	Typesetter *typeset.Client // nil: none
	Builtin    *Builtin
}

// first is try's answer from the typesetter, else the sandbox's. That the
// typesetter can't read a PDF is ErrBadPDF.
func first[T any](ctx context.Context, t *Tools, typesetter func(*typeset.Client) (T, error), builtin func(*Builtin) (T, error)) (T, error) {
	if t.Typesetter != nil && t.Typesetter.URL != "" {
		out, err := typesetter(t.Typesetter)
		var bad *typeset.CompileError
		switch {
		case err == nil, ctx.Err() != nil:
			return out, err
		case errors.As(err, &bad):
			return out, fmt.Errorf("%w: %w", ErrBadPDF, err)
		}
	}
	return builtin(t.Builtin)
}

func (t *Tools) Pages(ctx context.Context, pdf []byte) (int, error) {
	return first(ctx, t, func(c *typeset.Client) (int, error) { return c.Pages(ctx, pdf) },
		func(b *Builtin) (int, error) { return b.Pages(ctx, pdf) })
}

func (t *Tools) Render(ctx context.Context, pdf []byte, pages []int, dpi int) (map[int][]byte, error) {
	return first(ctx, t, func(c *typeset.Client) (map[int][]byte, error) { return c.Render(ctx, pdf, pages, dpi) },
		func(b *Builtin) (map[int][]byte, error) { return b.Render(ctx, pdf, pages, dpi) })
}

func (t *Tools) Extract(ctx context.Context, pdf []byte, from, to int) ([]byte, error) {
	return first(ctx, t, func(c *typeset.Client) ([]byte, error) { return c.Extract(ctx, pdf, from, to) },
		func(b *Builtin) ([]byte, error) { return b.Extract(ctx, pdf, from, to) })
}

func (t *Tools) SVG(ctx context.Context, svg []byte, width int) ([]byte, error) {
	return t.Typesetter.SVG(ctx, svg, width)
}
