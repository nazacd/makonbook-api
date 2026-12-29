package claudemodels

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// An answer that never fitted its schema is asked for once more, of the model
// before; where there is none, or it stops like that too, it is an error,
// even when what was written reads as an answer.
func TestShaped(t *testing.T) {
	const fits = "end_turn"
	for name, c := range map[string]struct {
		model string
		stops []string
		asked []string
		err   error
	}{
		"fits":                {"claude-opus-5-6", []string{fits}, []string{"claude-opus-5-6"}, nil},
		"opus, then fits":     {"claude-opus-5-6", []string{string(StopSchema), fits}, []string{"claude-opus-5-6", "claude-opus-5-5"}, nil},
		"sonnet, then fits":   {"claude-sonnet-5-6", []string{string(StopSchema), fits}, []string{"claude-sonnet-5-6", "claude-sonnet-5-5"}, nil},
		"neither fits":        {"claude-opus-5-6", []string{string(StopSchema), string(StopSchema)}, []string{"claude-opus-5-6", "claude-opus-5-5"}, ErrShape},
		"none before":         {"claude-haiku-9", []string{string(StopSchema)}, []string{"claude-haiku-9"}, ErrShape},
		"declined":            {"claude-opus-5-6", []string{"refusal"}, []string{"claude-opus-5-6"}, nil},
		"the newest declines": {"claude-opus-5-6", []string{string(StopSchema), "refusal"}, []string{"claude-opus-5-6", "claude-opus-5-5"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in struct{ Model string }
				_ = json.NewDecoder(r.Body).Decode(&in)
				stop := c.stops[len(asked)]
				asked = append(asked, in.Model)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": "m", "type": "message", "role": "assistant", "model": in.Model, "stop_reason": stop,
					"content": []map[string]any{{"type": "text", "text": "{}"}}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
				})
			}))
			defer srv.Close()
			client := anthropic.NewClient(option.WithAPIKey("k"), option.WithBaseURL(srv.URL))
			msg, err := Shaped(t.Context(), &client, anthropic.BetaMessageNewParams{Model: c.model, MaxTokens: 10,
				Messages: []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("x"))}})
			if !errors.Is(err, c.err) || (msg == nil) != (c.err != nil) || !slices.Equal(asked, c.asked) {
				t.Errorf("asked %v: %v", asked, err)
			}
		})
	}
}

// The models that can be asked before another can name their fallbacks too:
// the second request goes with the first's.
func TestFallbacks(t *testing.T) {
	for _, m := range falling {
		before := Before(m)
		if before != "" && !slices.Contains(falling, before) {
			t.Errorf("%s has no fallbacks, %s has", before, m)
		}
		betas, fallbacks := Fallbacks(m)
		raw, err := json.Marshal(fallbacks)
		if err != nil || len(betas) != 1 || !strings.Contains(string(raw), "default") {
			t.Errorf("%s: %v %s %v", m, betas, raw, err)
		}
	}
	if betas, _ := Fallbacks("claude-haiku-5-5"); betas != nil {
		t.Errorf("Haiku: %v", betas)
	}
}
