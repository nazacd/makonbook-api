package pdfpages

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tetratelabs/wazero"

	"github.com/nazacd/makonbook-api/internal/platform/typeset"
)

// cache: the module is compiled once for all the tests.
var cache = wazero.NewCompilationCache()

// samplePDF is a PDF of n pages, each with its number and a box, w by h points.
func samplePDF(n, w, h int) []byte {
	var out bytes.Buffer
	var at []int
	obj := func(s string) {
		at = append(at, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(at), s)
	}
	out.WriteString("%PDF-1.4\n")
	var kids []string
	for i := range n {
		kids = append(kids, fmt.Sprintf("%d 0 R", 4+2*i))
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] >>", n, strings.Join(kids, " ")))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i := range n {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> >> >>", w, h, 5+2*i))
		body := fmt.Sprintf("BT /F1 24 Tf 50 %d Td (%d. What is %d + 2?) Tj ET\n0 0 0 rg 50 50 %d 40 re f", h-80, i+1, i, 40*(i+1))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(body), body))
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, x := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", x)
	}
	fmt.Fprintf(&out, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF", len(at)+1, start)
	return out.Bytes()
}

func TestBuiltin(t *testing.T) {
	ctx := t.Context()
	b := &Builtin{cache: cache}
	defer b.Close()
	pdf := samplePDF(3, 612, 792)
	if n, err := b.Pages(ctx, pdf); err != nil || n != 3 {
		t.Fatalf("pages: %d %v", n, err)
	}
	imgs, err := b.Render(ctx, pdf, []int{1, 3}, 150)
	if err != nil || len(imgs) != 2 {
		t.Fatalf("render: %d %v", len(imgs), err)
	}
	dark := func(page []byte) int {
		img, err := png.Decode(bytes.NewReader(page))
		if err != nil {
			t.Fatal(err)
		}
		if w, h := img.Bounds().Dx(), img.Bounds().Dy(); w < 1274 || w > 1276 || h < 1649 || h > 1652 {
			t.Fatalf("size: %v", img.Bounds())
		}
		n := 0
		for y := 0; y < 1650; y += 5 {
			for x := 0; x < 1275; x += 5 {
				if r, _, _, _ := img.At(x, y).RGBA(); r < 0x4000 {
					n++
				}
			}
		}
		return n
	}
	if a, c := dark(imgs[1]), dark(imgs[3]); a == 0 || c < 2*a {
		t.Fatalf("drawn: page 1 has %d dark points, page 3 %d", a, c)
	}
	part, err := b.Extract(ctx, pdf, 2, 3)
	if err != nil || !bytes.HasPrefix(part, []byte("%PDF-")) {
		t.Fatalf("extract: %v", err)
	}
	if n, err := b.Pages(ctx, part); err != nil || n != 2 {
		t.Fatalf("the part's pages: %d %v", n, err)
	}

	// A file that isn't a PDF, then a page of 200 inches: drawn smaller.
	if _, err := b.Pages(ctx, []byte("%PDF-1.4 nothing more")); !errors.Is(err, ErrBadPDF) {
		t.Fatalf("damaged: %v", err)
	}
	big, err := b.Render(ctx, samplePDF(1, 14400, 14400), []int{1}, 300)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(big[1])); err != nil || cfg.Width*cfg.Height > maxPixels {
		t.Fatalf("a huge page: %+v %v", cfg, err)
	}
	if _, err := b.Render(ctx, pdf, []int{9}, 150); !errors.Is(err, ErrBadPDF) {
		t.Fatalf("no such page: %v", err)
	}
}

func TestTools(t *testing.T) {
	ctx := t.Context()
	b := &Builtin{cache: cache}
	defer b.Close()
	pdf := samplePDF(2, 612, 792)
	for name, c := range map[string]*typeset.Client{"none": nil, "no address": {}, "down": {URL: "http://127.0.0.1:1"}} {
		if n, err := (&Tools{Typesetter: c, Builtin: b}).Pages(ctx, pdf); err != nil || n != 2 {
			t.Errorf("%s: %d %v", name, n, err)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/info" {
			_, _ = w.Write([]byte(`{"pages": 7}`))
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"error": "the PDF couldn't be read"}`))
	}))
	defer srv.Close()
	tools := &Tools{Typesetter: &typeset.Client{URL: srv.URL}, Builtin: b}
	if n, err := tools.Pages(ctx, pdf); err != nil || n != 7 {
		t.Errorf("the typesetter's answer: %d %v", n, err)
	}
	if _, err := tools.Render(ctx, pdf, []int{1}, 150); !errors.Is(err, ErrBadPDF) {
		t.Errorf("the typesetter can't read it: %v", err)
	}
}
