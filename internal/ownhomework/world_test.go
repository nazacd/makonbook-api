package ownhomework

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/assignments"
	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/r2"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/roadmap"
)

// The tests use invented people and invented questions, and never the real
// AI: reader is its stand-in.

// TestMain: each test has a world, with a database copied from one that is
// migrated once. So they run side by side, three at a time: the other
// packages' tests run then too, and a small machine has four cores.
func TestMain(m *testing.M) {
	flag.Parse()
	if n, _ := strconv.Atoi(flag.Lookup("test.parallel").Value.String()); n > 3 {
		_ = flag.Set("test.parallel", "3")
	}
	os.Exit(testdb.Main(m))
}

// bucket is the store, in memory.
type bucket struct {
	mu   sync.Mutex
	down bool
	objs map[string][]byte
}

func (b *bucket) GetUpTo(_ context.Context, key string, _ int64) (r2.Object, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.down {
		return r2.Object{}, errors.New("r2: 503")
	}
	o, ok := b.objs[key]
	if !ok {
		return r2.Object{}, r2.ErrNotFound
	}
	return r2.Object{Body: o}, nil
}

func (b *bucket) Put(_ context.Context, key string, body []byte, _ string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.down {
		return errors.New("r2: 503")
	}
	b.objs[key] = bytes.Clone(body)
	return nil
}

func (b *bucket) Delete(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objs, key)
	return nil
}

func (b *bucket) PresignGet(key string, d time.Duration) (string, error) {
	return "https://bucket.example/" + key + "?for=" + d.String(), nil
}

