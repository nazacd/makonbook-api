package examtests

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"slices"
	"sync"

	"golang.org/x/image/draw"
)

// Light pictures of an import's pages and questions, for a phone on a slow
// connection (Options.QuestionCuts): JPEGs, small enough to load at once.

const (
	pageWidth    = 1100 // a whole page's light picture, in pixels
	pageQuality  = 72
	lightPageDPI = 130 // pages with no question, drawn only for this
)

// light is img as a JPEG at most width pixels wide, on white.
func light(img image.Image, width, quality int) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > width {
		w, h = width, max(1, h*width/w)
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if w == b.Dx() {
		draw.Draw(out, out.Bounds(), img, b.Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(out, out.Bounds(), img, b, draw.Over, nil)
	}
	var body bytes.Buffer
	if err := jpeg.Encode(&body, out, &jpeg.Options{Quality: quality}); err != nil {
		return nil // never: the encoder fails only on its writer
	}
	return body.Bytes()
}

func (s *Importer) lightPage(ctx context.Context, b Book, page int, img image.Image) error {
	key, err := b.Put(ctx, fmt.Sprintf("page-%d.jpg", page), light(img, pageWidth, pageQuality), "image/jpeg")
	if err != nil {
		return err
	}
	return b.SetPage(ctx, page, key)
}

// lightPages keeps a light picture of the pages that have none yet.
func (s *Importer) lightPages(ctx context.Context, b Book, pdf []byte, pages int, done []int) error {
	for page := 1; page <= pages; page++ {
		if slices.Contains(done, page) {
			continue
		}
		drawn, err := s.Tools.Render(ctx, pdf, []int{page}, lightPageDPI)
		if err != nil {
			if ctx.Err() == nil {
				s.Log.Warn("homework: a page wasn't drawn", "page", page, "err", err)
				continue
			}
			return err
		}
		img, err := png.Decode(bytes.NewReader(drawn[page]))
		if err != nil {
			return err
		}
		if err := s.lightPage(ctx, b, page, img); err != nil {
			return err
		}
	}
	return nil
}

// locate finds things on a page: a test's in one request, whose error ends
// its import; a homework's a few at a time. Those that weren't found out are
// asked for once more, half as many at once, and then done without: the page
// itself is shown instead, and a figure is put in by hand. With an error that
// ends the reading, what was found is given too.
func (s *Importer) locate(ctx context.Context, page int, look []byte, width, height int, things []FigureAsk) ([]FigureBox, Usage, error) {
	if s.Counter == nil {
		return s.Reader.Locate(ctx, look, width, height, things)
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		boxes []FigureBox
		spent Usage
		ended error
	)
	first, note := asked(ctx, fmt.Sprintf("pictures/%d", page), page)
	find := func(some []FigureAsk, again bool) bool {
		where := first
		if again {
			where = withAsking(ctx, page, true)
		}
		got, u, err := s.Reader.Locate(where, look, width, height, some)
		note(err)
		mu.Lock()
		defer mu.Unlock()
		spent.add(u)
		switch {
		case err == nil:
			boxes = append(boxes, got...)
		case stops(ctx, err) && ended == nil:
			ended = err
		}
		return err == nil || ended != nil
	}
	for some := range slices.Chunk(things, len(boxNames)) {
		wg.Go(func() {
			if find(some, false) {
				return
			}
			for half := range slices.Chunk(some, (len(some)+1)/2) {
				find(half, true)
			}
		})
	}
	wg.Wait()
	return boxes, spent, ended
}
