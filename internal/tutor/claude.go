package tutor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// The models (the owner's choice): the cheaper one for easy and medium
// questions, the stronger for hard ones, for everything Mako does with a
// question.
const (
	DefaultEasyModel = "claude-haiku-5-5"
	DefaultHardModel = "claude-sonnet-5-5"
)

// Claude is Mako's brain.
type Claude struct {
	client     anthropic.Client
	easy, hard string
}

// NewClaude: the key is ANTHROPIC_API_KEY's; opts are for tests.
func NewClaude(apiKey, easy, hard string, opts ...option.RequestOption) *Claude {
	if easy == "" {
		easy = DefaultEasyModel
	}
	if hard == "" {
		hard = DefaultHardModel
	}
	base := []option.RequestOption{option.WithAPIKey(apiKey), option.WithRequestTimeout(90 * time.Second), option.WithMaxRetries(2)}
	return &Claude{client: anthropic.NewClient(append(base, opts...)...), easy: easy, hard: hard}
}

// Models are the two models, for the log.
func (c *Claude) Models() (string, string) { return c.easy, c.hard }

// modelFor routes by the question's difficulty: only hard questions go to
// the stronger model (a question without one counts as medium).
func (c *Claude) modelFor(q Question) string {
	if q.Difficulty != nil && strings.EqualFold(*q.Difficulty, "hard") {
		return c.hard
	}
	return c.easy
}

// Models that can name their own fallback when a safety classifier declines.
var fallbackModels = []string{"claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5", "claude-fable-5-2", "claude-fable-5-1"}

func (c *Claude) params(model string, effort anthropic.BetaOutputConfigEffort, maxTokens int64, system string, messages []anthropic.BetaMessageParam) anthropic.BetaMessageNewParams {
	p := anthropic.BetaMessageNewParams{
		Model:     model,
		MaxTokens: maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
		Messages:  messages,
		// The conversation so far is cached as it grows (a breakpoint on the last block).
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: effort},
	}
	if slices.Contains(fallbackModels, model) {
		p.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	return p
}

// contextBlocks are the question (and its figures) as the first message's
// opening blocks.
func contextBlocks(q Question, withKey bool, extra string) []anthropic.BetaContentBlockParamUnion {
	text := questionText(q, withKey)
	if extra != "" {
		text += "\n" + extra
	}
	blocks := []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(text)}
	for _, url := range q.Images {
		blocks = append(blocks, anthropic.NewBetaImageBlock(anthropic.BetaURLImageSourceParam{URL: url}))
	}
	return blocks
}

func textOf(m *anthropic.BetaMessage) string {
	var b strings.Builder
	for _, block := range m.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	return strings.TrimSpace(b.String())
}

// structured asks for an answer in a JSON schema and decodes it.
func (c *Claude) structured(ctx context.Context, p anthropic.BetaMessageNewParams, schema map[string]any, out any) error {
	p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: schema}
	msg, err := c.client.Beta.Messages.New(ctx, p)
	if err != nil {
		return apiError(err)
	}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return errRefused
	case anthropic.BetaStopReasonMaxTokens:
		return errors.New("claude: answer cut off")
	}
	if err := json.Unmarshal([]byte(textOf(msg)), out); err != nil {
		return fmt.Errorf("claude: answer: %w", err)
	}
	return nil
}

var errRefused = errors.New("claude: declined")

func apiError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		return fmt.Errorf("claude: %d %s", apiErr.StatusCode, apiErr.RequestID)
	}
	return fmt.Errorf("claude: %w", err)
}

// object is a JSON schema's object; required is never null (the API
// refuses a schema with "required": null).
func object(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var str = map[string]any{"type": "string"}

var guideSchema = object(map[string]any{
	"hints": map[string]any{"type": "array", "items": str},
	"steps": map[string]any{"type": "array", "items": object(map[string]any{"ask": str, "expect": str, "explain": str}, "ask", "expect", "explain")},
	"choices": map[string]any{"type": "array", "items": object(map[string]any{
		"choice": map[string]any{"type": "string", "enum": []string{"A", "B", "C", "D"}}, "why": str,
	}, "choice", "why")},
	"solution": str,
}, "hints", "steps", "choices", "solution")

// Guide makes a question's guide, with its key and official explanation.
func (c *Claude) Guide(ctx context.Context, q Question) (Guide, string, error) {
	model := c.modelFor(q)
	msgs := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(contextBlocks(q, true, "Write the hints, the steps, the notes on the choices and the solution.")...)}
	var g Guide
	err := c.structured(ctx, c.params(model, anthropic.BetaOutputConfigEffortMedium, 8000, guideWriter, msgs), guideSchema, &g)
	return g, model, err
}

var solveSchema = object(map[string]any{"reply": str, "step_done": map[string]any{"type": "boolean"}}, "reply", "step_done")

