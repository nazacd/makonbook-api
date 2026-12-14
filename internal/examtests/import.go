package examtests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests/examtestsdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// The import (spec 40.5): Claude reads an uploaded PDF and the test is
// rebuilt from what it read.
//
//  1. outline: the whole PDF, for its modules and their pages, and the
//     pages of an answer key if it has one;
//  2. read: each module's pages, for its questions, in the content format,
//     with where each figure is;
//  3. key: the answer key's pages, if any;
//  4. figures: each page with figures, drawn as a picture, for where each
//     figure is; the figure is cut out of a sharper picture of the page;
//  5. redraw: each figure drawn again as an SVG from its cut; Claude then
//     compares the redraw with the cut, and the redraw is used only if it
//     shows the same, else the cut (flagged);
//  6. solve: every question solved twice, on its own each time;
//  7. check: the answer both solutions agree on (else the key's, else the
//     first's), flagged where they disagree with each other or the key;
//  8. build: the booklet and the key as PDFs.
//
// Each step's work is kept as it is done (the questions in their rows, the
// rest in the job's data), so a job a restart cut off goes on from there.

// Reader is Claude as the import uses it: each method is one request.
type Reader interface {
	Model() string
	Outline(ctx context.Context, pdf []byte, pages int, subject string) (Outline, Usage, error)
	ReadModule(ctx context.Context, pdf []byte, in ModuleInput) ([]ReadQuestion, Usage, error)
	ReadKey(ctx context.Context, pdf []byte, modules []OutlineModule) ([]KeyAnswer, Usage, error)
	Locate(ctx context.Context, page []byte, width, height int, figures []FigureAsk) ([]FigureBox, Usage, error)
	Redraw(ctx context.Context, cut []byte, alt string) (string, Usage, error)
	Compare(ctx context.Context, cut, drawn []byte) (bool, string, Usage, error)
	Solve(ctx context.Context, in SolveInput) (SolveOutput, Usage, error)
}

// Usage is what a request cost, in tokens.
type Usage struct{ In, Out int64 }

func (u *Usage) add(v Usage) { u.In, u.Out = u.In+v.In, u.Out+v.Out }

// Outline is the PDF's shape.
type Outline struct {
	Modules  []OutlineModule `json:"modules"`
	KeyFirst int             `json:"key_first"` // pages of the answer key; 0: none
	KeyLast  int             `json:"key_last"`
}

// OutlineModule is a module and its pages (1-based, the PDF's).
type OutlineModule struct {
	Title      string `json:"title"`
	Minutes    int    `json:"minutes"`
	Directions string `json:"directions"`
	First      int    `json:"first_page"`
	Last       int    `json:"last_page"`
	Questions  int    `json:"questions"`
}

// ModuleInput says which module the pages are.
type ModuleInput struct {
	Subject   string
	Module    int // 1-based
	Title     string
	Questions int // as the outline counted them
}

// ReadQuestion is a question as Claude read it. Pages are the module's
// pages, 1-based; figures are named in the text as ![alt](fig:name).
type ReadQuestion struct {
	Number  int          `json:"number"`
	Type    string       `json:"type"`
	Passage string       `json:"passage"`
	Stem    string       `json:"stem"`
	Choices []ReadChoice `json:"choices"`
	Figures []ReadFigure `json:"figures"`
	Page    int          `json:"page"`
	Unclear string       `json:"unclear"` // what couldn't be read; "" when all of it could
}

type ReadChoice struct {
	Letter string `json:"letter"`
	Text   string `json:"text"`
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
	Answer string `json:"answer"`
}

// FigureAsk is a figure to find on a page; FigureBox where it is, in the
// picture's pixels.
type FigureAsk struct {
	Name string `json:"name"`
	Alt  string `json:"alt"`
	Near string `json:"near"` // the question's opening words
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
}

