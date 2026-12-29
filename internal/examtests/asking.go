package examtests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/nazacd/makonbook-api/internal/platform/claudemodels"
)

// How a homework's requests are asked, and asked again (spec 46.3): an answer
// that can't be used is a normal thing, and never ends a reading alone.

// SecondModel is asked when the first gave nothing to use. The newest models
// can stop because their answer never fitted the schema; the same request
// sent to them again mostly stops in the same way. This one has no such stop,
// so it stays the older one on purpose (claudemodels.Before).
const SecondModel = "claude-sonnet-5-5"

// mostRoom is what each of the models can write in one answer.
const mostRoom = 128_000

var pngBegin = []byte("\x89PNG")

// Why a request gave nothing to use. Those that wrap ErrAway or ErrOffice end
// the reading for now; it goes on when they are over. All others wrap
// errUnusable: they are asked for in another way, and then done without.
var (
	errUnusable = errors.New("the answer can't be used")
	errShape    = fmt.Errorf("%w: it had the wrong shape", errUnusable)
	errCut      = fmt.Errorf("%w: it was cut off", errUnusable)
	errDeclined = fmt.Errorf("%w: it was declined", errUnusable)
	errRequest  = fmt.Errorf("%w: the request was refused", errUnusable)

	// ErrOffice: only the school's office can help (RequestError.Office).
	ErrOffice = errors.New("the office has to look at the AI's account")
)

// What only the office can solve, by code.
const (
	OfficeKey     = "ai_key"     // the key is wrong or was withdrawn
	OfficeMoney   = "ai_money"   // no credit, or a spending limit
	OfficeModel   = "ai_model"   // the account may not use the model
	OfficeAccount = "ai_account" // everything is refused, even the smallest request
)

// RequestError is a request that gave nothing to use: what the log and the
// office need to find the cause, and nothing the page says.
type RequestError struct {
	Model     string
	Office    string // one of the codes above, or ""
	Status    int    // of the answer; 0: there was none
	Type      string // the provider's name for the error, or the reason the answer stopped
	RequestID string
	Message   string // the provider's words about the request
	TokensOut int64
	// Tried: the usual model gave nothing to use before this one failed.
	Tried bool

	Why error // ErrAway, ErrOffice or another
}

func (e *RequestError) Unwrap() error { return e.Why }

func (e *RequestError) Error() string {
	out := fmt.Sprintf("%v (%s, %d %s, %s)", e.Why, e.Model, e.Status, e.Type, e.RequestID)
	if e.Message != "" {
		out += ": " + e.Message
	}
	return out
}

// stopSchema: the answer never came out in the shape asked for.
const stopSchema = string(claudemodels.StopSchema)

type askingKey struct{}

// asking says where in the PDF a request looks (0: not at one page), and
// whether what it asks was asked for before, in another way or (same) just so.
type asking struct {
	page        int
	again, same bool
}

func withAsking(ctx context.Context, page int, again bool) context.Context {
	return context.WithValue(ctx, askingKey{}, asking{page: page, again: again})
}

// PageAsked is the PDF's page a request is about; 0: more than one.
func PageAsked(ctx context.Context) int {
	a, _ := ctx.Value(askingKey{}).(asking)
	return a.page
}

// tries are the things the usual model gave nothing to use for, kept while a
// reading waits: they go to the second model at once, and aren't paid twice.
type tries struct {
	mu   sync.Mutex
	keys []string
}

type triesKey struct{}

func (t *tries) list() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.keys)
}

// asked is the context of a first request, by a key of what it asks; note is
// told how it ended.
func asked(ctx context.Context, key string, page int) (first context.Context, note func(error)) {
	t, _ := ctx.Value(triesKey{}).(*tries)
	if t == nil {
		return withAsking(ctx, page, false), func(error) {}
	}
	before := slices.Contains(t.list(), key)
	return context.WithValue(ctx, askingKey{}, asking{page: page, again: before, same: before}), func(err error) {
		var failed *RequestError
		if errors.As(err, &failed) && failed.Tried {
			t.mu.Lock()
			defer t.mu.Unlock()
			if !slices.Contains(t.keys, key) {
				t.keys = append(t.keys, key)
			}
		}
	}
}

// Meter is asked before each request whether it may be sent, with the model
// and the room for its answer, and told afterwards what it used and whether
// the model answered, usably or not.
type Meter func(ctx context.Context, model string, room int64) (done func(u Usage, answered bool) error, err error)

type meterKey struct{}

// WithMeter meters every request of a homework's reader.
func WithMeter(ctx context.Context, m Meter) context.Context {
	return context.WithValue(ctx, meterKey{}, m)
}

