package examtests

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/nazacd/makonbook-api/internal/practice"
)

// Teachers' own homework (spec 46) is read by the same Importer for a tenth
// of the money (46.3), because the teacher looks at what is unsure anyway:
//
//   - a cheaper model reads and solves, the cheapest finds the parts;
//   - the pages are read with little thinking, and counted again: what is
//     missing is asked for once (readPart);
//   - several questions are solved in one request (Importer.Many), with
//     little thinking, the solution, skill and difficulty together;
//   - a second solution, short and thought over longer, only for a question
//     whose answer in the PDF doesn't agree with the first, or that has
//     none; all of them together. There is no third.

const (
	// HomeworkModel reads and solves homework unless HOMEWORK_AI_MODEL says
	// otherwise.
	HomeworkModel = "claude-sonnet-5-6"
	// homeworkOutliner finds a PDF's parts: an easy question about all of it.
	homeworkOutliner = "claude-haiku-5-5"

	solveAtOnce = 10 // questions in one request, with their solutions
	againAtOnce = 20 // and the second time, shorter
)

// solveRoom is what a request for n solutions may write, thinking and all:
// about twice what it is expected to.
func solveRoom(n int, again bool) int64 {
	if again {
		return max(8000, 4000+1500*int64(n))
	}
	return max(8000, 2000+1400*int64(n))
}

// homeworkFallbacks can name their own fallback, besides fallbackModels.
var homeworkFallbacks = []string{"claude-sonnet-5-6", "claude-opus-5-6"}

// ForHomework reads teachers' own homework (spec 46) with the same requests:
// any worksheet, not only an SAT test, answers as students type them in the
// app, and each question found on its page. An empty model is HomeworkModel.
func (c *Claude) ForHomework(model string) *Claude {
	h := *c
	h.homework, h.model = true, model
	if model == "" {
		h.model = HomeworkModel
	}
	return &h
}

// outliner is the reader of the whole PDF at once.
func (c *Claude) outliner() *Claude {
	if !c.homework {
		return c
	}
	o := *c
	o.model = homeworkOutliner
	return &o
}

// effort is how long to think: a test's, or a homework's.
func (c *Claude) effort(test, homework anthropic.BetaOutputConfigEffort) anthropic.BetaOutputConfigEffort {
	if c.homework {
		return homework
	}
	return test
}

