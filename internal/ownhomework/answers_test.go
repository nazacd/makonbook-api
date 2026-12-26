package ownhomework

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/practice"
)

func TestKindOf(t *testing.T) {
	for a, want := range map[string]string{
		"12": "number", "-0.5": "number", "0,5": "number", "3/4": "number", "x = 5": "number", "1 000": "number", "2 1/3": "number", "|x|": "expression",
		"12,000": "number", "1,234,567": "number", "25%": "number", "$12": "number", "60°": "number", "5 cm": "number", "5cm": "number", "7 apples": "number", "15 km/h": "number",
		"20 000 so‘m": "number", "x^2 - 9": "expression", "2sqrt(3)": "expression", "2√3": "expression", "5a": "expression", "x": "expression", "3pi": "expression", "2ab": "expression",
		"a = 2b": "equation", "y = 2x + 3": "equation", "2; -3": "list", "x = 2; x = -3": "list", "2, 3": "list", "1,2,3": "list", "(2, 3)": "text",
		"no solution": "text", "Paris": "text", "x > 3": "text", "went": "text", "yes; no": "text", "10:30": "text", "well-known": "text", "log_2(8)": "text", "sin 30": "text",
	} {
		if got := kindOf([]string{a}); got != want {
			t.Errorf("%q is %s, want %s", a, got, want)
		}
	}
	if got := kindOf([]string{"0.5", "sqrt(2)/2"}); got != "expression" {
		t.Errorf("mixed: %s", got)
	}
}

const (
	right      = "right"
	wrong      = "wrong"
	unfinished = "unfinished"
)

type typed struct{ stem, accepted, given, want string }

const ascending = "Write 3, 1, 2 in ascending order."

