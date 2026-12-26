package examtests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// How a homework's requests are asked, and asked again (spec 46.3): an answer
// that can't be used is a normal thing, and never ends a reading alone.

// SecondModel is asked when the first gave nothing to use. The newest models
// can stop because their answer never fitted the schema; the same request
// sent to them again mostly stops in the same way. This one has no such stop.
const SecondModel = "claude-sonnet-5-5"

// mostRoom is what each of the models can write in one answer.
const mostRoom = 128_000

// Why an answer can't be used.
var (
	errUnusable = errors.New("the answer can't be used")
	errShape    = fmt.Errorf("%w: it had the wrong shape", errUnusable)
	errCut      = fmt.Errorf("%w: it was cut off", errUnusable)
	errDeclined = fmt.Errorf("%w: it was declined", errUnusable)
)

// stopSchema: the answer never came out in the shape asked for.
const stopSchema = "schema_enforcement_failed"

type askingKey struct{}

// asked says what a request is for, for the log, and whether it was asked
// for before.
type asked struct {
	step  string
	page  int
	again bool
}

// asking names a request's step and page (0: not one page), unless they are
// named already.
func asking(ctx context.Context, step string, page int) context.Context {
	if _, ok := ctx.Value(askingKey{}).(asked); ok {
		return ctx
	}
	return context.WithValue(ctx, askingKey{}, asked{step: step, page: page})
}

// twice asks, and when the answer can't be used asks the second model, with
// more room to answer. What was asked before goes to that one at once.
func (c *Claude) twice(ctx context.Context, p anthropic.BetaMessageNewParams, schema map[string]any, out any) (Usage, error) {
	what, _ := ctx.Value(askingKey{}).(asked)
	var u Usage
	if !what.again {
		first, err := c.once(ctx, p, schema, out)
		if u = first; err == nil {
			return u, nil
		}
		slog.WarnContext(ctx, "homework: a request failed", "step", what.step, "page", what.page, "model", c.model, "tokens_out", first.Out, "err", err)
		if !errors.Is(err, errUnusable) {
			return u, err
		}
	}
	second := *c
	if second.model = SecondModel; c.model == SecondModel {
		second.model = HomeworkModel
	}
	like := second.params(p.OutputConfig.Effort, min(2*p.MaxTokens, mostRoom), "")
	p.Model, p.MaxTokens, p.Betas, p.Fallbacks = like.Model, like.MaxTokens, like.Betas, like.Fallbacks
	again, err := second.once(ctx, p, schema, out)
	u.add(again)
	if err != nil {
		slog.WarnContext(ctx, "homework: a request failed", "step", what.step, "page", what.page, "model", second.model, "tokens_out", again.Out, "err", err)
	} else {
		slog.InfoContext(ctx, "homework: the second model answered", "step", what.step, "page", what.page, "model", second.model)
	}
	return u, err
}

// decode takes a homework's answer out of a message.
func decode(msg *anthropic.BetaMessage, resp *http.Response, out any) error {
	id := ""
	if resp != nil {
		id = resp.Header.Get("request-id")
	}
	switch msg.StopReason {
	case stopSchema:
		return fmt.Errorf("%w (%s)", errShape, id)
	case anthropic.BetaStopReasonRefusal:
		return fmt.Errorf("%w (%s)", errDeclined, id)
	case anthropic.BetaStopReasonMaxTokens, anthropic.BetaStopReasonModelContextWindowExceeded:
		return fmt.Errorf("%w (%s)", errCut, id)
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	if json.Unmarshal([]byte(strings.TrimSpace(text.String())), out) != nil {
		return fmt.Errorf("%w: no JSON of ours (%s)", errShape, id) // the error would quote the page
	}
	return nil
}

// Schemas ------------------------------------------------------------------------------
//
// Three rules keep an answer inside its schema: the prompt names the same keys
// as the schema, with an example; whatever the prompt lets the AI leave open
// can be null; and the keys keep an order that is natural to write, with no
// long text last, where a list tends to end early. The second model takes at
// most 16 keys that can be null.

type field struct {
	name   string
	schema any
}

type fieldList []field

// MarshalJSON keeps the fields' order.
func (l fieldList) MarshalJSON() ([]byte, error) {
	var out strings.Builder
	for i, f := range l {
		name, _ := json.Marshal(f.name)
		schema, err := json.Marshal(f.schema)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteByte(',')
		}
		fmt.Fprintf(&out, "%s:%s", name, schema)
	}
	return []byte("{" + out.String() + "}"), nil
}

