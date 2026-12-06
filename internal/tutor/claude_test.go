package tutor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/nazacd/makonbook-api/internal/practice"
)

// A Claude stand-in that records each request and answers with text.
func fake(t *testing.T, answer string) (*httptest.Server, *[]map[string]any, *[]http.Header) {
	t.Helper()
	var bodies []map[string]any
	var headers []http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got map[string]any
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		bodies, headers = append(bodies, got), append(headers, r.Header.Clone())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": got["model"],
			"content": []map[string]any{{"type": "text", "text": answer}}, "stop_reason": "end_turn",
			"usage": map[string]any{"input_tokens": 1000, "output_tokens": 50},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies, &headers
}

func testQuestion(diff string) Question {
	key := "B"
	return Question{PackageQuestion: practice.PackageQuestion{
		ID: "q1", Version: 1, Type: "mcq", Stem: "If x + 3 = 5, what is x?", Choices: map[string]string{"A": "1", "B": "2", "C": "8", "D": "15"},
		Key: &key, Explanation: "Subtract 3.", Domain: "Algebra", Skill: "Linear equations", Difficulty: &diff,
	}, Subject: "math"}
}

// Easy and medium questions go to the easy model (no fallbacks), hard ones
// to the hard one (with them); the question and its figure lead, the persona
// is cached.
func TestClaudeRouting(t *testing.T) {
	guide := `{"hints":["a","b","c"],"steps":[{"ask":"x?","expect":"2","explain":"subtract"}],"choices":[{"choice":"B","why":"right"}],"solution":"x = 2"}`
	srv, bodies, headers := fake(t, guide)
	c := NewClaude("k", "", "", option.WithBaseURL(srv.URL))
	g, model, err := c.Guide(context.Background(), testQuestion("easy"))
	if err != nil || model != DefaultEasyModel || len(g.Hints) != 3 || g.Solution != "x = 2" {
		t.Fatalf("guide: %+v %s %v", g, model, err)
	}
	easy := (*bodies)[0]
	if easy["model"] != DefaultEasyModel || easy["fallbacks"] != nil || (*headers)[0].Get("Anthropic-Beta") != "" {
		t.Errorf("easy request: model %v fallbacks %v", easy["model"], easy["fallbacks"])
	}
	oc, _ := easy["output_config"].(map[string]any)
	if f, _ := oc["format"].(map[string]any); f["type"] != "json_schema" {
		t.Errorf("guide format: %v", oc)
	}
	sys, _ := json.Marshal(easy["system"])
	if !strings.Contains(string(sys), "cache_control") {
		t.Errorf("system not cached: %s", sys)
	}

	q := testQuestion("hard")
	q.Images = []string{"https://files.example/figure.png"}
	if _, err := c.Reply(context.Background(), ReplyRequest{Question: q, Mode: ModeGuide, Kind: KindAsk, Message: "help"}, nil); err != nil {
		t.Fatal(err)
	}
	hard := (*bodies)[1]
	if hard["model"] != DefaultHardModel || hard["fallbacks"] != "default" || !strings.Contains((*headers)[1].Get("Anthropic-Beta"), "server-side-fallback") {
		t.Errorf("hard request: model %v fallbacks %v", hard["model"], hard["fallbacks"])
	}
	raw, _ := json.Marshal(hard["messages"])
	msgs := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(string(raw))
	for _, want := range []string{"If x + 3 = 5", "Correct answer: B", "figure.png", `"type":"image"`, "<student>"} {
		if !strings.Contains(msgs, want) {
			t.Errorf("the reply's request lacks %q", want)
		}
	}
	if sys, _ := json.Marshal(hard["system"]); !strings.Contains(string(sys), "NEVER give the answer away") {
		t.Error("guide rules missing")
	}

	// A harder remix says so to the model (the fake answers with a guide, so
	// only the request is looked at).
	_, _, _ = c.Remix(context.Background(), testQuestion("easy"), LevelHarder)
	if len(*bodies) < 3 {
		t.Fatal("no remix request")
	}
	if raw, _ := json.Marshal((*bodies)[2]["messages"]); !strings.Contains(string(raw), "slightly harder") {
		t.Error("a harder remix's request doesn't ask for it")
	}
	*bodies = (*bodies)[:2]

	for i, diff := range []string{"medium", ""} {
		q := testQuestion(diff)
		if diff == "" {
			q.Difficulty = nil
		}
		if _, _, err := c.Guide(context.Background(), q); err != nil {
			t.Fatal(err)
		}
		if got := (*bodies)[2+i]["model"]; got != DefaultEasyModel {
			t.Errorf("a %q question went to %v", diff, got)
		}
	}
}

// Every schema sent for structured output is one the API takes: no
// "required": null, no object without properties (a typed remix's choices
// once had both, and every remix of a typed question failed).
func TestSchemas(t *testing.T) {
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if x["type"] == "object" {
				if req, ok := x["required"]; !ok || req == nil {
					t.Errorf("%s: required is missing or null", path)
				} else if r, ok := req.([]string); ok && r == nil {
					t.Errorf("%s: required is null", path)
				}
				if props, _ := x["properties"].(map[string]any); len(props) == 0 {
					t.Errorf("%s: an object without properties", path)
				}
			}
			for k, sub := range x {
				walk(path+"."+k, sub)
			}
		case []any:
			for i, sub := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), sub)
			}
		}
	}
	for name, s := range map[string]map[string]any{
		"guide": guideSchema, "solve": solveSchema, "remix mcq": remixSchema(true), "remix typed": remixSchema(false),
		"answer": object(map[string]any{"answer": str}, "answer"),
	} {
		walk(name, s)
		if b, err := json.Marshal(s); err != nil || strings.Contains(string(b), `"required":null`) {
			t.Errorf("%s: %s %v", name, b, err)
		}
	}
	if _, ok := remixSchema(false)["properties"].(map[string]any)["choices"]; ok {
		t.Error("a typed remix asks for choices")
	}
}

// History: Mako may speak first; the question always leads.
func TestConversation(t *testing.T) {
	msgs := conversation(contextBlocks(testQuestion("easy"), true, ""), []Turn{{Role: "mako", Body: "What is x?"}, {Role: "student", Body: "2"}, {Role: "mako", Body: "Right."}}, "and then?")
	// The question with a note that Mako spoke first, Mako, the student, Mako, the student.
	if len(msgs) != 5 || msgs[0].OfUser == nil || msgs[1].OfAssistant == nil || msgs[2].OfUser == nil || msgs[3].OfAssistant == nil || msgs[4].OfUser == nil {
		t.Fatalf("shape: %d messages", len(msgs))
	}
	if msgs[0].OfUser == nil || len(msgs[0].OfUser.Content) != 2 {
		t.Errorf("first message: %+v", msgs[0].OfUser)
	}
}
