package examtests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// fits checks a value against a schema, as far as ours go.
func fits(schema, value any) string {
	s := schema.(map[string]any)
	if any, ok := s["anyOf"].([]any); ok {
		why := ""
		for _, one := range any {
			if why = fits(one, value); why == "" {
				return ""
			}
		}
		return why
	}
	kinds, _ := s["type"].([]any)
	if kind, ok := s["type"].(string); ok {
		kinds = []any{kind}
	}
	is := map[string]bool{}
	for _, k := range kinds {
		is[k.(string)] = true
	}
	switch v := value.(type) {
	case nil:
		if is["null"] {
			return ""
		}
	case string:
		if words, ok := s["enum"].([]any); ok && !contains(words, v) {
			return v + " isn't one of the words"
		}
		if is["string"] {
			return ""
		}
	case float64:
		if is["number"] || (is["integer"] && v == float64(int(v))) {
			return ""
		}
	case []any:
		if is["array"] {
			for _, one := range v {
				if why := fits(s["items"], one); why != "" {
					return why
				}
			}
			return ""
		}
	case map[string]any:
		props, _ := s["properties"].(map[string]any)
		if is["object"] && len(props) == len(v) {
			for k, one := range v {
				if props[k] == nil {
					return k + " isn't a key"
				}
				if why := fits(props[k], one); why != "" {
					return k + ": " + why
				}
			}
			return ""
		}
	}
	b, _ := json.Marshal(value)
	return string(b) + " doesn't fit"
}

func contains(words []any, v string) bool {
	for _, w := range words {
		if w == v {
			return true
		}
	}
	return false
}

