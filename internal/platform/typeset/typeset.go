// Package typeset talks to the typesetter (cmd/typesetter), the container
// that makes and reads the test library's PDFs (spec 40.5): LaTeX to PDF, a
// PDF's page count, pages as pictures, a range of pages, SVG to PNG.
package typeset

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrOff means the server has no typesetter (TYPESETTER_URL).
var ErrOff = errors.New("the typesetter isn't set up on the server")

// CompileError is TeX stopping: what it said last.
type CompileError struct {
	Message string
	Log     string
}

func (e *CompileError) Error() string { return "typeset: " + e.Message }

// Client is the typesetter at URL, e.g. http://makonbook-typesetter:8090.
type Client struct {
	URL  string
	HTTP *http.Client
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 4 * time.Minute}
}

func (c *Client) post(ctx context.Context, path string, query url.Values, body []byte, contentType string) ([]byte, error) {
	if c == nil || c.URL == "" {
		return nil, ErrOff
	}
	u := strings.TrimRight(c.URL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("typeset: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	if err != nil {
		return nil, fmt.Errorf("typeset: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
			Log   string `json:"log"`
		}
		_ = json.Unmarshal(out, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("status %d", resp.StatusCode)
		}
		return nil, &CompileError{Message: e.Error, Log: e.Log}
	}
	return out, nil
}

// Compile runs pdflatex on main among files (an SVG fig.svg is drawn as
// fig.pdf first) and returns the PDF.
func (c *Client) Compile(ctx context.Context, main string, files map[string][]byte) ([]byte, error) {
	body, err := json.Marshal(map[string]any{"main": main, "files": files})
	if err != nil {
		return nil, err
	}
	return c.post(ctx, "/compile", nil, body, "application/json")
}

// Pages counts a PDF's pages.
func (c *Client) Pages(ctx context.Context, pdf []byte) (int, error) {
	out, err := c.post(ctx, "/info", nil, pdf, "application/pdf")
	if err != nil {
		return 0, err
	}
	var v struct {
		Pages int `json:"pages"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return 0, fmt.Errorf("typeset: %w", err)
	}
	return v.Pages, nil
}

// Render draws pages (numbered from 1) of a PDF as PNGs at dpi, eight at a time.
func (c *Client) Render(ctx context.Context, pdf []byte, pages []int, dpi int) (map[int][]byte, error) {
	pages = append([]int(nil), pages...)
	sort.Ints(pages)
	out := map[int][]byte{}
	for len(pages) > 0 {
		n := min(8, len(pages))
		parts := make([]string, n)
		for i, p := range pages[:n] {
			parts[i] = strconv.Itoa(p)
		}
		pages = pages[n:]
		raw, err := c.post(ctx, "/pages", url.Values{"pages": {strings.Join(parts, ",")}, "dpi": {strconv.Itoa(dpi)}}, pdf, "application/pdf")
		if err != nil {
			return nil, err
		}
		var v struct {
			Images map[string][]byte `json:"images"`
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("typeset: %w", err)
		}
		for k, img := range v.Images {
			p, _ := strconv.Atoi(k)
			out[p] = img
		}
	}
	return out, nil
}

// Extract cuts pages first to last out of a PDF.
func (c *Client) Extract(ctx context.Context, pdf []byte, first, last int) ([]byte, error) {
	return c.post(ctx, "/extract", url.Values{"first": {strconv.Itoa(first)}, "last": {strconv.Itoa(last)}}, pdf, "application/pdf")
}

// SVG draws an SVG as a PNG width pixels wide, on white.
func (c *Client) SVG(ctx context.Context, svg []byte, width int) ([]byte, error) {
	return c.post(ctx, "/svg", url.Values{"width": {strconv.Itoa(width)}}, svg, "image/svg+xml")
}
