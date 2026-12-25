// Package marker talks to the marker, the small service that marks typed
// maths answers of the Foundation course (spec 41.7, D63). Its code lives in
// the private curriculum repository (tools/marker) and its image is built on
// the server; the API only knows its address (FOUNDATION_MARKER_URL). The
// contract is the curriculum's docs/marking.md: POST /mark, POST /read,
// GET /health.
//
// The package also holds the fast path: a part whose expected value is one
// rational number and whose answer is a plain number is marked here in Go,
// and results are kept in a bounded cache, so most answers never wait for
// the marker.
package marker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Results of a part or of an item (docs/marking.md section 4).
const (
	Right      = "right"      // equivalent and in the asked form
	Form       = "form"       // equivalent, but not in the asked form (no try used)
	Wrong      = "wrong"      // not equivalent (a try used)
	Unreadable = "unreadable" // the marker cannot read it (no try used)
)

// MaxPart is the longest answer part the marker takes, in characters.
const MaxPart = 200

// Timeout bounds one call; the marker itself stops a request after 4 s.
const Timeout = 5 * time.Second

// ErrUnavailable: no marker is set up, or it did not answer in time or
// properly. Callers answer 503 marker_unavailable and keep what the student
// typed.
var ErrUnavailable = errors.New("the marker is not available")

// ErrRejected: the marker answered, but can't work with this item (a check
// it can't read). It is an ErrUnavailable too; asking again won't help.
var ErrRejected = errors.New("the marker can't mark this")

// Request is what /mark needs: the item's id, its form, its machine check
// (sym, as the package has it), the book's answer (always: answer_corrected
// when there is one, else answer, LaTeX as in the package; the marker's form
// rules read it, and items without sym are marked against it) and what the
// student typed, one string per part.
type Request struct {
	Item   string          `json:"item"`
	Form   string          `json:"form"`
	Sym    json.RawMessage `json:"sym,omitempty"`
	Answer string          `json:"answer"`
	Parts  []string        `json:"parts"`
}

// Part is the mark of one part: Read is LaTeX (without \( \)) of how the
// answer was read; Message says what is asked (form) or why it can't be
// read (unreadable).
type Part struct {
	Result  string `json:"result"`
	Read    string `json:"read,omitempty"`
	Message string `json:"message,omitempty"`
}

// Mark is an item's mark: right when every part is right; else unreadable
// if a part is; else form if a part is; else wrong.
type Mark struct {
	Result string `json:"result"`
	Parts  []Part `json:"parts"`
	// Fast: marked in Go, without the marker.
	Fast bool `json:"-"`
}

// Reading is the live preview of what a student types: Read (LaTeX), or a
// Message when it can't be read.
type Reading struct {
	Read    *string `json:"read,omitempty"`
	Message *string `json:"message,omitempty"`
}

// Client is the marker at URL (http://satmakon-marker:8000). A nil client or
// an empty URL is "no marker": every call is ErrUnavailable, but the fast
// path still marks what it can.
type Client struct {
	URL   string
	HTTP  *http.Client
	cache *cache
}

// New returns a client for url with a cache of size results.
func New(url string, size int) *Client {
	return &Client{URL: strings.TrimRight(url, "/"), HTTP: &http.Client{Timeout: Timeout}, cache: newCache(size)}
}

// On says whether a marker is set up.
func (c *Client) On() bool { return c != nil && c.URL != "" }

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	if !c.On() {
		return ErrUnavailable
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: Timeout}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusInternalServerError {
		return fmt.Errorf("%w: %w: %s answered %d", ErrUnavailable, ErrRejected, path, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: %s answered %d", ErrUnavailable, path, resp.StatusCode)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrUnavailable, path, err)
	}
	return nil
}

// Cached is the mark the cache keeps for a request, if any: callers that
// limit how often a person may reach the marker count only what is not.
func (c *Client) Cached(r Request) (Mark, bool) {
	if c == nil || c.cache == nil {
		return Mark{}, false
	}
	return c.cache.get(markKey(r))
}

