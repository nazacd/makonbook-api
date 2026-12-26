package examtests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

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

// fakeReader is Claude: a test of two modules numbered on (1 and 2, then
// 3), a key, a figure, and two solutions that disagree on question 2.
type fakeReader struct {
	mu     sync.Mutex
	solves map[string]int
	fail   string // a step that fails once
	blank  int    // reads of module 1 that come back with question 1 empty
	reads  []ReadInput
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
		{Title: "Module 1", Minutes: 35, Directions: "Solve each problem.", First: 2, Last: 5, Questions: 2, FirstNumber: 1, LastNumber: 2},
		{Title: "Module 2", Minutes: 35, First: 6, Last: 10, Questions: 1, FirstNumber: 3, LastNumber: 3},
	}, KeyFirst: 11, KeyLast: 12}, Usage{In: 1000, Out: 100}, nil
}

func (f *fakeReader) Read(_ context.Context, pdf []byte, in ReadInput) ([]ReadQuestion, Usage, error) {
	if err := f.failing("read"); err != nil {
		return nil, Usage{}, err
	}
	f.mu.Lock()
	f.reads = append(f.reads, in)
	blank := in.Module == 1 && f.blank > 0
	if blank {
		f.blank--
	}
	f.mu.Unlock()
	if blank {
		return []ReadQuestion{{Number: 1, Type: "mcq", Page: 1, Unclear: "The pages look blank."}}, Usage{In: 5000, Out: 50}, nil
	}
	all := []ReadQuestion{ // each on the page it starts on
		{Number: 1, Type: "mcq", Stem: "The graph shows a line.\n\n![A line](fig:graph)\n\nWhat is its slope?",
			Choices: map[string]string{"A": "1", "B": "2", "C": "3", "D": "4"}, Figures: []ReadFigure{{Name: "graph", Alt: "A line", Page: 2}}, Page: 1},
		{Number: 2, Type: "mcq", Stem: `What is \(2 + 2\)?`, Choices: map[string]string{"A": "3", "B": "4", "C": "5", "D": "6"}, Page: 2},
	}
	if in.Module == 2 {
		all = []ReadQuestion{{Number: 3, Type: "grid_in", Stem: "What is half of 1?", Choices: map[string]string{"A": "", "B": "", "C": "", "D": ""}, Page: 1, Unclear: "a smudge"}}
	}
	out := []ReadQuestion{}
	for _, r := range all {
		if (len(in.Numbers) == 0 && r.Page == in.Page) || slices.Contains(in.Numbers, r.Number) {
			out = append(out, r)
		}
	}
	return out, Usage{In: 2000, Out: 300}, nil
}

