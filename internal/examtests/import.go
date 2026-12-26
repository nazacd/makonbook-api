package examtests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/nazacd/makonbook-api/internal/practice"
)

// The import (spec 40.5): Claude reads an uploaded PDF and the test is
// rebuilt from what it read.
//
//  1. outline: the whole PDF, for its modules and their pages, and the
//     pages of an answer key if it has one;
//  2. read: each module's pages, for its questions, in the content format,
//     with where each figure is: one request a page, the module's pages
//     cached between them, then the questions still missing asked for by
//     number, a few at a time, twice at most; what is read is kept in the
//     job as it comes, so a Retry asks only for what is still missing;
//  3. key: the answer key's pages, if any;
//  4. figures: each page with figures, drawn as a picture, for where each
//     figure is; the figure is cut out of a sharper picture of the page;
//  5. redraw: each figure drawn again as an SVG from its cut; Claude then
//     compares the redraw with the cut, and the redraw is used only if it
//     shows the same, else the cut (flagged);
//  6. solve: every question solved twice, on its own each time;
//  7. check: the answer both solutions agree on (else the key's, else the
//     first's), flagged where they disagree with each other or the key;
//  8. build: the booklet and the key as PDFs (the exam library's own).
//
// Each step's work is kept as it is done (the questions in their rows, the
// rest in the job's data), so a job a restart cut off goes on from there.
//
// The steps are the Importer's; where what they find is kept is the Book's.
// The exam library's book is its tables (book.go); teachers' own homework
// (spec 46, internal/ownhomework) reads its PDFs with the same Importer into
// tables of its own, with other Options: no redraw, no PDFs, a picture of
// each question cut out of its page.

// Tools reads PDFs: the typesetter (platform/typeset), or anything that does
// the same.
type Tools interface {
	Render(ctx context.Context, pdf []byte, pages []int, dpi int) (map[int][]byte, error)
	Extract(ctx context.Context, pdf []byte, first, last int) ([]byte, error)
	SVG(ctx context.Context, svg []byte, width int) ([]byte, error)
}

// ErrStop, in a Reader's error, ends the import there: nothing more may be
// asked (where a failed request otherwise only flags its question).
var ErrStop = errors.New("the import was stopped")

// ErrAway, in a Reader's error: the provider doesn't answer, or is too busy,
// after several tries. A homework's import stops there and goes on when it is
// tried again; its questions aren't left as if nobody could solve them.
var ErrAway = errors.New("the AI doesn't answer")

// ErrNothing: every page was asked for in every way, and none gave a question.
var ErrNothing = errors.New("not one page gave a question")

// Options is how an import differs from the exam library's (the zero value).
type Options struct {
	// CutsOnly: a figure is shown as it was cut out of its page, never
	// redrawn; every question with one is flagged for a look.
	CutsOnly bool
	// QuestionCuts: each question is cut out of its page as a picture too
	// (Question.Cut), and every page kept as a light picture (Book.SetPage).
	QuestionCuts bool
	// MaxQuestions an outline may count; more is no import (0: any number).
	MaxQuestions int
	// ReadWhole: the percent of a part's questions that must be read whole
	// (0: 90). Fewer than all are told to the Book (Short).
	ReadWhole int
	// MaxAnswer is a written answer's longest form (0: 12).
	MaxAnswer int
}

// Importer runs an import's steps, but the last: laying out PDFs is the
// exam library's own.
type Importer struct {
	Store  Store
	Tools  Tools
	Reader Reader
	Log    *slog.Logger
	// Many solves several questions in one request, and a second time only
	// those the PDF's own answers don't confirm (solveMany); nil: each
	// question alone, twice.
	Many ManySolver
	// Counter counts a homework's questions again after they were read
	// (readPart); nil: they are read against the outline's numbers.
	Counter Counter
	// Same says whether two typed answers are the same, where they aren't
	// written the same; nil: only equal numbers are.
	Same func(a, b string) bool
	Options
}

// Progress is where an import is: its step, how far, what its steps found
// that isn't in the questions (Data, given back to Run after a restart), and
// what the last requests used.
type Progress struct {
	Step        string
	Done, Total int
	Data        []byte
	Usage       Usage
}

// Book is what an import reads and where it keeps what it finds.
type Book interface {
	Subject() string
	Pages() int
	Original(ctx context.Context) ([]byte, error)
	// Put stores a file of the book under a name, and gives its key.
	Put(ctx context.Context, name string, body []byte, contentType string) (string, error)
	Save(ctx context.Context, p Progress) error
	SetModules(ctx context.Context, modules []Module) error
	// AddModule stores the questions of the module after the first before
	// ones, numbered on from theirs (make is told the first number), and the
	// progress with them; anything of the later modules goes first.
	AddModule(ctx context.Context, before int, numbered func(first int) []Question, p Progress) error
	Questions(ctx context.Context) ([]Question, error)
	Question(ctx context.Context, number int) (Question, error)
	SetSourceKey(ctx context.Context, number int, answer string) error
	SetFigures(ctx context.Context, q Question) error // its figures, flags and cut
	SetPage(ctx context.Context, page int, key string) error
	AddSolve(ctx context.Context, number int, s Solve) error
	SetOutcome(ctx context.Context, number int, o Outcome) error
	// Short: fewer questions were read than the PDF seems to have; missing
	// are the labels of the others, "" for one without, as far as known.
	// skipped are numbers its row leaves out, which nobody saw.
	Short(ctx context.Context, read, seen int, missing, skipped []string, gone []int) error
}

// Outcome is a question's answer as its solutions and the source's key
// decided it, and what a person has to look at.
type Outcome struct {
	Correct     *string
	Accepted    []string
	Explanation string
	Domain      string
	Skill       string
	Difficulty  *string
	Flags       []string
}

// Reader is Claude as the import uses it: each method is one request.
type Reader interface {
	Model() string
	Outline(ctx context.Context, pdf []byte, pages int, subject string) (Outline, Usage, error)
	Read(ctx context.Context, pdf []byte, in ReadInput) ([]ReadQuestion, Usage, error)
	ReadKey(ctx context.Context, pdf []byte, modules []OutlineModule) ([]KeyAnswer, Usage, error)
	Locate(ctx context.Context, page []byte, width, height int, figures []FigureAsk) ([]FigureBox, Usage, error)
	Redraw(ctx context.Context, cut []byte, alt string) (string, Usage, error)
	Compare(ctx context.Context, cut, drawn []byte) (bool, string, Usage, error)
	Solve(ctx context.Context, in SolveInput) (SolveOutput, Usage, error)
}

// Usage is what a request cost, in tokens and in millionths of a dollar.
type Usage struct{ In, Out, Cost int64 }

func (u *Usage) add(v Usage) { u.In, u.Out, u.Cost = u.In+v.In, u.Out+v.Out, u.Cost+v.Cost }

// Outline is the PDF's shape.
type Outline struct {
	Modules  []OutlineModule `json:"modules"`
	KeyFirst int             `json:"key_first"` // pages of the answer key; 0: none
	KeyLast  int             `json:"key_last"`
}

// OutlineModule is a module and its pages (1-based, the PDF's), with the
// numbers printed on its first and last question (0 when not numbered).
type OutlineModule struct {
	Title       string `json:"title"`
	Minutes     int    `json:"minutes"`
	Directions  string `json:"directions"`
	First       int    `json:"first_page"`
	Last        int    `json:"last_page"`
	Questions   int    `json:"questions"`
	FirstNumber int    `json:"first_number"`
	LastNumber  int    `json:"last_number"`
}

