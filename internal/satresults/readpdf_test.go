package satresults

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// TestMain: ReadPDF starts this program again, which is the tests' own here.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == ReadCommand {
		if err := readChild(os.Stdin, os.Stdout, readMemory*raceRoom); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// papers are reports as they come: College Board's own, changed, saved again.
func papers() map[string]paper {
	out := map[string]paper{}
	for name, edit := range map[string]func(*paper){
		"good":               func(*paper) {},
		"a name drawn over":  func(p *paper) { p.overName = "Boshqa Bola" },
		"a second total":     func(p *paper) { p.overTotal = "1590" },
		"the same total":     func(p *paper) { p.overTotal = "1550" },
		"no locator":         func(p *paper) { p.locator = "—" },
		"printed again":      func(p *paper) { p.producer = "Microsoft: Print To PDF" },
		"redrawn smaller":    func(p *paper) { p.sizes = [2]float64{15, 9.5} },
		"no name or date":    func(p *paper) { p.name, p.admin = "", "" },
		"an unreadable date": func(p *paper) { p.admin = "SAT some day" },
		"no scores":          func(p *paper) { p.sizes = [2]float64{8, 8} },
		"compressed":         func(p *paper) { p.packed = true },
		"a large file":       func(p *paper) { p.drawing = strings.Repeat("10 10 20 20 re f\n", 7<<20/17/raceRoom) },
		"a large page":       func(p *paper) { p.drawing, p.packed = strings.Repeat("10 10 20 20 re f\n", 8<<20/17/raceRoom), true },
	} {
		p := goodPaper()
		edit(&p)
		out[name] = p
	}
	return out
}

// Reading in a process of its own changes nothing in what is read: every
// field, and the words when it isn't a report.
func TestReadApartReadsTheSame(t *testing.T) {
	for name, p := range papers() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data := fakePDF(p)
			want, wantErr := readPDF(data)
			got, err := ReadPDF(t.Context(), data)
			if !reflect.DeepEqual(got, want) || fmt.Sprint(err) != fmt.Sprint(wantErr) || errors.Is(err, ErrNotReport) != (wantErr != nil) {
				t.Errorf("got %+v, %v\nwant %+v, %v", got, err, want, wantErr)
			}
		})
	}
}

// loops is a report whose tree of pages holds itself: the library looks for
// the first page for ever.
func loops() []byte {
	return []byte(strings.Replace(string(fakePDF(goodPaper())), "/Kids [3 0 R]", "/Kids [2 0 R]", 1))
}

// Damaged and hostile files (the first ones as in the teachers' homework,
// internal/platform/pdfpages) end within the limits. The library alone goes
// round for ever on some, and on others ends the whole process, out of
// memory: the log says which were given up.
func TestDamagedFiles(t *testing.T) {
	const limit, deadline = 5 * time.Second, 30 * time.Second
	good := string(fakePDF(goodPaper()))
	xref := strings.Index(good, "xref\n")
	bomb := goodPaper()
	bomb.drawing, bomb.packed = strings.Repeat("q ", 32<<20), true
	for name, file := range map[string]string{
		"pages inside themselves":        string(loops()),
		"a table that goes on in itself": strings.Replace(good, "/Size", fmt.Sprintf("/Prev %d /Size", xref), 1),
		"a page's parent is itself": strings.Replace(strings.Replace(good, "/Parent 2 0 R", "/Parent 3 0 R", 1),
			"/Resources", "/Xesources", 1),
		"a table of billions": strings.Replace(good, "xref\n0 7", "xref\n2000000000 7", 1),
		"a page that unpacks": string(fakePDF(bomb)),
		"a false count":       strings.Replace(good, "/Count 1", "/Count 2000000000", 1),
		"below nothing":       strings.Replace(good, "/Count 1", "/Count -5", 1),
		"half of it":          good[:len(good)/2],
		"no table":            good[:xref],
		"a table far away":    strings.Replace(good, "startxref\n", "startxref\n99999999999", 1),
		"open brackets":       "%PDF-1.7\n1 0 obj\n" + strings.Repeat("<<[", 200_000),
		"a long stream":       strings.Replace(good, "/Length", "/Length 2147483647 /X", 1),
		"noise":               "%PDF-1.7\n" + strings.Repeat("\x00\xff\x13obj stream", 50_000),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if file == good {
				t.Fatal("not damaged")
			}
			ctx, cancel := context.WithTimeout(t.Context(), deadline)
			defer cancel()
			began := time.Now()
			_, err := readPDFWithin(ctx, []byte(file), limit)
			if ctx.Err() != nil {
				t.Fatalf("still at it after %s", deadline)
			}
			if !errors.Is(err, ErrNotReport) {
				t.Errorf("%v", err)
			}
			t.Logf("%s: %v", time.Since(began).Round(time.Millisecond), err)
		})
	}
}

// What isn't the file's doing isn't blamed on it: the bot tries again.
func TestReadNotTheFilesDoing(t *testing.T) {
	good := fakePDF(goodPaper())
	if _, err := readPDFWithin(t.Context(), good, 0); err == nil || errors.Is(err, ErrNotReport) {
		t.Errorf("no time to start: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := ReadPDF(ctx, loops()); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrNotReport) {
		t.Errorf("the bot is stopping: %v", err)
	}
}

// A damaged file is kept as unreadable, and the next one counts.
func TestIngestDamaged(t *testing.T) {
	s := NewService(testdb.New(t), fakeHH{})
	s.now = func() time.Time { return now }
	s.read = func(ctx context.Context, data []byte) (Report, error) { return readPDFWithin(ctx, data, 5*time.Second) }
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cert := func(msg int64, data []byte) Certificate {
		return Certificate{Source: SourceTelegram, ChatID: -1002603006385, MessageID: msg, SenderID: 555, SenderName: "Sanjar",
			PostedAt: now, Name: "report.pdf", Mime: "application/pdf", Data: data}
	}
	if got, err := s.Ingest(ctx, cert(1, loops())); err != nil || got.Post != PostUnreadable || got.Before {
		t.Fatalf("damaged: %+v %v", got, err)
	}
	if got, err := s.Ingest(ctx, cert(1, loops())); err != nil || got.Post != PostUnreadable || !got.Before {
		t.Errorf("read twice: %+v %v", got, err)
	}
	if got, err := s.Ingest(ctx, cert(2, fakePDF(goodPaper()))); err != nil || got.Post != PostNew || got.Status != StatusCounted {
		t.Errorf("the next: %+v %v", got, err)
	}
	// The reader didn't start: nothing is written down, so it is read again.
	s.read = func(context.Context, []byte) (Report, error) { return Report{}, errors.New("no more processes") }
	if _, err := s.Ingest(ctx, cert(3, loops())); err == nil {
		t.Error("the reader didn't start, and the file was taken as read")
	}
	s.read = ReadPDF
	late := goodPaper()
	late.locator, late.admin, late.testedOn = "4100000009", "SAT May 2, 2026", "May 2, 2026"
	if got, err := s.Ingest(ctx, cert(3, fakePDF(late))); err != nil || got.Before {
		t.Errorf("again: %+v %v", got, err)
	}
}