// CachedRead is the reading the cache keeps for text of a kind, if any.
func (c *Client) CachedRead(kind, text string) (Reading, bool) {
	if c == nil || c.cache == nil {
		return Reading{}, false
	}
	m, ok := c.cache.get(readKey(kind, text))
	if !ok || len(m.Parts) != 1 {
		return Reading{}, false
	}
	return reading(m.Parts[0]), true
}

// Mark marks an answer. The result is cached by item, form, machine check
// and normalised parts.
func (c *Client) Mark(ctx context.Context, r Request) (Mark, error) {
	key := markKey(r)
	if c != nil && c.cache != nil {
		if m, ok := c.cache.get(key); ok {
			return m, nil
		}
	}
	var m Mark
	if err := c.post(ctx, "/mark", r, &m); err != nil {
		return Mark{}, err
	}
	if !validMark(m, len(r.Parts)) {
		return Mark{}, fmt.Errorf("%w: /mark gave %d parts (%q) for %d", ErrUnavailable, len(m.Parts), m.Result, len(r.Parts))
	}
	if c.cache != nil {
		c.cache.put(key, m)
	}
	return m, nil
}

// Read is the live preview: how the marker reads text typed into a field of
// the kind.
func (c *Client) Read(ctx context.Context, kind, text string) (Reading, error) {
	key := readKey(kind, text)
	if c != nil && c.cache != nil {
		if m, ok := c.cache.get(key); ok && len(m.Parts) == 1 {
			return reading(m.Parts[0]), nil
		}
	}
	var out Reading
	if err := c.post(ctx, "/read", map[string]string{"kind": kind, "text": text}, &out); err != nil {
		return Reading{}, err
	}
	if (out.Read == nil) == (out.Message == nil) {
		return Reading{}, fmt.Errorf("%w: /read gave neither read nor message", ErrUnavailable)
	}
	if c.cache != nil {
		p := Part{Result: Right}
		if out.Read != nil {
			p.Read = *out.Read
		} else {
			p.Result, p.Message = Unreadable, *out.Message
		}
		c.cache.put(key, Mark{Result: p.Result, Parts: []Part{p}})
	}
	return out, nil
}

func readKey(kind, text string) string { return "read\x00" + kind + "\x00" + Normalize(text) }

func reading(p Part) Reading {
	if p.Result == Unreadable {
		m := p.Message
		return Reading{Message: &m}
	}
	r := p.Read
	return Reading{Read: &r}
}

func validMark(m Mark, parts int) bool {
	if len(m.Parts) != parts || !known(m.Result) {
		return false
	}
	for _, p := range m.Parts {
		if !known(p.Result) {
			return false
		}
	}
	return true
}

func known(result string) bool {
	switch result {
	case Right, Form, Wrong, Unreadable:
		return true
	}
	return false
}

// Combine is an item's result from its parts' (docs/marking.md section 4).
func Combine(parts []Part) string {
	has := func(r string) bool {
		for _, p := range parts {
			if p.Result == r {
				return true
			}
		}
		return false
	}
	switch {
	case len(parts) == 0:
		return Wrong
	case has(Unreadable):
		return Unreadable
	case has(Form):
		return Form
	case has(Wrong):
		return Wrong
	}
	return Right
}

// Normalize is a part as the cache keys it: trimmed, with every run of
// spaces made one (spaces never matter but inside a mixed number, "2 1/3").
func Normalize(s string) string { return strings.Join(strings.Fields(s), " ") }

func markKey(r Request) string {
	h := sha256.New()
	h.Write(r.Sym)
	h.Write([]byte{0})
	h.Write([]byte(r.Answer))
	var b strings.Builder
	b.WriteString("mark\x00")
	b.WriteString(r.Item)
	b.WriteByte(0)
	b.WriteString(r.Form)
	b.WriteByte(0)
	b.WriteString(hex.EncodeToString(h.Sum(nil))[:16])
	for _, p := range r.Parts {
		b.WriteByte(0)
		b.WriteString(Normalize(p))
	}
	return b.String()
}
