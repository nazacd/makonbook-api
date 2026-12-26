package examtests

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

func TestSameLabel(t *testing.T) {
	for in, want := range map[string]string{
		"5": "5", "5.": "5", "№ 7.": "7", "3 a)": "3a", "3.a": "3a", "3A": "3a", "2.1": "2.1", "Exercise 4": "4", "(b)": "b", "": "", "Задание 12": "12", "12б": "12б",
	} {
		if got := sameLabel(in); got != want {
			t.Errorf("%q is %q, want %q", in, got, want)
		}
	}
}

func row(labels ...string) []ReadQuestion {
	var out []ReadQuestion
	for i, l := range labels {
		out = append(out, ReadQuestion{Label: l, Type: "grid_in", Stem: fmt.Sprintf("Question %d.", i), Page: 1 + i/5})
	}
	return out
}

func labelsOf(all []Listed) string {
	var out []string
	for _, l := range all {
		out = append(out, l.Label)
	}
	return strings.Join(out, " ")
}

func TestGaps(t *testing.T) {
	for _, c := range []struct{ have, want string }{
		{"1 2 3 4 6 7 8 10", "5 9"}, {"1 2 3 4", ""}, {"1 3 5 7 9 11", ""}, {"12 13 15 16 17", "14"}, {"1 2 4", ""}, // too few to say
		{"1a 1b 1d 2 3 4", "1c"}, {"1a 1c 2 3 4", "1b"}, {"1 2 3 1 2 3 4", ""}, {"a b d", ""}, {"", ""}, {"4 97 98 99", ""},
	} {
		if got := labelsOf(gaps(row(strings.Fields(c.have)...), nil)); got != c.want {
			t.Errorf("%s: %q, want %q", c.have, got, c.want)
		}
	}
}

func TestNotRead(t *testing.T) {
	listed := []Listed{{1, "a"}, {1, "b"}, {2, "a"}, {2, ""}, {2, ""}}
	read := []ReadQuestion{{Label: "a)", Page: 1, Stem: "x"}, {Label: "a", Page: 2, Stem: "y"}, {Page: 2, Stem: "z"}}
	lost := notRead(read, listed)
	if !reflect.DeepEqual(lost, []Listed{{1, "b"}, {2, ""}}) {
		t.Errorf("lost: %v", lost)
	}
	all, missing := inOrder(read, listed, lost)
	var got []string
	for _, r := range all {
		got = append(got, r.Label+r.Stem)
	}
	if strings.Join(got, " ") != "a)x b ay z " || !reflect.DeepEqual(missing, []string{"b", ""}) {
		t.Errorf("in order: %q, missing %q", got, missing)
	}
}

func TestTidy(t *testing.T) {
	o := Outline{Modules: []OutlineModule{{Title: "C", First: 6, Last: 99, Questions: 2}, {Title: "A", First: 1, Last: 2, Questions: 5, FirstNumber: 1, LastNumber: 5}, {Title: "B", First: 2, Last: 3, Questions: 4}, {First: 5, Last: 4}}}
	o.tidy(7)
	if !reflect.DeepEqual(o.Modules, []OutlineModule{{First: 1, Last: 3, Questions: 9}, {Title: "C", First: 6, Last: 7, Questions: 2}}) {
		t.Errorf("%+v", o.Modules)
	}
}

func TestAllFigures(t *testing.T) {
	r := allFigures(ReadQuestion{Stem: "See ![A plan](fig:the plan).", Page: 3, Choices: map[string]string{"A": "![](fig:a)"}, Figures: []ReadFigure{{Name: "graph 1", Alt: "A [small] graph", Page: 2}}})
	if r.Stem != "See ![A plan](fig:the-plan).\n\n![A small graph](fig:graph-1)" || len(r.Figures) != 3 || r.Figures[1] != (ReadFigure{Name: "the-plan", Alt: "A plan", Page: 3}) {
		t.Errorf("%+v", r)
	}
}

// Who doesn't answer, and what is wrong with the request itself, are told
// apart.
func TestAway(t *testing.T) {
	status := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"x","message":"no"}}`))
	}))
	c := NewClaude("k", "", option.WithBaseURL(srv.URL), option.WithMaxRetries(0)).ForHomework("")
	ask := func() error {
		_, _, err := c.SolveMany(t.Context(), SolveManyInput{Subject: "math", Questions: []NumberedQuestion{{1, SolveInput{Type: "grid_in", Stem: "x"}}}})
		return err
	}
	for code, away := range map[int]bool{529: true, 500: true, 429: true, 401: true, 400: false, 413: false} {
		status = code
		if err := ask(); err == nil || errors.Is(err, ErrAway) != away {
			t.Errorf("%d: %v", code, err)
		}
	}
	srv.Close()
	if err := ask(); !errors.Is(err, ErrAway) {
		t.Errorf("not there: %v", err)
	}
}