// importState is what the steps found that isn't in the questions' rows.
type importState struct {
	Outline     *Outline `json:"outline,omitempty"`
	Read        int      `json:"read"` // modules read
	KeyRead     bool     `json:"key_read"`
	PagesLocked []int    `json:"pages_done,omitempty"` // pages whose figures were looked for
	Checked     bool     `json:"checked"`
}

const (
	locateDPI = 150 // the page Claude looks at: inside the model's picture limits for A4 and Letter
	cutDPI    = 300 // the page a figure is cut from
	solvers   = 3   // solutions running at once
)

func (s *Service) runImport(ctx context.Context, job examtestsdb.ExamTestJob) error {
	q := examtestsdb.New(s.pool)
	t, err := q.GetTest(ctx, job.TestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // deleted while it was read
	}
	if err != nil {
		return err
	}
	var st importState
	_ = json.Unmarshal(job.Data, &st)
	save := func(step string, done, total int, u Usage) error {
		data, _ := json.Marshal(st)
		job.Step, job.Done, job.Total = step, int32(done), int32(total) //nolint:gosec // small
		return q.SaveJob(ctx, examtestsdb.SaveJobParams{ID: job.ID, Step: step, Done: job.Done, Total: job.Total, Data: data,
			TokensIn: u.In, TokensOut: u.Out})
	}
	var original []byte
	pdf := func() ([]byte, error) {
		if original != nil {
			return original, nil
		}
		if !t.OriginalFile.Valid {
			return nil, &ImportError{"the original PDF is missing"}
		}
		obj, err := s.store.GetUpTo(ctx, t.OriginalFile.String, MaxOriginalBytes)
		if err != nil {
			return nil, err
		}
		original = obj.Body
		return original, nil
	}
	pages := int(t.OriginalPages.Int32)

	// 1. The outline.
	if st.Outline == nil {
		if err := save("outline", 0, 1, Usage{}); err != nil {
			return err
		}
		body, err := pdf()
		if err != nil {
			return err
		}
		o, u, err := s.reader.Outline(ctx, body, pages, t.Subject)
		if err != nil {
			return err
		}
		if err := checkOutline(&o, pages); err != nil {
			return err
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
		raw, _ := json.Marshal(modules)
		if err := q.SetModules(ctx, examtestsdb.SetModulesParams{ID: t.ID, Modules: raw}); err != nil {
			return err
		}
		if err := save("outline", 1, 1, u); err != nil {
			return err
		}
	}
	o := st.Outline

	// 2. Each module's questions, numbered on from the modules before.
	for st.Read < len(o.Modules) {
		if err := save("read", st.Read, len(o.Modules), Usage{}); err != nil {
			return err
		}
		m := o.Modules[st.Read]
		body, err := pdf()
		if err != nil {
			return err
		}
		part, err := s.typeset.Extract(ctx, body, m.First, m.Last)
		if err != nil {
			return err
		}
		in := ModuleInput{Subject: t.Subject, Module: st.Read + 1, Title: m.Title, Questions: m.Questions}
		read, u, err := s.reader.ReadModule(ctx, part, in)
		if err != nil {
			return err
		}
		if readShort(read, m.Questions) != "" {
			// Once more: a read that comes back short is not kept.
			var again Usage
			read, again, err = s.reader.ReadModule(ctx, part, in)
			u.add(again)
			if err != nil {
				return err
			}
			if short := readShort(read, m.Questions); short != "" {
				_ = save("read", st.Read, len(o.Modules), u)
				return &ImportError{fmt.Sprintf("Module %d (%s, pages %d to %d): %s", st.Read+1, strings.TrimSpace(m.Title), m.First, m.Last, short)}
			}
		}
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			tq := examtestsdb.New(tx)
			existing, err := tq.Questions(ctx, t.ID)
			if err != nil {
				return err
			}
			next := 1
			for _, x := range existing {
				if int(x.Module) <= st.Read {
					next = int(x.Number) + 1
				} else if err := tq.DeleteQuestion(ctx, examtestsdb.DeleteQuestionParams{TestID: t.ID, Number: x.Number}); err != nil {
					return err // a half-read module from before a restart
				}
			}
			sort.SliceStable(read, func(i, j int) bool { return read[i].Number < read[j].Number })
			for _, r := range read {
				if err := tq.InsertQuestion(ctx, insertRead(t.ID, next, st.Read+1, m.First-1, r)); err != nil {
					return err
				}
				next++
			}
			st.Read++
			data, _ := json.Marshal(st)
			return tq.SaveJob(ctx, examtestsdb.SaveJobParams{ID: job.ID, Step: "read", Done: int32(st.Read), Total: int32(len(o.Modules)), //nolint:gosec // small
				Data: data, TokensIn: u.In, TokensOut: u.Out})
		})
		if err != nil {
			return err
		}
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
			part, err := s.typeset.Extract(ctx, body, o.KeyFirst, o.KeyLast)
			if err != nil {
				return err
			}
			answers, u, err := s.reader.ReadKey(ctx, part, o.Modules)
			if err != nil {
				return err
			}
			if err := s.applyKey(ctx, q, t.ID, answers); err != nil {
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
	qs, err := s.questions(ctx, q, t.ID)
	if err != nil {
		return err
	}
	byPage := map[int][]int{} // page → question numbers with a figure on it still to cut
	for _, x := range qs {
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
		u, err := s.cutPage(ctx, q, t.ID, body, page, byPage[page])
		if err != nil {
			return err
		}
		st.PagesLocked = append(st.PagesLocked, page)
		if err := save("figures", len(st.PagesLocked), total, u); err != nil {
			return err
		}
	}

	// 5. Each figure redrawn, and the redraw compared with its cut.
	if qs, err = s.questions(ctx, q, t.ID); err != nil {
		return err
	}
	type figRef struct{ q, i int }
	var redo []figRef
	done := 0
	for qi, x := range qs {
		for fi, f := range x.Figures {
			switch {
			case f.Cut != "" && f.Match == nil:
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
		u, err := s.redraw(ctx, t.ID, &x, r.i)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(x.Figures)
		if err := q.SetFiguresAndFlags(ctx, examtestsdb.SetFiguresAndFlagsParams{TestID: t.ID, Number: int16(x.Number), Figures: raw, Flags: x.Flags}); err != nil { //nolint:gosec // small
			return err
		}
		qs[r.q] = x
		done++
		if err := save("redraw", done, total, u); err != nil {
			return err
		}
	}

	// 6. Every question solved twice.
	if qs, err = s.questions(ctx, q, t.ID); err != nil {
		return err
	}
	if err := s.solveAll(ctx, q, t, qs, save); err != nil {
		return err
	}

	// 7. The answers, and what the examiner has to look at.
	if !st.Checked {
		if qs, err = s.questions(ctx, q, t.ID); err != nil {
			return err
		}
		for _, x := range qs {
			p := outcome(x)
			p.TestID, p.Number = t.ID, int16(x.Number) //nolint:gosec // small
			if err := q.SetOutcome(ctx, p); err != nil {
				return err
			}
		}
		st.Checked = true
		if err := save("check", 1, 1, Usage{}); err != nil {
			return err
		}
	}

	// 8. The PDFs; then an examiner reviews it.
	if err := save("build", 0, 1, Usage{}); err != nil {
		return err
	}
	if err := q.Touch(ctx, t.ID); err != nil {
		return err
	}
	if err := s.build(ctx, job); err != nil {
		return err
	}
	if err := save("done", 1, 1, Usage{}); err != nil {
		return err
	}
	return q.SetState(ctx, examtestsdb.SetStateParams{ID: t.ID, State: StateReview})
}

// checkOutline keeps an outline that makes sense of the PDF.
func checkOutline(o *Outline, pages int) error {
	if len(o.Modules) == 0 {
		return &ImportError{"Claude found no test in this PDF"}
	}
	if len(o.Modules) > 9 {
		return &ImportError{"Claude found more than 9 modules: is this one test?"}
	}
	for i, m := range o.Modules {
		if m.First < 1 || m.Last < m.First || m.Last > pages {
			return &ImportError{fmt.Sprintf("Claude couldn't tell where module %d is", i+1)}
		}
	}
	if o.KeyFirst < 1 || o.KeyLast < o.KeyFirst || o.KeyLast > pages {
		o.KeyFirst, o.KeyLast = 0, 0
	}
	return nil
}

// readShort says what is wrong with a module's read, or "": too few
// questions Claude could read whole (a stem, and choices for a multiple
// choice one) for the count the outline gave, with Claude's own notes.
func readShort(read []ReadQuestion, expected int) string {
	whole := 0
	var notes []string
	for _, r := range read {
		choices := 0
		for _, c := range r.Choices {
			if strings.TrimSpace(c.Text) != "" {
				choices++
			}
		}
		if strings.TrimSpace(r.Stem) != "" && (r.Type == "grid_in" || choices >= 2) {
			whole++
		}
		if note := strings.TrimSpace(r.Unclear); note != "" && !slices.Contains(notes, note) && len(notes) < 3 {
			notes = append(notes, clip(note, 300))
		}
	}
	// The outline's count can be off by one or so: a tenth is let through.
	if whole > 0 && whole*10 >= expected*9 {
		return ""
	}
	msg := fmt.Sprintf("Claude read %d whole questions where the outline counted %d.", whole, expected)
	if len(notes) > 0 {
		msg += " Its note: " + strings.Join(notes, " ")
	}
	return msg
}

// insertRead is a read question as a row, its figures' pages the PDF's.
func insertRead(id pgtype.UUID, number, module, offset int, r ReadQuestion) examtestsdb.InsertQuestionParams {
	in := QuestionInput{Module: module, Type: r.Type, Stem: strings.TrimSpace(r.Stem)}
	if strings.TrimSpace(r.Passage) != "" {
		p := strings.TrimSpace(r.Passage)
		in.Passage = &p
	}
	var flags []string
	if r.Type != "grid_in" {
		in.Type = "mcq"
		in.Choices = map[string]string{}
		for _, c := range r.Choices {
			l := strings.ToUpper(strings.TrimSpace(c.Letter))
			if slices.Contains(choiceLetters, l) && strings.TrimSpace(c.Text) != "" {
				in.Choices[l] = strings.TrimSpace(c.Text)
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
	p := questionParams(id, number, in, figs)
	p.Flags = flags
	if p.Flags == nil {
		p.Flags = []string{}
	}
	if r.Page > 0 {
		p.Page = pgtype.Int4{Int32: int32(r.Page + offset), Valid: true} //nolint:gosec // small
	}
	if note := strings.TrimSpace(r.Unclear); note != "" {
		s := clip(note, 1000)
		p.Explanation = "Unclear when read: " + s
	}
	return p
}

// applyKey keeps the key's answers on the questions (module and number as
// the PDF prints them, matched to the questions in order).
func (s *Service) applyKey(ctx context.Context, q *examtestsdb.Queries, id pgtype.UUID, answers []KeyAnswer) error {
	qs, err := s.questions(ctx, q, id)
	if err != nil {
		return err
	}
	first := map[int]int{} // module → its first question's number
	for _, x := range qs {
		if _, ok := first[x.Module]; !ok {
			first[x.Module] = x.Number
		}
	}
	count := map[int]int{}
	for _, x := range qs {
		count[x.Module]++
	}
	for _, a := range answers {
		ans := strings.TrimSpace(a.Answer)
		if ans == "" || a.Number < 1 || a.Number > count[a.Module] || len(ans) > 12 {
			continue
		}
		n := first[a.Module] + a.Number - 1
		if err := q.SetSourceKey(ctx, examtestsdb.SetSourceKeyParams{TestID: id, Number: int16(n), SourceKey: textArg(&ans)}); err != nil { //nolint:gosec // small
			return err
		}
	}
	return nil
}

// cutPage finds the figures of these questions on a page and cuts them out.
func (s *Service) cutPage(ctx context.Context, q *examtestsdb.Queries, id pgtype.UUID, pdf []byte, page int, numbers []int) (Usage, error) {
	var u Usage
	small, err := s.typeset.Render(ctx, pdf, []int{page}, locateDPI)
	if err != nil {
		return u, err
	}
	look := small[page]
	cfg, err := png.DecodeConfig(bytes.NewReader(look))
	if err != nil {
		return u, err
	}
	// A page larger than A4 or Letter is drawn smaller, inside the limits.
	if dpi := fitDPI(cfg.Width, cfg.Height, locateDPI); dpi < locateDPI {
		if small, err = s.typeset.Render(ctx, pdf, []int{page}, dpi); err != nil {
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
		row, err := q.Question(ctx, examtestsdb.QuestionParams{TestID: id, Number: int16(n)}) //nolint:gosec // small
		if err != nil {
			return u, err
		}
		x := questionOf(row)
		rows[n] = x
		for _, f := range x.Figures {
			if f.Page == page && f.Cut == "" {
				asks = append(asks, FigureAsk{Name: fmt.Sprintf("q%d-%s", n, f.Name), Alt: f.Alt, Near: clip(x.Stem, 120)})
			}
		}
	}
	boxes, used, err := s.reader.Locate(ctx, look, cfg.Width, cfg.Height, asks)
	u.add(used)
	if err != nil {
		return u, err
	}
	big, err := s.typeset.Render(ctx, pdf, []int{page}, cutDPI)
	if err != nil {
		return u, err
	}
	img, err := png.Decode(bytes.NewReader(big[page]))
	if err != nil {
		return u, err
	}
	scale := float64(img.Bounds().Dx()) / float64(cfg.Width)
	for _, n := range numbers {
		x := rows[n]
		for i, f := range x.Figures {
			if f.Page != page || f.Cut != "" {
				continue
			}
			want := fmt.Sprintf("q%d-%s", n, f.Name)
			i0 := slices.IndexFunc(boxes, func(b FigureBox) bool { return b.Name == want && b.Found })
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
			key := fileKey(id, fmt.Sprintf("fig/q%d-%s-cut.png", n, f.Name))
			if err := s.store.Put(ctx, key, cut, "image/png"); err != nil {
				return u, err
			}
			x.Figures[i].Cut, x.Figures[i].Key, x.Figures[i].Kind = key, key, "png"
		}
		raw, _ := json.Marshal(x.Figures)
		if err := q.SetFiguresAndFlags(ctx, examtestsdb.SetFiguresAndFlagsParams{TestID: id, Number: int16(n), Figures: raw, Flags: x.Flags}); err != nil { //nolint:gosec // small
			return u, err
		}
	}
	return u, nil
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
	var out bytes.Buffer
	if err := png.Encode(&out, sub.SubImage(r)); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

// redraw draws a figure again and compares it with its cut; the redraw is
// used only when it shows the same.
func (s *Service) redraw(ctx context.Context, id pgtype.UUID, x *Question, i int) (Usage, error) {
	var u Usage
	f := &x.Figures[i]
	no := false
	cut, _, err := s.figureBytes(ctx, false, f.Cut)
	if err != nil {
		return u, err
	}
	keepCut := func(note string) (Usage, error) {
		f.Key, f.Kind, f.Match, f.Note = f.Cut, "png", &no, note
		x.Flags = addFlag(x.Flags, FlagFigureCut)
		return u, nil
	}
	svg, used, err := s.reader.Redraw(ctx, cut, f.Alt)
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
	drawn, err := s.typeset.SVG(ctx, clean, min(max(cfg.Width, 200), 1600))
	if err != nil {
		if ctx.Err() != nil {
			return u, err
		}
		return keepCut("The redraw couldn't be drawn: the cut from the original is used.")
	}
	key := fileKey(id, fmt.Sprintf("fig/q%d-%s-redrawn.svg", x.Number, f.Name))
	if err := s.store.Put(ctx, key, clean, "image/svg+xml"); err != nil {
		return u, err
	}
	f.Redrawn = key
	match, note, used, err := s.reader.Compare(ctx, cut, drawn)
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
func (s *Service) solveAll(ctx context.Context, q *examtestsdb.Queries, t examtestsdb.GetTestRow, qs []Question, save func(string, int, int, Usage) error) error {
	type work struct {
		x Question
	}
	var jobs []work
	done := 0
	for _, x := range qs {
		have := min(len(x.Solves), 2)
		done += have
		for range 2 - have {
			jobs = append(jobs, work{x})
		}
	}
	total := 2 * len(qs)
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
				out, u, err := s.solveOne(ctx, t.Subject, w.x)
				mu.Lock()
				if err != nil && ctx.Err() != nil {
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					continue
				}
				raw, _ := json.Marshal(out)
				if e := q.AddSolve(ctx, examtestsdb.AddSolveParams{TestID: t.ID, Number: int16(w.x.Number), Solve: raw}); e != nil && firstErr == nil { //nolint:gosec // small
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

// solveOne is one solution; a failed one is kept with its error (the
// question is flagged), only the context's end stops the import.
func (s *Service) solveOne(ctx context.Context, subject string, x Question) (Solve, Usage, error) {
	in := SolveInput{Subject: subject, Type: x.Type, Stem: x.Stem, Choices: x.Choices, Domains: practice.Taxonomy[subject]}
	if x.Passage != nil {
		in.Passage = *x.Passage
	}
	for _, f := range x.Figures {
		if f.Cut == "" {
			continue
		}
		if body, _, err := s.figureBytes(ctx, false, f.Cut); err == nil {
			in.Figures = append(in.Figures, body)
		}
	}
	out, u, err := s.reader.Solve(ctx, in)
	sv := Solve{Model: s.reader.Model()}
	if err != nil {
		if ctx.Err() != nil {
			return sv, u, err
		}
		sv.Error = clip(err.Error(), 300)
		return sv, u, nil
	}
	sv.Answer, sv.Solution = clip(strings.TrimSpace(out.Answer), 12), strings.TrimSpace(out.Solution)
	sv.Domain, sv.Skill, sv.Difficulty = out.Domain, out.Skill, out.Difficulty
	if x.Type == "mcq" {
		sv.Answer = strings.ToUpper(sv.Answer)
		if _, ok := x.Choices[sv.Answer]; !ok {
			sv.Error = "answered " + sv.Answer + ", not one of the choices"
		}
	} else if sv.Answer == "" {
		sv.Error = "gave no answer"
	}
	return sv, u, nil
}

// outcome decides a question's answer from its two solutions and the
// source's key, and flags what an examiner has to look at.
func outcome(x Question) examtestsdb.SetOutcomeParams {
	flags := slices.DeleteFunc(slices.Clone(x.Flags), func(f string) bool {
		return f == FlagSolversDisagree || f == FlagKeyDiffers || f == FlagNotSolved
	})
	var ok []Solve
	for _, sv := range x.Solves {
		if sv.Error == "" && sv.Answer != "" {
			ok = append(ok, sv)
		}
	}
	same := func(a, b string) bool { return sameAnswer(x.Type, a, b) }
	key := ""
	if x.SourceKey != nil {
		key = strings.TrimSpace(*x.SourceKey)
		if x.Type == "mcq" {
			key = strings.ToUpper(key)
			if _, in := x.Choices[key]; !in {
				key = ""
			}
		}
	}
	chosen := ""
	switch {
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
	p := examtestsdb.SetOutcomeParams{Flags: flags, Explanation: x.Explanation, Domain: x.Domain, Skill: x.Skill}
	switch {
	case x.Type == "mcq" && chosen != "":
		p.Correct = textArg(&chosen)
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
				p.Difficulty = textArg(&d)
			}
			break
		}
	}
	if x.Difficulty != nil && !p.Difficulty.Valid {
		p.Difficulty = textArg(x.Difficulty)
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
