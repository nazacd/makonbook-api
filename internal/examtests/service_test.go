package examtests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/platform/typeset"
)

// memStore is the bucket, in memory.
type memStore struct {
	mu   sync.Mutex
	objs map[string][]byte
}

func (m *memStore) GetUpTo(_ context.Context, key string, _ int64) (r2.Object, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objs[key]
	if !ok {
		return r2.Object{}, r2.ErrNotFound
	}
	return r2.Object{Body: b}, nil
}

func (m *memStore) Put(_ context.Context, key string, body []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objs[key] = append([]byte(nil), body...)
	return nil
}

func (m *memStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objs, key)
	return nil
}

func (m *memStore) has(prefix string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k := range m.objs {
		if strings.HasPrefix(k, prefix) {
			n++
		}
	}
	return n
}

func whitePNG(w, h int) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(w/2, h/2, color.Black)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// fakeTypesetter answers like cmd/typesetter; failCompile makes LaTeX fail.
func fakeTypesetter(t *testing.T, compiled *[]string, failCompile *bool) *typeset.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/compile":
			var in struct {
				Main  string            `json:"main"`
				Files map[string][]byte `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			if *failCompile {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"error":"LaTeX failed","log":"./booklet.tex:12: Undefined control sequence."}`))
				return
			}
			*compiled = append(*compiled, in.Main+" "+strconv.Itoa(len(in.Files)))
			_, _ = w.Write([]byte("%PDF-1.5 " + in.Main))
		case "/info":
			_, _ = w.Write([]byte(`{"pages": 12}`))
		case "/pages":
			dpi, _ := strconv.Atoi(r.URL.Query().Get("dpi"))
			out := map[string][]byte{}
			for _, p := range strings.Split(r.URL.Query().Get("pages"), ",") {
				out[p] = whitePNG(dpi*85/10, dpi*11)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"images": out})
		case "/extract":
			_, _ = w.Write([]byte("%PDF-1.5 pages " + r.URL.Query().Get("first") + "-" + r.URL.Query().Get("last")))
		case "/svg":
			_, _ = w.Write(whitePNG(300, 200))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return &typeset.Client{URL: srv.URL}
}

// fakeReader is Claude: a test of two modules, a key, a figure, and two
// solutions that disagree on question 2.
type fakeReader struct {
	mu     sync.Mutex
	solves map[string]int
	fail   string // a step that fails once
	short  int    // reads of module 1 that come back with one empty question
}

func (f *fakeReader) Model() string { return "fake" }

func (f *fakeReader) failing(step string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail == step {
		f.fail = ""
		return errors.New("claude: 529 overloaded")
	}
	return nil
}

func (f *fakeReader) Outline(_ context.Context, pdf []byte, pages int, subject string) (Outline, Usage, error) {
	if err := f.failing("outline"); err != nil {
		return Outline{}, Usage{}, err
	}
	return Outline{Modules: []OutlineModule{
		{Title: "Module 1", Minutes: 35, Directions: "Solve each problem.", First: 2, Last: 5, Questions: 2},
		{Title: "Module 2", Minutes: 35, First: 6, Last: 10, Questions: 1},
	}, KeyFirst: 11, KeyLast: 12}, Usage{In: 1000, Out: 100}, nil
}

func (f *fakeReader) ReadModule(_ context.Context, pdf []byte, in ModuleInput) ([]ReadQuestion, Usage, error) {
	if err := f.failing("read"); err != nil {
		return nil, Usage{}, err
	}
	f.mu.Lock()
	short := in.Module == 1 && f.short > 0
	if short {
		f.short--
	}
	f.mu.Unlock()
	if short {
		return []ReadQuestion{{Number: 1, Type: "mcq", Page: 1, Unclear: "The pages look blank."}}, Usage{In: 5000, Out: 50}, nil
	}
	if in.Module == 1 {
		return []ReadQuestion{
			{Number: 2, Type: "mcq", Stem: `What is \(2 + 2\)?`, Choices: []ReadChoice{{"A", "3"}, {"B", "4"}, {"C", "5"}, {"D", "6"}}, Page: 1},
			{Number: 1, Type: "mcq", Stem: "The graph shows a line.\n\n![A line](fig:graph)\n\nWhat is its slope?",
				Choices: []ReadChoice{{"A", "1"}, {"B", "2"}, {"C", "3"}, {"D", "4"}}, Figures: []ReadFigure{{Name: "graph", Alt: "A line", Page: 2}}, Page: 1},
		}, Usage{In: 5000, Out: 900}, nil
	}
	return []ReadQuestion{{Number: 1, Type: "grid_in", Stem: "What is half of 1?", Page: 1, Unclear: "a smudge"}}, Usage{}, nil
}

