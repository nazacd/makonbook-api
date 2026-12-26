package satresults

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
	"golang.org/x/text/unicode/norm"
)

// Report is what a College Board SAT score report says (spec 37.2), read
// from the PDF the student downloads from College Board.
type Report struct {
	Name           string    `json:"name"`
	Administration string    `json:"administration"` // "SAT June 7, 2025"
	TestDate       time.Time `json:"test_date"`      // the administration's date
	TestedOn       time.Time `json:"tested_on"`      // zero when unreadable
	Locator        string    `json:"record_locator"` // one per sitting
	Total          int       `json:"total"`
	ReadingWriting int       `json:"reading_writing"`
	Math           int       `json:"math"`
	// Overdrawn: text drawn over College Board's (more scores than a
	// report has, a name drawn twice): someone changed the report.
	Overdrawn bool `json:"-"`
	// Standard: drawn at College Board's sizes (a file printed again is
	// often scaled).
	Standard   bool   `json:"-"`
	TotalRange [2]int `json:"-"`
	RWRange    [2]int `json:"-"`
	MathRange  [2]int `json:"-"`
	// The file itself: College Board's download is a one-page PDF made by
	// Chromium and finished with pdf-lib, titled "Your SAT Score Report".
	Producer string    `json:"-"`
	Creator  string    `json:"-"`
	Title    string    `json:"-"`
	Created  time.Time `json:"-"`
	Pages    int       `json:"-"`
}

// ErrNotReport: the PDF can't be read, or isn't an SAT score report.
var ErrNotReport = errors.New("not an SAT score report")

// MaxFileSize is the largest file read; College Board's are about 60 KB.
const MaxFileSize = 8 << 20

// readPDF reads a score report in this process. A damaged file can keep it
// busy for ever or end the process: ReadPDF is what the rest calls. A PDF
// that isn't a report, or has no text, is ErrNotReport.
func readPDF(data []byte) (rep Report, err error) {
	if len(data) > MaxFileSize {
		return Report{}, fmt.Errorf("%w: the file is too large", ErrNotReport)
	}
	defer func() { // the PDF reader panics on some broken files
		if p := recover(); p != nil {
			rep, err = Report{}, fmt.Errorf("%w: unreadable PDF", ErrNotReport)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Report{}, fmt.Errorf("%w: unreadable PDF", ErrNotReport)
	}
	info := r.Trailer().Key("Info")
	rep.Producer = strings.TrimSpace(info.Key("Producer").Text())
	rep.Creator = strings.TrimSpace(info.Key("Creator").Text())
	rep.Title = strings.TrimSpace(info.Key("Title").Text())
	rep.Created = pdfDate(info.Key("CreationDate").Text())
	rep.Pages = r.NumPage()
	if rep.Pages < 1 {
		return Report{}, fmt.Errorf("%w: no pages", ErrNotReport)
	}
	lines := pageLines(r.Page(1))
	if err := rep.parse(lines); err != nil {
		return Report{}, err
	}
	return rep, nil
}

// line is the text at one height of the page, in one size.
type line struct {
	y, size float64
	text    string
	runs    int // runs of letters drawn on it
	back    int // times the pen went back over letters already drawn
}

// pageLines puts a page's letters back into lines, top to bottom. Letters
// come in the order they were drawn, in runs; a file saved again (printed
// from a phone) gives every letter of a run the run's position, so runs are
// kept whole and only ordered among themselves. College Board's PDF has its
// spaces as letters, so none are guessed from gaps.
func pageLines(p pdf.Page) []line {
	type run struct {
		x, y, size float64
		lastX      float64
		back       int
		text       strings.Builder
	}
	var runs []*run
	for _, t := range p.Content().Text {
		if len(runs) > 0 {
			if r := runs[len(runs)-1]; math.Abs(t.Y-r.y) <= 1.5 && math.Abs(t.FontSize-r.size) <= 3 {
				if t.X < r.lastX-2 {
					r.back++
				}
				r.lastX = t.X
				r.text.WriteString(t.S)
				continue
			}
		}
		r := &run{x: t.X, y: t.Y, size: t.FontSize, lastX: t.X}
		r.text.WriteString(t.S)
		runs = append(runs, r)
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if math.Abs(runs[i].y-runs[j].y) > 1.5 {
			return runs[i].y > runs[j].y
		}
		return runs[i].x < runs[j].x
	})
	var out []line
	for _, r := range runs {
		text := norm.NFKC.String(strings.ReplaceAll(r.text.String(), "\uFFFD", ""))
		if n := len(out); n > 0 && math.Abs(out[n-1].y-r.y) <= 1.5 && math.Abs(out[n-1].size-r.size) <= 3 {
			out[n-1].text += text
			out[n-1].runs++
			out[n-1].back += r.back
			continue
		}
		out = append(out, line{y: r.y, size: r.size, text: text, runs: 1, back: r.back})
	}
	for i := range out {
		out[i].text = strings.TrimSpace(out[i].text)
	}
	return out
}