// Answers of every kind, as a phone's keyboard gives them. Those with sym
// need the marker of the courses to know the maths.
var typedAnswers = []typed{
	// Numbers.
	{"", "0.5", "0,5", right}, {"", "1/2", ".5", right}, {"", "5", "x = 5", right}, {"", "x=5", "5", right}, {"", "-3", "−3", right}, {"", "3", "4", wrong},
	{"", "2 1/3", "7/3", right}, {"", "2 1/3", "21/3", wrong}, {"", "21/3", "2 1/3", wrong}, {"", "-1 1/2", "-1.5", right}, {"", "12", "1 2", wrong}, {"", "5", "", wrong},
	// Thousands with a comma or a space, and decimals with a comma.
	{"", "12,000", "12000", right}, {"", "12,000", "12", wrong}, {"", "12,000", "12 000", right}, {"", "12,000", "12,000", right}, {"", "12,000", "12.000", wrong},
	{"", "1500", "1,500", right}, {"", "1500", "1 500", right}, {"", "1500", "1.5", wrong}, {"", "1.5", "1,5", right}, {"", "1.5", "1,500", right}, {"", "1,234,567", "1234567", right},
	{"", "0,125", "0.125", right}, {"", "0,125", "125", wrong}, {"", "1234.5", "1,234.5", right}, {"", "1234.5", "1 234,5", right}, {"", "12500", "12 500", right}, {"", "2.3", "2,3", right},
	// Units, percents and money.
	{"", "5 cm", "5", right}, {"", "5 cm", "5cm", right}, {"", "5 cm", "5 CM", right}, {"", "5 cm", "5 m", wrong}, {"", "5 cm", "6 cm", wrong}, {"", "12 cm²", "12 cm^2", right},
	{"How long is it, in cm?", "5", "5 cm", right}, {"How long is it?", "5", "5 cm", wrong}, {"Change 50 mm to cm.", "5", "5 cm", right}, {"Change 50 mm to cm.", "5", "5 mm", wrong},
	{"The sum of two sides is 9 cm. How long is the second?", "7", "7 cm", right}, {"What is the scale factor, in simplest form?", "2x", "2*x", right},
	{"How many apples are left?", "7", "7 apples", right}, {"A side is 5 m long.", "20", "20 m", right}, {`Simplify \(2m + 3m\).`, "5m", "5", wrong}, {`Simplify \(2m + 3m\).`, "5", "5m", wrong},
	{"", "25%", "25", right}, {"", "25%", "25 %", right}, {"What percent is it?", "25", "25%", right}, {"What is half of 50?", "25", "25%", wrong}, {"Necha foiz?", "25", "25%", right},
	{"", "$12", "12", right}, {"", "$1,500", "1500", right}, {"What does it cost, in dollars?", "12", "$12", right}, {"", "60°", "60", right}, {`Find \(\angle ABC\).`, "60", "60°", right}, {"", "20 000 so'm", "20000", right},
	{"", "20 000 so'm", "20 000 soʻm", right},
	// Lists.
	{"", "2; -3", "-3; 2", right}, {"", "2; -3", "x = 2, x = -3", right}, {"", "2; -3", "2 or -3", right}, {"", "2; -3", "2", wrong}, {"", "2; 2", "2; 3", wrong}, {"", "2; -3", "2; -3; 4", wrong},
	{"", "2; 3", "2,3", right}, {"", "2; 3", "2, 3", right}, {"", "2, 3", "3, 2", right}, {"", "2, 3", "3; 2", right}, {"", "2; 3", "2.3", wrong}, {"", "0.5; 1.5", "1,5; 0,5", right},
	{"", "0.5; 1.5", "0,5, 1,5", right}, {"", "1; 2; 3", "3,2,1", right}, {"", "2; 3", "2 va 3", right}, {"", "2; 3", "2 и 3", right}, {"", "x1 = 2; x2 = 3", "2; 3", right},
	{"", "(2, 3)", "(2;3)", right}, {"", "(2, 3)", "(2,3)", right}, {"", "(2, 3)", "(3, 2)", wrong}, {"", "(0.5; 1)", "(1/2; 1)", right},
	// Signs and brackets that change nothing: finished answers.
	{"", "3", "+3", right}, {"", "3", "(3)", right}, {"", "-3", "(-3)", right}, {"", "-1/2", "-(1/2)", right}, {"", "2; -2", "+2; -2", right}, {"", "3", "-(3)", wrong}, {"", "5 cm", "+5 cm", right},
	{"", "-2; 2", "±2", right}, {"", "±2", "-2; 2", right}, {"", "±2", "2, -2", right}, {"", "2; -2", "x = ±2", right}, {"", "±2", "2", wrong}, {"", "2", "±2", wrong}, {"", "-2; 2", "+/-2", right}, {"", "-0.5; 0.5", "±1/2", right},
	// The order counts where the question says so, and named values go by name.
	{ascending, "1, 2, 3", "3, 1, 2", wrong}, {ascending, "1, 2, 3", "1; 2; 3", right}, {ascending, "1, 2, 3", "1,2,3", right}, {"Расположите в порядке убывания.", "3; 2; 1", "1; 2; 3", wrong}, {"O'sish tartibida yozing.", "1; 2; 3", "3; 2; 1", wrong},
	{"Match the words with their meanings.", "b, a, c", "a, b, c", wrong}, {"Match the words with their meanings.", "b, a, c", "b; a; c", right}, {"In order to pass, which must be true?", "a, c", "c, a", right}, {"Mind the order of operations.", "2; -3", "-3; 2", right},
	{"Solve the system.", "x = 2; y = 3", "x = 3; y = 2", wrong}, {"Solve the system.", "x = 2; y = 3", "y = 3; x = 2", right}, {"Solve the system.", "x = 2; y = 3", "x=2,y=3", right}, {"", "x=2,y=3", "y=3, x=2", right}, {"", "a=4, b=1", "a = 1, b = 4", wrong},
	// Names in capitals are no products: an angle, a vector, who came first.
	{`Name the largest angle, \(\angle ABC\) or \(\angle BAC\).`, "BAC", "ABC", wrong}, {`Name the largest angle, \(\angle ABC\) or \(\angle BAC\).`, "BAC", "bac", right}, {`Which vector is it, \(\vec{AB}\) or \(\vec{BA}\)?`, "AB", "BA", wrong},
	{`In what order do they finish, \(A\), \(B\), \(C\)?`, "BCA", "ABC", wrong}, {`The triangle \(PQR\) equals which?`, "QPR", "PQR", wrong},
	// The question typed back, also where nothing says what to do.
	{`Simplify \(\frac{x^3}{x}\).`, "x^2", "x^3/x", unfinished}, {`Simplify \(\frac{x^3}{x}\).`, "x^2", "(x^3)/x", unfinished}, {`Simplify \(\frac{(x-3)(x+3)}{x-3}\).`, "x+3", "(x-3)(x+3)/(x-3)", unfinished}, {`Simplify \(\frac{x}{2x^2}\).`, "1/(2x)", "x/(2x^2)", unfinished},
	{`Simplify \(3+2(x+1)\).`, "2x+5", "3+2(x+1)", unfinished}, {`\(\frac{x^3}{x} = \)`, "x^2", "x^3/x", unfinished}, {`The slope is \(\frac{2}{4}\). What is it?`, "1/2", "2/4", right},
	{"", "x = 2; y = 3", "2; 3", right}, {"", "x = 2; y = 3", "3; 2", wrong}, {"", "x = 2; y = 3", "(2; 3)", right}, {"", "x = 2; y = 3", "a = 2; b = 3", wrong}, {"", "x = 2; y = 3", "x = 2", wrong},
	// Inequalities, written from either side.
	{"", "x > 5", "5 < x", right}, {"", "x > 5", "x>5", right}, {"", "x > 5", "x >= 5", wrong}, {"", "x > 5", "5 > x", wrong}, {"", "2 < x < 5", "5 > x > 2", right}, {"", "x ≤ 1/2", "0.5 >= x", right},
	// The form a number is asked for in.
	{"Write 1/4 as a decimal.", "0.25", "1/4", unfinished}, {"Write 1/4 as a decimal.", "0.25", "0,25", right}, {"Give your answer as a fraction or a decimal.", "0.25", "1/4", right}, {`Evaluate \(2x^2\) at x = 1/2.`, "0.5", "1/2", right},
	// Letters written side by side, and units after roots and π.
	{"", "2πr", "2 π r", right}, {"", "36π cm²", "36π", right}, {"", "2√3 cm", "2√3", right}, {"", "2√3 cm", "2√3 m", wrong}, {"", "36π cm²", "36π cm^2", right},
	// Words stay apart, and an article counts where the question is about it.
	{"", "every day", "everyday", wrong}, {"", "every day", "Every  day.", right}, {"", "a lot", "alot", wrong}, {"Fill in: a, an or the.", "the sun", "sun", wrong}, {"She looked at ______.", "the sun", "sun", wrong}, {"What shines by day?", "the sun", "sun", right},
	// Words, with every apostrophe a keyboard has.
	{"", "Paris", " paris. ", right}, {"", "the sun", "Sun", right}, {"", "went", "gone", wrong}, {"", "x > 3", "x>3", right}, {"", "no solution", "No solution", right},
	{"", "o'qituvchi", "oʻqituvchi", right}, {"", "o'qituvchi", "o‘qituvchi", right}, {"", "o'qituvchi", "o`qituvchi", right}, {"", "oʻqituvchi", "O'qituvchi", right}, {"", "don't", "don’t", right}, {"", "ma'no", "maʼno", right},
	// A calculation typed instead of its result.
	{`Calculate \(37 \cdot 43\).`, "1591", "1591", right}, {`Calculate \(10/2\).`, "5", "10/2", unfinished}, {`Simplify \(\frac{12}{18}\).`, "2/3", "12/18", unfinished},
	{`Simplify \(\frac{12}{18}\).`, "2/3", "4/6", right}, {"Simplify 12/18.", "2/3", "12/18", unfinished}, {"Which is larger, 3/4 or 2/3?", "3/4", "3/4", right}, {"Write 0.75 as a fraction.", "3/4", "0.75", unfinished},
	{`Open the brackets: \((x-3)(x+3)\).`, "x^2 - 9", "(x-3)(x+3)", unfinished}, {`Open the brackets: \((x-3)(x+3)\).`, "x^2 - 9", "x²-9", right},
}