// numbered: the module's questions carry printed numbers, First to Last.
func (m OutlineModule) numbered() bool { return m.FirstNumber > 0 }

// ReadInput says what to copy out of a module's pages: the questions that
// start on one page, or the questions with these numbers.
type ReadInput struct {
	FirstPage   int // of a homework's part, in the whole PDF
	Subject     string
	Module      int // 1-based
	Title       string
	Pages       int // in the PDF given
	First, Last int // the module's printed numbers; 0 when not numbered
	Questions   int // as the outline counted them
	Page        int // 1-based; with no Numbers
	Numbers     []int
	// A homework's page once more: the questions with these labels ("": one
	// more without), and how those that are there already begin.
	Labels []string
	Have   []string
}

// ReadQuestion is a question as Claude read it. Pages are the module's
// pages, 1-based; figures are named in the text as ![alt](fig:name).
type ReadQuestion struct {
	Number  int               `json:"number"`
	Label   string            `json:"label,omitempty"` // a homework's: the number as printed, with its letter
	Type    string            `json:"type"`
	Passage string            `json:"passage"`
	Stem    string            `json:"stem"`
	Choices map[string]string `json:"choices"` // A to D; "" for none
	Figures []ReadFigure      `json:"figures"`
	Page    int               `json:"page"`
	Unclear string            `json:"unclear"` // what couldn't be read; "" when all of it could
}

type ReadFigure struct {
	Name string `json:"name"`
	Alt  string `json:"alt"`
	Page int    `json:"page"`
}

// KeyAnswer is one line of the answer key: a module's question number.
type KeyAnswer struct {
	Module int    `json:"module"`
	Number int    `json:"number"`
	Label  string `json:"label,omitempty"` // a homework's, as the question's
	Answer string `json:"answer"`
}

// FigureAsk is a figure to find on a page; FigureBox where it is, in the
// picture's pixels.
type FigureAsk struct {
	Name string `json:"name"`
	Alt  string `json:"alt"`
	Near string `json:"near"` // the question's opening words
	// Whole: find the whole question, not a figure (Options.QuestionCuts).
	Whole bool `json:"whole_question,omitempty"`
}

type FigureBox struct {
	Name  string `json:"name"`
	Found bool   `json:"found"`
	X0    int    `json:"x0"`
	Y0    int    `json:"y0"`
	X1    int    `json:"x1"`
	Y1    int    `json:"y1"`
}

// SolveInput is a question to solve, with its figures as pictures.
type SolveInput struct {
	Subject string
	Type    string
	Passage string
	Stem    string
	Choices map[string]string
	Figures [][]byte // PNG
	Domains map[string][]string
}

// SolveOutput is one solution.
type SolveOutput struct {
	Answer     string `json:"answer"`
	Solution   string `json:"solution"`
	Domain     string `json:"domain"`
	Skill      string `json:"skill"`
	Difficulty string `json:"difficulty"`
	// Ordered: "yes" or "no" for a homework's answer of several values.
	Ordered string `json:"ordered,omitempty"`
}

// importState is what the steps found that isn't in the questions' rows.
type importState struct {
	Outline     *Outline       `json:"outline,omitempty"`
	Read        int            `json:"read"` // modules read
	KeyRead     bool           `json:"key_read"`
	Partial     []ReadQuestion `json:"partial,omitempty"`    // what is read so far of the module being read
	PagesLocked []int          `json:"pages_done,omitempty"` // pages whose figures were looked for
	Checked     bool           `json:"checked"`
	Pictures    bool           `json:"pictures,omitempty"` // every page is kept as a light picture
	Seen        int            `json:"seen,omitempty"`     // questions the outline counted in the parts read
	// A homework's: the pages the outline left out were looked at, how far the
	// part being read is, and what was read and is missing of the parts before.
	LeftOut bool      `json:"left_out,omitempty"`
	Part    *partRead `json:"part,omitempty"`
	Got     int       `json:"got,omitempty"`
	Missing []string  `json:"missing,omitempty"`
	Skipped []string  `json:"skipped,omitempty"`
	Gone    []int     `json:"gone,omitempty"`  // pages that couldn't be read
	Tried   []string  `json:"tried,omitempty"` // what the usual model gave nothing to use for (tries)
}

const (
	locateDPI = 150 // the page Claude looks at: inside the model's picture limits for A4 and Letter
	cutDPI    = 300 // the page a figure is cut from
	solvers   = 3   // requests running at once
	askAgain  = 2   // rounds of asking for a module's questions still missing, by number
	askAtOnce = 4   // numbers in one such ask
)

