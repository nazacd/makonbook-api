package examtests

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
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
	listed := []Listed{{Page: 1, Label: "a"}, {Page: 1, Label: "b"}, {Page: 2, Label: "a"}, {Page: 2, Label: ""}, {Page: 2, Label: ""}}
	read := []ReadQuestion{{Label: "a)", Page: 1, Stem: "x"}, {Label: "a", Page: 2, Stem: "y"}, {Page: 2, Stem: "z"}}
	lost := notRead(read, listed)
	if !reflect.DeepEqual(lost, []Listed{{Page: 1, Label: "b"}, {Page: 2, Label: ""}}) {
		t.Errorf("lost: %v", lost)
	}
	all, missing := inOrder(read, listed, lost, 0)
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

// Letters of two alphabets: by their place in it, by how they look, or not at
// all.
func TestAligned(t *testing.T) {
	for _, c := range []struct {
		list, like, want string
		sure             bool
	}{
		{"a b c d", "а б в г", "а б в г", true}, {"а б в г", "a b c d", "a b c d", true}, {"1a 1b 1c 2", "1а 1б 1в 2", "1а 1б 1в 2", true}, {"1а 1с", "1a 1c", "1а 1с", true}, {"1а", "1a", "1а", true},
		{"a b c", "a b c", "a b c", true}, {"а б в", "а б в", "а б в", true}, {"1 2 3", "1а 2а", "1 2 3", true}, {"a b x", "а б в", "а б ч", false}, {"Q1 Q2", "1а 2а", "Q1 Q2", true},
	} {
		got, sure := aligned(strings.Fields(c.list), strings.Fields(c.like))
		if sure != c.sure || (sure && strings.Join(got, " ") != c.want) {
			t.Errorf("%s like %s: %q %v", c.list, c.like, got, sure)
		}
	}
}

// keyBook is a Book that only keeps the PDF's own answers.
type keyBook struct {
	Book
	qs   []Question
	keys map[int]string
}

func (b *keyBook) Questions(context.Context) ([]Question, error) { return slices.Clone(b.qs), nil }

func (b *keyBook) SetSourceKey(_ context.Context, n int, answer string) error {
	b.keys[n] = answer
	return nil
}

func TestKeyByLabel(t *testing.T) {
	for _, c := range []struct{ questions, key, want string }{
		{"а б в г", "a=1 b=2 c=3 d=4", "1 2 3 4"}, {"а б в г", "а=1 б=2 в=3 г=4", "1 2 3 4"}, {"a b c", "а=1 б=2 в=3", "1 2 3"}, {"а б в г", "a=1 b=2 x=3", "- - - -"}, {"1а 2а", "1a=1 2a=2", "1 2"},
		{"A1 A2", "1=1 2=2", "1 2"}, {"1 2 3", "1=1 3=3", "1 - 3"}, {"1 1", "1=1 1=2", "1 2"}, {"1а 1б 2", "1a=1 1x=2 2=5", "- - 5"},
	} {
		b := &keyBook{keys: map[int]string{}}
		for i, l := range strings.Fields(c.questions) {
			b.qs = append(b.qs, Question{Number: i + 1, Label: l})
		}
		var answers []KeyAnswer
		for _, a := range strings.Fields(c.key) {
			l, v, _ := strings.Cut(a, "=")
			answers = append(answers, KeyAnswer{Label: l, Answer: v})
		}
		if err := (&Importer{}).keyByLabel(t.Context(), b, answers); err != nil {
			t.Fatal(err)
		}
		var got []string
		for i := range b.qs {
			v := b.keys[i+1]
			if v == "" {
				v = "-"
			}
			got = append(got, v)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s with %s: %q, want %q", c.questions, c.key, got, c.want)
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

// A page nobody could read has the numbers missing from the row there, and
// otherwise one place; what is listed on it needs none.
func TestOnGone(t *testing.T) {
	var read []ReadQuestion
	for _, n := range []int{1, 2, 3, 7, 8, 9, 10, 11, 12} {
		read = append(read, ReadQuestion{Label: strconv.Itoa(n), Page: 1 + 2*(n/7), Stem: "x"}) // pages 1 and 3
	}
	for name, c := range map[string]struct {
		listed []Listed
		gone   []int
		want   []Listed
	}{
		"in the middle":          {nil, []int{2}, []Listed{{2, "4", true}, {2, "5", true}, {2, "6", true}}},
		"partly listed":          {[]Listed{{Page: 2, Label: "4"}}, []int{2}, []Listed{{2, "5", true}, {2, "6", true}}},
		"listed":                 {[]Listed{{Page: 2, Label: "4"}, {Page: 2, Label: "5"}, {Page: 2, Label: "6"}}, []int{2}, nil},
		"the last":               {nil, []int{4}, []Listed{{4, "", true}}},
		"the last of all, twice": {[]Listed{{4, "", true}}, []int{4}, nil},
	} {
		if got := onGone(read, c.listed, c.gone); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
}