var markedAnswers = []typed{
	{"", "x^2-9", "(x+3)(x-3)", right}, {"", "x^2-9", "x^2+9", wrong}, {"", "y = 2x + 3", "2x - y + 3 = 0", right}, {"", "y = 2x+3", "y = 3x", wrong}, {"", "x^2-9", "I don't know", wrong},
	{`Open the brackets: \((x-3)(x+3)\).`, "x^2 - 9", "(x+3)(x-3)", unfinished},
	{`Calculate \(37 \cdot 43\).`, "1591", "37*43", unfinished}, {"Calculate 37 · 43.", "1591", "43 * 37", unfinished}, {"How many are left?", "5", "4+1", unfinished}, {"How many are left?", "5", "4+2", wrong},
}

// realAnswers need all of the courses' marker.
var realAnswers = []typed{
	{"", "2πr", "2*pi*r", right}, {"", "πr²", "π*r^2", right}, {`A rectangle has sides \(x\) and \(y\). Its area?`, "xy", "x*y", right}, {`A rectangle has sides \(x\) and \(y\). Its area?`, "xy", "yx", right}, {`A box has sides \(a\), \(b\) and \(c\).`, "abc", "c*a*b", right},
	{`A rectangle has sides \(x\) and \(y\). Its area?`, "xy", "x+y", wrong}, {"", "36π cm²", "pi*36 cm^2", right}, {"", "2√3 cm", "√12", right}, {"", "1+√2; 1-√2", "1±√2", right},
	{`Simplify \(a^{-3}\).`, "1/a^3", "1/(a*a*a)", unfinished}, {`Simplify \(4(x+1)+4\).`, "4x+8", "4(x+2)", right}, {`Simplify \(a^2/a^5\).`, "1/a^3", "a^-3", right},
	{"Write 12 as a product of prime factors.", "2^2*3", "12", unfinished}, {"Write 12 as a product of prime factors.", "2^2*3", "4*3", unfinished}, {"Write 12 as a product of prime factors.", "2^2*3", "3*2*2", right}, {"Write 32000 in standard form.", "3.2*10^4", "32000", unfinished}, {"Write 32000 in standard form.", "3.2*10^4", "10^4 * 3.2", right},
	{"Solve.", "3", "+3", right}, {"Solve.", "-2; 2", "±√4", unfinished},
	{"Simplify.", "x^2", "x^3/x", unfinished}, {"Simplify.", "x+3", "(x-3)(x+3)/(x-3)", unfinished}, {"Simplify.", "x+1", "x(x+1)/x", unfinished}, {"Simplify.", "2x+5", "3+2(x+1)", unfinished}, {"Simplify.", "4ab", "a^2+2ab+b^2-(a-b)^2", unfinished},
	{"Simplify.", "x/z", "(x/y)/(z/y)", unfinished}, {"Simplify.", "4x+8", "4(x+2)", right}, {"Simplify.", "4x+8", "8+4x", right}, {"Simplify.", "x^2-1", "(x-1)(x+1)", right}, {"Simplify.", "3", "(3)", right}, {"Simplify.", "-2; 2", "±2", right}, {"Simplify.", "x", "+x", right},
	{"Simplify.", "1/a^3", "a^-3", right}, {"Simplify.", "sqrt(2)/2", "1/sqrt(2)", right}, {"Simplify.", "2sqrt(3)", "sqrt(12)", unfinished}, {"Simplify.", "x/(x+1)", "x/(1+x)", right},
	{`Two sides are \(x\) and \(y\).`, "xy", "Yx", right},
	{"", "2√3", "√12", right}, {"", "√(x+1)", "sqrt(1+x)", right}, {"", "|x-1|+2", "2+|1-x|", right}, {"", "2π", "2pi", right}, {"", "y=x²", "x^2 - y = 0", right}, {"", "x/2", "0.5x", right},
	{"Solve.", "4", "√16", unfinished}, {"Solve.", "9", "3^2", unfinished},
	{`Раскройте скобки: \((x+1)^2\).`, "x^2+2x+1", "(x+1)^2", unfinished}, {`Раскройте скобки: \((x+1)^2\).`, "x^2+2x+1", "1 + 2x + x^2", right},
	{`Qavslarni oching: \(3(a+b)\).`, "3a + 3b", "3b+3a", right}, {`Qavslarni oching: \(3(a+b)\).`, "3a + 3b", "3(b+a)", unfinished},
	{`Factorise \(x^2 - 9\).`, "(x-3)(x+3)", "x*x - 9", unfinished}, {`Factorise \(x^2 - 9\).`, "(x-3)(x+3)", "(3+x)(x-3)", right}, {`Factorise \(x^2 - 9\).`, "(x-3)(x+3)", "x^2 - 9", unfinished},
	{`Simplify \(2x + 3x\).`, "5x", "2x + 3x", unfinished}, {`Simplify \(2x + 3x\).`, "5x", "3x+2x", unfinished}, {`Simplify \(2x + 3x\).`, "5x", "x*5", right}, {`Simplify \(\sqrt{12}\).`, "2sqrt(3)", "√12", unfinished}, {`Simplify \(\sqrt{12}\).`, "2sqrt(3)", "2√3", right},
	// The accepted answer itself isn't in the form asked for: any equal one is right.
	{`Open the brackets: \(2(x+1)\).`, "2(x+1)", "2x+2", right},
}