// Run reads the book's PDF into its questions, from where data (the last
// Progress saved) says an earlier run stopped.
func (s *Importer) Run(ctx context.Context, b Book, data []byte) (ended error) {
	var st importState
	_ = json.Unmarshal(data, &st)
	useless := &tries{keys: st.Tried}
	var last Progress
	save := func(step string, done, total int, u Usage) error {
		st.Tried = useless.list()
		data, _ := json.Marshal(st)
		last = Progress{Step: step, Done: done, Total: total}
		return b.Save(ctx, Progress{Step: step, Done: done, Total: total, Data: data, Usage: u})
	}
	if s.Counter != nil {
		ctx = context.WithValue(ctx, triesKey{}, useless)
		defer func() {
			if ended != nil && ctx.Err() == nil && len(useless.list()) > len(st.Tried) {
				_ = save(last.Step, last.Done, last.Total, Usage{})
			}
		}()
	}
	var original []byte
	pdf := func() ([]byte, error) {
		if original != nil {
			return original, nil
		}
		body, err := b.Original(ctx)
		original = body
		return body, err
	}
	pages := b.Pages()

	// 1. The outline.
	if st.Outline == nil {
		if err := save("outline", 0, 1, Usage{}); err != nil {
			return err
		}
		body, err := pdf()
		if err != nil {
			return err
		}
		first, note := asked(ctx, "outline", 0)
		o, u, err := s.Reader.Outline(first, body, pages, b.Subject())
		note(err)
		if s.Counter != nil && err != nil && !stops(ctx, err) {
			// Without it, all pages are one part.
			s.Log.Warn("homework: read without its parts", "err", err)
			o, err = Outline{Modules: []OutlineModule{{First: 1, Last: pages}}}, nil
		}
		if err != nil {
			return err
		}
		if s.Counter != nil {
			parts := len(o.Modules)
			if o.tidy(pages); parts > 0 && len(o.Modules) == 0 {
				o.Modules = []OutlineModule{{First: 1, Last: pages}} // on pages there aren't
			}
		}
		if err := checkOutline(&o, pages); err != nil {
			_ = save("outline", 0, 1, u) // what was spent stays counted
			return err
		}
		if n := counted(o); s.MaxQuestions > 0 && n > s.MaxQuestions {
			_ = save("outline", 0, 1, u)
			return &ImportError{Code: ImportTooMany, Message: fmt.Sprintf("the PDF has %d questions: at most %d can be read", n, s.MaxQuestions)}
		}
		st.Outline = &o
		modules := make([]Module, 0, len(o.Modules))
		for i, m := range o.Modules {
			title := strings.TrimSpace(m.Title)
			if title == "" {
				title = fmt.Sprintf("Module %d", i+1)
			}
			modules = append(modules, Module{Title: clip(title, 80), Minutes: min(max(m.Minutes, 0), 300), Directions: clip(strings.TrimSpace(m.Directions), 4000)})
		}
		if err := b.SetModules(ctx, modules); err != nil {
			return err
		}
		if err := save("outline", 1, 1, u); err != nil {
			return err
		}
	}
	o := st.Outline
	if s.Counter != nil && !st.LeftOut {
		body, err := pdf()
		if err != nil {
			return err
		}
		if err := s.leftOut(ctx, b, body, o, pages); err != nil {
			return err
		}
		st.LeftOut = true
		if err := save("outline", 1, 1, Usage{}); err != nil {
			return err
		}
	}

	// 2. Each module's questions, numbered on from the modules before.
	allPages, pagesBefore := 0, 0
	for i, m := range o.Modules {
		allPages += m.Last - m.First + 1
		if i < st.Read {
			pagesBefore += m.Last - m.First + 1
		}
	}
	for st.Read < len(o.Modules) {
		if err := save("read", pagesBefore, allPages, Usage{}); err != nil {
			return err
		}
		m := o.Modules[st.Read]
		body, err := pdf()
		if err != nil {
			return err
		}
		part, err := s.Tools.Extract(ctx, body, m.First, m.Last)
		if err != nil {
			return err
		}
		var read []ReadQuestion
		var u Usage
		if s.Counter != nil {
			if st.Part == nil {
				st.Part = &partRead{}
			}
			var short shortOf
			read, short, err = s.readPart(ctx, part, b.Subject(), st.Read, m, st.Part, s.MaxQuestions-st.Got, func(pages int) error {
				return save("read", pagesBefore+pages, allPages, Usage{})
			})
			if err == nil {
				st.Got += len(read) - len(short.missing) - short.blank
				st.Missing, st.Skipped = append(st.Missing, short.missing...), append(st.Skipped, short.skipped...)
				for _, p := range short.gone {
					st.Gone = append(st.Gone, m.First+p-1)
				}
				for i := range read {
					read[i] = allFigures(read[i])
				}
				st.Part = nil
			}
		} else {
			read, u, err = s.readModule(ctx, part, b.Subject(), st.Read, m, st.Partial, func(pages int, sofar []ReadQuestion) error {
				st.Partial = sofar
				return save("read", pagesBefore+pages, allPages, Usage{})
			})
		}
		if err != nil {
			_ = save("read", pagesBefore, allPages, u) // what was spent stays counted
			return err
		}
		before := st.Read
		st.Read++
		st.Partial = nil
		st.Seen += max(m.Questions, len(read))
		pagesBefore += m.Last - m.First + 1
		data, _ := json.Marshal(st)
		if err := b.AddModule(ctx, before, func(first int) []Question {
			qs := make([]Question, 0, len(read))
			for i, r := range read {
				qs = append(qs, readQuestion(first+i, before+1, m.First-1, r))
			}
			return qs
		}, Progress{Step: "read", Done: pagesBefore, Total: allPages, Data: data, Usage: u}); err != nil {
			return err
		}
	}

	if s.Counter != nil && st.Got == 0 && !st.Checked {
		// Not one question was read: a set of empty places helps nobody. Tried
		// again, all of it is asked for again.
		st = importState{Outline: st.Outline, LeftOut: st.LeftOut}
		if err := save("read", 0, allPages, Usage{}); err != nil {
			return err
		}
		return ErrNothing
	}

	// 3. The answer key, if the PDF has one.
	if !st.KeyRead {
		if o.KeyFirst > 0 {
			if err := save("key", 0, 1, Usage{}); err != nil {
				return err
			}
			body, err := pdf()
			if err != nil {
				return err
			}
			part, err := s.Tools.Extract(ctx, body, o.KeyFirst, o.KeyLast)
			if err != nil {
				return err
			}
			first, note := asked(ctx, "key", 0)
			answers, u, err := s.Reader.ReadKey(first, part, o.Modules)
			note(err)
			if s.Counter != nil && err != nil && !stops(ctx, err) {
				answers, err = s.keyByPage(ctx, part, o)
			}
			if err != nil {
				return err
			}
			if s.Counter != nil {
				err = s.keyByLabel(ctx, b, answers)
			} else {
				err = s.applyKey(ctx, b, o, answers)
			}
			if err != nil {
				return err
			}
			st.KeyRead = true
			if err := save("key", 1, 1, u); err != nil {
				return err
			}
		}
		st.KeyRead = true
	}

	// 4. Where each figure is, cut out of its page.
	qs, err := b.Questions(ctx)
	if err != nil {
		return err
	}
	byPage := map[int][]int{} // page → question numbers with a figure on it still to cut
	for _, x := range qs {
		if s.QuestionCuts && x.Cut == "" && x.Page != nil && !slices.Contains(st.PagesLocked, *x.Page) {
			byPage[*x.Page] = append(byPage[*x.Page], x.Number)
		}
		for _, f := range x.Figures {
			if f.Cut == "" && f.Page > 0 && !slices.Contains(st.PagesLocked, f.Page) && !slices.Contains(byPage[f.Page], x.Number) {
				byPage[f.Page] = append(byPage[f.Page], x.Number)
			}
		}
	}
	todo := make([]int, 0, len(byPage))
	for p := range byPage {
		todo = append(todo, p)
	}
	sort.Ints(todo)
	total := len(st.PagesLocked) + len(todo)
	for _, page := range todo {
		if err := save("figures", len(st.PagesLocked), total, Usage{}); err != nil {
			return err
		}
		body, err := pdf()
		if err != nil {
			return err
		}
		u, err := s.cutPage(ctx, b, body, page, byPage[page])
		if err != nil {
			return err
		}
		st.PagesLocked = append(st.PagesLocked, page)
		if err := save("figures", len(st.PagesLocked), total, u); err != nil {
			return err
		}
	}

	if s.QuestionCuts && !st.Pictures {
		body, err := pdf()
		if err != nil {
			return err
		}
		if err := s.lightPages(ctx, b, body, pages, st.PagesLocked); err != nil {
			return err
		}
		st.Pictures = true
	}

	// 5. Each figure redrawn, and the redraw compared with its cut.
	if qs, err = b.Questions(ctx); err != nil {
		return err
	}
	type figRef struct{ q, i int }
	var redo []figRef
	done := 0
	for qi, x := range qs {
		for fi, f := range x.Figures {
			switch {
			case f.Cut != "" && f.Match == nil && !s.CutsOnly:
				redo = append(redo, figRef{qi, fi})
			case f.Cut != "":
				done++
			}
		}
	}
	total = done + len(redo)
	for _, r := range redo {
		if err := save("redraw", done, total, Usage{}); err != nil {
			return err
		}
		x := qs[r.q]
		u, err := s.redraw(ctx, b, &x, r.i)
		if err != nil {
			return err
		}
		if err := b.SetFigures(ctx, x); err != nil {
			return err
		}
		qs[r.q] = x
		done++
		if err := save("redraw", done, total, u); err != nil {
			return err
		}
	}

	// 6. Every question solved twice.
	if s.Many != nil {
		if err := s.solveMany(ctx, b, save); err != nil {
			return err
		}
	} else {
		if qs, err = b.Questions(ctx); err != nil {
			return err
		}
		if err := s.solveAll(ctx, b, qs, save); err != nil {
			return err
		}
	}

	// 7. The answers, and what the examiner has to look at.
	if !st.Checked {
		if qs, err = b.Questions(ctx); err != nil {
			return err
		}
		for _, x := range qs {
			if err := b.SetOutcome(ctx, x.Number, s.decide(x)); err != nil {
				return err
			}
		}
		got, seen := len(qs), st.Seen
		if s.Counter != nil {
			got, seen = st.Got, st.Got+len(st.Missing)
		}
		if got < seen || len(st.Skipped) > 0 || len(st.Gone) > 0 {
			if err := b.Short(ctx, got, seen, st.Missing, st.Skipped, st.Gone); err != nil {
				return err
			}
		}
		st.Checked = true
		if err := save("check", 1, 1, Usage{}); err != nil {
			return err
		}
	}
	return nil
}