func (f *fakeReader) ReadKey(_ context.Context, pdf []byte, modules []OutlineModule) ([]KeyAnswer, Usage, error) {
	return []KeyAnswer{{Module: 1, Number: 1, Answer: "B"}, {Module: 1, Number: 2, Answer: "B"}, {Module: 2, Number: 1, Answer: "1/2"}}, Usage{}, nil
}

func (f *fakeReader) Locate(_ context.Context, page []byte, w, h int, figs []FigureAsk) ([]FigureBox, Usage, error) {
	out := []FigureBox{}
	for _, a := range figs {
		out = append(out, FigureBox{Name: a.Name, Found: true, X0: w / 4, Y0: h / 4, X1: w / 2, Y1: h / 2})
	}
	return out, Usage{}, nil
}

func (f *fakeReader) Redraw(_ context.Context, cut []byte, alt string) (string, Usage, error) {
	return `<svg viewBox="0 0 10 10" onload="alert(1)"><script>alert(1)</script><line x1="0" y1="10" x2="10" y2="0" stroke="black"/></svg>`, Usage{}, nil
}

func (f *fakeReader) Compare(_ context.Context, cut, drawn []byte) (bool, string, Usage, error) {
	return true, "Matches the original.", Usage{}, nil
}

func (f *fakeReader) Solve(_ context.Context, in SolveInput) (SolveOutput, Usage, error) {
	f.mu.Lock()
	f.solves[in.Stem]++
	n := f.solves[in.Stem]
	f.mu.Unlock()
	out := SolveOutput{Solution: "Because.", Domain: "Algebra", Skill: "Linear functions", Difficulty: "easy"}
	switch {
	case strings.Contains(in.Stem, "slope"):
		out.Answer = "B"
		if len(in.Figures) != 1 {
			out.Answer = "no figure"
		}
	case strings.Contains(in.Stem, "2 + 2"):
		out.Answer = []string{"B", "C"}[(n-1)%2] // the two solutions disagree
	default:
		out.Answer = ".5"
	}
	return out, Usage{In: 800, Out: 400}, nil
}

func setup(t *testing.T) (*Service, *memStore, *fakeReader, *[]string, *bool) {
	t.Helper()
	pool := testdb.New(t)
	store := &memStore{objs: map[string][]byte{}}
	var compiled []string
	fail := false
	reader := &fakeReader{solves: map[string]int{}}
	svc := NewService(pool, store, nil, fakeTypesetter(t, &compiled, &fail), nil).WithReader(reader)
	return svc, store, reader, &compiled, &fail
}

func stateCode(err error) string {
	var s *StateError
	if errors.As(err, &s) {
		return s.Code
	}
	return ""
}

func isInput(err error) bool {
	var in *InputError
	return errors.As(err, &in)
}

