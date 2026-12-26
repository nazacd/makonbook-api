package examtests

import "strings"

// What a request costs, for the homework's monthly ceiling (spec 46.10): the
// provider's list prices of 25 December 2026, in dollars for a million tokens
// (platform.claude.com/docs/en/about-claude/pricing). A new model needs its
// line here; until it has one it is counted at the dearest price, so that the
// ceiling is reached early rather than passed.

// Price is a model's price for a million tokens.
type Price struct {
	In, Write, Read, Out float64 // sent; sent and kept for 5 minutes; sent again out of what is kept; written
}

var prices = map[string]Price{
	"claude-sonnet-5-6": {2, 2.5, 0.1, 10},
	"claude-sonnet-5-5": {2, 2.5, 0.1, 10},
	"claude-sonnet-5":   {2, 2.5, 0.2, 10},
	"claude-opus-5-6":   {4, 5, 0.2, 20},
	"claude-opus-5-5":   {4, 5, 0.2, 20},
	"claude-opus-5":     {5, 6.25, 0.5, 25},
	"claude-opus-4-8":   {5, 6.25, 0.5, 25},
	"claude-haiku-5-5":  {0.1, 0.125, 0.01, 0.5},
	"claude-haiku-4-5":  {1, 1.25, 0.1, 5},
}

// longHaiku: that model costs five times as much when all that is sent
// passes 100,000 tokens.
var longHaiku = Price{0.5, 0.625, 0.05, 2.5}

var dearest = Price{10, 12.5, 1, 50}

// PriceOf is a model's price; sent is how many tokens a request sends.
func PriceOf(model string, sent int64) Price {
	if model == "claude-haiku-5-5" && sent > 100_000 {
		return longHaiku
	}
	for name, p := range prices {
		// A dated name of a model is that model.
		if model == name || strings.HasPrefix(model, name+"-20") {
			return p
		}
	}
	return dearest
}

// cost is a request's price in millionths of a dollar.
func cost(model string, in, write, read, out int64) int64 {
	p := PriceOf(model, in+write+read)
	return int64(float64(in)*p.In + float64(write)*p.Write + float64(read)*p.Read + float64(out)*p.Out + 0.5)
}