// Named values are compared by their names, whatever is stored, and also beside
// an answer without them.
func TestNamesDecide(t *testing.T) {
	down := false
	s := &Service{marker: fakeMarker(t, &down)}
	for _, c := range []struct {
		accepted []string
		order    string
		given    string
		right    bool
	}{
		{[]string{"x = 2; y = 3"}, "any", "x=3; y=2", false}, {[]string{"x = 2; y = 3"}, "any", "y=3; x=2", true}, {[]string{"x = 2; y = 3"}, "ordered", "y=2; x=3", false}, {[]string{"x = 2; y = 3"}, "ordered", "y=3; x=2", true},
		{[]string{"2; 3", "x = 2; y = 3"}, "any", "x=3; y=2", false}, {[]string{"2; 3", "x = 2; y = 3"}, "any", "3; 2", true}, {[]string{"2; 3"}, "any", "x=3; y=2", true}, {[]string{"1; 2; 3"}, "ordered", "1; 3; 2", false}, {[]string{"1; 2; 3"}, "any", "1; 3; 2", true},
	} {
		m, err := s.Grade(t.Context(), practice.PackageQuestion{Type: "grid_in", Accepted: c.accepted, Own: true, ListOrder: c.order}, c.given)
		if err != nil || m.Right != c.right {
			t.Errorf("%q for %q (%s): %v %v", c.given, c.accepted, c.order, m, err)
		}
	}
}