// counted is how many questions an outline has.
func counted(o Outline) int {
	n := 0
	for _, m := range o.Modules {
		n += m.Questions
	}
	return n
}

// checkOutline keeps an outline that makes sense of the PDF.
func checkOutline(o *Outline, pages int) error {
	if len(o.Modules) == 0 {
		return &ImportError{Code: ImportNoTest, Message: "Claude found no test in this PDF"}
	}
	if len(o.Modules) > 9 {
		return &ImportError{Code: ImportTooMany, Message: "Claude found more than 9 modules: is this one test?"}
	}
	for i := range o.Modules {
		m := &o.Modules[i]
		if m.First < 1 || m.Last < m.First || m.Last > pages {
			return &ImportError{Code: ImportUnread, Message: fmt.Sprintf("Claude couldn't tell where module %d is", i+1)}
		}
		// The printed numbers are what the read is checked against.
		if m.FirstNumber < 1 || m.LastNumber < m.FirstNumber || m.LastNumber-m.FirstNumber >= 200 {
			m.FirstNumber, m.LastNumber = 0, 0
		} else {
			m.Questions = m.LastNumber - m.FirstNumber + 1
		}
	}
	if o.KeyFirst < 1 || o.KeyLast < o.KeyFirst || o.KeyLast > pages {
		o.KeyFirst, o.KeyLast = 0, 0
	}
	return nil
}

// readModule copies a module's questions out of its pages (part). The pages
// are one PDF, cached, and each request copies the questions that start on
// one page, so that none is skipped in a long answer. In a module whose
// questions are numbered, the numbers still missing or read only in part
// are then asked for again, askAtOnce at a time, in up to askAgain rounds.
// A tenth of the module may stay unread: those questions are kept as "?"
// (flagged, not solved) for the examiner to copy from the original. More
// than that fails the import, saying how each came back.
//
// kept is what an earlier run read of the module, and keep is told the
// pages read and every answer so far, for the job to save: a Retry asks
// only for what is still missing.
func (s *Importer) readModule(ctx context.Context, part []byte, subject string, index int, m OutlineModule, kept []ReadQuestion, keep func(pages int, read []ReadQuestion) error) ([]ReadQuestion, Usage, error) {
	pages := m.Last - m.First + 1
	base := ReadInput{Subject: subject, Module: index + 1, Title: strings.TrimSpace(m.Title), Pages: pages, First: m.FirstNumber, Last: m.LastNumber, Questions: m.Questions}
	var total Usage
	// pass reads every page: the first alone, so the others find the pages
	// cached. A question's page is the page asked for when Claude gives none.
	pass := func(got func(read []ReadQuestion) error) error {
		asks := make([]ReadInput, 0, pages)
		for p := 1; p <= pages; p++ {
			in := base
			in.Page = p
			asks = append(asks, in)
		}
		onPage := func(in ReadInput, read []ReadQuestion) error {
			for i := range read {
				if read[i].Page < 1 || read[i].Page > pages {
					read[i].Page = in.Page
				}
			}
			return got(read)
		}
		if err := s.ask(ctx, part, asks[:1], &total, onPage, nil); err != nil {
			return err
		}
		return s.ask(ctx, part, asks[1:], &total, onPage, nil)
	}
	where := fmt.Sprintf("Module %d (%s, pages %d to %d)", index+1, base.Title, m.First, m.Last)

	if !m.numbered() {
		// No numbers to check: the count, and once more if it is short.
		read := func() ([]ReadQuestion, error) {
			var got []ReadQuestion
			done := 0
			err := pass(func(read []ReadQuestion) error {
				got = append(got, read...)
				done++
				return keep(done, nil)
			})
			sort.SliceStable(got, func(i, j int) bool { return got[i].Page < got[j].Page })
			return got, err
		}
		got, err := read()
		if err != nil {
			return nil, total, err
		}
		if s.short(got, m.Questions) != "" {
			again, err := read()
			if err != nil {
				return nil, total, err
			}
			if wholeCount(again) > wholeCount(got) {
				got = again
			}
			if short := s.short(got, m.Questions); short != "" {
				return nil, total, &ImportError{Code: ImportUnread, Message: where + ": " + short}
			}
		}
		return got, total, nil
	}

	byNumber := mergeRead(nil, kept, m)
	sofar := func() []ReadQuestion {
		out := make([]ReadQuestion, 0, len(byNumber))
		for n := m.FirstNumber; n <= m.LastNumber; n++ {
			if r, ok := byNumber[n]; ok {
				out = append(out, r)
			}
		}
		return out
	}
	if len(byNumber) == 0 {
		done := 0
		err := pass(func(read []ReadQuestion) error {
			byNumber = mergeRead(byNumber, read, m)
			done++
			return keep(done, sofar())
		})
		if err != nil {
			return nil, total, err
		}
	}
	for range askAgain {
		missing := unread(byNumber, m)
		if len(missing) == 0 {
			break
		}
		var asks []ReadInput
		for numbers := range slices.Chunk(missing, askAtOnce) {
			in := base
			in.Numbers = numbers
			asks = append(asks, in)
		}
		err := s.ask(ctx, part, asks, &total, func(_ ReadInput, read []ReadQuestion) error {
			byNumber = mergeRead(byNumber, read, m)
			return keep(pages, sofar())
		}, nil)
		if err != nil {
			return nil, total, err
		}
	}
	missing := unread(byNumber, m)
	if len(missing)*100 > m.Questions*(100-s.readWhole()) {
		msg := fmt.Sprintf("%s: Claude couldn't read %s whole (%s).", where, numberList(missing), whyUnread(byNumber, missing))
		if notes := readNotes(byNumber); notes != "" {
			msg += " Its note: " + notes
		}
		return nil, total, &ImportError{Code: ImportUnread, Message: msg}
	}
	out := make([]ReadQuestion, 0, m.Questions)
	page := 0
	for n := m.FirstNumber; n <= m.LastNumber; n++ {
		r, ok := byNumber[n]
		if !ok {
			r = ReadQuestion{Number: n, Type: "mcq", Page: page, Unclear: "Claude couldn't read this question: copy it from the original."}
		}
		page = r.Page
		out = append(out, r)
	}
	return out, total, nil
}

// ask sends reads, solvers at a time, and hands each answer to got, one at
// a time; the first error stops the reads not yet sent. Each read is logged
// by its numbers, so a module that won't read leaves a trail.
func (s *Importer) ask(ctx context.Context, part []byte, asks []ReadInput, total *Usage, got func(ReadInput, []ReadQuestion) error, gone func(ReadInput)) error {
	var (
		mu    sync.Mutex
		first error
		wg    sync.WaitGroup
	)
	ch := make(chan ReadInput)
	for range min(solvers, len(asks)) {
		wg.Go(func() {
			for in := range ch {
				read, u, err := s.readPage(ctx, part, in)
				mu.Lock()
				total.add(u)
				s.noteRead(in, read, u, err)
				if errors.Is(err, errNoPage) {
					read, err = nil, nil
					if gone != nil {
						gone(in)
					}
				}
				if err == nil {
					err = got(in, read)
				}
				if err != nil && first == nil {
					first = err
				}
				mu.Unlock()
			}
		})
	}
	for _, in := range asks {
		mu.Lock()
		stop := first != nil
		mu.Unlock()
		if stop {
			break
		}
		ch <- in
	}
	close(ch)
	wg.Wait()
	return first
}