var (
	reName     = regexp.MustCompile(`^Name:\s*(.+)$`)
	reAdmin    = regexp.MustCompile(`^Test\s*administration:\s*(.+)$`)
	reTestedOn = regexp.MustCompile(`^Tested\s*on:\s*(.+)$`)
	reLocator  = regexp.MustCompile(`^Record\s*Locator:\s*(\S+)`)
	reNumber   = regexp.MustCompile(`^\d{3,4}$`)
	reTwo      = regexp.MustCompile(`^\d{6,8}$`) // two scores drawn on one spot
	reRange    = regexp.MustCompile(`Score\s*Range:\s*(\d{3,4})\s*[-–]\s*(\d{3,4})`)
	reDay      = regexp.MustCompile(`([A-Za-z]+)\.?\s*(\d{1,2}),\s*(\d{4})`)
	reCamel    = regexp.MustCompile(`([a-z])([A-Z])`)
	reSpaces   = regexp.MustCompile(`\s+`)

	reLocatorOK = regexp.MustCompile(`^\d{10}$`)
)

func (rep *Report) parse(lines []line) error {
	// College Board's own file draws each line at the top in one piece; on
	// one that is it (its name and sizes), a second piece is text drawn over
	// it.
	pieces := false
	header := func(l line) {
		if l.runs > 1 {
			pieces = true
		}
	}
	for _, l := range lines {
		t := strings.TrimSpace(reSpaces.ReplaceAllString(l.text, " "))
		if m := reName.FindStringSubmatch(t); m != nil && rep.Name == "" {
			rep.Name = strings.TrimSpace(m[1])
			header(l)
		} else if m := reAdmin.FindStringSubmatch(t); m != nil && rep.Administration == "" {
			rep.Administration = strings.TrimSpace(m[1])
			header(l)
		} else if m := reTestedOn.FindStringSubmatch(t); m != nil {
			rep.TestedOn = parseDay(m[1])
			header(l)
		} else if m := reLocator.FindStringSubmatch(t); m != nil && rep.Locator == "" {
			rep.Locator = m[1]
			header(l)
		}
	}
	// A report printed from Firefox loses its spaces: NurmukhammadMMirzayev.
	if !strings.Contains(rep.Name, " ") {
		rep.Name = reCamel.ReplaceAllString(rep.Name, "$1 $2")
	}
	if rep.Name == "" || rep.Administration == "" {
		return fmt.Errorf("%w: no name or test date on it", ErrNotReport)
	}
	rep.TestDate = parseDay(rep.Administration)
	if rep.TestDate.IsZero() {
		return fmt.Errorf("%w: unreadable test date %q", ErrNotReport, rep.Administration)
	}

	// The scores are the numbers that stand alone: the total in the largest
	// type (19.5 pt), the two sections in the next size (11.7 pt), Reading
	// and Writing above Math. Any more of them were drawn over these.
	type num struct {
		v       int
		y, size float64
	}
	var nums []num
	for _, l := range lines {
		if l.size < 9 {
			continue
		}
		t := strings.ReplaceAll(strings.ReplaceAll(l.text, " ", ""), "\n", "")
		switch {
		case reNumber.MatchString(t):
			v, _ := strconv.Atoi(t)
			nums = append(nums, num{v, l.y, l.size})
		case reTwo.MatchString(t):
			rep.Overdrawn = true
			v, _ := strconv.Atoi(t[:len(t)/2])
			nums = append(nums, num{v, l.y, l.size})
		}
	}
	if len(nums) != 3 {
		rep.Overdrawn = rep.Overdrawn || len(nums) > 3
	}
	closest := func(size float64, n int) []num {
		c := append([]num(nil), nums...)
		sort.SliceStable(c, func(i, j int) bool { return math.Abs(c[i].size-size) < math.Abs(c[j].size-size) })
		if len(c) > n {
			c = c[:n]
		}
		return c
	}
	if len(nums) < 3 {
		return fmt.Errorf("%w: no scores on it", ErrNotReport)
	}
	total := closest(19.5, 1)[0]
	var sections []num
	for _, n := range closest(11.7, len(nums)) {
		if n != total && n.v <= 800 && len(sections) < 2 && (len(sections) == 0 || math.Abs(sections[0].y-n.y) > 5) {
			sections = append(sections, n)
		}
	}
	if len(sections) != 2 {
		return fmt.Errorf("%w: no section scores on it", ErrNotReport)
	}
	sort.SliceStable(sections, func(i, j int) bool { return sections[i].y > sections[j].y })
	rep.Total, rep.ReadingWriting, rep.Math = total.v, sections[0].v, sections[1].v
	rep.Standard = math.Abs(total.size-19.5) < 0.3 && math.Abs(sections[0].size-11.7) < 0.3
	if pieces && rep.own() && rep.Standard {
		rep.Overdrawn = true
	}

	var all strings.Builder
	for _, l := range lines {
		all.WriteString(strings.ReplaceAll(l.text, "\n", " "))
		all.WriteByte('\n')
	}
	ranges := reRange.FindAllStringSubmatch(all.String(), -1)
	pick := func(i int) [2]int {
		if i >= len(ranges) {
			return [2]int{}
		}
		a, _ := strconv.Atoi(ranges[i][1])
		b, _ := strconv.Atoi(ranges[i][2])
		return [2]int{a, b}
	}
	rep.TotalRange, rep.RWRange, rep.MathRange = pick(0), pick(1), pick(2)
	return nil
}