func (c typed) question() practice.PackageQuestion {
	return practice.PackageQuestion{Type: "grid_in", Stem: c.stem, Accepted: []string{c.accepted}, Own: true}
}

func markAll(t *testing.T, s *Service, cases []typed) {
	t.Helper()
	for _, c := range cases {
		m, err := s.Grade(t.Context(), c.question(), c.given)
		got := wrong
		switch {
		case m.Right:
			got = right
		case m.Note != "":
			got = unfinished
		}
		if err != nil || got != c.want || (m.Right && m.Note != "") {
			t.Errorf("%q for %q (%s): %s, want %s (%q %v)", c.given, c.accepted, c.stem, got, c.want, m.Note, err)
		}
		if got == unfinished && (!strings.HasPrefix(m.Note, rightValue) || len(m.Note) < len(rightValue)+10) {
			t.Errorf("%q: told %q", c.given, m.Note)
		}
	}
}

func TestAnswers(t *testing.T) {
	down := false
	s := &Service{marker: fakeMarker(t, &down)}
	markAll(t, s, typedAnswers)
	markAll(t, s, markedAnswers)
	markAll(t, s, []typed{{"", "log(8)", "log (8)", right}, {"", "log(8)", "log(9)", wrong}}) // the marker can't read these

	down = true
	expression := typed{"", "x^2-9", "(x+3)(x-3)", ""}.question()
	if _, err := s.Grade(t.Context(), expression, "(x+3)(x-3)"); !errors.Is(err, practice.ErrMarkerUnavailable) {
		t.Errorf("the marker is down: %v", err)
	}
	if m, err := s.Grade(t.Context(), expression, "x^2 - 9"); err != nil || !m.Right {
		t.Errorf("no marker needed: %v %v", m, err)
	}
	markAll(t, s, typedAnswers) // none of them needs it
}