// readPage is one read. Where a homework's page gives nothing to use, it is
// asked for alone, with the page its last question may run on to, and then as
// a picture. After that the page is done without: what is on it is found by
// the count, and has its places for the teacher (errNoPage).
func (s *Importer) readPage(ctx context.Context, part []byte, in ReadInput) ([]ReadQuestion, Usage, error) {
	if s.Counter == nil {
		return s.Reader.Read(ctx, part, in)
	}
	at := in.FirstPage + in.Page - 1 // in the PDF
	first, note := asked(ctx, fmt.Sprintf("read/%d/%t", at, len(in.Labels) > 0), at)
	read, spent, err := s.Reader.Read(first, part, in)
	note(err)
	if err == nil || stops(ctx, err) {
		return read, spent, err
	}
	if len(in.Labels) > 0 {
		return nil, spent, errNoPage // it was read before; what is missing has its place
	}
	alone := func(pdf []byte, pages int) ([]ReadQuestion, error) {
		one := in
		one.Pages, one.Page, one.Questions = pages, 1, 0
		read, u, err := s.Reader.Read(withAsking(ctx, at, true), pdf, one)
		spent.add(u)
		moved := func(p int) int { return min(max(p, 1), pages) + in.Page - 1 }
		for i := range read {
			read[i].Page = moved(read[i].Page)
			for j := range read[i].Figures {
				read[i].Figures[j].Page = moved(read[i].Figures[j].Page)
			}
		}
		return read, err
	}
	last := min(in.Page+1, in.Pages)
	if in.Pages > 2 {
		if pdf, err := s.Tools.Extract(ctx, part, in.Page, last); err == nil {
			if read, err := alone(pdf, last-in.Page+1); err == nil || stops(ctx, err) {
				return read, spent, err
			}
		}
	}
	if drawn, err := s.lookAt(ctx, part, in.Page); err == nil {
		if read, err := alone(drawn, 1); err == nil || stops(ctx, err) {
			return read, spent, err
		}
	}
	return nil, spent, errNoPage
}

var errNoPage = errors.New("the page couldn't be read")

// lookAt draws a page as large as the AI looks at it.
func (s *Importer) lookAt(ctx context.Context, pdf []byte, page int) ([]byte, error) {
	for dpi := locateDPI; ; {
		drawn, err := s.Tools.Render(ctx, pdf, []int{page}, dpi)
		if err != nil {
			return nil, err
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(drawn[page]))
		if err != nil {
			return nil, err
		}
		fits := fitDPI(cfg.Width, cfg.Height, dpi)
		if fits >= dpi || dpi < locateDPI {
			return drawn[page], nil
		}
		dpi = fits
	}
}

// noteRead logs what a read gave back: the numbers read whole and those
// read in part (no text of the test).
func (s *Importer) noteRead(in ReadInput, read []ReadQuestion, u Usage, err error) {
	var full, inPart []int
	for _, r := range read {
		if whole(r) {
			full = append(full, r.Number)
		} else {
			inPart = append(inPart, r.Number)
		}
	}
	args := []any{"module", in.Module, "whole", full, "in_part", inPart, "tokens_out", u.Out}
	if len(in.Numbers) > 0 {
		args = append(args, "asked", in.Numbers)
	} else {
		args = append(args, "page", in.Page)
	}
	if err != nil {
		args = append(args, "err", err)
	}
	s.Log.Info("exam tests: read", args...)
}

// whole: a question read with its stem, and its choices if it has any.
func whole(r ReadQuestion) bool {
	if strings.TrimSpace(r.Stem) == "" {
		return false
	}
	if r.Type == "grid_in" {
		return true
	}
	choices := 0
	for _, l := range choiceLetters {
		if strings.TrimSpace(r.Choices[l]) != "" {
			choices++
		}
	}
	return choices >= 2
}

func wholeCount(read []ReadQuestion) int {
	n := 0
	for _, r := range read {
		if whole(r) {
			n++
		}
	}
	return n
}

// mergeRead adds what was read to the module's questions by number: a
// question read whole wins over one read in part, and the longer of two
// whole ones wins. Numbers outside the module are another module's.
func mergeRead(into map[int]ReadQuestion, read []ReadQuestion, m OutlineModule) map[int]ReadQuestion {
	if into == nil {
		into = map[int]ReadQuestion{}
	}
	size := func(r ReadQuestion) int { return len(r.Passage) + len(r.Stem) }
	for _, r := range read {
		if r.Number < m.FirstNumber || r.Number > m.LastNumber {
			continue
		}
		old, ok := into[r.Number]
		switch {
		case !ok, whole(r) && !whole(old), whole(r) == whole(old) && size(r) > size(old):
			into[r.Number] = r
		}
	}
	return into
}

// unread is the module's numbers not read whole.
func unread(byNumber map[int]ReadQuestion, m OutlineModule) []int {
	var out []int
	for n := m.FirstNumber; n <= m.LastNumber; n++ {
		if r, ok := byNumber[n]; !ok || !whole(r) {
			out = append(out, n)
		}
	}
	return out
}

