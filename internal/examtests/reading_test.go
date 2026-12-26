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
		"Q1": "1", "No 1": "1", "Q. 12b": "12b", "1а": "1a", "1С)": "1c", "A1": "a1", "I.1": "i1", "ex. 3": "3", "а)": "a",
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

// Two looks at a page that write its labels in two ways: nothing is missing.
func TestLabelsInTwoWays(t *testing.T) {
	for _, c := range []struct{ read, listed, lost string }{
		{"1 2 3", "Q1 Q2 Q3", ""}, {"1 2 3", "No.1 No.2 No.3", ""}, {"1 2 3", "I.1 I.2 I.3", ""}, {"A1 A2 A3", "1 2 3", ""}, {"1а 1б 1в", "1a 1б 1b", ""}, {"1а 2а 3а", "1a 2a 3a", ""},
		{"a b c", "3a 3b 3c", ""}, {"3a 3b 4", "3 3a 3b 4", ""}, {"3a 3b 4", "3 4", ""}, {"i ii iii", "1 2 3", ""}, {"x y z", "1 2 3", ""}, {"I.1 I.2 II.1 II.2", "1 2 1 2", ""},
		{"1 2 3", "1 2 3 4", "4"}, {"Q1 Q2 Q4", "1 2 3 4", "3"}, {"1 2 3 4a 4b", "1 2 3 4 5", "5"}, {"x y", "1 2 3", "3"}, {"A1 A2", "A1 A2 B1", "B1"},
	} {
		read, listed := row(strings.Fields(c.read)...), []Listed{}
		for _, l := range strings.Fields(c.listed) {
			listed = append(listed, Listed{Page: 1, Label: l})
		}
		if got := labelsOf(notRead(read, questionsOnly(read, listed))); got != c.lost {
			t.Errorf("read %s, listed %s: %q is missing, want %q", c.read, c.listed, got, c.lost)
		}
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