// Metered sends one request through the context's meter.
func Metered(ctx context.Context, model string, room int64, send func() (Usage, error)) (Usage, error) {
	meter, ok := ctx.Value(meterKey{}).(Meter)
	if !ok {
		return send()
	}
	done, err := meter(ctx, model, room)
	if err != nil {
		return Usage{}, err
	}
	u, err := send()
	var failed *RequestError
	answered := err == nil || (errors.As(err, &failed) && failed.Status == http.StatusOK && !errors.Is(err, ErrAway) && !errors.Is(err, ErrOffice))
	if e := done(u, answered); e != nil {
		return u, e
	}
	return u, err
}

// notAnswered is a homework's request the provider refused or left
// unanswered, before it is known what that means (requestFailed).
type notAnswered struct{ err error }

func (e *notAnswered) Error() string { return e.err.Error() }

type failedKey struct{}

// WithFailed has told told of each request that failed inside another: the
// first of two whose second is answered. (What a call gives back as its error
// isn't told.)
func WithFailed(ctx context.Context, told func(*RequestError)) context.Context {
	return context.WithValue(ctx, failedKey{}, told)
}

// TellFailed tells of such a request.
func TellFailed(ctx context.Context, e *RequestError) {
	if told, ok := ctx.Value(failedKey{}).(func(*RequestError)); ok {
		told(e)
	}
}

type givenUpKey struct{}

// GiveUpSecond: the second model was busy for long enough. It is still asked,
// but not waited for.
func GiveUpSecond(ctx context.Context) context.Context {
	return context.WithValue(ctx, givenUpKey{}, true)
}

// SecondGivenUp says so.
func SecondGivenUp(ctx context.Context) bool { return ctx.Value(givenUpKey{}) != nil }

// twice asks, and when the answer can't be used asks the second model, with
// more room to answer; also when the account may not use the first. What was
// asked before goes to the second at once. A second that can't be had is no
// reason to wait while the first answers: a smaller piece goes to the first
// after all, and the rest is done without.
func (c *Claude) twice(ctx context.Context, p anthropic.BetaMessageNewParams, schema map[string]any, out any) (Usage, error) {
	what, _ := ctx.Value(askingKey{}).(asking)
	usual := p
	var u Usage
	var first error
	if !what.again {
		var failed *RequestError
		u, first = c.once(ctx, p, schema, out)
		if errors.As(first, &failed); !errors.Is(first, errUnusable) && (failed == nil || failed.Office != OfficeModel) {
			return u, first
		}
		if failed != nil {
			TellFailed(ctx, failed)
		}
	}
	second := c.with(SecondModel)
	if c.model == SecondModel {
		second = c.with(HomeworkModel)
	}
	like := second.params(p.OutputConfig.Effort, min(2*p.MaxTokens, mostRoom), "")
	p.Model, p.MaxTokens, p.Betas, p.Fallbacks = like.Model, like.MaxTokens, like.Betas, like.Fallbacks
	again, err := second.once(ctx, p, schema, out)
	u.add(again)
	var failed *RequestError
	if !errors.As(err, &failed) {
		return u, err
	}
	useless := errors.Is(first, errUnusable)
	failed.Tried = useless
	if failed.Office != OfficeModel && (!errors.Is(err, ErrAway) || !SecondGivenUp(ctx)) {
		return u, err
	}
	switch {
	case useless || what.same:
		failed.Why = errRequest
	case what.again:
		TellFailed(ctx, failed)
		usual.MaxTokens = p.MaxTokens
		more, err := c.once(ctx, usual, schema, out)
		u.add(more)
		return u, err
	}
	return u, err
}

func (c *Claude) with(model string) *Claude {
	o := *c
	o.model = model
	return &o
}