func (f *fakeReader) ReadKey(_ context.Context, pdf []byte, modules []OutlineModule) ([]KeyAnswer, Usage, error) {
	return []KeyAnswer{{Module: 1, Number: 1, Answer: "B"}, {Module: 1, Number: 2, Answer: "B"}, {Module: 2, Number: 3, Answer: "1/2"}}, Usage{}, nil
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
	p := outcomeRow((&Importer{}).decide(q))
	if p.Correct.String != "B" || !slices.Equal(p.Flags, []string{FlagKeyDiffers}) || p.Explanation != "b" {
		t.Fatalf("agree, key differs: %+v", p)
	}
	q.Solves = []Solve{{Error: "declined"}, {Answer: "C", Solution: "c"}}
	if p = outcomeRow((&Importer{}).decide(q)); p.Correct.String != "C" || !slices.Equal(p.Flags, []string{FlagNotSolved}) || p.Explanation != "c" {
		t.Fatalf("one solved: %+v", p)
	}
	q.SourceKey, q.Solves = nil, []Solve{{Error: "x"}, {Error: "y"}}
	if p = outcomeRow((&Importer{}).decide(q)); p.Correct.Valid || !slices.Equal(p.Flags, []string{FlagNotSolved}) {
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

// Questions read in part are asked for again by number, and the import
// fails with Claude's note if they still can't be read: nothing is solved
// or laid out.
func TestImportUnreadQuestions(t *testing.T) {
	svc, _, reader, _, _ := setup(t)
	ctx := t.Context()

	reader.blank = 6 // the four pages of module 1, then the two asks by number
	d, err := svc.Import(ctx, "Nodira", ImportInput{Subject: "math"}, []byte("%PDF-1.5 original"))
	if err != nil {
		t.Fatal(err)
	}
	runAll(t, svc, "import")
	if d, _ = svc.Test(ctx, d.ID); d.State != StateFailed || d.Job == nil || d.Job.Error == nil || len(d.Questions) != 0 {
		t.Fatalf("unread: %+v %+v", d.State, d.Job)
	}
	if msg := *d.Job.Error; !strings.Contains(msg, "Module 1 (Module 1, pages 2 to 5): Claude couldn't read questions 1 and 2 whole "+
		"(question 2 wasn't in its answers; question 1 came back without its text).") ||
		!strings.Contains(msg, "The pages look blank.") {
		t.Fatalf("error: %s", msg)
	}
	var tokens int64
	if err := svc.pool.QueryRow(ctx, `SELECT tokens_in FROM exam_test_jobs WHERE test_id = $1`, d.ID).Scan(&tokens); err != nil || tokens != 31000 {
		t.Fatalf("tokens of the outline and the six reads kept: %d %v", tokens, err)
	}
	if last := reader.reads[len(reader.reads)-1]; !slices.Equal(last.Numbers, []int{1, 2}) || last.First != 1 || last.Last != 2 || last.Pages != 4 {
		t.Fatalf("the ask by number: %+v", last)
	}

	reader.reads = nil // what was read is kept: only the ask by number again
	if _, err := svc.Retry(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	runAll(t, svc, "import")
	if d, _ = svc.Test(ctx, d.ID); d.State != StateReview || len(d.Questions) != 3 {
		t.Fatalf("read by number: %+v, %d questions", d.State, len(d.Questions))
	}
	if q := d.Questions[0]; slices.Contains(q.Flags, FlagUnclear) || !strings.Contains(q.Stem, "slope") || *q.Page != 2 {
		t.Fatalf("the whole read is kept: %+v", q)
	}
	if len(reader.reads) != 1+5 || !slices.Equal(reader.reads[0].Numbers, []int{1, 2}) {
		t.Fatalf("reads: %+v", reader.reads)
	}
}

// fakePages is a module of twelve questions on three pages: the questions
// in never are never read, question 5 only in part on its own page and
// whole with the next, and the last page also shows the next module's first
// question.
type fakePages struct {
	mu    sync.Mutex
	never []int
	asked [][]int
	pages int // pages read
}

func (*fakePages) Model() string { return "fake" }
func (*fakePages) Outline(context.Context, []byte, int, string) (Outline, Usage, error) {
	return Outline{}, Usage{}, nil
}
func (f *fakePages) Read(_ context.Context, _ []byte, in ReadInput) ([]ReadQuestion, Usage, error) {
	q := func(n, page int, stem string) ReadQuestion {
		return ReadQuestion{Number: n, Type: "mcq", Stem: stem, Page: page, Choices: map[string]string{"A": "1", "B": "2", "C": "3", "D": "4"}}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(in.Numbers) > 0 {
		f.asked = append(f.asked, in.Numbers)
		return []ReadQuestion{}, Usage{In: 10}, nil
	}
	f.pages++
	var out []ReadQuestion
	for n := (in.Page-1)*4 + 1; n <= in.Page*4; n++ {
		switch {
		case slices.Contains(f.never, n):
		case n == 5:
			out = append(out, ReadQuestion{Number: 5, Type: "mcq", Stem: "Five", Page: 0}) // no choices
		case n == 8:
			out = append(out, q(5, 2, "Five, whole"), q(8, 2, "Eight"))
		default:
			out = append(out, q(n, in.Page, fmt.Sprint(n)))
		}
	}
	if in.Page == 3 {
		out = append(out, q(13, 3, "The next module's"))
	}
	return out, Usage{In: 100, Out: 10}, nil
}
func (*fakePages) ReadKey(context.Context, []byte, []OutlineModule) ([]KeyAnswer, Usage, error) {
	return nil, Usage{}, nil
}
func (*fakePages) Locate(context.Context, []byte, int, int, []FigureAsk) ([]FigureBox, Usage, error) {
	return nil, Usage{}, nil
}
func (*fakePages) Redraw(context.Context, []byte, string) (string, Usage, error) {
	return "", Usage{}, nil
}
func (*fakePages) Compare(context.Context, []byte, []byte) (bool, string, Usage, error) {
	return false, "", Usage{}, nil
}
func (*fakePages) Solve(context.Context, SolveInput) (SolveOutput, Usage, error) {
	return SolveOutput{}, Usage{}, nil
}

// One question in ten may stay unread: it is kept as "?" for the examiner.
func TestReadModule(t *testing.T) {
	r := &fakePages{never: []int{7}}
	s := &Importer{Reader: r, Log: slog.New(slog.DiscardHandler)}
	var (
		progress []int
		saved    []ReadQuestion
		mu       sync.Mutex
	)
	keep := func(p int, sofar []ReadQuestion) error {
		mu.Lock()
		progress, saved = append(progress, p), sofar
		mu.Unlock()
		return nil
	}
	m := OutlineModule{Title: "Part 1", First: 4, Last: 6, FirstNumber: 1, LastNumber: 12, Questions: 12}
	read, u, err := s.readModule(t.Context(), []byte("%PDF"), "math", 0, m, nil, keep)
	if err != nil {
		t.Fatal(err)
	}
	if len(read) != 12 || u.In != 320 || !slices.Equal(progress[3:], []int{3, 3}) || slices.Max(progress[:3]) != 3 {
		t.Fatalf("read %d, usage %+v, progress %v", len(read), u, progress)
	}
	for i, x := range read {
		if x.Number != i+1 {
			t.Fatalf("order: %d at %d", x.Number, i)
		}
	}
	if len(r.asked) != askAgain || !slices.Equal(r.asked[0], []int{7}) || !slices.Equal(r.asked[1], []int{7}) {
		t.Fatalf("asked again: %v", r.asked)
	}
	if len(saved) != 11 || saved[4].Stem != "Five, whole" {
		t.Fatalf("kept for the job: %d", len(saved))
	}
	if read[4].Stem != "Five, whole" || read[6].Stem != "" || read[6].Unclear == "" || read[6].Page != 2 {
		t.Fatalf("five %+v, seven %+v", read[4], read[6])
	}
	p := questionRow(pgtype.UUID{}, readQuestion(7, 1, 3, read[6]))
	if p.Stem != "?" || !slices.Equal(p.Flags, []string{FlagUnclear}) || p.Page.Int32 != 5 {
		t.Fatalf("seven as a row: %+v", p)
	}

	// Two of twelve unread fail the module, saying how they came back.
	r.never, r.asked = []int{7, 10}, nil
	_, _, err = s.readModule(t.Context(), []byte("%PDF"), "math", 0, m, nil, keep)
	var ie *ImportError
	if !errors.As(err, &ie) || ie.Error() != "Module 1 (Part 1, pages 4 to 6): Claude couldn't read questions 7 and 10 whole (questions 7 and 10 weren't in its answers)." ||
		len(r.asked) != askAgain || !slices.Equal(r.asked[0], []int{7, 10}) {
		t.Fatalf("two of twelve: %v %v", err, r.asked)
	}

	// Many missing are asked for a few at a time.
	r.never, r.asked = []int{1, 2, 3, 4, 9, 10}, nil
	_, _, err = s.readModule(t.Context(), []byte("%PDF"), "math", 0, m, nil, keep)
	slices.SortFunc(r.asked, func(a, b []int) int { return a[0] - b[0] })
	if !errors.As(err, &ie) || len(r.asked) != 2*askAgain || !slices.Equal(r.asked[0], []int{1, 2, 3, 4}) || !slices.Equal(r.asked[3], []int{9, 10}) {
		t.Fatalf("asked in fours: %v %v", err, r.asked)
	}

	// What an earlier run read is kept: only the rest is asked for, by number.
	r.never, r.asked, r.pages = nil, nil, 0
	var earlier []ReadQuestion
	for _, x := range read {
		if x.Number != 7 {
			earlier = append(earlier, x)
		}
	}
	again, _, err := s.readModule(t.Context(), []byte("%PDF"), "math", 0, m, earlier, keep)
	if err != nil || len(again) != 12 || r.pages != 0 || len(r.asked) != askAgain || !slices.Equal(r.asked[0], []int{7}) {
		t.Fatalf("from what was kept: %v, %d read, %d pages, asked %v", err, len(again), r.pages, r.asked)
	}
}

func TestNumberList(t *testing.T) {
	for ns, want := range map[string]string{
		"7": "question 7", "3 7 12": "questions 3, 7 and 12", "16 17 18 19 20": "questions 16 to 20",
		"1 2 5 6 7": "questions 1, 2 and 5 to 7", "1 2": "questions 1 and 2",
	} {
		var in []int
		for _, f := range strings.Fields(ns) {
			n, _ := strconv.Atoi(f)
			in = append(in, n)
		}
		if got := numberList(in); got != want {
			t.Errorf("%s: %q", ns, got)
		}
	}
}
