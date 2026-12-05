package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// A Claude stand-in: records the request and answers with text.
func fakeClaude(t *testing.T, reply string, stop string) (*httptest.Server, *map[string]any, *http.Header) {
	t.Helper()
	var got map[string]any
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path %s", r.URL.Path)
		}
		hdr = r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_1", "type": "message", "role": "assistant", "model": got["model"],
			"content":     []map[string]any{{"type": "text", "text": reply}},
			"stop_reason": stop, "usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
		})
	}))
	t.Cleanup(srv.Close)
	return srv, &got, &hdr
}

func TestClaudeCheck(t *testing.T) {
	srv, got, hdr := fakeClaude(t, `{"allowed":false,"category":"insult","severity":"medium","reason":"Calls another player stupid."}`, "end_turn")
	c := NewClaude("test-key", "", option.WithBaseURL(srv.URL))
	v, err := c.Check(context.Background(), Input{Kind: KindChat, Where: WhereGlobal, Text: "you are stupid", Context: []string{"A: gg"}})
	if err != nil {
		t.Fatal(err)
	}
	if v.Allowed || v.Category != "insult" || v.Severity != "medium" || v.Reason == "" {
		t.Errorf("verdict %+v", v)
	}
	req := *got
	if req["model"] != DefaultModel {
		t.Errorf("model %v", req["model"])
	}
	oc, _ := req["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Errorf("effort %v", oc["effort"])
	}
	format, _ := oc["format"].(map[string]any)
	if format["type"] != "json_schema" || format["schema"] == nil {
		t.Errorf("format %v", format)
	}
	if _, ok := req["fallbacks"]; ok || hdr.Get("Anthropic-Beta") != "" {
		t.Errorf("Haiku has no server-side fallbacks: %v, beta %q", req["fallbacks"], hdr.Get("Anthropic-Beta"))
	}
	if _, ok := req["thinking"]; ok {
		t.Error("thinking is left to the model")
	}
	body := userPrompt(Input{Kind: KindChat, Where: WhereGlobal, Text: "you are stupid", Context: []string{"A: gg"}})
	msgs, _ := json.Marshal(req["messages"])
	if !strings.Contains(string(msgs), "you are stupid") {
		t.Errorf("messages %s", msgs)
	}
	for _, want := range []string{"global chat", "<context>\nA: gg\n</context>", "<text>\nyou are stupid\n</text>"} {
		if !strings.Contains(body, want) {
			t.Errorf("prompt lacks %q: %s", want, body)
		}
	}
}

// Opus, if MODERATION_MODEL names it, asks for server-side fallbacks.
func TestClaudeOpus(t *testing.T) {
	srv, got, hdr := fakeClaude(t, `{"allowed":true,"category":"none","severity":"none","reason":"Friendly."}`, "end_turn")
	c := NewClaude("k", "claude-opus-5-5", option.WithBaseURL(srv.URL))
	v, err := c.Check(context.Background(), Input{Kind: KindName, Text: "Madina"})
	if err != nil || !v.Allowed {
		t.Fatalf("%+v %v", v, err)
	}
	if (*got)["model"] != "claude-opus-5-5" || (*got)["fallbacks"] != "default" || !strings.Contains(hdr.Get("Anthropic-Beta"), "server-side-fallback") {
		t.Errorf("model %v, fallbacks %v, beta %q", (*got)["model"], (*got)["fallbacks"], hdr.Get("Anthropic-Beta"))
	}
}

func TestClaudeRefusal(t *testing.T) {
	srv, _, _ := fakeClaude(t, "", "refusal")
	v, err := NewClaude("k", "", option.WithBaseURL(srv.URL)).Check(context.Background(), Input{Kind: KindChat, Text: "x"})
	if err != nil || v.Allowed || v.Severity != "high" {
		t.Errorf("a refusal is held for a person: %+v %v", v, err)
	}
}

func TestClaudeBadAnswer(t *testing.T) {
	srv, _, _ := fakeClaude(t, "not json", "end_turn")
	if _, err := NewClaude("k", "", option.WithBaseURL(srv.URL)).Check(context.Background(), Input{Kind: KindChat, Text: "x"}); err == nil {
		t.Error("an answer that doesn't parse is a failed check")
	}
}

type stub struct {
	v   Verdict
	err error
	n   int
}

func (s *stub) Check(context.Context, Input) (Verdict, error) {
	s.n++
	return s.v, s.err
}

func TestServiceFailsOpen(t *testing.T) {
	var off *Service
	if v := off.Check(context.Background(), Input{Kind: KindChat, Text: "x"}); !v.Allowed || v.Checked || off.On() {
		t.Errorf("off: %+v", v)
	}
	s := New(nil, &stub{err: errors.New("down")}, "m", nil, nil)
	if v := s.Check(context.Background(), Input{Kind: KindChat, Text: "x"}); !v.Allowed || v.Checked {
		t.Errorf("failed check lets it through, unchecked: %+v", v)
	}
	s = New(nil, &stub{v: Verdict{Allowed: false, Severity: "low"}}, "m", nil, nil)
	if v := s.Check(context.Background(), Input{Kind: KindChat, Text: "x"}); v.Allowed || !v.Checked || v.Category != "other" || v.Severity != "medium" {
		t.Errorf("flagged: %+v", v)
	}
	if New(nil, nil, "", nil, nil) != nil {
		t.Error("no checker, no service")
	}
}

func TestServiceDailyLimit(t *testing.T) {
	st := &stub{v: Verdict{Allowed: true}}
	s := New(nil, st, "m", nil, nil)
	s.DailyLimit = 2
	for range 3 {
		s.Check(context.Background(), Input{Kind: KindChat, Text: "x"})
	}
	if st.n != 2 {
		t.Errorf("checked %d times, want 2", st.n)
	}
}
