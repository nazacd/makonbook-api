package ownhomework

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/pdfpages"
)

// twoPages is a PDF of two pages with text and a black box, as a teacher's
// word processor makes one. The pages are A6: at the resolution they are cut
// from they are still wider than a light page, with a quarter of A4's pixels.
func twoPages() []byte {
	var out bytes.Buffer
	var at []int
	obj := func(s string) {
		at = append(at, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", len(at), s)
	}
	out.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj("<< /Type /Pages /Count 2 /Kids [4 0 R 6 0 R] >>")
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i := range 2 {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 298 421] /Contents %d 0 R /Resources << /Font << /F1 3 0 R >> >> >>", 5+2*i))
		c := fmt.Sprintf("0.5 0 0 0.5 0 0 cm BT /F1 18 Tf 50 760 Td (%d. What is %d + 2?) Tj ET 0 0 0 rg 80 560 200 90 re f", i+1, i)
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(c), c))
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(at)+1)
	for _, x := range at {
		fmt.Fprintf(&out, "%010d 00000 n \n", x)
	}
	fmt.Fprintf(&out, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF", len(at)+1, start)
	return out.Bytes()
}

// A real PDF read with no typesetter on the server: its pages counted and
// drawn, the questions and the picture cut out of them.
func TestImportWithoutTypesetter(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	b := &pdfpages.Builtin{}
	defer b.Close()
	w.svc.WithReader(w.reader, &pdfpages.Tools{Builtin: b})
	status, set := w.upload(w.teacher, 1, twoPages())
	if status != 201 {
		t.Fatalf("uploaded: %d %v", status, set)
	}
	w.work()
	id := set["id"].(string)
	if x := w.do(200, "GET", base+"/sets/"+id, w.teacher, nil); x["state"] != "check" || x["questions"] != 6.0 || obj(x["file"])["pages"] != 2.0 {
		t.Fatalf("read: %v", x)
	}
	if x := w.do(200, "GET", base+"/sets/"+id+"/pages/1", w.teacher, nil); obj(x["image"])["width"] != 1100.0 {
		t.Errorf("page: %v", x)
	}
	for _, k := range w.store.under(setPrefix) {
		if strings.HasSuffix(k, ".pdf") || strings.HasSuffix(k, ".png") {
			continue
		}
		img, err := jpeg.Decode(bytes.NewReader(w.store.objs[k]))
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if n := len(w.store.objs[k]); n > 300<<10 || img.Bounds().Dx() > 1100 {
			t.Errorf("%s: %d bytes, %v", k, n, img.Bounds())
		}
	}
	if n := len(w.store.under(setPrefix)); n != 1+2+5+2 { // the PDF, the pages, five questions, the picture sharp and light
		t.Errorf("%d files: %v", n, w.store.under(setPrefix))
	}
}