func (b *bucket) under(prefix string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for k := range b.objs {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out
}

// tools draws white pages.
type tools struct {
	pages int
	err   error
}

func (t *tools) Pages(context.Context, []byte) (int, error) { return t.pages, t.err }
func (t *tools) Extract(_ context.Context, pdf []byte, _, _ int) ([]byte, error) {
	return pdf, nil
}
func (t *tools) SVG(context.Context, []byte, int) ([]byte, error) {
	return nil, errors.New("no SVG is drawn for a homework")
}
func (t *tools) Render(_ context.Context, _ []byte, pages []int, _ int) (map[int][]byte, error) {
	out := map[int][]byte{}
	for _, p := range pages {
		out[p] = whitePage()
	}
	return out, nil
}

// whitePage is as wide as a light page, whatever the dpi: shrinking real ones
// is slow under the race detector (TestImportWithoutTypesetter does it). Drawn
// once for all tests, and never changed.
var whitePage = sync.OnceValue(func() []byte {
	img := image.NewGray(image.Rect(0, 0, 1100, 1512))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	img.Set(150, 150, color.Black)
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
})

// reader is the AI's stand-in: a homework of six questions on two pages.
//
//	1 mcq, both times B
//	2 mcq with a picture, both times C
//	3 typed number, 1/2 and .5
//	4 typed expression, x^2 - 9 and (x+3)(x-3)
//	5 mcq, the two answers differ (A and D)
//	6 couldn't be read
type reader struct {
	mu      sync.Mutex
	outline *examtests.Outline
	fail    string // a step that fails once
	reads   int
	solved  []string // each request: which time, and the questions'
	key     []examtests.KeyAnswer
	asked   []examtests.FigureAsk
	onSolve func()
	// What the sheet has, and what the first reading, the count and the first
	// look don't see of it.
	sheet      []examtests.ReadQuestion
	skips      map[string]int // label → times
	unseen     []string
	listed     []examtests.Listed // what the count gives instead
	elsewhere  []examtests.Listed // on pages the outline left out
	again      []string           // each reading once more: page, labels, how many were there
	away       string             // a step the provider doesn't answer in, until it is ""
	awayAfter  int                // … after so many answers
	places     []int              // how many things each request for places was about
	unplaced   int                // so many requests for places give nothing to use
	dear       int64              // what each of those costs more
	unsolved   bool               // no solution can be used
	noKey      bool               // nor the PDF's answers
	noParts    bool               // nor the PDF's parts
	lost       []int              // pages whose readings give nothing to use
	uncounted  bool               // nor the count
	pagesIn    int                // pages of its part
	looks      []string           // each reading of a lost page
	unlisted   []int              // pages the count gives nothing for
	long       bool               // each answer is as long as it may be
	room       int64              // tokens each request may write
	refused    *examtests.RequestError
	secondOnly bool                    // only the second model is away
	fewer      *examtests.RequestError // the first model of an outline can't be used
}

var errUnfit = &examtests.RequestError{Model: "stand-in", Status: 200, Type: "schema_enforcement_failed", RequestID: "req_2", Why: errors.New("it had the wrong shape")}

// metered asks the stand-in as the real one is asked: each request through the
// import's meter.
type metered struct{ *reader }

func through[T any](ctx context.Context, room int64, long bool, ask func() (T, examtests.Usage, error)) (out T, u examtests.Usage, err error) {
	u, err = examtests.Metered(ctx, "stand-in", room, func() (examtests.Usage, error) {
		if out, u, err = ask(); long && err == nil {
			u.Cost = room * 50
		}
		return u, err
	})
	return out, u, err
}

func (m metered) Outline(ctx context.Context, pdf []byte, pages int, subject string) (examtests.Outline, examtests.Usage, error) {
	if m.fewer != nil {
		examtests.TellFailed(ctx, m.fewer)
	}
	return through(ctx, m.room, m.long, func() (examtests.Outline, examtests.Usage, error) { return m.reader.Outline(ctx, pdf, pages, subject) })
}

func (m metered) Read(ctx context.Context, pdf []byte, in examtests.ReadInput) ([]examtests.ReadQuestion, examtests.Usage, error) {
	return through(ctx, m.room, m.long, func() ([]examtests.ReadQuestion, examtests.Usage, error) { return m.reader.Read(ctx, pdf, in) })
}

func (m metered) Count(ctx context.Context, pdf []byte, in examtests.CountInput) ([]examtests.Listed, examtests.Usage, error) {
	return through(ctx, m.room, m.long, func() ([]examtests.Listed, examtests.Usage, error) { return m.reader.Count(ctx, pdf, in) })
}

func (m metered) ReadKey(ctx context.Context, pdf []byte, parts []examtests.OutlineModule) ([]examtests.KeyAnswer, examtests.Usage, error) {
	return through(ctx, m.room, m.long, func() ([]examtests.KeyAnswer, examtests.Usage, error) { return m.reader.ReadKey(ctx, pdf, parts) })
}

func (m metered) Locate(ctx context.Context, page []byte, w, h int, asks []examtests.FigureAsk) ([]examtests.FigureBox, examtests.Usage, error) {
	return through(ctx, m.room, m.long, func() ([]examtests.FigureBox, examtests.Usage, error) { return m.reader.Locate(ctx, page, w, h, asks) })
}

func (m metered) SolveMany(ctx context.Context, in examtests.SolveManyInput) (map[int]examtests.SolveOutput, examtests.Usage, error) {
	return through(ctx, m.room, m.long, func() (map[int]examtests.SolveOutput, examtests.Usage, error) { return m.reader.SolveMany(ctx, in) })
}

func (f *reader) Model() string { return "stand-in" }

func (f *reader) failing(step string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.away == step {
		if f.awayAfter--; f.awayAfter >= 0 {
			return nil
		}
		if f.refused != nil {
			return f.refused
		}
		return &examtests.RequestError{Model: "stand-in", Status: 529, Type: "overloaded_error", RequestID: "req_1", Why: examtests.ErrAway}
	}
	if f.fail == step {
		f.fail = ""
		return errors.New("529 overloaded")
	}
	return nil
}

func (f *reader) Outline(context.Context, []byte, int, string) (examtests.Outline, examtests.Usage, error) {
	if err := f.failing("outline"); err != nil {
		return examtests.Outline{}, examtests.Usage{}, err
	}
	if f.noParts {
		return examtests.Outline{}, examtests.Usage{In: 900, Out: 40, Cost: 1000}, errUnfit
	}
	if f.outline != nil {
		return *f.outline, examtests.Usage{In: 900, Out: 40, Cost: 1000}, nil
	}
	return examtests.Outline{Modules: []examtests.OutlineModule{{Title: "Exercises", First: 1, Last: 2, Questions: 6}}}, examtests.Usage{In: 1000, Out: 100, Cost: 3000}, nil
}

func four(a, b, c, d string) map[string]string {
	return map[string]string{"A": a, "B": b, "C": c, "D": d}
}

func theSix() []examtests.ReadQuestion {
	return []examtests.ReadQuestion{
		{Label: "1", Type: "mcq", Stem: `What is \(2 + 2\)?`, Choices: four("3", "4", "5", "6"), Page: 1},
		{Label: "2", Type: "mcq", Stem: "The line is shown.\n\n![A line](fig:line)\n\nWhat is its slope?", Choices: four("1", "2", "3", "4"), Page: 1,
			Figures: []examtests.ReadFigure{{Name: "line", Alt: "A line", Page: 1}}},
		{Label: "3", Type: "grid_in", Stem: "What is half of 1?", Page: 1},
		{Label: "4", Type: "grid_in", Stem: `Open the brackets: \((x-3)(x+3)\).`, Page: 2},
		{Label: "5", Type: "mcq", Stem: "Which is odd?", Choices: four("1", "2", "4", "7"), Page: 2},
		{Label: "6", Type: "mcq", Stem: "", Choices: four("", "", "", ""), Page: 2, Unclear: "The scan is dark here."},
	}
}

// sums is a sheet of n sums, half on each of two pages.
func sums(n int) []examtests.ReadQuestion {
	var out []examtests.ReadQuestion
	for i := 1; i <= n; i++ {
		out = append(out, examtests.ReadQuestion{Label: strconv.Itoa(i), Type: "mcq", Stem: fmt.Sprintf(`What is \(2 + 2\), %d?`, i), Choices: four("3", "4", "5", "6"), Page: 1 + (2*i-1)/(n+1)})
	}
	return out
}

func (f *reader) Read(ctx context.Context, pdf []byte, in examtests.ReadInput) ([]examtests.ReadQuestion, examtests.Usage, error) {
	if err := f.failing("read"); err != nil {
		return nil, examtests.Usage{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if p := examtests.PageAsked(ctx); slices.Contains(f.lost, p) {
		how := "all"
		if bytes.HasPrefix(pdf, []byte("\x89PNG")) {
			how = "picture"
		} else if in.Pages < f.pagesIn {
			how = "alone"
		}
		f.looks = append(f.looks, fmt.Sprint(p, " ", how))
		return nil, examtests.Usage{In: 2000, Out: 300, Cost: 30_000}, errUnfit
	}
	out := []examtests.ReadQuestion{}
	for _, q := range f.sheet {
		if q.Page != in.Page || (len(in.Labels) > 0 && !slices.Contains(in.Labels, q.Label)) {
			continue
		}
		if f.skips[q.Label] > 0 {
			f.skips[q.Label]-- // overlooked
			continue
		}
		out = append(out, q)
	}
	if len(in.Labels) > 0 {
		f.again = append(f.again, fmt.Sprint(in.Page, in.Labels, len(in.Have)))
	}
	return out, examtests.Usage{In: 2000, Out: 300, Cost: 30_000}, nil
}

// Count sees the whole sheet, but what is unseen.
func (f *reader) Count(_ context.Context, _ []byte, in examtests.CountInput) ([]examtests.Listed, examtests.Usage, error) {
	if err := f.failing("count"); err != nil {
		return nil, examtests.Usage{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if in.Quick {
		return f.elsewhere, examtests.Usage{In: 500, Out: 20, Cost: 100}, nil
	}
	if f.uncounted {
		return nil, examtests.Usage{In: 2000, Out: 100, Cost: 5000}, errUnfit
	}
	if f.listed != nil {
		return f.listed, examtests.Usage{In: 2000, Out: 100, Cost: 5000}, nil
	}
	var out []examtests.Listed
	for _, q := range f.sheet {
		if l := (examtests.Listed{Page: q.Page, Label: q.Label}); !slices.Contains(f.unseen, q.Label) && !slices.Contains(f.unlisted, q.Page) && !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out, examtests.Usage{In: 2000, Out: 100, Cost: 5000}, nil
}

func (f *reader) ReadKey(context.Context, []byte, []examtests.OutlineModule) ([]examtests.KeyAnswer, examtests.Usage, error) {
	if f.noKey {
		return nil, examtests.Usage{In: 1000, Out: 50, Cost: 9000}, errUnfit
	}
	return f.key, examtests.Usage{In: 1000, Out: 50, Cost: 9000}, nil
}

func (f *reader) Locate(ctx context.Context, _ []byte, w, h int, asks []examtests.FigureAsk) ([]examtests.FigureBox, examtests.Usage, error) {
	if err := f.failing("pictures"); err != nil && (!f.secondOnly || !examtests.SecondGivenUp(ctx)) {
		return nil, examtests.Usage{}, err
	}
	f.mu.Lock()
	f.asked = append(f.asked, asks...)
	f.places = append(f.places, len(asks))
	f.unplaced--
	unfit := f.unplaced >= 0
	f.mu.Unlock()
	if unfit {
		return nil, examtests.Usage{In: 1500, Out: 900, Cost: 12_000}, errUnfit
	}
	var out []examtests.FigureBox
	for i, a := range asks {
		out = append(out, examtests.FigureBox{Name: a.Name, Found: a.Name != "q3", X0: w / 10, Y0: h / 10 * (i + 1), X1: w / 2, Y1: h/10*(i+1) + h/5})
	}
	return out, examtests.Usage{In: 1500, Out: 80, Cost: 12_000}, nil
}

func (f *reader) Redraw(context.Context, []byte, string) (string, examtests.Usage, error) {
	return "", examtests.Usage{}, errors.New("a homework's figures aren't redrawn")
}

func (f *reader) Compare(context.Context, []byte, []byte) (bool, string, examtests.Usage, error) {
	return false, "", examtests.Usage{}, errors.New("a homework's figures aren't redrawn")
}

func (f *reader) Solve(context.Context, examtests.SolveInput) (examtests.SolveOutput, examtests.Usage, error) {
	return examtests.SolveOutput{}, examtests.Usage{}, errors.New("a homework's questions are solved together")
}

func (f *reader) SolveMany(_ context.Context, in examtests.SolveManyInput) (map[int]examtests.SolveOutput, examtests.Usage, error) {
	if err := f.failing("solve"); err != nil {
		return nil, examtests.Usage{}, err
	}
	if f.unsolved {
		return nil, examtests.Usage{In: 200, Out: 400, Cost: 8000 + f.dear}, errUnfit
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onSolve != nil {
		f.onSolve()
		f.onSolve = nil
	}
	n, got, numbers := 0, map[int]examtests.SolveOutput{}, []int{}
	if in.Again {
		n = 1
	}
	for _, q := range in.Questions {
		numbers = append(numbers, q.Number)
		out := examtests.SolveOutput{Solution: "Because.", Domain: "Algebra", Skill: "Linear functions", Difficulty: "easy"}
		switch {
		case strings.Contains(q.Stem, "2 + 2"):
			out.Answer = "B"
		case strings.Contains(q.Stem, "(LIST "):
			out.Answer = "1; 2; 3"
			out.Ordered = strings.TrimSuffix(q.Stem[strings.Index(q.Stem, "(LIST ")+6:], ")")
		case strings.Contains(q.Stem, "at length"):
			out.Answer = strings.Repeat("9", maxTyped+1)
		case strings.Contains(q.Stem, "slope"):
			if out.Answer = "C"; len(q.Figures) != 1 {
				out.Answer = "no picture"
			}
		case strings.Contains(q.Stem, "half"):
			out.Answer = []string{"1/2", ".5"}[n]
		case strings.Contains(q.Stem, "brackets"):
			out.Answer = []string{"x^2 - 9", "(x+3)(x-3)"}[n]
		default:
			out.Answer = []string{"A", "D"}[n]
			out.Solution = "Because of " + out.Answer + "."
		}
		if in.Again {
			out.Domain, out.Skill, out.Difficulty = "", "", ""
		}
		got[q.Number] = out
	}
	slices.Sort(numbers)
	f.solved = append(f.solved, fmt.Sprint(n+1, numbers))
	count := int64(len(in.Questions))
	return got, examtests.Usage{In: 200 * count, Out: 400 * count, Cost: 8000 * count}, nil
}

// fakeMarker knows x^2 - 9 in two forms, and two sums; down makes it stop answering.
func fakeMarker(t *testing.T, down *bool) *marker.Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *down {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var in struct {
			Form  string            `json:"form"`
			Sym   map[string]string `json:"sym"`
			Parts []string          `json:"parts"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if strings.Contains(in.Sym["answer"], "log") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		same := func(s string) string {
			s = strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "2*x", "2x")
			return map[string]string{"(x+3)(x-3)": "x^2-9", "(x-3)(x+3)": "x^2-9", "2x-y+3=0": "y=2x+3", "-9+x^2": "x^2-9", "4+1": "5", "37*43": "1591", "43*37": "1591"}[s] + map[bool]string{true: s}[map[string]bool{"x^2-9": true, "y=2x+3": true, "5": true, "1591": true}[s]]
		}
		result, message := "wrong", ""
		if a := same(in.Sym["answer"]); a != "" && a == same(in.Parts[0]) {
			result = "right"
			if in.Form == "expand" && strings.Contains(in.Parts[0], "(") {
				result, message = "form", "Open all the brackets."
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"result": result, "parts": []any{map[string]any{"result": result, "read": "x", "message": message}}})
	}))
	t.Cleanup(srv.Close)
	return marker.New(srv.URL, 0)
}

type world struct {
	t      *testing.T
	pool   *pgxpool.Pool
	svc    *Service
	store  *bucket
	reader *reader
	tools  *tools
	down   bool // the marker
	srv    *httptest.Server
	now    time.Time
	// tokens
	teacher, other, support, s1, s2, s3 string
}

var tashkent = time.FixedZone("Asia/Tashkent", 5*60*60)

// People: teacher 10 has groups 100 and 101 (Mondays and Wednesdays, 14:00
// to 15:30), teacher 11 group 102 and 100 too; teacher 12 no group. Students
// 1 and 2 are in 100, 3 in 101 and 102. Now is Monday 11 January 2027, 16:45.
func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: testdb.New(t), store: &bucket{objs: map[string][]byte{}}, reader: &reader{sheet: theSix()}, tools: &tools{pages: 2},
		now: time.Date(2027, 1, 11, 16, 45, 0, 0, tashkent)}
	today := time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC)
	item := func(id int32, teachers ...int32) []people.ScheduleItem {
		return []people.ScheduleItem{{ID: id, BeginTime: 14 * time.Hour, EndTime: 15*time.Hour + 30*time.Minute, Weekdays: 1 | 4, TeacherIDs: teachers}}
	}
	err := pgx.BeginFunc(t.Context(), w.pool, func(tx pgx.Tx) error {
		_, err := people.Apply(t.Context(), tx, people.Snapshot{Today: today, StudentsComplete: true,
			Offices: []people.Office{{ID: 3, Name: "NOVZA"}, {ID: 4, Name: "MINOR"}},
			Groups: []people.Group{
				{ID: 100, Name: "Math A", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 3, Schedule: item(1, 10, 11)},
				{ID: 101, Name: "Math B", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 3, Schedule: item(2, 10)},
				{ID: 102, Name: "Math C", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 4, Schedule: item(3, 11)},
				{ID: 103, Name: "One to one", Discipline: "PRE SAT MATH", LearningType: "IV OFFLINE", OfficeID: 3, Schedule: item(4, 10)},
			},
			Teachers: []people.Teacher{{ID: 10, FirstName: "Test", LastName: "Teacher"}, {ID: 11, FirstName: "Other", LastName: "Teacher"}},
			Students: []people.Student{{ClientID: 1, FirstName: "One", LastName: "A", StatusID: people.StatusStudying},
				{ClientID: 2, FirstName: "Two", LastName: "B", StatusID: people.StatusStudying}, {ClientID: 3, FirstName: "Three", LastName: "C", StatusID: people.StatusStudying}},
			Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1}, {GroupID: 100, StudentClientID: 2}, {GroupID: 101, StudentClientID: 3},
				{GroupID: 102, StudentClientID: 3}, {GroupID: 103, StudentClientID: 3}},
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids)
		SELECT g, d::date, 90, ARRAY[g - 99] FROM generate_series(100, 103) g, generate_series('2026-12-20'::date, '2027-02-10', '1 day') d WHERE extract(isodow FROM d) IN (1, 3)`)
	w.exec(`UPDATE homework_settings SET import_on = true`) // off until the office switches it on
	w.exec(`INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (12, 'Support', 'Teacher', '', false)`)

	log := slog.New(slog.DiscardHandler)
	w.svc = NewService(w.pool, w.store, tashkent, log).WithReader(metered{w.reader}, w.tools).WithMarker(fakeMarker(t, &w.down))
	w.svc.now = func() time.Time { return w.now }
	practiceSvc := practice.NewService(w.pool, nil).WithOwn(Bank{S: w.svc})
	directory := people.NewDirectory(w.pool)
	roadmapSvc := roadmap.NewService(w.pool, practiceSvc, directory)
	assignmentsSvc := assignments.NewService(w.pool, roadmapSvc, practiceSvc, tashkent)
	w.svc.WithAssignments(assignmentsSvc)

	mux := http.NewServeMux()
	authSvc := auth.NewService(w.pool, directory, auth.NewHasher())
	authHandler := auth.NewHandler(authSvc, tashkent, false)
	roadmap.NewHandler(roadmapSvc, tashkent, authSvc.Profile, authHandler.Require, authHandler.RequireContent).Register(mux)
	assignments.NewHandler(assignmentsSvc, tashkent, authHandler.Require, authHandler.RequireContent).Register(mux)
	NewHandler(w.svc, authHandler.Require).Register(mux)
	w.srv = httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(log)))
	t.Cleanup(w.srv.Close)
	w.exec(`INSERT INTO credentials (person_kind, person_id, password_hash, password_changed_at)
		SELECT 'teacher', id, 'x', now() FROM teachers UNION ALL SELECT 'student', client_id, 'x', now() FROM students`)
	signIn := func(kind string, id int) string {
		token := fmt.Sprintf("token-%s-%d", kind, id)
		sum := sha256.Sum256([]byte(token))
		w.exec(`INSERT INTO auth_sessions (token_hash, person_kind, person_id, device_id, expires_at) VALUES ($1, $2, $3, 'd', now() + interval '1 day')`, sum[:], kind, id)
		return token
	}
	w.teacher, w.other, w.support = signIn("teacher", 10), signIn("teacher", 11), signIn("teacher", 12)
	w.s1, w.s2, w.s3 = signIn("student", 1), signIn("student", 2), signIn("student", 3)
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func value[T any](w *world, sql string, args ...any) T {
	w.t.Helper()
	var v T
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&v); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

type body = map[string]any

// raw sends a request; do wants a status.
func (w *world) raw(method, path, token string, in any) (int, body) {
	w.t.Helper()
	var rd io.Reader
	switch v := in.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(v)
	default:
		b, _ := json.Marshal(v)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(w.t.Context(), method, w.srv.URL+path, rd)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := w.srv.Client().Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out body
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (w *world) do(want int, method, path, token string, in any) body {
	w.t.Helper()
	status, out := w.raw(method, path, token, in)
	if status != want {
		w.t.Fatalf("%s %s: %d, want %d: %v", method, path, status, want, out)
	}
	return out
}

// refused wants an error with a code.
func (w *world) refused(want int, code, method, path, token string, in any) body {
	w.t.Helper()
	out := w.do(want, method, path, token, in)
	e, _ := out["error"].(body)
	if e["code"] != code {
		w.t.Fatalf("%s %s: %v, want %s", method, path, e, code)
	}
	return e
}

const base = "/v1/teacher/homework"

func madeUp(size int, seed byte) []byte {
	b := bytes.Repeat([]byte{seed}, size)
	copy(b, "%PDF-1.7 made up")
	return b
}

func key(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// upload sends a whole file and finishes it.
func (w *world) upload(token string, n int, file []byte) (int, body) {
	w.t.Helper()
	w.do(200, "POST", base+"/uploads", token, body{"key": key(n), "size": len(file), "name": "Ratios 2.pdf", "subject": "math"})
	for i := 0; i*PartSize < len(file); i++ {
		w.do(200, "PUT", base+"/uploads/"+key(n)+"/parts/"+strconv.Itoa(i), token, file[i*PartSize:min(len(file), (i+1)*PartSize)])
	}
	return w.raw("POST", base+"/uploads/"+key(n)+"/finish", token, nil)
}

// imported is a set that was read.
func (w *world) imported() string {
	w.t.Helper()
	status, set := w.upload(w.teacher, 1, madeUp(1001, 7))
	if status != 201 {
		w.t.Fatalf("finish: %d %v", status, set)
	}
	w.work()
	return set["id"].(string)
}

// later goes past the pauses of the readings that wait, and works on.
func (w *world) later() {
	w.t.Helper()
	w.exec(`UPDATE homework_imports SET wait_until = now() WHERE wait_until IS NOT NULL`)
	w.work()
}

func (w *world) work() {
	w.t.Helper()
	for range 5 {
		ran, err := w.svc.RunNext(w.t.Context())
		if err != nil {
			w.t.Fatal(err)
		}
		if !ran {
			return
		}
	}
}

func list(v any) []any { l, _ := v.([]any); return l }
func obj(v any) body   { m, _ := v.(body); return m }

// questions are a set's, by number from 0.
func (w *world) questions(set string) []body {
	w.t.Helper()
	var out []body
	for _, q := range list(w.do(200, "GET", base+"/sets/"+set+"/questions", w.teacher, nil)["questions"]) {
		out = append(out, obj(q))
	}
	return out
}

func (w *world) tap(set string, q body, tap body) body {
	w.t.Helper()
	return w.do(200, "POST", base+"/sets/"+set+"/questions/"+q["id"].(string)+"/check", w.teacher, tap)
}

// ready is a set with everything checked: question 6 left out, 5 is D.
func (w *world) ready() string {
	w.t.Helper()
	set := w.imported()
	qs := w.questions(set)
	w.tap(set, qs[1], body{"do": "ok"})
	w.tap(set, qs[4], body{"do": "answer", "answer": "D"})
	if out := w.tap(set, qs[5], body{"do": "leave_out"}); out["state"] != "ready" {
		w.t.Fatalf("not ready: %v", out)
	}
	return set
}