// onceMore asks for what is missing on a page.
func (c *Claude) onceMore(in ReadInput) string {
	var labels []string
	more := 0
	for _, l := range in.Labels {
		if l == "" {
			more++
		} else {
			labels = append(labels, l)
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Some questions of page %d of these pages were overlooked. Look at that page again from top to bottom and copy ", in.Page)
	switch {
	case len(labels) > 0 && more > 0:
		fmt.Fprintf(&out, "the ones labelled %s, and %d more without a label", strings.Join(labels, ", "), more)
	case len(labels) > 0:
		fmt.Fprintf(&out, "the ones labelled %s", strings.Join(labels, ", "))
	default:
		fmt.Fprintf(&out, "%d more", more)
	}
	out.WriteString(", each one whole. If one isn't there, leave it out: don't make one up.")
	if len(in.Have) > 0 {
		out.WriteString(" These are copied already, so leave them out:\n- " + strings.Join(in.Have, "\n- "))
	}
	return out.String()
}

// Count lists the questions on the pages. It sends what Read does before the
// pages, so that they are found kept.
func (c *Claude) Count(ctx context.Context, pdf []byte, in CountInput) ([]Listed, Usage, error) {
	doc, done, err := c.document(ctx, pdf)
	if err != nil {
		return nil, Usage{}, err
	}
	defer done()
	r := c
	if in.Quick {
		r = c.outliner()
	} else {
		doc.OfDocument.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
	}
	ask := fmt.Sprintf(`These %d pages are from a homework in %s. List in "listed" every question that begins on them, in the order they are printed: go through each page from top to bottom and leave none out. Every place that needs an answer of its own is a question, so an exercise 3 with parts a, b and c is three. `+
		`For each: the page it begins on (1 is the first of these pages), and its label, which is its number as printed with its letter (5, 3a, 3b; null if it has none; the teacher's own number where a pasted question has another inside: #4 above "Example 1" is 4). Explanations, worked examples and lists of answers have no questions: a page of them gives nothing. A question called "Example" whose solution isn't printed is one. Copy no texts: "questions" stays an empty list.

Answer with these keys, for example `+countExample, in.Pages, subjectWordsLong[in.Subject])
	var out struct {
		Listed []Listed `json:"listed"`
	}
	u, err := r.structured(ctx, r.params(anthropic.BetaOutputConfigEffortLow, 16000, c.reader(), doc, anthropic.NewBetaTextBlock(ask)), homeworkReadSchema, &out)
	return slices.DeleteFunc(out.Listed, func(l Listed) bool { return l.Page < 1 || l.Page > in.Pages }), u, err
}

// samePassage is what a homework's reader writes for a text it has just
// copied: ten questions on one text would otherwise pay for it ten times.
const samePassage = "="

func fillPassages(read []ReadQuestion) {
	last := ""
	for i := range read {
		if strings.TrimSpace(read[i].Passage) == samePassage {
			read[i].Passage = last
		}
		last = read[i].Passage
	}
}

// Solving many at once ----------------------------------------------------------------

// ManySolver solves several questions in one request.
type ManySolver interface {
	// SolveMany gives an output by question number; one may be missing.
	SolveMany(ctx context.Context, in SolveManyInput) (map[int]SolveOutput, Usage, error)
}

// SolveManyInput is what one request solves. Again: the second time, shorter
// (no skill or difficulty).
type SolveManyInput struct {
	Subject   string
	Questions []NumberedQuestion
	Domains   map[string][]string
	Again     bool
}

// NumberedQuestion is a question to solve and its number in the answer.
type NumberedQuestion struct {
	Number int
	SolveInput
}

const typedAnswer = "the answer as a student types it on one line of a phone, as short as it can be: a number (12, -0.5, 3/4), an expression in simplest form (x^2 - 9, 2sqrt(3)), several values with ; between them (2; -3), an equation (y = 2x + 3), or the word or words asked for; no units, no LaTeX, no full stop"

const orderedAsk = `"ordered": "yes" when the answer has several values whose order is part of it (sorted, matched to a list, the next terms), "no" when they are right in any order (the solutions of an equation), else "one value"; `

func (c *Claude) SolveMany(ctx context.Context, in SolveManyInput) (map[int]SolveOutput, Usage, error) {
	blocks := []anthropic.BetaContentBlockParamUnion{}
	var text strings.Builder
	last := NumberedQuestion{}
	for _, q := range in.Questions {
		fmt.Fprintf(&text, "\n### Question %d (%s)\n", q.Number, map[bool]string{true: "choices", false: "typed"}[q.Type == "mcq"])
		switch {
		case q.Passage != "" && q.Passage == last.Passage:
			fmt.Fprintf(&text, "(The same text as question %d.)\n\n", last.Number)
		case q.Passage != "":
			text.WriteString(q.Passage + "\n\n")
		}
		last = q
		text.WriteString(q.Stem + "\n")
		letters := make([]string, 0, len(q.Choices))
		for l := range q.Choices {
			letters = append(letters, l)
		}
		sort.Strings(letters)
		if q.Type == "mcq" {
			for _, l := range letters {
				fmt.Fprintf(&text, "%s) %s\n", l, q.Choices[l])
			}
		}
		for _, f := range q.Figures {
			blocks = append(blocks, anthropic.NewBetaTextBlock(fmt.Sprintf("Picture of question %d:", q.Number)), pngBlock(f))
		}
	}
	ask := fmt.Sprintf("Solve each of these %d %s homework questions on its own. ", len(in.Questions), subjectWordsLong[in.Subject])
	fields := []field{{"number", integer}, {"solution", str}, {"answer", orNull("string")}, {"ordered", oneOf("yes", "no", "one value")}}
	example := solveAgainExample
	const its = "For every question give its number; "
	const answer = "its answer (the letter of the right choice, or for a typed one " + typedAnswer + "; null if the question can't be answered as it stands); " + orderedAsk
	if in.Again {
		ask += its + `why, for a student, in simple English, in 1 or 2 short sentences, math as \( \) LaTeX, no dollar signs; and ` + strings.TrimSuffix(answer, "; ") + ".\n"
	} else {
		var skills []string
		for _, ss := range in.Domains {
			skills = append(skills, ss...)
		}
		sort.Strings(skills)
		skill := any(orNull("string"))
		if len(skills) > 0 {
			skill = map[string]any{"anyOf": []any{oneOf(skills...), map[string]any{"type": "null"}}}
		}
		ask += its + `a solution a student can follow, in simple English, 2 to 4 short sentences, math as \( \) LaTeX, no dollar signs; ` + answer +
			`the skill of this list nearest to what it practises, or null if none is near: "` + strings.Join(skills, `", "`) + `"; and how hard it is for a student preparing for the SAT: "easy", "medium" or "hard".` + "\n"
		fields = append(fields, field{"skill", skill}, field{"difficulty", oneOf("easy", "medium", "hard")})
		example = solveExample
	}
	ask += "Answer with these keys, one entry for each question, for example " + example + "\n"
	blocks = append(blocks, anthropic.NewBetaTextBlock(ask+text.String()))
	// The first thinks little; the second, which has to catch what the first
	// got wrong, longer.
	effort := anthropic.BetaOutputConfigEffortLow
	if in.Again {
		effort = anthropic.BetaOutputConfigEffortMedium
	}
	var out struct {
		Answers []struct {
			Number int `json:"number"`
			SolveOutput
		} `json:"answers"`
	}
	u, err := c.structured(ctx, c.params(effort, solveRoom(len(in.Questions), in.Again), homeworkSolver, blocks...), ordered(field{"answers", array(ordered(fields...))}), &out)
	if err != nil {
		return nil, u, err
	}
	got := make(map[int]SolveOutput, len(out.Answers))
	for _, a := range out.Answers {
		if strings.TrimSpace(a.Answer) == "" {
			continue // it can't be answered
		}
		a.Ordered, a.Difficulty = strings.ToLower(a.Ordered), strings.ToLower(a.Difficulty)
		for d, ss := range in.Domains {
			// Some models write a name with other capitals.
			if i := slices.IndexFunc(ss, func(s string) bool { return strings.EqualFold(s, a.Skill) }); i >= 0 {
				a.Domain, a.Skill = d, ss[i]
			}
		}
		if _, twice := got[a.Number]; !twice {
			got[a.Number] = a.SolveOutput
		}
	}
	return got, u, nil
}

// solveMany gives every question a solution, several in one request, and a
// second answer to those the PDF's own answers don't confirm.
func (s *Importer) solveMany(ctx context.Context, b Book, save func(string, int, int, Usage) error) error {
	qs, err := b.Questions(ctx)
	if err != nil {
		return err
	}
	qs = slices.DeleteFunc(qs, unreadQuestion)
	if len(qs) == 0 {
		return nil
	}
	total, done := 2*len(qs), 0
	var first []Question
	for _, x := range qs {
		done += min(len(x.Solves), 2)
		if len(x.Solves) == 0 {
			first = append(first, x)
		}
	}
	if err := save("solve", done, total, Usage{}); err != nil {
		return err
	}
	if done, err = s.solveChunks(ctx, b, first, solveAtOnce, false, done, total, save); err != nil {
		return err
	}
	if qs, err = b.Questions(ctx); err != nil {
		return err
	}
	var again []Question
	for _, x := range qs {
		if !unreadQuestion(x) && len(x.Solves) == 1 && !s.confirmed(x) {
			again = append(again, x)
		}
	}
	if _, err = s.solveChunks(ctx, b, again, againAtOnce, true, done, total, save); err != nil {
		return err
	}
	return save("solve", total, total, Usage{})
}

func (s *Importer) solveChunks(ctx context.Context, b Book, qs []Question, size int, again bool, done, total int, save func(string, int, int, Usage) error) (int, error) {
	var (
		mu    sync.Mutex
		first error
		wg    sync.WaitGroup
	)
	fail := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	ch := make(chan []Question)
	for range solvers {
		wg.Go(func() {
			for chunk := range ch {
				out, u, err := s.solveChunk(ctx, b.Subject(), chunk, again)
				mu.Lock()
				fail(err)
				for _, x := range chunk {
					if sv, ok := out[x.Number]; ok {
						fail(b.AddSolve(ctx, x.Number, sv))
						done++
					}
				}
				if err == nil {
					fail(save("solve", done, total, u))
				}
				mu.Unlock()
			}
		})
	}
	for chunk := range slices.Chunk(qs, size) {
		mu.Lock()
		stop := first != nil
		mu.Unlock()
		if stop {
			break
		}
		ch <- chunk
	}
	close(ch)
	wg.Wait()
	return done, first
}

// solveChunk is one request. Where the AI gives nothing to use, its questions
// are asked for once more, half as many at once; then each keeps the error,
// for the teacher to answer. When nobody answers the import stops, and goes on
// from here.
func (s *Importer) solveChunk(ctx context.Context, subject string, qs []Question, again bool) (map[int]Solve, Usage, error) {
	in := SolveManyInput{Subject: subject, Domains: practice.Taxonomy[subject], Again: again}
	for _, x := range qs {
		one, err := s.solveInput(ctx, subject, x)
		if err != nil {
			return nil, Usage{}, err
		}
		in.Questions = append(in.Questions, NumberedQuestion{Number: x.Number, SolveInput: one})
	}
	out := make(map[int]Solve, len(qs))
	keep := func(qs []Question, got map[int]SolveOutput, err error) {
		for _, x := range qs {
			a, ok := got[x.Number]
			switch {
			case err != nil:
				out[x.Number] = Solve{Model: s.Reader.Model(), Error: clip(err.Error(), 300)}
			case !ok:
				out[x.Number] = Solve{Model: s.Reader.Model(), Error: "gave no answer"}
			default:
				out[x.Number] = s.solved(x, a)
			}
		}
	}
	first, note := asked(ctx, fmt.Sprintf("solve/%d/%t", qs[0].Number, again), 0)
	got, spent, err := s.Many.SolveMany(first, in)
	note(err)
	if err == nil || stops(ctx, err) || len(qs) == 1 {
		if err != nil && stops(ctx, err) {
			return nil, spent, err
		}
		keep(qs, got, err)
		return out, spent, nil
	}
	half := (len(qs) + 1) / 2
	for i, part := range [][]NumberedQuestion{in.Questions[:half], in.Questions[half:]} {
		in := in
		in.Questions = part
		got, u, err := s.Many.SolveMany(withAsking(ctx, 0, true), in)
		spent.add(u)
		if err != nil && stops(ctx, err) {
			return out, spent, err // the first half is there
		}
		keep([][]Question{qs[:half], qs[half:]}[i], got, err)
	}
	return out, spent, nil
}

// confirmed: the PDF's own answer and the one solution there is agree, so
// nobody needs to solve it again or look at it.
func (s *Importer) confirmed(x Question) bool {
	key := sourceKey(x)
	if s.Many == nil || key == "" {
		return false
	}
	ok := usable(x.Solves)
	return len(ok) == 1 && s.same(x.Type, key, ok[0].Answer)
}

// same compares two answers: Same, where it is set, sees more of them as
// one.
func (s *Importer) same(qtype, a, b string) bool {
	return sameAnswer(qtype, a, b) || (s.Same != nil && qtype != "mcq" && s.Same(a, b))
}