func runAll(t *testing.T, svc *Service, kind string) {
	t.Helper()
	for range 10 {
		ran, err := svc.RunNext(t.Context(), kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !ran {
			return
		}
	}
	t.Fatalf("%s jobs never ended", kind)
}

func TestImportReviewApprove(t *testing.T) {
	svc, store, reader, compiled, fail := setup(t)
	ctx := t.Context()

	if _, err := svc.Import(ctx, "Nodira", ImportInput{Subject: "math"}, []byte("not a pdf")); !isInput(err) {
		t.Fatalf("not a PDF: %v", err)
	}
	if _, err := svc.Import(ctx, "Nodira", ImportInput{Subject: "art"}, []byte("%PDF-1.5")); !isInput(err) {
		t.Fatalf("no subject: %v", err)
	}
	reader.fail = "read"
	d, err := svc.Import(ctx, "Nodira", ImportInput{Subject: "math", Name: "C:\\tests\\October Math.pdf", Kinds: []string{"midterm", "monthly"}}, []byte("%PDF-1.5 original"))
	if err != nil {
		t.Fatal(err)
	}
	if d.State != StateImporting || d.Title != "October Math" || !slices.Equal(d.Kinds, []string{"monthly", "midterm"}) ||
		d.Job == nil || d.Job.Kind != "import" || !d.Files.Original || *d.Files.OriginalPages != 12 || !strings.HasPrefix(d.Code, "M-") {
		t.Fatalf("imported: %+v", d)
	}
	if _, err := svc.SaveMeta(ctx, d.ID, MetaInput{Code: "X", Title: "X", Subject: "math"}); stateCode(err) != CodeBusy {
		t.Fatalf("edit while importing: %v", err)
	}

	// The read fails once: the test is failed, then tried again from there.
	runAll(t, svc, "import")
	if d, _ = svc.Test(ctx, d.ID); d.State != StateFailed || d.Job == nil || d.Job.Error == nil || len(d.Modules) != 2 {
		t.Fatalf("failed: %+v %+v", d, d.Job)
	}
	if d, err = svc.Retry(ctx, d.ID); err != nil || d.State != StateImporting {
		t.Fatalf("retry: %v %+v", err, d)
	}
	runAll(t, svc, "import")
	d, err = svc.Test(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d.State != StateReview || len(d.Questions) != 3 || d.Counts.Flagged != 2 || !d.Files.Booklet || !d.Files.Key || d.Files.Stale {
		t.Fatalf("read: %+v counts %+v files %+v", d.State, d.Counts, d.Files)
	}
	if len(*compiled) != 2 || !strings.HasPrefix((*compiled)[0], "booklet.tex 3") { // the shield, the figure's SVG, the LaTeX
		t.Fatalf("compiled: %v", *compiled)
	}
	q1, q2, q3 := d.Questions[0], d.Questions[1], d.Questions[2]
	// Module 1 in its printed order; the figure cut, redrawn (cleaned) and used.
	if !strings.Contains(q1.Stem, "slope") || q1.Module != 1 || *q1.Correct != "B" || len(q1.Flags) != 0 || len(q1.Solves) != 2 || q1.Explanation != "Because." {
		t.Fatalf("question 1: %+v", q1)
	}
	f := q1.Figures[0]
	if f.Cut == "" || f.Redrawn == "" || f.Key != f.Redrawn || f.Kind != "svg" || f.Match == nil || !*f.Match || f.Page != 3 {
		t.Fatalf("figure: %+v", f)
	}
	svg, _ := store.GetUpTo(ctx, f.Redrawn, 1<<20)
	if bytes.Contains(svg.Body, []byte("script")) || bytes.Contains(svg.Body, []byte("onload")) {
		t.Fatalf("the redraw kept a script: %s", svg.Body)
	}
	// The solutions disagree: the key decides, and it's flagged.
	if *q2.Correct != "B" || !slices.Contains(q2.Flags, FlagSolversDisagree) || slices.Contains(q2.Flags, FlagKeyDiffers) {
		t.Fatalf("question 2: %+v", q2)
	}
	// Written answers: .5 and the key's 1/2 are the same; unclear when read.
	if q3.Module != 2 || q3.Number != 3 || !slices.Equal(q3.Accepted, []string{".5"}) || !slices.Equal(q3.Flags, []string{FlagUnclear}) || *q3.SourceKey != "1/2" {
		t.Fatalf("question 3: %+v", q3)
	}

	// Approval waits for the flagged questions to be checked.
	if _, err := svc.Approve(ctx, "Nodira", d.ID); stateCode(err) != CodeIncomplete {
		t.Fatalf("approve with flags: %v", err)
	}
	if d, err = svc.Check(ctx, "Nodira", d.ID, 2, true); err != nil || d.Counts.Flagged != 1 {
		t.Fatalf("check: %v %+v", err, d.Counts)
	}
	// An edit checks the question and makes the PDFs stale; the worker remakes them.
	edit := QuestionInput{Module: 2, Type: "grid_in", Stem: "What is half of 1?", Accepted: []string{"1/2", " .5 "}, Explanation: "Halve it."}
	if d, err = svc.SaveQuestion(ctx, "Aziza", d.ID, 3, edit); err != nil || d.Counts.Flagged != 0 || !d.Files.Stale || *d.Questions[2].CheckedBy != "Aziza" {
		t.Fatalf("edit: %v %+v %+v", err, d.Counts, d.Files)
	}
	if _, err := svc.Approve(ctx, "Nodira", d.ID); stateCode(err) != CodeIncomplete {
		t.Fatalf("approve with stale PDFs: %v", err)
	}
	if _, err := svc.pool.Exec(ctx, `UPDATE exam_tests SET updated_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	runAll(t, svc, "build")
	if d, err = svc.Approve(ctx, "Nodira", d.ID); err != nil || d.State != StateReady || *d.ApprovedBy != "Nodira" {
		t.Fatalf("approve: %v %+v", err, d)
	}

	// Editing a ready test's question takes the approval back.
	edit.Explanation = "Half of 1 is 1/2."
	if d, err = svc.SaveQuestion(ctx, "Aziza", d.ID, 3, edit); err != nil || d.State != StateReview || d.ApprovedAt != nil {
		t.Fatalf("edit a ready test: %v %+v", err, d)
	}

	// A LaTeX error stays on the test, and stops the approval.
	*fail = true
	if d, err = svc.Build(ctx, "Aziza", d.ID); err != nil {
		t.Fatal(err)
	}
	runAll(t, svc, "build")
	if d, _ = svc.Test(ctx, d.ID); d.Files.BuildError == nil || !strings.Contains(*d.Files.BuildError, "Undefined control sequence") {
		t.Fatalf("build error: %+v", d.Files)
	}
	if _, err := svc.Approve(ctx, "Nodira", d.ID); stateCode(err) != CodeIncomplete {
		t.Fatalf("approve after a failed build: %v", err)
	}

	// Questions added and taken out keep the numbers in order.
	add := QuestionInput{Module: 1, Type: "mcq", Stem: "New?", Choices: map[string]string{"A": "x", "B": "y"}, Correct: ptr("b")}
	if d, err = svc.AddQuestion(ctx, "Aziza", d.ID, 1, add); err != nil || len(d.Questions) != 4 || d.Questions[0].Stem != "New?" ||
		*d.Questions[0].Correct != "B" || !strings.Contains(d.Questions[1].Stem, "slope") || d.Questions[1].Figures[0].Name != "graph" {
		t.Fatalf("add: %v %+v", err, d.Questions)
	}
	if d, err = svc.DeleteQuestion(ctx, d.ID, 1); err != nil || len(d.Questions) != 3 || d.Questions[0].Number != 1 || !strings.Contains(d.Questions[0].Stem, "slope") {
		t.Fatalf("delete: %v %+v", err, d.Questions)
	}
	bad := add
	bad.Correct = ptr("E")
	if _, err := svc.SaveQuestion(ctx, "Aziza", d.ID, 1, bad); !isInput(err) {
		t.Fatalf("an answer that isn't a choice: %v", err)
	}

	// Details; a module with questions stays.
	meta := MetaInput{Code: "OCT-M", Title: "October mid-term, Math", Subject: "math", Level: "Foundation", Kinds: []string{"midterm"},
		Modules: []Module{{Title: "Module 1", Minutes: 35}}}
	if _, err := svc.SaveMeta(ctx, d.ID, meta); !isInput(err) {
		t.Fatalf("drop a module with questions: %v", err)
	}
	meta.Modules = append(meta.Modules, Module{Title: "Module 2", Minutes: 35})
	if d, err = svc.SaveMeta(ctx, d.ID, meta); err != nil || d.Code != "OCT-M" || d.Level != "Foundation" {
		t.Fatalf("meta: %v %+v", err, d)
	}

	// The PDFs and figures are served; the original too.
	if f, err := svc.PDF(ctx, d.ID, "original"); err != nil || string(f.Body) != "%PDF-1.5 original" || f.Name != "OCT-M original.pdf" {
		t.Fatalf("original: %v %+v", err, f.Name)
	}
	if _, err := svc.PDF(ctx, d.ID, "secret"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another file: %v", err)
	}
	if f, err := svc.FigureFile(ctx, d.ID, 1, "graph", "cut"); err != nil || f.ContentType != "image/png" {
		t.Fatalf("cut: %v %+v", err, f.ContentType)
	}

	// The list.
	list, err := svc.Tests(ctx)
	if err != nil || len(list) != 1 || list[0].Code != "OCT-M" || list[0].Counts.Questions != 3 {
		t.Fatalf("list: %v %+v", err, list)
	}

	// A test a sitting has is locked; deleting one takes its files.
	if err := svc.Delete(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if n := store.has("exam-tests/"); n != 0 {
		t.Fatalf("files left: %d", n)
	}
}

func TestUsedTestIsLocked(t *testing.T) {
	svc, _, _, _, _ := setup(t)
	ctx := t.Context()
	if _, err := svc.pool.Exec(ctx, `
INSERT INTO exam_tests (id, code, title, subject, source, state, created_by, approved_by, approved_at) VALUES
  ('e0000000-0000-4000-8000-000000000001', 'EX1-M', 'Exam one, Math', 'math', 'variant', 'ready', 'exam variant', 'exam variant', now());
INSERT INTO exam_test_questions (test_id, number, module, type, stem, choices, correct) VALUES
  ('e0000000-0000-4000-8000-000000000001', 1, 1, 'mcq', 'One?', '{"A":"1","B":"2"}', 'B');
INSERT INTO exams (id, kind, academic_year, title, created_by) VALUES ('20000000-0000-4000-8000-000000000001', 'final', '2026/2027', 'Final', 'Super');
INSERT INTO exam_sessions (exam_id, subject, retake, paper_id, starts_at, minutes, created_by) VALUES
  ('20000000-0000-4000-8000-000000000001', 'math', false, 'e0000000-0000-4000-8000-000000000001', now(), 60, 'Super');
`); err != nil {
		t.Fatal(err)
	}
	id := "e0000000-0000-4000-8000-000000000001"
	d, err := svc.Test(ctx, id)
	if err != nil || d.UsedBy == nil || d.UsedBy.Exam != "Final" {
		t.Fatalf("used: %v %+v", err, d.UsedBy)
	}
	if _, err := svc.Check(ctx, "Nodira", id, 1, true); stateCode(err) != CodeUsed {
		t.Fatalf("change a used test: %v", err)
	}
	if err := svc.Delete(ctx, id); stateCode(err) != CodeUsed {
		t.Fatalf("delete a used test: %v", err)
	}
}

func TestOutcome(t *testing.T) {
	key := "C"
	q := Question{Type: "mcq", Choices: map[string]string{"A": "1", "B": "2", "C": "3", "D": "4"}, SourceKey: &key,
		Solves: []Solve{{Answer: "B", Solution: "b"}, {Answer: "B", Solution: "b2"}}}
	p := outcome(q)
	if p.Correct.String != "B" || !slices.Equal(p.Flags, []string{FlagKeyDiffers}) || p.Explanation != "b" {
		t.Fatalf("agree, key differs: %+v", p)
	}
	q.Solves = []Solve{{Error: "declined"}, {Answer: "C", Solution: "c"}}
	if p = outcome(q); p.Correct.String != "C" || !slices.Equal(p.Flags, []string{FlagNotSolved}) || p.Explanation != "c" {
		t.Fatalf("one solved: %+v", p)
	}
	q.SourceKey, q.Solves = nil, []Solve{{Error: "x"}, {Error: "y"}}
	if p = outcome(q); p.Correct.Valid || !slices.Equal(p.Flags, []string{FlagNotSolved}) {
		t.Fatalf("none solved: %+v", p)
	}
	if !sameAnswer("grid_in", "3/4", ".75") || sameAnswer("grid_in", "3/4", "0.7") || !sameAnswer("mcq", "b", "B") {
		t.Fatal("same answer")
	}
}

func TestSanitizeSVG(t *testing.T) {
	in := `<?xml version="1.0"?><!DOCTYPE svg><svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10">` +
		`<style>@import url(http://x)</style><foreignObject><div>x</div></foreignObject><a href="http://x"><text>link</text></a>` +
		`<image href="file:///etc/passwd"/><use xlink:href="#p"/><use href="http://x#p"/><path id="p" d="M0 0L10 10" fill="url(http://x)" onclick="x()"/>` +
		`<rect fill="url(#g)" width="1" height="1"/><text x="1" y="2">a &lt; b</text></svg>`
	out, err := SanitizeSVG([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, bad := range []string{"style", "foreignObject", "http://x", "file:", "onclick", "<a", "image", "DOCTYPE", "link"} {
		if strings.Contains(got, bad) {
			t.Errorf("kept %q: %s", bad, got)
		}
	}
	for _, good := range []string{`<use href="#p">`, `fill="url(#g)"`, `a &lt; b`, `xmlns="http://www.w3.org/2000/svg"`, `d="M0 0L10 10"`} {
		if !strings.Contains(got, good) {
			t.Errorf("lost %q: %s", good, got)
		}
	}
	if _, err := SanitizeSVG([]byte(`<html><svg/></html>`)); err == nil {
		t.Error("not an svg")
	}
}

func TestFitDPI(t *testing.T) {
	if d := fitDPI(1275, 1650, 150); d != 150 {
		t.Errorf("letter at 150: %d", d)
	}
	if d := fitDPI(2550, 3300, 300); d >= 300 || d < 150 {
		t.Errorf("letter at 300: %d", d)
	}
}

func ptr(s string) *string { return &s }

// A read that comes back short is tried once more, and fails the import
// with Claude's note if it is short again: nothing is solved or laid out.
func TestImportShortRead(t *testing.T) {
	svc, _, reader, _, _ := setup(t)
	ctx := t.Context()

	reader.short = 2
	d, err := svc.Import(ctx, "Nodira", ImportInput{Subject: "math"}, []byte("%PDF-1.5 original"))
	if err != nil {
		t.Fatal(err)
	}
	runAll(t, svc, "import")
	if d, _ = svc.Test(ctx, d.ID); d.State != StateFailed || d.Job == nil || d.Job.Error == nil || len(d.Questions) != 0 {
		t.Fatalf("short twice: %+v %+v", d.State, d.Job)
	}
	if msg := *d.Job.Error; !strings.Contains(msg, "Claude read 0 whole questions where the outline counted 2") ||
		!strings.Contains(msg, "The pages look blank.") {
		t.Fatalf("error: %s", msg)
	}
	var tokens int64
	if err := svc.pool.QueryRow(ctx, `SELECT tokens_in FROM exam_test_jobs WHERE test_id = $1`, d.ID).Scan(&tokens); err != nil || tokens != 11000 {
		t.Fatalf("tokens of the outline and both reads kept: %d %v", tokens, err)
	}

	reader.short = 1
	if _, err := svc.Retry(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	runAll(t, svc, "import")
	if d, _ = svc.Test(ctx, d.ID); d.State != StateReview || len(d.Questions) != 3 {
		t.Fatalf("short once: %+v, %d questions", d.State, len(d.Questions))
	}
	if q := d.Questions[0]; slices.Contains(q.Flags, FlagUnclear) {
		t.Fatalf("the good read is kept: %+v", q.Flags)
	}
}
