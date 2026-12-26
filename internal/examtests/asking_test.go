package examtests

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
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