// ordered is an object with all of these keys, in this order.
func ordered(fields ...field) map[string]any {
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.name
	}
	return map[string]any{"type": "object", "properties": fieldList(fields), "required": names, "additionalProperties": false}
}

func orNull(kind string) map[string]any { return map[string]any{"type": []string{kind, "null"}} }

func oneOf(words ...string) map[string]any { return map[string]any{"type": "string", "enum": words} }

var homeworkOutlineSchema = ordered(
	field{"modules", array(ordered(
		field{"title", orNull("string")}, field{"directions", orNull("string")}, field{"first_page", integer}, field{"last_page", integer},
		field{"questions", integer}, field{"first_number", orNull("integer")}, field{"last_number", orNull("integer")}))},
	field{"key_first", orNull("integer")}, field{"key_last", orNull("integer")})

const outlineExample = `{"modules": [{"title": "Exercise 1", "directions": null, "first_page": 1, "last_page": 3, "questions": 12, "first_number": 1, "last_number": 12}], "key_first": null, "key_last": null}.`

// homeworkReadSchema is for the reading and the count: one for both, so that
// the pages stay kept between them.
var homeworkReadSchema = ordered(
	field{"questions", array(ordered(
		field{"label", orNull("string")}, field{"number", orNull("integer")}, field{"type", oneOf("mcq", "grid_in")}, field{"passage", orNull("string")}, field{"stem", str},
		field{"choices", map[string]any{"anyOf": []any{ordered(field{"A", str}, field{"B", str}, field{"C", str}, field{"D", str}), map[string]any{"type": "null"}}}},
		field{"figures", array(ordered(field{"name", str}, field{"alt", str}, field{"page", integer}))},
		field{"unclear", orNull("string")}, field{"page", integer}))},
	field{"listed", array(ordered(field{"page", integer}, field{"label", orNull("string")}))})

const (
	readExample = `{"questions": [{"label": "3a", "number": null, "type": "mcq", "passage": null, "stem": "Which is odd?", "choices": {"A": "2", "B": "3", "C": "4", "D": "6"}, "figures": [], "unclear": null, "page": 1}, ` +
		`{"label": "4", "number": 4, "type": "grid_in", "passage": null, "stem": "What is the area of the shape? ![a shape](fig:shape)", "choices": null, "figures": [{"name": "shape", "alt": "a shape", "page": 1}], "unclear": null, "page": 1}], "listed": []}.`
	countExample = `{"questions": [], "listed": [{"page": 1, "label": "3a"}, {"page": 1, "label": null}]}.`
)

var homeworkKeySchema = ordered(field{"answers", array(ordered(
	field{"module", integer}, field{"label", orNull("string")}, field{"number", orNull("integer")}, field{"answer", str}))})

const keyExample = `{"answers": [{"module": 1, "label": "3a", "number": null, "answer": "B"}, {"module": 1, "label": "4", "number": 4, "answer": "x^2 - 9"}]}.`

const (
	solveExample = `{"answers": [{"number": 7, "solution": "The sides are equal, so \\(4x = 20\\) and \\(x = 5\\).", "answer": "5", "ordered": "one value", "skill": null, "difficulty": "easy"}]}.`

	solveAgainExample = `{"answers": [{"number": 7, "solution": "The sides are equal, so \\(4x = 20\\).", "answer": "5", "ordered": "one value"}]}.`
)

// Where things are ----------------------------------------------------------------------

// boxNames are what the things to find on a page are called in one request:
// always the same few, so that the schema stays one and a name is easy to
// repeat.
var boxNames = []string{"A", "B", "C", "D", "E", "F"}

var homeworkLocateSchema = ordered(field{"figures", array(ordered(field{"name", oneOf(boxNames...)},
	field{"x0", orNull("number")}, field{"y0", orNull("number")}, field{"x1", orNull("number")}, field{"y1", orNull("number")}))})