// readNotes is up to three of Claude's notes on what it couldn't read.
func readNotes(byNumber map[int]ReadQuestion) string {
	numbers := make([]int, 0, len(byNumber))
	for n := range byNumber {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	var notes []string
	for _, n := range numbers {
		if note := strings.TrimSpace(byNumber[n].Unclear); note != "" && !slices.Contains(notes, clip(note, 300)) && len(notes) < 3 {
			notes = append(notes, clip(note, 300))
		}
	}
	return strings.Join(notes, " ")
}

// whyUnread says how the numbers missing came back: not at all, without
// the question's text, or without its choices.
func whyUnread(byNumber map[int]ReadQuestion, missing []int) string {
	var absent, noText, noChoices []int
	for _, n := range missing {
		r, ok := byNumber[n]
		switch {
		case !ok:
			absent = append(absent, n)
		case strings.TrimSpace(r.Stem) == "":
			noText = append(noText, n)
		default:
			noChoices = append(noChoices, n)
		}
	}
	var parts []string
	if len(absent) == 1 {
		parts = append(parts, numberList(absent)+" wasn't in its answers")
	} else if len(absent) > 1 {
		parts = append(parts, numberList(absent)+" weren't in its answers")
	}
	if len(noText) == 1 {
		parts = append(parts, numberList(noText)+" came back without its text")
	} else if len(noText) > 1 {
		parts = append(parts, numberList(noText)+" came back without their text")
	}
	if len(noChoices) == 1 {
		parts = append(parts, numberList(noChoices)+" came back without its choices")
	} else if len(noChoices) > 1 {
		parts = append(parts, numberList(noChoices)+" came back without their choices")
	}
	return strings.Join(parts, "; ")
}

// numberList is "question 7", "questions 3, 7 and 12" or "questions 16 to 30".
func numberList(ns []int) string {
	if len(ns) == 1 {
		return fmt.Sprintf("question %d", ns[0])
	}
	var parts []string
	for i := 0; i < len(ns); {
		j := i
		for j+1 < len(ns) && ns[j+1] == ns[j]+1 {
			j++
		}
		switch {
		case j-i >= 2:
			parts = append(parts, fmt.Sprintf("%d to %d", ns[i], ns[j]))
		case j > i:
			parts = append(parts, fmt.Sprint(ns[i]), fmt.Sprint(ns[j]))
		default:
			parts = append(parts, fmt.Sprint(ns[i]))
		}
		i = j + 1
	}
	if len(parts) == 1 {
		return "questions " + parts[0]
	}
	return "questions " + strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func (s *Importer) readWhole() int {
	if s.ReadWhole > 0 {
		return s.ReadWhole
	}
	return 90
}

// short says what is wrong with a module's read, or "": too few
// questions Claude could read whole (a stem, and choices for a multiple
// choice one) for the count the outline gave, with Claude's own notes.
func (s *Importer) short(read []ReadQuestion, expected int) string {
	var notes []string
	for _, r := range read {
		if note := strings.TrimSpace(r.Unclear); note != "" && !slices.Contains(notes, clip(note, 300)) && len(notes) < 3 {
			notes = append(notes, clip(note, 300))
		}
	}
	n := wholeCount(read)
	// The outline's count can be off by one or so: a tenth is let through.
	if n > 0 && n*100 >= expected*s.readWhole() {
		return ""
	}
	msg := fmt.Sprintf("Claude read %d whole questions where the outline counted %d.", n, expected)
	if len(notes) > 0 {
		msg += " Its note: " + strings.Join(notes, " ")
	}
	return msg
}

// readQuestion is a question as it was read, numbered in the book, its
// figures' pages the PDF's.
func readQuestion(number, module, offset int, r ReadQuestion) Question {
	in := Question{Number: number, Module: module, Label: clip(strings.TrimSpace(r.Label), 20), Type: r.Type, Stem: strings.TrimSpace(r.Stem)}
	if strings.TrimSpace(r.Passage) != "" {
		p := strings.TrimSpace(r.Passage)
		in.Passage = &p
	}
	var flags []string
	if r.Type != "grid_in" {
		in.Type = "mcq"
		in.Choices = map[string]string{}
		for _, l := range choiceLetters {
			if c := strings.TrimSpace(r.Choices[l]); c != "" {
				in.Choices[l] = c
			}
		}
		if len(in.Choices) < 2 {
			in.Choices = map[string]string{"A": "?", "B": "?", "C": "?", "D": "?"}
			flags = append(flags, FlagUnclear)
		}
	}
	if in.Stem == "" {
		in.Stem = "?"
		if !slices.Contains(flags, FlagUnclear) {
			flags = append(flags, FlagUnclear)
		}
	}
	if strings.TrimSpace(r.Unclear) != "" && !slices.Contains(flags, FlagUnclear) {
		flags = append(flags, FlagUnclear)
	}
	figs := []Figure{}
	for _, f := range r.Figures {
		name := safeName(f.Name)
		if name == "" || slices.ContainsFunc(figs, func(g Figure) bool { return g.Name == name }) {
			continue
		}
		page := f.Page
		if page < 1 {
			page = r.Page
		}
		figs = append(figs, Figure{Name: name, Alt: clip(strings.TrimSpace(f.Alt), 500), Page: page + offset})
	}
	in.Figures, in.Flags = figs, flags
	if in.Flags == nil {
		in.Flags = []string{}
	}
	if in.Type == "grid_in" {
		in.Accepted = []string{} // not answered yet
	}
	if r.Page > 0 {
		p := r.Page + offset
		in.Page = &p
	}
	if note := strings.TrimSpace(r.Unclear); note != "" {
		in.Explanation = UnclearNote + clip(note, 1000)
	}
	return in
}

// UnclearNote goes before the reader's note on what it couldn't read.
const UnclearNote = "Unclear when read: "

// applyKey keeps the key's answers on the questions. The key gives a
// module and a number as printed: the module's own number where its
// questions are numbered on from the module before (16 to 30), else the
// place in the module (1 to 15).
func (s *Importer) applyKey(ctx context.Context, b Book, o *Outline, answers []KeyAnswer) error {
	qs, err := b.Questions(ctx)
	if err != nil {
		return err
	}
	first := map[int]int{} // module → its first question's number
	count := map[int]int{}
	for _, x := range qs {
		if _, ok := first[x.Module]; !ok {
			first[x.Module] = x.Number
		}
		count[x.Module]++
	}
	for _, a := range answers {
		ans := strings.TrimSpace(a.Answer)
		if ans == "" || a.Module < 1 || a.Module > len(o.Modules) || len(ans) > s.maxAnswer() {
			continue
		}
		at := a.Number - 1
		if m := o.Modules[a.Module-1]; m.numbered() && a.Number >= m.FirstNumber && a.Number <= m.LastNumber {
			at = a.Number - m.FirstNumber
		}
		if at < 0 || at >= count[a.Module] {
			continue
		}
		n := first[a.Module] + at
		if err := b.SetSourceKey(ctx, n, ans); err != nil {
			return err
		}
	}
	return nil
}

func (s *Importer) maxAnswer() int {
	if s.MaxAnswer > 0 {
		return s.MaxAnswer
	}
	return 12
}

// cutPage finds the figures of these questions on a page and cuts them out.
func (s *Importer) cutPage(ctx context.Context, b Book, pdf []byte, page int, numbers []int) (Usage, error) {
	var u Usage
	small, err := s.Tools.Render(ctx, pdf, []int{page}, locateDPI)
	if err != nil {
		if s.Counter != nil && ctx.Err() == nil {
			return u, s.notDrawn(ctx, b, page, numbers, err)
		}
		return u, err
	}
	look := small[page]
	cfg, err := png.DecodeConfig(bytes.NewReader(look))
	if err != nil {
		return u, err
	}
	// A page larger than A4 or Letter is drawn smaller, inside the limits.
	if dpi := fitDPI(cfg.Width, cfg.Height, locateDPI); dpi < locateDPI {
		if small, err = s.Tools.Render(ctx, pdf, []int{page}, dpi); err != nil {
			return u, err
		}
		look = small[page]
		if cfg, err = png.DecodeConfig(bytes.NewReader(look)); err != nil {
			return u, err
		}
	}
	rows := map[int]Question{}
	var asks []FigureAsk
	for _, n := range numbers {
		x, err := b.Question(ctx, n)
		if err != nil {
			return u, err
		}
		rows[n] = x
		near := clip(x.Stem, 120)
		if x.Stem == "?" {
			near = strings.TrimSpace("question " + x.Label) // it couldn't be read
		}
		if s.QuestionCuts && x.Page != nil && *x.Page == page && x.Cut == "" {
			asks = append(asks, FigureAsk{Name: fmt.Sprintf("q%d", n), Alt: "a whole question", Near: near, Whole: true})
		}
		for _, f := range x.Figures {
			if f.Page == page && f.Cut == "" {
				asks = append(asks, FigureAsk{Name: fmt.Sprintf("q%d-%s", n, f.Name), Alt: f.Alt, Near: clip(x.Stem, 120)})
			}
		}
	}
	if len(asks) == 0 {
		return u, nil
	}
	boxes, used, ended := s.locate(ctx, page, look, cfg.Width, cfg.Height, asks)
	u.add(used)
	if ended != nil && len(boxes) == 0 {
		return u, ended
	}
	big, err := s.Tools.Render(ctx, pdf, []int{page}, cutDPI)
	if err != nil {
		return u, err
	}
	img, err := png.Decode(bytes.NewReader(big[page]))
	if err != nil {
		return u, err
	}
	scale := float64(img.Bounds().Dx()) / float64(cfg.Width)
	if s.QuestionCuts {
		if err := s.lightPage(ctx, b, page, img); err != nil {
			return u, err
		}
	}
	for _, n := range numbers {
		x := rows[n]
		if s.QuestionCuts && x.Page != nil && *x.Page == page && x.Cut == "" {
			// Not found: the page itself is shown.
			if i := slices.IndexFunc(boxes, func(b FigureBox) bool { return b.Name == fmt.Sprintf("q%d", n) && b.Found }); i >= 0 {
				if cut, ok := cropped(img, boxes[i], scale); ok {
					key, err := b.Put(ctx, fmt.Sprintf("cut/q%d.jpg", n), light(cut, 1000, 80), "image/jpeg")
					if err != nil {
						return u, err
					}
					x.Cut = key
				}
			}
		}
		for i, f := range x.Figures {
			if f.Page != page || f.Cut != "" {
				continue
			}
			want := fmt.Sprintf("q%d-%s", n, f.Name)
			i0 := slices.IndexFunc(boxes, func(b FigureBox) bool { return b.Name == want && b.Found })
			if i0 < 0 && ended != nil {
				continue // asked for when the reading goes on
			}
			if i0 < 0 {
				x.Figures[i].Note = "Not found on page " + fmt.Sprint(page) + ": put it in by hand."
				x.Flags = addFlag(x.Flags, FlagFigureCut)
				continue
			}
			cut, ok := crop(img, boxes[i0], scale)
			if !ok {
				x.Figures[i].Note = "Its place on page " + fmt.Sprint(page) + " couldn't be read: put it in by hand."
				x.Flags = addFlag(x.Flags, FlagFigureCut)
				continue
			}
			key, err := b.Put(ctx, fmt.Sprintf("fig/q%d-%s-cut.png", n, f.Name), cut, "image/png")
			if err != nil {
				return u, err
			}
			x.Figures[i].Cut, x.Figures[i].Key, x.Figures[i].Kind = key, key, "png"
			if s.CutsOnly {
				// The sharp cut is for solving; what is shown is a light one.
				x.Flags = addFlag(x.Flags, FlagFigureCut)
				if shown, ok := cropped(img, boxes[i0], scale); ok {
					if key, err = b.Put(ctx, fmt.Sprintf("fig/q%d-%s.jpg", n, f.Name), light(shown, 1000, 85), "image/jpeg"); err != nil {
						return u, err
					}
					x.Figures[i].Key, x.Figures[i].Kind = key, "jpg"
				}
			}
		}
		if err := b.SetFigures(ctx, x); err != nil {
			return u, err
		}
	}
	return u, ended
}

// notDrawn: a homework's page that can't be drawn has no pictures. Its
// questions stay, and the teacher puts in what is missing.
func (s *Importer) notDrawn(ctx context.Context, b Book, page int, numbers []int, why error) error {
	s.Log.Warn("homework: a page wasn't drawn", "page", page, "err", why)
	for _, n := range numbers {
		x, err := b.Question(ctx, n)
		if err != nil {
			return err
		}
		for i, f := range x.Figures {
			if f.Page == page && f.Cut == "" {
				x.Figures[i].Note = "Page " + fmt.Sprint(page) + " couldn't be drawn: put it in by hand."
				x.Flags = addFlag(x.Flags, FlagFigureCut)
			}
		}
		if err := b.SetFigures(ctx, x); err != nil {
			return err
		}
	}
	return nil
}

// fitDPI is the resolution at which a page drawn w × h at dpi fits the
// model's picture limits (2576 px on the long edge, 4784 tokens of 28 px).
func fitDPI(w, h, dpi int) int {
	scale := math.Min(1, 2576/float64(max(w, h)))
	tokens := math.Ceil(float64(w)*scale/28) * math.Ceil(float64(h)*scale/28)
	if tokens > 4784 {
		scale *= math.Sqrt(4784/tokens) * 0.97
	}
	return max(36, int(float64(dpi)*scale))
}

// crop cuts a box (in the small picture's pixels) out of the sharp page,
// with a margin.
func crop(img image.Image, b FigureBox, scale float64) ([]byte, bool) {
	cut, ok := cropped(img, b, scale)
	if !ok {
		return nil, false
	}
	var out bytes.Buffer
	if err := png.Encode(&out, cut); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

func cropped(img image.Image, b FigureBox, scale float64) (image.Image, bool) {
	r := image.Rect(int(float64(b.X0)*scale), int(float64(b.Y0)*scale), int(float64(b.X1)*scale), int(float64(b.Y1)*scale)).Canon()
	pad := img.Bounds().Dx() / 60
	r = image.Rect(r.Min.X-pad, r.Min.Y-pad, r.Max.X+pad, r.Max.Y+pad).Intersect(img.Bounds())
	if r.Dx() < 40 || r.Dy() < 40 {
		return nil, false
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return nil, false
	}
	return sub.SubImage(r), true
}

// redraw draws a figure again and compares it with its cut; the redraw is
// used only when it shows the same.
func (s *Importer) redraw(ctx context.Context, b Book, x *Question, i int) (Usage, error) {
	var u Usage
	f := &x.Figures[i]
	no := false
	cut, err := s.fileBytes(ctx, f.Cut)
	if err != nil {
		return u, err
	}
	keepCut := func(note string) (Usage, error) {
		f.Key, f.Kind, f.Match, f.Note = f.Cut, "png", &no, note
		x.Flags = addFlag(x.Flags, FlagFigureCut)
		return u, nil
	}
	svg, used, err := s.Reader.Redraw(ctx, cut, f.Alt)
	u.add(used)
	if err != nil {
		if ctx.Err() != nil {
			return u, err
		}
		return keepCut("Couldn't be redrawn: the cut from the original is used.")
	}
	clean, err := SanitizeSVG([]byte(svg))
	if err != nil {
		return keepCut("The redraw wasn't a drawing: the cut from the original is used.")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(cut))
	if err != nil {
		return u, err
	}
	drawn, err := s.Tools.SVG(ctx, clean, min(max(cfg.Width, 200), 1600))
	if err != nil {
		if ctx.Err() != nil {
			return u, err
		}
		return keepCut("The redraw couldn't be drawn: the cut from the original is used.")
	}
	key, err := b.Put(ctx, fmt.Sprintf("fig/q%d-%s-redrawn.svg", x.Number, f.Name), clean, "image/svg+xml")
	if err != nil {
		return u, err
	}
	f.Redrawn = key
	match, note, used, err := s.Reader.Compare(ctx, cut, drawn)
	u.add(used)
	if err != nil {
		if ctx.Err() != nil {
			return u, err
		}
		return keepCut("The redraw couldn't be compared: the cut from the original is used.")
	}
	if !match {
		return keepCut(clip(strings.TrimSpace(note), 500))
	}
	yes := true
	f.Key, f.Kind, f.Match, f.Note = key, "svg", &yes, clip(strings.TrimSpace(note), 500)
	return u, nil
}

// solveAll gives every question its two solutions, a few at once.
func (s *Importer) solveAll(ctx context.Context, b Book, qs []Question, save func(string, int, int, Usage) error) error {
	type work struct {
		x Question
	}
	var jobs []work
	done := 0
	total := 0
	for _, x := range qs {
		if unreadQuestion(x) {
			continue // nothing to solve until the examiner copies it
		}
		total += 2
		have := min(len(x.Solves), 2)
		done += have
		for range 2 - have {
			jobs = append(jobs, work{x})
		}
	}
	if len(jobs) == 0 {
		return nil
	}
	if err := save("solve", done, total, Usage{}); err != nil {
		return err
	}
	var mu sync.Mutex
	var firstErr error
	ch := make(chan work)
	var wg sync.WaitGroup
	for range solvers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for w := range ch {
				out, u, err := s.solveOne(ctx, b.Subject(), w.x)
				mu.Lock()
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					continue
				}
				if e := b.AddSolve(ctx, w.x.Number, out); e != nil && firstErr == nil {
					firstErr = e
				}
				done++
				if e := save("solve", done, total, u); e != nil && firstErr == nil {
					firstErr = e
				}
				mu.Unlock()
			}
		}()
	}
	for _, w := range jobs {
		mu.Lock()
		stop := firstErr != nil
		mu.Unlock()
		if stop {
			break
		}
		ch <- w
	}
	close(ch)
	wg.Wait()
	return firstErr
}