// parseDay reads "SAT June 7, 2025", "Jun 7, 2025" or "SATAugust22,2026".
func parseDay(s string) time.Time {
	m := reDay.FindStringSubmatch(strings.TrimPrefix(strings.TrimSpace(s), "SAT"))
	if m == nil {
		return time.Time{}
	}
	for _, layout := range []string{"January 2 2006", "Jan 2 2006"} {
		if t, err := time.Parse(layout, m[1]+" "+m[2]+" "+m[3]); err == nil {
			return t
		}
	}
	return time.Time{}
}

// pdfDate reads a PDF date (D:20250620112203Z or D:20250620112203+05'00').
func pdfDate(s string) time.Time {
	s = strings.TrimPrefix(strings.TrimSpace(s), "D:")
	if len(s) < 14 {
		return time.Time{}
	}
	t, err := time.Parse("20060102150405", s[:14])
	if err != nil {
		return time.Time{}
	}
	return t
}

// Validity is what the file says about itself (spec 37.2). College Board
// offers no way to check a report, so a valid one is an unchanged College
// Board download whose numbers agree with each other.
type Validity string

const (
	// Original: College Board's own file, numbers consistent.
	Original Validity = "original"
	// Resaved: the numbers agree but the file was saved again (printed from
	// a phone, opened and exported), so it may have been changed. Counted
	// for the history only: the collector takes originals.
	Resaved Validity = "resaved"
	// Inconsistent: the numbers don't agree (a total that isn't the sum, a
	// score outside its printed range): it was edited.
	Inconsistent Validity = "inconsistent"
	// Picture: a photo or screenshot, read by a person (the history only).
	Picture Validity = "picture"
)

// Check says whether the report is College Board's own file and whether
// its numbers agree, with what is wrong in words.
func (rep Report) Check(now time.Time) (Validity, []string) {
	var wrong []string
	if rep.Overdrawn {
		wrong = append(wrong, "text was drawn over the report's own (a name or scores changed)")
	}
	if rep.Total != rep.ReadingWriting+rep.Math {
		wrong = append(wrong, fmt.Sprintf("the total %d isn't %d + %d", rep.Total, rep.ReadingWriting, rep.Math))
	}
	for _, s := range []struct {
		what   string
		v      int
		r      [2]int
		lo, hi int
	}{
		{"Reading and Writing", rep.ReadingWriting, rep.RWRange, 200, 800},
		{"Math", rep.Math, rep.MathRange, 200, 800},
		{"the total", rep.Total, rep.TotalRange, 400, 1600},
	} {
		switch {
		case s.v < s.lo || s.v > s.hi || s.v%10 != 0:
			wrong = append(wrong, fmt.Sprintf("%s %d isn't an SAT score", s.what, s.v))
		case s.r != [2]int{} && (s.v < s.r[0] || s.v > s.r[1]):
			wrong = append(wrong, fmt.Sprintf("%s %d is outside its printed range %d to %d", s.what, s.v, s.r[0], s.r[1]))
		}
	}
	if !reLocatorOK.MatchString(rep.Locator) {
		wrong = append(wrong, "no record locator")
	}
	switch {
	case rep.TestDate.Before(time.Date(2023, 3, 1, 0, 0, 0, 0, time.UTC)):
		wrong = append(wrong, "a test date before the digital SAT")
	case rep.TestDate.After(now):
		wrong = append(wrong, "a test date still to come")
	}
	if !rep.TestedOn.IsZero() && (rep.TestedOn.Before(rep.TestDate) || rep.TestedOn.After(rep.TestDate.AddDate(0, 0, 30))) {
		wrong = append(wrong, "tested on a day that doesn't fit the administration")
	}
	if !rep.Created.IsZero() && rep.Created.Before(rep.TestDate) {
		wrong = append(wrong, "the file is older than the test")
	}
	if len(wrong) > 0 {
		return Inconsistent, wrong
	}
	if rep.Pages != 1 || !rep.own() || !rep.Standard {
		return Resaved, []string{"not College Board's own file: it was saved again" + savedBy(rep)}
	}
	return Original, nil
}

// own: the file says it is College Board's download.
func (rep Report) own() bool {
	return strings.HasPrefix(rep.Producer, "pdf-lib") && rep.Creator == "Chromium" && rep.Title == "Your SAT Score Report"
}

func savedBy(rep Report) string {
	switch {
	case rep.Producer != "" && !strings.HasPrefix(rep.Producer, "pdf-lib"):
		return " (" + shorten(rep.Producer, 60) + ")"
	case rep.Creator != "" && rep.Creator != "Chromium":
		return " (" + shorten(rep.Creator, 60) + ")"
	case !rep.Standard:
		return " (redrawn at another size)"
	}
	return ""
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