const locateExample = `{"figures": [{"name": "A", "x0": 120, "y0": 85.5, "x1": 610, "y1": 240}, {"name": "B", "x0": null, "y0": null, "x1": null, "y1": null}]}.`

// locateHomework finds up to len(boxNames) things on a homework's page.
func (c *Claude) locateHomework(ctx context.Context, page []byte, width, height int, things []FigureAsk) ([]FigureBox, Usage, error) {
	if len(things) > len(boxNames) {
		return nil, Usage{}, fmt.Errorf("%d things to find in one request", len(things))
	}
	called := slices.Clone(things)
	for i := range called {
		called[i].Name = boxNames[i]
	}
	list, _ := json.MarshalIndent(called, "", "  ")
	ask := fmt.Sprintf(`This picture of a homework page is %d pixels wide and %d high; (0, 0) is its top left corner. Find each of the %d things in the list below on it and give the smallest box that holds it: x0, y0 is the box's top left corner and x1, y1 its bottom right, in this picture's pixels.
- One with "whole_question": the whole question that begins with the words in "near": its number, the instruction above it if that is right above, its text, its figure and all its choices, and nothing of the questions beside it.
- Any other is a figure: the whole figure with its labels, axis numbers and title, but none of the question's text or answer choices.

Answer with one entry in "figures" for each name in the list, in the same order. For one that isn't on this page, x0, y0, x1 and y1 are null. For example `, width, height, len(things)) +
		locateExample + "\n\nThe list:\n" + string(list)
	var out struct {
		Figures []struct {
			Name           string
			X0, Y0, X1, Y1 *float64
		}
	}
	u, err := c.structured(asking(ctx, "pictures", 0), c.params(anthropic.BetaOutputConfigEffortLow, 16000, c.reader(), pngBlock(page), anthropic.NewBetaTextBlock(ask)), homeworkLocateSchema, &out)
	if err != nil {
		return nil, u, err
	}
	at := func(v *float64, most int) int { return int(math.Round(min(max(*v, 0), float64(most)))) }
	boxes := make([]FigureBox, 0, len(things))
	for _, b := range out.Figures {
		i := slices.Index(boxNames, strings.ToUpper(b.Name))
		if i < 0 || i >= len(things) || b.X0 == nil || b.Y0 == nil || b.X1 == nil || b.Y1 == nil {
			continue
		}
		boxes = append(boxes, FigureBox{Name: things[i].Name, Found: true, X0: at(b.X0, width), Y0: at(b.Y0, height), X1: at(b.X1, width), Y1: at(b.Y1, height)})
	}
	return boxes, u, nil
}

// locate finds things on a page: a test's in one request, whose error ends
// its import; a homework's a few at a time. Those that weren't found out are
// asked for once more, half as many at once, and then done without: the page
// itself is shown instead, and a figure is put in by hand.
func (s *Importer) locate(ctx context.Context, page int, look []byte, width, height int, things []FigureAsk) ([]FigureBox, Usage, error) {
	if s.Counter == nil {
		return s.Reader.Locate(ctx, look, width, height, things)
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		boxes []FigureBox
		spent Usage
		ended error
	)
	find := func(some []FigureAsk, again bool) bool {
		got, u, err := s.Reader.Locate(context.WithValue(ctx, askingKey{}, asked{"pictures", page, again}), look, width, height, some)
		mu.Lock()
		defer mu.Unlock()
		spent.add(u)
		switch {
		case err == nil:
			boxes = append(boxes, got...)
		case stops(ctx, err):
			if ended == nil {
				ended = err
			}
		default:
			s.Log.Warn("homework: places not found", "step", "pictures", "page", page, "things", len(some), "again", again, "err", err)
		}
		return err == nil || ended != nil
	}
	for some := range slices.Chunk(things, len(boxNames)) {
		wg.Go(func() {
			if find(some, false) {
				return
			}
			for half := range slices.Chunk(some, (len(some)+1)/2) {
				find(half, true)
			}
		})
	}
	wg.Wait()
	return boxes, spent, ended
}
