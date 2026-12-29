// Package claudemodels says what the requests to Claude have to know about
// its models. The models themselves are chosen where they are asked.
package claudemodels

import (
	"context"
	"errors"
	"slices"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// StopSchema: the answer never came out in the shape asked for. The models
// after 5.5 can stop like this; what they wrote until then isn't the answer,
// even where it reads as one.
const StopSchema anthropic.BetaStopReason = "schema_enforcement_failed"

// falling can name their own fallback when a safety classifier declines a
// request (server-side fallbacks); the others answer without.
var falling = []string{
	"claude-opus-5-6", "claude-opus-5-5", "claude-opus-5",
	"claude-sonnet-5-6", "claude-sonnet-5-5",
	"claude-fable-5-2", "claude-fable-5-1",
}

// Fallbacks are a request's betas and fallbacks for a model: none for one
// that can't have them.
func Fallbacks(model string) ([]anthropic.AnthropicBeta, anthropic.BetaFallbacksParamUnion) {
	if !slices.Contains(falling, model) {
		return nil, anthropic.BetaFallbacksParamUnion{}
	}
	return []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}, anthropic.BetaFallbacksParamOfDefault()
}

// Before is the model to ask once when a model stopped with StopSchema: the
// one before it, at the same price, which has no such stop. The same request
// sent to the same model again mostly stops in the same way (spec 46.3).
// Empty: there is none to ask.
func Before(model string) string {
	switch model {
	case "claude-opus-5-6":
		return "claude-opus-5-5"
	case "claude-sonnet-5-6":
		return "claude-sonnet-5-5"
	}
	return ""
}

// ErrShape: the answer never fitted its schema.
var ErrShape = errors.New("the answer didn't fit its schema")

// Shaped sends a request whose answer has a schema (OutputConfig.Format).
// Where the model stopped with StopSchema, the one before it is asked once.
func Shaped(ctx context.Context, client *anthropic.Client, p anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	msg, err := client.Beta.Messages.New(ctx, p)
	if before := Before(p.Model); err == nil && msg.StopReason == StopSchema && before != "" {
		p.Model = before
		msg, err = client.Beta.Messages.New(ctx, p)
	}
	if err == nil && msg.StopReason == StopSchema {
		return nil, ErrShape
	}
	return msg, err
}
