package marker

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// A fake marker that follows the contract: "ok" parts are right, "form"
// parts are in the wrong form, "??" can't be read, anything else is wrong.
func fake(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/mark":
			var req Request
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			var parts []Part
			for _, p := range req.Parts {
				switch p {
				case "ok":
					parts = append(parts, Part{Result: Right, Read: p})
				case "form":
					parts = append(parts, Part{Result: Form, Read: p, Message: "Open all the brackets."})
				case "??":
					parts = append(parts, Part{Result: Unreadable, Message: "Check the brackets."})
				case "slow":
					time.Sleep(200 * time.Millisecond)
					parts = append(parts, Part{Result: Wrong, Read: p})
				default:
					parts = append(parts, Part{Result: Wrong, Read: p})
				}
			}
			_ = json.NewEncoder(w).Encode(Mark{Result: Combine(parts), Parts: parts})
		case "/read":
			var req struct{ Kind, Text string }
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Text == "??" {
				_ = json.NewEncoder(w).Encode(map[string]string{"message": "Check the brackets."})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"read": req.Text})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestMark(t *testing.T) {
	var calls atomic.Int32
	srv := fake(t, &calls)
	defer srv.Close()
	c := New(srv.URL, 2)
	ctx := t.Context()

	m, err := c.Mark(ctx, Request{Item: "X-1", Form: "expand", Parts: []string{"ok", "form"}})
	if err != nil || m.Result != Form || m.Parts[1].Message == "" {
		t.Fatalf("mark: %+v %v", m, err)
	}
	// The same answer, spaced differently, comes from the cache.
	if m, err := c.Mark(ctx, Request{Item: "X-1", Form: "expand", Parts: []string{" ok ", "form"}}); err != nil || m.Result != Form || calls.Load() != 1 {
		t.Fatalf("cached mark: %+v %v (%d calls)", m, err, calls.Load())
	}
	// Another book answer, form or check is another key.
	if _, ok := c.Cached(Request{Item: "X-1", Form: "expand", Answer: `\(1\)`, Parts: []string{"ok", "form"}}); ok {
		t.Error("the cache ignores the book's answer")
	}

	if _, err := c.Mark(ctx, Request{Item: "X-1", Form: "free", Parts: []string{"ok", "form"}}); err != nil || calls.Load() != 2 {
		t.Fatalf("another form: %v (%d calls)", err, calls.Load())
	}
	if _, err := c.Mark(ctx, Request{Item: "X-1", Form: "free", Sym: json.RawMessage(`{"task":"x"}`), Parts: []string{"ok", "form"}}); err != nil || calls.Load() != 3 {
		t.Fatalf("another check: %v (%d calls)", err, calls.Load())
	}
	if m, ok := c.Cached(Request{Item: "X-1", Form: "free", Sym: json.RawMessage(`{"task":"x"}`), Parts: []string{"ok", " form"}}); !ok || m.Result != Form {
		t.Errorf("Cached: %+v %v", m, ok)
	}
	if _, ok := c.Cached(Request{Item: "X-1", Form: "free", Parts: []string{"no"}}); ok {
		t.Error("Cached found a mark never made")
	}
	if c.cached() != 2 {
		t.Errorf("the cache holds %d, not its size 2", c.cached())
	}

	// The live preview.
	if r, err := c.Read(ctx, "expression", "x^2"); err != nil || r.Read == nil || *r.Read != "x^2" || r.Message != nil {
		t.Errorf("read: %+v %v", r, err)
	}
	if r, err := c.Read(ctx, "expression", "??"); err != nil || r.Message == nil || r.Read != nil {
		t.Errorf("read unreadable: %+v %v", r, err)
	}
	if r, ok := c.CachedRead("expression", " x^2"); !ok || r.Read == nil {
		t.Errorf("CachedRead: %+v %v", r, ok)
	}
	before := calls.Load()
	if r, err := c.Read(ctx, "expression", "??"); err != nil || r.Message == nil || calls.Load() != before {
		t.Errorf("cached read: %+v %v", r, err)
	}

	// No marker, a marker that is down, a marker that answers nonsense.
	for _, off := range []*Client{nil, New("", 10)} {
		if _, err := off.Mark(ctx, Request{Item: "X-1", Parts: []string{"ok"}}); !errors.Is(err, ErrUnavailable) {
			t.Errorf("no marker: %v", err)
		}
	}
	down := New("http://127.0.0.1:1", 10)
	if _, err := down.Mark(ctx, Request{Item: "X-1", Parts: []string{"ok"}}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a marker that is down: %v", err)
	}
	if _, err := down.Read(ctx, "number", "1"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a marker that is down, read: %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"result":"right","parts":[]}`))
	}))
	defer bad.Close()
	if _, err := New(bad.URL, 10).Mark(ctx, Request{Item: "X-1", Parts: []string{"ok"}}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a marker that answers nonsense: %v", err)
	}
	slow := New(srv.URL, 0)
	slow.HTTP = &http.Client{Timeout: 50 * time.Millisecond}
	if _, err := slow.Mark(ctx, Request{Item: "X-1", Parts: []string{"slow"}}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a slow marker: %v", err)
	}
}

func TestCombine(t *testing.T) {
	for _, c := range []struct {
		parts []string
		want  string
	}{
		{[]string{Right, Right}, Right},
		{[]string{Right, Wrong}, Wrong},
		{[]string{Form, Wrong}, Form},
		{[]string{Form, Unreadable, Wrong}, Unreadable},
		{nil, Wrong},
	} {
		var parts []Part
		for _, r := range c.parts {
			parts = append(parts, Part{Result: r})
		}
		if got := Combine(parts); got != c.want {
			t.Errorf("Combine(%v) = %s, want %s", c.parts, got, c.want)
		}
	}
}