// decode takes a homework's answer out of a message.
func (c *Claude) decode(msg *anthropic.BetaMessage, resp *http.Response, u Usage, out any) error {
	e := &RequestError{Model: c.model, Status: http.StatusOK, Type: string(msg.StopReason), TokensOut: u.Out}
	if resp != nil {
		e.RequestID = resp.Header.Get("request-id")
	}
	switch msg.StopReason {
	case claudemodels.StopSchema:
		e.Why = errShape
		return e
	case anthropic.BetaStopReasonRefusal:
		e.Why = errDeclined
		return e
	case anthropic.BetaStopReasonMaxTokens, anthropic.BetaStopReasonModelContextWindowExceeded:
		e.Why = errCut
		return e
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	if json.Unmarshal([]byte(strings.TrimSpace(text.String())), out) != nil {
		e.Why, e.Type = errShape, "no_json" // the error itself would quote the page
		return e
	}
	return nil
}

// requestFailed says what an error of a homework's request means: whether to
// wait, to call the office, or to ask in another way. It asks one small thing
// where the answer alone doesn't tell (Usage: what that cost).
func (c *Claude) requestFailed(ctx context.Context, err error) (Usage, error) {
	if ctx.Err() != nil {
		return Usage{}, ctx.Err()
	}
	var api *anthropic.Error
	if !errors.As(err, &api) {
		return Usage{}, &RequestError{Model: c.model, Type: "no_answer", Message: clip(err.Error(), 200), Why: ErrAway}
	}
	kind, code := string(api.Type()), string(api.ErrorCode())
	e := &RequestError{Model: c.model, Status: api.StatusCode, Type: kind, RequestID: api.RequestID, Message: clip(strings.TrimSpace(api.Message), 200)}
	if code != "" {
		e.Type = kind + "/" + code
	}
	office := func(code string) { e.Office, e.Why = code, ErrOffice }
	// An error in the middle of an answer comes with the status of its
	// beginning, 200: its type tells.
	switch {
	case api.StatusCode == http.StatusPaymentRequired, kind == "billing_error", strings.Contains(code, "spend_limit"), strings.Contains(code, "billing"):
		office(OfficeMoney)
	case api.StatusCode == http.StatusUnauthorized, kind == "authentication_error":
		office(OfficeKey)
	case api.StatusCode == http.StatusForbidden, api.StatusCode == http.StatusNotFound, kind == "permission_error", kind == "not_found_error":
		office(OfficeModel)
	case strings.Contains(code, "on_hold"):
		office(OfficeAccount)
	case ctx.Value(probingKey{}) != nil && (api.StatusCode == http.StatusBadRequest || kind == "invalid_request_error"):
		e.Why = errRequest // the smallest request itself
	case api.StatusCode == http.StatusBadRequest, kind == "invalid_request_error":
		// No credit is told like this too, in words that may change. So the
		// smallest request there is tells whether the fault is this one's.
		u, probe := c.probe(ctx)
		var refused *RequestError
		switch {
		case probe == nil:
			e.Why = errRequest
		case !errors.As(probe, &refused):
			return u, probe // the meter, or the reading was stopped
		case refused.Status == http.StatusOK && !errors.Is(refused, ErrAway) && !errors.Is(refused, ErrOffice):
			e.Why = errRequest // the smallest request is answered, somehow
		case errors.Is(refused, ErrAway):
			e.Why = ErrAway // it isn't known: asked again later
		default:
			if refused.Why = ErrOffice; refused.Office == "" {
				refused.Office = OfficeAccount
			}
			return u, refused
		}
		return u, e
	case api.StatusCode >= 400 && api.StatusCode < 500 && api.StatusCode != http.StatusRequestTimeout && api.StatusCode != http.StatusConflict && api.StatusCode != http.StatusTooManyRequests:
		e.Why = errRequest
	default:
		e.Why = ErrAway
	}
	return Usage{}, e
}

type probingKey struct{}

// probe asks next to nothing in the way the other requests are asked.
func (c *Claude) probe(ctx context.Context) (Usage, error) {
	var out struct{ OK bool }
	u, err := c.once(context.WithValue(ctx, probingKey{}, true), c.params(anthropic.BetaOutputConfigEffortLow, 2000, homeworkReader, anthropic.NewBetaTextBlock(`Answer {"ok": true}.`)),
		ordered(field{"ok", boolean}), &out)
	return u, err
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

// boxFields are where a thing is: null when it isn't there.
var boxFields = []field{{"x0", orNull("number")}, {"y0", orNull("number")}, {"x1", orNull("number")}, {"y1", orNull("number")}}

var homeworkLocateSchema = ordered(field{"figures", array(ordered(append([]field{{"name", oneOf(boxNames...)}}, boxFields...)...))})

// placed is where the AI says a thing is.
type placed struct {
	Name           string
	X0, Y0, X1, Y1 *float64
}

// box is the place on the picture, under the thing's name; ok is false for
// one that isn't there.
func (p placed) box(name string, width, height int) (box FigureBox, ok bool) {
	if p.X0 == nil || p.Y0 == nil || p.X1 == nil || p.Y1 == nil {
		return FigureBox{}, false
	}
	at := func(v *float64, most int) int { return int(math.Round(min(max(*v, 0), float64(most)))) }
	return FigureBox{Name: name, Found: true, X0: at(p.X0, width), Y0: at(p.Y0, height), X1: at(p.X1, width), Y1: at(p.Y1, height)}, true
}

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
		Figures []placed
	}
	u, err := c.structured(ctx, c.params(anthropic.BetaOutputConfigEffortLow, 16000, c.reader(), pngBlock(page), anthropic.NewBetaTextBlock(ask)), homeworkLocateSchema, &out)
	if err != nil {
		return nil, u, err
	}
	boxes := make([]FigureBox, 0, len(things))
	for _, b := range out.Figures {
		i := slices.Index(boxNames, strings.ToUpper(b.Name))
		if i < 0 || i >= len(things) {
			continue
		}
		if box, ok := b.box(things[i].Name, width, height); ok {
			boxes = append(boxes, box)
		}
	}
	return boxes, u, nil
}