// The same with the courses' real marker (the curriculum's tools/marker), when
// one is running: MARKER_URL=http://127.0.0.1:8000.
func TestAnswersRealMarker(t *testing.T) {
	url := os.Getenv("MARKER_URL")
	if url == "" {
		t.Skip("MARKER_URL isn't set")
	}
	s := &Service{marker: marker.New(url, 0)}
	markAll(t, s, typedAnswers)
	markAll(t, s, markedAnswers)
	markAll(t, s, realAnswers)
}

// Every form a teacher is told counts, does.
func TestCounts(t *testing.T) {
	down := false
	s := &Service{marker: fakeMarker(t, &down)}
	for _, c := range []struct {
		stem, accepted string
		examples       string
		note           string
	}{
		{"", "12,000", "12,000 | 12000 | 12 000", "in any form"},
		{"", "0.5", "0.5 | 0,5 | 1/2", "in any form"},
		{"", "1/2", "1/2 | 0.5 | 0,5", "in any form"},
		{"", "2/3", "2/3", "in any form"},
		{"", "2,125", "2,125 | 2125 | 2 125", "in any form"}, // read as thousands: the teacher sees it
		{"", "5 cm", "5 cm | 5", "with or without its unit"},
		{"How many cm?", "5", "5 | 5 cm", "with or without its unit"},
		{"What percent?", "25", "25 | 25%", "with or without its unit"},
		{"", "2; 3", "2; 3 | 2, 3 | 2,3 | 3; 2", "in any order"},
		{ascending, "1, 2, 3", "1, 2, 3 | 1; 2; 3 | 1,2,3", "in this order"},
		{"", "x = 2; y = 3", "x = 2; y = 3 | y = 3; x = 2 | 2; 3", "by its name"},
		{"", "±2", "±2 | 2; -2 | 2, -2 | 2,-2 | -2; 2", "in any order"},
		{"She looked at ______.", "the sun", "the sun", "The article counts"},
		{"", "0.5; 1.5", "0.5; 1.5 | 0.5, 1.5 | 1.5; 0.5", "in any order"},
		{"", "(2, 3)", "(2, 3) | (2; 3)", "in this order"},
		{"", "Paris", "Paris | paris", "Capitals"},
		{"", "x^2 - 9", "x^2 - 9", "equal"},
		{`Open the brackets: \((x-3)(x+3)\).`, "x^2 - 9", "x^2 - 9", "with the brackets opened"},
		{"", "y = 2x + 3", "y = 2x + 3", "same line"},
	} {
		x := typed{c.stem, c.accepted, "", ""}
		got := countsOf(x.stem, []string{x.accepted})
		if strings.Join(got.Examples, " | ") != c.examples || !strings.Contains(got.Note, c.note) {
			t.Errorf("%q (%s): %q, %q", c.accepted, c.stem, strings.Join(got.Examples, " | "), got.Note)
		}
		for _, e := range got.Examples {
			if m, err := s.Grade(t.Context(), x.question(), e); err != nil || !m.Right {
				t.Errorf("%q for %q doesn't count: %v %v", e, c.accepted, m, err)
			}
		}
	}
	if countsOf("", nil) != nil {
		t.Error("no answer yet")
	}
}