// Reply answers a student. Ask in full mode streams; the rest come whole
// (a reply in guide mode is checked for leaks before it is shown).
func (c *Claude) Reply(ctx context.Context, r ReplyRequest, onText func(string)) (Reply, error) {
	model := c.modelFor(r.Question)
	rules := fullRules
	if r.Mode == ModeGuide {
		rules = guideRules
	}
	system := persona + "\n\n" + rules
	if r.Kind == KindSolve {
		end := " and tell them the answer"
		if r.Mode == ModeGuide {
			end = " and tell them to choose their answer now (don't name it)"
		}
		system += "\n\n" + fmt.Sprintf(solveRules, end)
	}
	extra := guideText(r.Guide, r.Kind, r.Step)
	if r.Picked != nil && r.Mode == ModeFull {
		extra += fmt.Sprintf("\nThe student answered: %s\n", *r.Picked)
	}
	msgs := conversation(contextBlocks(r.Question, true, extra), r.History, r.Message)
	p := c.params(model, anthropic.BetaOutputConfigEffortLow, 3000, system, msgs)

	if r.Kind == KindSolve {
		var out struct {
			Reply    string `json:"reply"`
			StepDone bool   `json:"step_done"`
		}
		if err := c.structured(ctx, p, solveSchema, &out); err != nil {
			if errors.Is(err, errRefused) {
				return Reply{Text: refusedText, Model: model, Refused: true}, nil
			}
			return Reply{}, err
		}
		return Reply{Text: strings.TrimSpace(out.Reply), Model: model, StepDone: out.StepDone}, nil
	}
	if r.Mode == ModeGuide || onText == nil {
		msg, err := c.client.Beta.Messages.New(ctx, p)
		if err != nil {
			return Reply{}, apiError(err)
		}
		if msg.StopReason == anthropic.BetaStopReasonRefusal {
			return Reply{Text: refusedText, Model: model, Refused: true}, nil
		}
		return Reply{Text: textOf(msg), Model: model, In: int(msg.Usage.InputTokens), Out: int(msg.Usage.OutputTokens)}, nil
	}
	stream := c.client.Beta.Messages.NewStreaming(ctx, p)
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return Reply{}, fmt.Errorf("claude: stream: %w", err)
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok && t.Text != "" {
				onText(t.Text)
			}
		}
	}
	if err := stream.Err(); err != nil {
		return Reply{}, apiError(err)
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return Reply{Text: refusedText, Model: model, Refused: true}, nil
	}
	return Reply{Text: textOf(&msg), Model: model, In: int(msg.Usage.InputTokens), Out: int(msg.Usage.OutputTokens)}, nil
}

const refusedText = "I can't help with that one. Let's get back to the question: what part of it is giving you trouble?"

// conversation: the question first, then the turns, the new message last.
func conversation(context []anthropic.BetaContentBlockParamUnion, history []Turn, message string) []anthropic.BetaMessageParam {
	var msgs []anthropic.BetaMessageParam
	first := true
	pending := context
	flushStudent := func(body string) {
		blocks := pending
		pending = nil
		blocks = append(blocks, anthropic.NewBetaTextBlock("<student>\n"+body+"\n</student>"))
		msgs = append(msgs, anthropic.NewBetaUserMessage(blocks...))
		first = false
	}
	for _, t := range history {
		switch t.Role {
		case "student":
			flushStudent(t.Body)
		case "mako":
			if first {
				// Mako spoke first (a hint, a step): the question still leads.
				flushStudent("(I opened Mako on this question.)")
			}
			msgs = append(msgs, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
				Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(t.Body)},
			}})
		}
	}
	// Two student turns in a row (a reply that failed) merge into one.
	if n := len(msgs); n > 0 && msgs[n-1].OfUser != nil && pending == nil {
		msgs[n-1].OfUser.Content = append(msgs[n-1].OfUser.Content, anthropic.NewBetaTextBlock("<student>\n"+message+"\n</student>"))
		return msgs
	}
	flushStudent(message)
	return msgs
}

// remixSchema: a multiple-choice remix has its four choices and a letter; a
// typed one has no choices at all (an empty object would be a schema the API
// may refuse) and its value with the accepted forms.
func remixSchema(mcq bool) map[string]any {
	nullable := map[string]any{"type": []string{"string", "null"}}
	accepted := map[string]any{"type": "array", "items": str}
	if !mcq {
		return object(map[string]any{
			"passage": nullable, "stem": str, "correct": str, "accepted": accepted, "explanation": str,
		}, "passage", "stem", "correct", "accepted", "explanation")
	}
	return object(map[string]any{
		"passage": nullable, "stem": str,
		"choices":  object(map[string]any{"A": str, "B": str, "C": str, "D": str}, "A", "B", "C", "D"),
		"correct":  map[string]any{"type": "string", "enum": []string{"A", "B", "C", "D"}},
		"accepted": accepted, "explanation": str,
	}, "passage", "stem", "choices", "correct", "accepted", "explanation")
}

// Remix writes a new question on the same skill, as hard as level says.
func (c *Claude) Remix(ctx context.Context, q Question, level string) (RemixContent, string, error) {
	model := c.modelFor(q)
	note := "Write one new question. For a multiple-choice one, give four choices A to D and the letter of the right one; leave accepted empty."
	if q.Type != "mcq" {
		note = "Write one new question with a typed numeric answer: no choices, correct is the value, accepted lists its equivalent forms (like 0.5 and 1/2)."
	}
	note += " " + levelNote(level)
	msgs := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(contextBlocks(q, true, note)...)}
	var out RemixContent
	err := c.structured(ctx, c.params(model, anthropic.BetaOutputConfigEffortMedium, 8000, remixWriter, msgs), remixSchema(q.Type == "mcq"), &out)
	return out, model, err
}

// Solve answers a question blind.
func (c *Claude) Solve(ctx context.Context, q Question) (string, error) {
	model := c.modelFor(q)
	msgs := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(contextBlocks(q, false, "")...)}
	var out struct {
		Answer string `json:"answer"`
	}
	err := c.structured(ctx, c.params(model, anthropic.BetaOutputConfigEffortMedium, 8000, solver, msgs), object(map[string]any{"answer": str}, "answer"), &out)
	return strings.TrimSpace(out.Answer), err
}