// Each homework prompt shows an answer with the keys of its schema, and what
// it lets the AI leave open can be null there.
func TestPromptAndSchemaAgree(t *testing.T) {
	p := &provider{text: anyAnswer}
	h := p.client(t).ForHomework("")
	ctx := t.Context()
	_, _, _ = h.Outline(ctx, []byte("%PDF-"), 3, "math")
	_, _, _ = h.Read(ctx, []byte("%PDF-"), ReadInput{Subject: "math", Module: 1, Pages: 3, Page: 2})
	_, _, _ = h.Count(ctx, []byte("%PDF-"), CountInput{Subject: "math", Pages: 3})
	_, _, _ = h.ReadKey(ctx, []byte("%PDF-"), nil)
	_, _, _ = h.Locate(ctx, []byte("png"), 100, 200, []FigureAsk{{Name: "q1"}})
	in := SolveManyInput{Subject: "math", Domains: map[string][]string{"Algebra": {"Linear functions"}}, Questions: []NumberedQuestion{{7, SolveInput{Type: "mcq", Stem: "x"}}}}
	_, _, _ = h.SolveMany(ctx, in)
	in.Again = true
	_, _, _ = h.SolveMany(ctx, in)
	if len(p.sent) != 7 {
		t.Fatalf("%d requests", len(p.sent))
	}
	for i, s := range p.sent {
		var body struct {
			OutputConfig struct {
				Format struct {
					Schema map[string]any `json:"schema"`
				} `json:"format"`
			} `json:"output_config"`
			Messages []struct {
				Content []struct{ Text string } `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal([]byte(s.body), &body); err != nil {
			t.Fatal(err)
		}
		content := body.Messages[0].Content
		_, example, ok := strings.Cut(content[len(content)-1].Text, "or example {")
		if !ok {
			t.Errorf("request %d shows no example", i)
			continue
		}
		var shown any
		if err := json.NewDecoder(strings.NewReader("{" + example)).Decode(&shown); err != nil {
			t.Errorf("request %d: %v", i, err)
		} else if why := fits(body.OutputConfig.Format.Schema, shown); why != "" {
			t.Errorf("request %d: %s", i, why)
		}
		if n := strings.Count(s.body, `"null"`); n > 16 {
			t.Errorf("request %d has %d keys that can be null", i, n)
		}
	}
	// The keys are sent in the order they are asked for.
	if want := `"properties":{"name":{"enum":["A","B","C","D","E","F"],"type":"string"},"x0":{"type":["number","null"]},"y0":{"type":["number","null"]},"x1":{"type":["number","null"]},"y1":{"type":["number","null"]}}`; !strings.Contains(p.sent[4].body, want) {
		t.Errorf("%s", p.sent[4].body)
	}
}

// Places between two pixels, outside the page, and of things that aren't there.
func TestLocateHomework(t *testing.T) {
	p := &provider{text: `{"figures": [{"name": "A", "x0": 12.5, "y0": -3, "x1": 412.4, "y1": 9000}, {"name": "B", "x0": null, "y0": null, "x1": null, "y1": null},
		{"name": "c", "x0": 1, "y0": 2, "x1": 3, "y1": 4}, {"name": "F", "x0": 1, "y0": 2, "x1": 3, "y1": 4}]}`}
	h := p.client(t).ForHomework("")
	boxes, _, err := h.Locate(t.Context(), []byte("png"), 1275, 1650, []FigureAsk{{Name: "q12", Whole: true}, {Name: "q12-fig1"}, {Name: "q13"}})
	if want := []FigureBox{{"q12", true, 13, 0, 412, 1650}, {"q13", true, 1, 2, 3, 4}}; err != nil || !reflect.DeepEqual(boxes, want) {
		t.Fatalf("%+v %v", boxes, err)
	}
	if s := p.sent[0]; strings.Contains(s.body, "q12") || s.MaxTokens < 16000 {
		t.Errorf("%s", s.body)
	}
}

// Whatever can't be used is asked of the second model, never twice in the
// same way.
func TestSecondModel(t *testing.T) {
	const good = `{"figures": []}`
	for name, p := range map[string]*provider{
		"shape":    {text: good, stop: []string{stopSchema}},
		"cut off":  {text: good, stop: []string{"max_tokens"}},
		"declined": {text: good, stop: []string{"refusal"}},
		"no JSON":  {text: good, texts: []string{`{"figures": [{"name": "A", "x0": "left"`}},
		"empty":    {text: good, texts: []string{""}},
	} {
		h := p.client(t).ForHomework("")
		if _, _, err := h.Locate(t.Context(), []byte("png"), 10, 10, []FigureAsk{{Name: "q1"}}); err != nil || len(p.sent) != 2 || p.sent[1].Model != SecondModel || p.sent[1].MaxTokens != 32000 {
			t.Errorf("%s: %v, %d requests", name, err, len(p.sent))
		}
	}
	p := &provider{text: anyAnswer, stop: []string{stopSchema, "end_turn", stopSchema}}
	c := p.client(t)
	if _, _, err := c.ForHomework("").Outline(t.Context(), []byte("%PDF-"), 2, "math"); err != nil || p.sent[0].Model != homeworkOutliner || p.sent[1].Model != SecondModel {
		t.Errorf("the outline: %v", err)
	}
	if _, _, err := c.ForHomework(SecondModel).Locate(t.Context(), []byte("png"), 10, 10, []FigureAsk{{Name: "q1"}}); err != nil || p.sent[3].Model != HomeworkModel {
		t.Errorf("the other way round: %v", err)
	}
}

// What a refused request means: wait, call the office, or ask in another way.
func TestRequestFailed(t *testing.T) {
	const words = "Something about the account"
	coded := func(status int, kind, code string) fail {
		return fail{status, `{"type": "error", "error": {"type": "` + kind + `", "message": "x", "details": {"error_code": "` + code + `"}}}`}
	}
	for name, x := range map[string]struct {
		fails  []fail
		is     error
		office string
		sent   int
	}{
		"busy":                     {[]fail{refusal(529, "overloaded_error", "x")}, ErrAway, "", 1},
		"too many requests":        {[]fail{refusal(429, "rate_limit_error", "x")}, ErrAway, "", 1},
		"down":                     {[]fail{refusal(500, "api_error", "x")}, ErrAway, "", 1},
		"a proxy's page":           {[]fail{{502, "<html>"}}, ErrAway, "", 1},
		"busy in the middle":       {[]fail{refusal(200, "overloaded_error", "x")}, ErrAway, "", 1},
		"the key":                  {[]fail{refusal(401, "authentication_error", "x")}, ErrOffice, OfficeKey, 1},
		"the bill":                 {[]fail{refusal(402, "billing_error", "x")}, ErrOffice, OfficeMoney, 1},
		"a spending limit":         {[]fail{coded(429, "rate_limit_error", "enforced_spend_limit_reached")}, ErrOffice, OfficeMoney, 1},
		"the model":                {[]fail{refusal(404, "not_found_error", "x"), refusal(404, "not_found_error", "x")}, ErrOffice, OfficeModel, 2},
		"only the first model":     {[]fail{refusal(404, "not_found_error", "x"), {}}, nil, "", 2},
		"not allowed":              {[]fail{refusal(403, "permission_error", "x"), refusal(529, "overloaded_error", "x")}, ErrAway, "", 2},
		"no credit":                {[]fail{refusal(400, "invalid_request_error", words), refusal(400, "invalid_request_error", words)}, ErrOffice, OfficeAccount, 2},
		"no credit, then busy":     {[]fail{refusal(400, "invalid_request_error", words), refusal(529, "overloaded_error", "x")}, ErrAway, "", 2},
		"no credit, then nobody":   {[]fail{refusal(400, "invalid_request_error", words), {502, "<html>"}}, ErrAway, "", 2},
		"the second busy":          {[]fail{refusal(413, "request_too_large", "x"), refusal(529, "overloaded_error", "x")}, ErrAway, "", 2},
		"the credit ends":          {[]fail{refusal(413, "request_too_large", "x"), refusal(402, "billing_error", "x")}, ErrOffice, OfficeMoney, 2},
		"this request":             {[]fail{refusal(400, "invalid_request_error", "x"), {}, refusal(400, "invalid_request_error", "x"), {}}, errUnusable, "", 4},
		"this request, first only": {[]fail{refusal(400, "invalid_request_error", "x"), {}, {}}, nil, "", 3},
		"too large":                {[]fail{refusal(413, "request_too_large", "x"), refusal(413, "request_too_large", "x")}, errUnusable, "", 2},
		"no second model":          {[]fail{refusal(413, "request_too_large", "x"), refusal(404, "not_found_error", "x")}, errUnusable, OfficeModel, 2},
	} {
		p := &provider{text: `{"figures": [], "ok": true}`, fails: x.fails}
		var told []*RequestError
		ctx := WithFailed(t.Context(), func(e *RequestError) { told = append(told, e) })
		_, _, err := p.client(t).ForHomework("").Locate(ctx, []byte("png"), 10, 10, []FigureAsk{{Name: "q1"}})
		var failed *RequestError
		if !errors.Is(err, x.is) || len(p.sent) != x.sent || (x.is != nil && (!errors.As(err, &failed) || failed.Office != x.office || failed.RequestID == "" || failed.Status == 0)) {
			t.Errorf("%s: %v after %d requests", name, err, len(p.sent))
		}
		if name == "no credit" && failed.Message != words {
			t.Errorf("the office is told %q", failed.Message)
		}
		if first := x.sent > 1 && !strings.HasPrefix(name, "no credit"); first != (len(told) == 1) {
			t.Errorf("%s: %d told", name, len(told))
		}
	}
	// Nobody there at all.
	c := NewClaude("k", "", option.WithBaseURL("http://127.0.0.1:1"), option.WithMaxRetries(0)).ForHomework("")
	if _, _, err := c.Outline(t.Context(), []byte("%PDF-"), 1, "math"); !errors.Is(err, ErrAway) {
		t.Errorf("nobody: %v", err)
	}
	// An error never quotes what the AI wrote, which is the page's.
	p := &provider{text: `{"questions": "Secret text of the page`}
	if _, _, err := p.client(t).ForHomework("").Read(t.Context(), []byte("%PDF-"), ReadInput{Subject: "math", Pages: 1, Page: 1}); err == nil || strings.Contains(err.Error(), "Secret") {
		t.Errorf("%v", err)
	}
}

// Each request is metered by itself: what it may write, what it used, and
// whether the model answered.
func TestMetered(t *testing.T) {
	p := &provider{text: `{"figures": [], "ok": true}`, stop: []string{stopSchema}}
	h := p.client(t).ForHomework("")
	var seen []string
	ctx := WithMeter(t.Context(), func(_ context.Context, model string, room int64) (func(Usage, bool) error, error) {
		seen = append(seen, fmt.Sprint(model, " ", room))
		return func(u Usage, answered bool) error { seen = append(seen, fmt.Sprint(u.Out, " ", answered)); return nil }, nil
	})
	ask := func(want ...string) {
		t.Helper()
		seen = nil
		if _, _, _ = h.Locate(ctx, []byte("png"), 10, 10, []FigureAsk{{Name: "q1"}}); !slices.Equal(seen, want) {
			t.Errorf("metered: %q", seen)
		}
	}
	ask(HomeworkModel+" 16000", "7 true", SecondModel+" 32000", "7 true")
	p.fails = []fail{refusal(529, "overloaded_error", "x")}
	ask(HomeworkModel+" 16000", "0 false")
	p.fails = []fail{refusal(400, "invalid_request_error", "x"), {}, {}}
	ask(HomeworkModel+" 16000", "0 false", HomeworkModel+" 2000", "7 true", SecondModel+" 32000", "7 true")
	// Nothing is sent that the meter doesn't let through.
	n, no := len(p.sent), errors.New("no money")
	ctx = WithMeter(t.Context(), func(context.Context, string, int64) (func(Usage, bool) error, error) { return nil, no })
	if _, _, err := h.Locate(ctx, []byte("png"), 10, 10, []FigureAsk{{Name: "q1"}}); !errors.Is(err, no) || len(p.sent) != n {
		t.Errorf("sent without money: %v", err)
	}
}

// The second model can't be had: a piece that is asked for alone goes to the
// usual one, which works, and the office hears of it. One that stays busy is
// waited for, but not for ever.
func TestSecondModelNotThere(t *testing.T) {
	gone, busy := refusal(404, "not_found_error", "x"), refusal(529, "overloaded_error", "x")
	for name, x := range map[string]struct {
		again, same, givenUp bool
		fails                []fail
		stop                 []string
		is                   error
		models               []string
		told                 int
	}{
		"not allowed":              {again: true, fails: []fail{gone}, models: []string{SecondModel, HomeworkModel}, told: 1},
		"neither is allowed":       {again: true, fails: []fail{gone, gone}, is: ErrOffice, models: []string{SecondModel, HomeworkModel}, told: 1},
		"nor of use":               {again: true, fails: []fail{gone}, stop: []string{stopSchema}, is: errUnusable, models: []string{SecondModel, HomeworkModel}, told: 1},
		"the same request again":   {again: true, same: true, fails: []fail{gone}, is: errUnusable, models: []string{SecondModel}},
		"busy":                     {again: true, fails: []fail{busy}, is: ErrAway, models: []string{SecondModel}},
		"busy for long":            {again: true, givenUp: true, fails: []fail{busy}, models: []string{SecondModel, HomeworkModel}, told: 1},
		"both busy for long":       {again: true, givenUp: true, fails: []fail{busy, busy}, is: ErrAway, models: []string{SecondModel, HomeworkModel}, told: 1},
		"the same, busy for long":  {again: true, same: true, givenUp: true, fails: []fail{busy}, is: errUnusable, models: []string{SecondModel}},
		"useless, then busy":       {fails: []fail{{}, busy}, stop: []string{stopSchema}, is: ErrAway, models: []string{HomeworkModel, SecondModel}, told: 1},
		"useless, busy for long":   {givenUp: true, fails: []fail{{}, busy}, stop: []string{stopSchema}, is: errUnusable, models: []string{HomeworkModel, SecondModel}, told: 1},
		"no first, second is busy": {givenUp: true, fails: []fail{gone, busy}, is: ErrAway, models: []string{HomeworkModel, SecondModel}, told: 1},
	} {
		p := &provider{text: `{"figures": []}`, fails: x.fails, stop: x.stop}
		var told []*RequestError
		ctx := context.WithValue(t.Context(), askingKey{}, asking{again: x.again, same: x.same})
		if x.givenUp {
			ctx = GiveUpSecond(ctx)
		}
		ctx = WithFailed(ctx, func(e *RequestError) { told = append(told, e) })
		_, _, err := p.client(t).ForHomework("").Locate(ctx, []byte("png"), 10, 10, []FigureAsk{{Name: "q1"}})
		var models []string
		for _, s := range p.sent {
			models = append(models, s.Model)
		}
		if !errors.Is(err, x.is) || !slices.Equal(models, x.models) || len(told) != x.told {
			t.Errorf("%s: %v, asked %q, %d told", name, err, models, len(told))
		}
		if x.again && !x.same && len(p.sent) == 2 && p.sent[1].MaxTokens != 32000 {
			t.Errorf("%s: room for %d", name, p.sent[1].MaxTokens)
		}
		if strings.HasPrefix(name, "not allowed") && told[0].Office != OfficeModel {
			t.Errorf("the office isn't told: %+v", told[0])
		}
	}
}