// unreadQuestion: a question kept as "?" because Claude couldn't read it.
func unreadQuestion(x Question) bool {
	return x.Stem == "?" || (x.Type == "mcq" && x.Choices["A"] == "?" && x.Choices["B"] == "?")
}

// solveOne is one solution; a failed one is kept with its error (the
// question is flagged), only the context's end and ErrStop stop the import.
func (s *Importer) solveOne(ctx context.Context, subject string, x Question) (Solve, Usage, error) {
	in, err := s.solveInput(ctx, subject, x)
	if err != nil {
		return Solve{Model: s.Reader.Model()}, Usage{}, err
	}
	out, u, err := s.Reader.Solve(ctx, in)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, ErrStop) {
			return Solve{Model: s.Reader.Model()}, u, err
		}
		return Solve{Model: s.Reader.Model(), Error: clip(err.Error(), 300)}, u, nil
	}
	return s.solved(x, out), u, nil
}

// solveInput is a question as it is sent to be solved.
func (s *Importer) solveInput(ctx context.Context, subject string, x Question) (SolveInput, error) {
	in := SolveInput{Subject: subject, Type: x.Type, Stem: x.Stem, Choices: x.Choices, Domains: practice.Taxonomy[subject]}
	if x.Passage != nil {
		in.Passage = *x.Passage
	}
	for _, f := range x.Figures {
		if f.Cut == "" {
			continue
		}
		body, err := s.fileBytes(ctx, f.Cut)
		if errors.Is(err, ErrOffice) {
			return in, err // not solved without its picture: the storage is down
		}
		if err == nil {
			in.Figures = append(in.Figures, body)
		}
	}
	return in, nil
}

