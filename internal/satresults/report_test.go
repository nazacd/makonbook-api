package satresults

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// paper is a made-up score report: what fakePDF draws.
type paper struct {
	name, admin, testedOn, locator string
	total, rw, math                int
	ranges                         [3][2]int // total, RW, math
	producer, creator, title       string
	sizes                          [2]float64 // the total's and the sections' type
	overName, overTotal            string     // text drawn over the name, a second total
	drawing                        string     // drawn before the text
	packed                         bool       // the page is compressed
}

func goodPaper() paper {
	return paper{name: "Testbek Sinovov", admin: "SAT March 14, 2026", testedOn: "Mar 14, 2026", locator: "4100000001",
		total: 1550, rw: 750, math: 800, ranges: [3][2]int{{1510, 1590}, {720, 780}, {770, 800}},
		producer: "pdf-lib (https://github.com/Hopding/pdf-lib)", creator: "Chromium", title: "Your SAT Score Report",
		sizes: [2]float64{19.5, 11.7}}
}

// fakePDF draws a one-page report the way College Board's lays out its
// text: the header lines, then each score above its range.
func fakePDF(p paper) []byte {
	var c strings.Builder
	c.WriteString(p.drawing)
	text := func(size, x, y float64, s string) {
		fmt.Fprintf(&c, "BT /F1 %.1f Tf %.1f %.1f Td (%s) Tj ET\n", size, x, y, s)
	}
	text(9, 400, 760, "Name: "+p.name)
	text(9, 400, 748, "Test administration: "+p.admin)
	text(9, 400, 736, "Tested on: "+p.testedOn)
	text(9, 400, 724, "Record Locator: "+p.locator)
	text(p.sizes[0], 50, 600, fmt.Sprint(p.total))
	if p.overTotal != "" {
		text(p.sizes[0], 50, 600, p.overTotal)
	}
	text(5, 50, 585, fmt.Sprintf("Score Range: %d-%d", p.ranges[0][0], p.ranges[0][1]))
	text(p.sizes[1], 50, 550, fmt.Sprint(p.rw))
	text(5, 50, 540, fmt.Sprintf("Your Score Range: %d-%d", p.ranges[1][0], p.ranges[1][1]))
	text(p.sizes[1], 50, 500, fmt.Sprint(p.math))
	text(5, 50, 490, fmt.Sprintf("Your Score Range: %d-%d", p.ranges[2][0], p.ranges[2][1]))
	if p.overName != "" { // an editor draws its text last, over the page's own
		text(9, 430, 760, p.overName)
	}
	stream, filter := c.String(), ""
	if p.packed {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		_, _ = w.Write([]byte(stream)) // to memory
		_ = w.Close()
		stream, filter = z.String()+"\n", " /Filter /FlateDecode"
	}

	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d%s >>\nstream\n%sendstream", len(stream), filter, stream),
		fmt.Sprintf("<< /Producer (%s) /Creator (%s) /Title (%s) /CreationDate (D:20260330120000Z) >>", p.producer, p.creator, p.title),
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Info 6 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func TestReadPDF(t *testing.T) {
	rep, err := ReadPDF(t.Context(), fakePDF(goodPaper()))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Name != "Testbek Sinovov" || !rep.TestDate.Equal(time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC)) || rep.Locator != "4100000001" ||
		rep.Total != 1550 || rep.ReadingWriting != 750 || rep.Math != 800 || rep.MathRange != [2]int{770, 800} {
		t.Fatalf("read: %+v", rep)
	}
	if v, why := rep.Check(now); v != Original {
		t.Fatalf("original: %s %v", v, why)
	}
}

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*paper)
		want Validity
		says string
	}{
		{"a total that isn't the sum", func(p *paper) { p.total = 1580; p.ranges[0] = [2]int{1540, 1600} }, Inconsistent, "isn't 750 + 800"},
		{"a score outside its range", func(p *paper) { p.rw = 760; p.total = 1560; p.ranges[1] = [2]int{690, 750} }, Inconsistent, "outside its printed range"},
		{"a name drawn over", func(p *paper) { p.overName = "Boshqa Bola" }, Inconsistent, "drawn over"},
		{"a second total on the first", func(p *paper) { p.overTotal = "1590" }, Inconsistent, "drawn over"},
		{"a test still to come", func(p *paper) { p.admin = "SAT March 13, 2027"; p.testedOn = "Mar 13, 2027" }, Inconsistent, "still to come"},
		{"no record locator", func(p *paper) { p.locator = "—" }, Inconsistent, "no record locator"},
		{"printed again", func(p *paper) { p.producer = "Microsoft: Print To PDF" }, Resaved, "Microsoft"},
		{"redrawn smaller", func(p *paper) { p.sizes = [2]float64{15, 9.5} }, Resaved, "another size"},
	} {
		p := goodPaper()
		c.edit(&p)
		rep, err := ReadPDF(t.Context(), fakePDF(p))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		v, why := rep.Check(now)
		if v != c.want || !strings.Contains(strings.Join(why, "; "), c.says) {
			t.Errorf("%s: %s %q", c.name, v, why)
		}
	}
}

func TestNotReport(t *testing.T) {
	p := goodPaper()
	p.name, p.admin = "", ""
	for name, data := range map[string][]byte{"no name": fakePDF(p), "not a PDF": []byte("hello"), "empty": nil} {
		if _, err := ReadPDF(t.Context(), data); !errors.Is(err, ErrNotReport) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