// solved is an answer as it is kept.
func (s *Importer) solved(x Question, out SolveOutput) Solve {
	sv := Solve{Model: s.Reader.Model()}
	sv.Answer, sv.Solution = clip(strings.TrimSpace(out.Answer), s.maxAnswer()), strings.TrimSpace(out.Solution)
	if s.Many != nil && len([]rune(strings.TrimSpace(out.Answer))) > s.maxAnswer() {
		sv.Answer, sv.Error = "", "its answer is too long to be typed"
		return sv
	}
	sv.Domain, sv.Skill, sv.Difficulty, sv.Ordered = out.Domain, out.Skill, out.Difficulty, out.Ordered
	if x.Type == "mcq" {
		sv.Answer = strings.ToUpper(sv.Answer)
		if _, ok := x.Choices[sv.Answer]; !ok {
			sv.Error = "answered " + sv.Answer + ", not one of the choices"
		}
	} else if sv.Answer == "" {
		sv.Error = "gave no answer"
	}
	return sv
}

// fileBytes is a picture the import stored.
func (s *Importer) fileBytes(ctx context.Context, key string) ([]byte, error) {
	obj, err := s.Store.GetUpTo(ctx, key, MaxFigureBytes*2)
	return obj.Body, err
}

// usable are the solutions that gave an answer.
func usable(solves []Solve) []Solve {
	var ok []Solve
	for _, sv := range solves {
		if sv.Error == "" && sv.Answer != "" {
			ok = append(ok, sv)
		}
	}
	return ok
}

// sourceKey is the PDF's own answer to a question, or "".
func sourceKey(x Question) string {
	if x.SourceKey == nil {
		return ""
	}
	key := strings.TrimSpace(*x.SourceKey)
	if x.Type == "mcq" {
		key = strings.ToUpper(key)
		if _, in := x.Choices[key]; !in {
			return ""
		}
	}
	return key
}

// decide decides a question's answer from its two solutions and the
// source's key, and flags what an examiner has to look at.
func (s *Importer) decide(x Question) Outcome {
	flags := slices.DeleteFunc(slices.Clone(x.Flags), func(f string) bool {
		return f == FlagSolversDisagree || f == FlagKeyDiffers || f == FlagNotSolved
	})
	ok := usable(x.Solves)
	same := func(a, b string) bool { return s.same(x.Type, a, b) }
	key := sourceKey(x)
	chosen := ""
	switch {
	case s.confirmed(x):
		chosen = ok[0].Answer
	case len(ok) < 2:
		flags = addFlag(flags, FlagNotSolved)
		switch {
		case key != "":
			chosen = key
		case len(ok) == 1:
			chosen = ok[0].Answer
		}
		if key != "" && len(ok) == 1 && !same(key, ok[0].Answer) {
			flags = addFlag(flags, FlagKeyDiffers)
		}
	case same(ok[0].Answer, ok[1].Answer):
		chosen = ok[0].Answer
		if key != "" && !same(key, chosen) {
			flags = addFlag(flags, FlagKeyDiffers)
		}
	default:
		flags = addFlag(flags, FlagSolversDisagree)
		chosen = ok[0].Answer
		if key != "" {
			if !same(key, ok[0].Answer) && !same(key, ok[1].Answer) {
				flags = addFlag(flags, FlagKeyDiffers)
			}
			chosen = key
		}
	}
	p := Outcome{Flags: flags, Explanation: x.Explanation, Domain: x.Domain, Skill: x.Skill}
	switch {
	case x.Type == "mcq" && chosen != "":
		p.Correct = &chosen
	case x.Type == "grid_in" && chosen != "":
		p.Accepted = []string{chosen}
	case x.Type == "grid_in":
		p.Accepted = []string{}
	}
	// The explanation, domain, skill and difficulty of the first solution
	// that gives the chosen answer.
	for _, sv := range ok {
		if chosen != "" && same(sv.Answer, chosen) {
			p.Explanation = sv.Solution
			if sv.Domain != "" {
				p.Domain, p.Skill = clip(sv.Domain, 120), clip(sv.Skill, 120)
			}
			if slices.Contains([]string{"easy", "medium", "hard"}, sv.Difficulty) {
				d := sv.Difficulty
				p.Difficulty = &d
			}
			break
		}
	}
	if s.Many != nil && p.Domain == "" {
		// A second solution doesn't say what the question practises.
		for _, sv := range ok {
			if d := sv.Difficulty; sv.Domain != "" {
				p.Domain, p.Skill, p.Difficulty = clip(sv.Domain, 120), clip(sv.Skill, 120), &d
				break
			}
		}
	}
	if x.Difficulty != nil && p.Difficulty == nil {
		p.Difficulty = x.Difficulty
	}
	return p
}

// sameAnswer: the same letter, or the same written answer (equal numbers
// count as the same: 1/2 and .5).
func sameAnswer(qtype, a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if qtype == "mcq" {
		return strings.EqualFold(a, b)
	}
	norm := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "−", "-") }
	if norm(a) == norm(b) {
		return true
	}
	x, okA := practice.ParseNumber(a)
	y, okB := practice.ParseNumber(b)
	return okA && okB && x.Cmp(y) == 0
}

func addFlag(flags []string, f string) []string {
	if slices.Contains(flags, f) {
		return flags
	}
	return append(flags, f)
}
