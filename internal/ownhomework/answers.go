package ownhomework

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// Typed answers (spec 46.5). A question's accepted answers say what kind of
// answer it asks for (kindOf), which is the field the app shows and how it is
// marked: numbers, words and lists here; expressions and equations by the
// marker the courses use (spec 41.7), which compares them as maths.
//
// People write numbers in many ways, and some can be read as two: 2,3 is 2.3
// or 2 and 3, 1,500 is 1500 or 1.5. An accepted answer has one reading; what
// a student types is right when one of its readings is.

const (
	kindExpression = "expression" // x^2 - 9, 2sqrt(3)
	kindList       = "list"       // 2; -3
	kindEquation   = "equation"   // y = 2x + 3
	kindText       = "text"       // a word or a few
)

const maxTyped = 100 // characters of an answer

var (
	// named is a value given its letter: "x = 5" is 5.
	named = regexp.MustCompile(`^[A-Za-z][0-9₁₂₃]?\s*=\s*([^=]+)$`)
	// words are the letters of a maths answer that aren't unknowns.
	words   = regexp.MustCompile(`(?i)sqrt|cbrt|root|abs|pi|oo`)
	longRun = regexp.MustCompile(`\p{L}{3,}`)
	blanks  = regexp.MustCompile(`\s+`)
)

// oneSign writes the signs a keyboard has many of in one way: minus, times,
// powers, and the apostrophes of Uzbek words (ʻ ʼ ‘ ’ ` ´ ′).
var oneSign = strings.NewReplacer("−", "-", "–", "-", "≤", "<=", "≥", ">=", "≠", "!=", "·", "*", "×", "*", "²", "^2", "³", "^3", "π", " pi ", "+/-", "±",
	"ʻ", "'", "ʼ", "'", "‘", "'", "’", "'", "`", "'", "´", "'", "′", "'", "\u00a0", " ", "\u202f", " ")

// plain is an answer as it is compared: no spaces around, one kind of each
// sign, "x = 5" as 5.
func plain(s string) string {
	s = blanks.ReplaceAllString(strings.TrimSpace(oneSign.Replace(s)), " ")
	if m := named.FindStringSubmatch(s); m != nil {
		if rest := strings.TrimSpace(m[1]); !strings.ContainsFunc(words.ReplaceAllString(rest, ""), unicode.IsLetter) {
			s = rest
		}
	}
	return s
}

// bareNumber takes off a number what changes nothing: +3, (3) and -(1/2) are 3,
// 3 and -1/2.
func bareNumber(s string) string {
	s = strings.TrimSpace(s)
	if rest := strings.TrimPrefix(s, "+"); rest != s {
		return bareNumber(rest)
	}
	if m := inBrackets.FindStringSubmatch(s); m != nil && (m[1] == "" || !strings.HasPrefix(strings.TrimSpace(m[2]), "-")) {
		return m[1] + bareNumber(m[2])
	}
	return s
}

var inBrackets = regexp.MustCompile(`^(-?)\s*\(([^()]*)\)$`)

// tight is an answer without the spaces that mean nothing: "2 1/3" keeps its
// own, or it would be 21/3.
func tight(s string) string {
	rs := []rune(strings.ToLower(plain(s)))
	var b strings.Builder
	for i, r := range rs {
		between := i > 0 && i+1 < len(rs) && unicode.IsDigit(rs[i-1]) && unicode.IsDigit(rs[i+1])
		if r == ' ' && !between {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Numbers ------------------------------------------------------------------------------

var (
	mixed        = regexp.MustCompile(`^(-?)(\d+) (\d+/\d+)$`)                                             // 2 1/3
	thousands    = regexp.MustCompile(`^-?[1-9]\d{0,2}(?:(?:,\d{3})+(?:\.\d+)?|(?: \d{3})+(?:[.,]\d+)?)$`) // 12,500  12 500  1 234,5
	commaDecimal = regexp.MustCompile(`^-?\d*,\d+$`)                                                       // 0,5
	groupMark    = regexp.MustCompile(`[ ,](\d{3})`)
)

// readings are the numbers an answer can be, thousands before decimals:
// 1,500 is 1500 or 1.5.
func readings(s string) []*big.Rat {
	if strings.Contains(plain(s), ", ") {
		return nil // a list
	}
	s = bareNumber(tight(s))
	var out []*big.Rat
	add := func(s string) {
		if r, ok := practice.ParseNumber(s); ok {
			out = append(out, r)
		}
	}
	if m := mixed.FindStringSubmatch(s); m != nil {
		whole, ok1 := practice.ParseNumber(m[2])
		part, ok2 := practice.ParseNumber(m[3])
		if !ok1 || !ok2 {
			return nil
		}
		n := whole.Add(whole, part)
		if m[1] == "-" {
			n.Neg(n)
		}
		return append(out, n)
	}
	if thousands.MatchString(s) {
		whole, rest := s, ""
		if i := strings.LastIndexAny(s, "."); i >= 0 {
			whole, rest = s[:i], s[i:]
		} else if i := strings.LastIndex(s, ","); i >= 0 && strings.Contains(s, " ") {
			whole, rest = s[:i], "."+s[i+1:]
		}
		add(groupMark.ReplaceAllString(whole, "$1") + rest)
	}
	if commaDecimal.MatchString(s) {
		add(strings.Replace(s, ",", ".", 1))
	}
	add(s)
	return out
}

// number is an accepted answer as a number: its first reading.
func number(s string) (*big.Rat, bool) {
	if r := readings(s); len(r) > 0 {
		return r[0], true
	}
	return nil, false
}

// sameNumber: one of the readings of given is want.
func sameNumber(want *big.Rat, given string) bool {
	return slices.ContainsFunc(readings(given), func(r *big.Rat) bool { return r.Cmp(want) == 0 })
}

// Units --------------------------------------------------------------------------------

// quantity is a number and what is counted: 5 cm, 25%, $12, 7 apples.
var quantity = regexp.MustCompile(`^([+-]?(?:\d[\d ,.]*|\.\d+)(?:/\d+)?)(\s*)(%|°[CcFf]?|[$€£]|\p{L}[\p{L}'/]*\.?(?:\^?[23²³])?(?: \p{L}[\p{L}']+)?)$`)

// units are the ones known by more than one name.
var units = map[string]string{}

func init() {
	for name, all := range map[string]string{
		"mm": "mm мм millimetre millimeter", "cm": "cm sm см centimetre centimeter santimetr", "dm": "dm дм", "m": "m м metre meter metr метр", "km": "km км kilometre kilometer kilometr",
		"mg": "mg мг", "g": "g г gram gramm грамм", "kg": "kg кг kilogram kilogramm", "ml": "ml мл", "l": "l л litre liter litr литр", "km/h": "km/h км/ч kmh", "m/s": "m/s м/с",
		"h": "h hr hour soat ч час", "min": "min minute daqiqa мин минута", "s": "s sec second soniya с сек", "day": "day kun день", "%": "% percent foiz процент", "$": "$ dollar usd", "€": "€ euro eur",
		"°": "° degree gradus deg градус", "so'm": "so'm som sum uzs сум",
	} {
		for _, n := range strings.Fields(all) {
			units[n] = name
		}
	}
}

// powerOf is a unit's square or cube at its end.
var powerOf = regexp.MustCompile(`(?:\^?([23])|([²³]))$`)

// unitOf is a unit's one name, and whether it is a known one: "metres" is m,
// "cm^2" is cm².
func unitOf(raw string) (name string, known bool) {
	u := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	power := ""
	if m := powerOf.FindStringSubmatch(u); m != nil {
		u, power = strings.TrimSuffix(u, m[0]), strings.NewReplacer("2", "²", "3", "³").Replace(m[1]+m[2])
	}
	for _, try := range []string{u, strings.TrimSuffix(u, "s"), strings.TrimSuffix(u, "es")} {
		if n, ok := units[try]; ok {
			return n + power, true
		}
	}
	return strings.TrimSuffix(u, "s") + power, false
}

// prompt is a question as its answers are marked by.
type prompt struct {
	words string // its text without the maths, small letters
	whole string // all of it, small letters
	maths string // its maths, as it is written
	order string // how its lists are compared (listOrder); "": as the words say
}

var mathsPart = regexp.MustCompile(`(?s)\\\(.*?\\\)|\\\[.*?\\\]`)

func askedBy(stem string) prompt {
	maths := commandTeX.ReplaceAllString(strings.Join(mathsPart.FindAllString(stem, -1), " "), " ")
	stem = strings.ToLower(oneSign.Replace(stem))
	return prompt{maths: maths, words: mathsPart.ReplaceAllString(stem, " "), whole: stem}
}

// split takes the unit off an answer: its number, its unit's name, "" for
// none. A single letter is a unit only where the question's words use it so:
// 5m is a length there, else five times m.
func (q prompt) split(s string) (core, unit string) {
	s = plain(s)
	if r, sign := strings.TrimPrefix(s, "-"), ""; r != "" && strings.ContainsRune("$€£", []rune(r)[0]) {
		if r != s {
			sign = "-"
		}
		symbol := string([]rune(r)[0])
		return sign + strings.TrimSpace(strings.TrimPrefix(r, symbol)), symbol
	}
	m := quantity.FindStringSubmatch(s)
	if m == nil || len(readings(m[1])) == 0 {
		return s, ""
	}
	name, known := unitOf(m[3])
	letters := len([]rune(strings.TrimRight(m[3], "^23²³.")))
	switch {
	case words.MatchString(m[3]) && !known:
		return s, "" // 2sqrt, 3pi
	case unicode.IsLetter([]rune(m[3])[0]) && letters == 1 && !q.uses(name):
		return s, ""
	case !known && (letters < 2 || (m[2] == "" && letters < 3)):
		return s, "" // 2ab is a product
	}
	return strings.TrimSpace(m[1]), name
}

// afterMaths is a unit after a root or pi: 2√3 cm, 36π cm².
var afterMaths = regexp.MustCompile(`^(.*[\d)i])\s+(%|°|\p{L}{2,}(?:/\p{L}+)?(?:\^?[23²³])?)$`)

// splitMaths takes a known unit off a number written with roots or pi.
func (q prompt) splitMaths(s string) (core, unit string) {
	m := afterMaths.FindStringSubmatch(s)
	if m == nil || words.MatchString(m[2]) || hasUnknown(m[1]) || !strings.ContainsFunc(m[1], func(r rune) bool { return r == '√' || unicode.IsLetter(r) }) {
		return s, ""
	}
	if name, known := unitOf(m[2]); known {
		return strings.TrimSpace(m[1]), name
	}
	return s, ""
}

var degrees = regexp.MustCompile(`°|\\circ|\\angle|∠|degree|angle|gradus|burchak|градус|угол|угл`)

var wordRun = regexp.MustCompile(`[\p{L}'/]+|[%$€£°]`)

// uses says whether the question's words name the unit. A letter alone is
// one after a number ("5 m long") or after "in" ("in m").
func (q prompt) uses(unit string) bool {
	unit = strings.TrimRight(unit, "²³")
	switch unit {
	case "°":
		return degrees.MatchString(q.whole)
	case "$":
		return strings.Contains(q.whole, "$") || strings.Contains(q.whole, "dollar")
	case "%":
		return strings.Contains(q.whole, "%") || slices.Contains(q.named(), "%")
	}
	return slices.Contains(q.named(), unit)
}

var loneUnit = regexp.MustCompile(`(?:\d\s?|\b(?:in|to|into) )(\p{L})(?:[²³]|\^[23])?(?:[^\p{L}]|$)`)

// named are the units and things the question's words name.
func (q prompt) named() []string {
	var out []string
	for _, w := range wordRun.FindAllString(q.words, -1) {
		if len([]rune(w)) > 1 || !unicode.IsLetter([]rune(w)[0]) {
			n, _ := unitOf(w)
			out = append(out, n)
		}
	}
	for _, m := range loneUnit.FindAllStringSubmatch(q.words, -1) {
		if n, known := unitOf(m[1]); known {
			out = append(out, n)
		}
	}
	return out
}

// takes says whether an answer with this unit is what the question asks for,
// when the accepted answer has none. Where it names several ("Change 50 mm to
// cm"), the one it asks for.
func (q prompt) takes(unit string) bool {
	if !q.uses(unit) {
		return false
	}
	base := strings.TrimRight(unit, "²³")
	others := map[string]bool{}
	for _, n := range (prompt{words: notUnits.ReplaceAllString(q.words, " ")}).named() {
		if _, known := units[n]; known {
			others[n] = true
		}
	}
	delete(others, base)
	if len(others) == 0 {
		return true
	}
	for _, m := range wantsUnit.FindAllStringSubmatch(q.words, -1) {
		if n, _ := unitOf(m[1]); n == base {
			return true
		}
	}
	return false
}

// notUnits are words that are a unit's name too, but mostly something else.
var notUnits = regexp.MustCompile(`\b(?:sums?|second|degrees?|angles?)\b`)

var wantsUnit = regexp.MustCompile(`(?:\b(?:in|to|into|how many|what|necha|nechta)|(?:^|\s)(?:в|сколько)) (?:square |cubic |kvadrat )?([\p{L}/%$°']+)`)

// Kinds ---------------------------------------------------------------------------------

var (
	pair = regexp.MustCompile(`^\(([^()]+)[;,]([^()]+)\)$`)
	// commaList is 2, 3 or 1,2,3: commas that can't be a decimal's or thousands'.
	commaList = regexp.MustCompile(`, |,.*,|,[a-zA-Z][0-9₁₂₃]?\s*=`)
)

func isList(s string) bool {
	if strings.Contains(s, ";") || strings.Contains(s, "±") {
		return true
	}
	return commaList.MatchString(s) && len(readings(s)) == 0 && !strings.ContainsAny(s, "()")
}

// kindOne is the kind of one accepted answer.
func (q prompt) kindOne(s string) string {
	s = plain(s)
	if pair.MatchString(s) {
		return kindText // a point
	}
	if isList(s) {
		for _, part := range items(s, 0) {
			if k := q.kindOne(part); k != practice.AnswerNumber && k != kindExpression {
				return kindText
			}
		}
		return kindList
	}
	if core, _ := q.split(s); len(readings(core)) > 0 {
		return practice.AnswerNumber
	}
	if core, unit := q.splitMaths(s); unit != "" {
		s = core
	}
	if q.product(s) {
		return kindExpression
	}
	bare := words.ReplaceAllString(s, "")
	maths := strings.ContainsAny(bare, "0123456789+-*/^()²³√π|") || len([]rune(strings.TrimSpace(bare))) <= 1
	if longRun.MatchString(bare) || !maths || strings.ContainsAny(bare, "<>,%°:'\"$") {
		return kindText
	}
	if strings.Count(s, "=") == 1 {
		return kindEquation
	}
	if strings.Contains(s, "=") {
		return kindText
	}
	return kindExpression
}

// kindOf is the kind of a question's accepted answers: the most general of
// them ("" for none).
func (q prompt) kindOf(accepted []string) string {
	rank := []string{practice.AnswerNumber, kindExpression, kindEquation, kindList, kindText}
	best := ""
	for _, a := range accepted {
		if k := q.kindOne(a); best == "" || slices.Index(rank, k) > slices.Index(rank, best) {
			best = k
		}
	}
	return best
}

var sideBySide = regexp.MustCompile(`^[a-z]{2,4}$`)

// product: letters side by side are a product where each of them stands for a
// number in the question's maths: xy for a rectangle with sides x and y.
// Capitals are names: the angle ABC, the vector AB, who came first.
func (q prompt) product(s string) bool {
	if !sideBySide.MatchString(s) {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune(q.maths, r) {
			return false
		}
	}
	return true
}

var commandTeX = regexp.MustCompile(`\\[A-Za-z]+|\\[()\[\]]`)

func kindOf(accepted []string) string { return prompt{}.kindOf(accepted) }

// What the question asks to do ------------------------------------------------------------

// tasks are the words that ask for an answer in a form (the marker's names
// for the forms: the curriculum's docs/marking.md), in English, Russian and
// Uzbek, and what is told of an answer that isn't in it.
var tasks = []struct {
	form, told string
	words      *regexp.Regexp
}{
	{"expand", "Open all the brackets.", regexp.MustCompile(`open (?:all )?(?:the )?(?:brackets|parenthes)|expand|multiply out|remove (?:the )?(?:brackets|parenthes)|раскр\p{L}* скоб|qavs\p{L}* (?:och|yech)`)},
	{"factor", "Write it as a product.", regexp.MustCompile(`factori[sz]e|(?:^|[.:;\n])\s*factor\b|разлож\p{L}* .*множител|ko'paytuvchi`)},
	{"reduce", "Reduce the fraction.", regexp.MustCompile(`reduce the fraction|сократи\p{L}* дроб|kasr\p{L}* qisqartir`)},
	{"simplify", "Simplify it.", regexp.MustCompile(`simplif|упрост|soddalashtir|ixcham`)},
	{"value", "Work it out to the end.", regexp.MustCompile(`calculat|evaluat|work out|compute|find the value|вычисл|найдите значение|hisobla|qiymatini top`)},
}

func (q prompt) task() (form, told string) {
	for _, t := range tasks {
		if t.words.MatchString(q.words) {
			return t.form, t.told
		}
	}
	return "", ""
}

var (
	fraction = regexp.MustCompile(`\\[dt]?frac\s*\{([^{}]*)\}\s*\{([^{}]*)\}`)
	rootTeX  = regexp.MustCompile(`\\sqrt\s*\{([^{}]*)\}`)
	powerTeX = regexp.MustCompile(`\^\{([^{}]*)\}`)
	aroundOp = regexp.MustCompile(`\s*([*+/^=-])\s*`)
	inBreaks = regexp.MustCompile(`\(\s+|\s+\)|\)\s+\(`)
	timesOf  = regexp.MustCompile(`(\d|\))\*([a-z(])`)
	simple   = regexp.MustCompile(`^[a-z0-9.]+$`)
)

// asLine writes maths on one line, whether it was LaTeX or typed.
func asLine(s string) string {
	s = strings.ToLower(oneSign.Replace(s))
	s = strings.NewReplacer(`\(`, " ", `\)`, " ", `\[`, " ", `\]`, " ", `\left`, "", `\right`, "", `\cdot`, "*", `\times`, "*", `\div`, "/", `\,`, "", `\;`, "", `\!`, "",
		"÷", "/", "²", "^2", "³", "^3").Replace(s)
	part := func(x string) string {
		if x = strings.TrimSpace(x); simple.MatchString(x) {
			return x
		}
		return "(" + x + ")"
	}
	for range 5 {
		s = powerTeX.ReplaceAllStringFunc(s, func(m string) string { return "^" + part(powerTeX.FindStringSubmatch(m)[1]) })
		s = rootTeX.ReplaceAllString(s, "sqrt($1)")
		s = fraction.ReplaceAllStringFunc(s, func(m string) string {
			f := fraction.FindStringSubmatch(m)
			return part(f[1]) + "/" + part(f[2])
		})
	}
	s = rootAll.ReplaceAllString(rootOf.ReplaceAllString(s, "sqrt($1)"), "sqrt(")
	s = aroundOp.ReplaceAllString(s, "$1")
	s = inBreaks.ReplaceAllStringFunc(s, func(m string) string { return strings.ReplaceAll(m, " ", "") })
	s = timesOf.ReplaceAllString(s, "$1$2")
	return blanks.ReplaceAllString(strings.TrimSpace(s), " ")
}

// noBrackets drops the brackets around a product or a power, to compare how
// two expressions are written: (x^3)/x is x^3/x.
func noBrackets(s string) string {
	for from := 0; ; {
		open := strings.IndexByte(s[from:], '(')
		if open < 0 {
			return s
		}
		open += from
		depth, end, sum := 0, -1, false
		for i := open; i < len(s) && end < 0; i++ {
			switch s[i] {
			case '(':
				depth++
			case ')':
				if depth--; depth == 0 {
					end = i
				}
			case '+', '-':
				sum = sum || (depth == 1 && i > open+1)
			}
		}
		if end < 0 {
			return s
		}
		if sum || (open > 0 && s[open-1] >= 'a' && s[open-1] <= 'z') { // sqrt(3)
			from = open + 1
			continue
		}
		s = s[:open] + s[open+1:end] + s[end+1:]
	}
}

// typedBack: the answer is the question's own expression, still to be worked
// out.
func (q prompt) typedBack(given string) bool {
	g, all := noBrackets(asLine(given)), noBrackets(asLine(q.whole))
	if form, _ := q.task(); form == "" {
		// Nothing says what to do: only the whole of the question's maths, and
		// no number, which may just be written another way.
		if len(readings(given)) > 0 || !strings.ContainsAny(g[min(1, len(g)):], "+-*/^(") {
			return false
		}
		return slices.ContainsFunc(mathsPart.FindAllString(q.whole, -1), func(part string) bool {
			return strings.Trim(noBrackets(asLine(part)), " =?.") == g
		})
	}
	if len(g) < 3 || !strings.ContainsAny(g[1:], "+-*/^(") {
		return false
	}
	begins := " :,;=\n"
	if len(readings(given)) > 0 {
		begins = " :,;\n" // "at x = 1/2" doesn't ask to work out 1/2
	}
	for from := 0; ; {
		i := strings.Index(all[from:], g)
		if i < 0 {
			return false
		}
		i += from
		before, after := " ", " "
		if i > 0 {
			before = all[i-1 : i]
		}
		if i+len(g) < len(all) {
			after = all[i+len(g) : i+len(g)+1]
		}
		if strings.Contains(begins, before) && strings.Contains(" .,;:?!=\n", after) {
			return true
		}
		from = i + 1
	}
}

// Marking ---------------------------------------------------------------------------------

// rightValue begins what a student is told whose answer is equal to the right
// one, but not finished.
const rightValue = "Your answer has the right value, but it isn't finished. "

func notFinished(told string) practice.Mark { return practice.Mark{Note: rightValue + told} }

// Grade marks an answer to a teacher's own question.
func (s *Service) Grade(ctx context.Context, q practice.PackageQuestion, answer string) (practice.Mark, error) {
	if strings.TrimSpace(answer) == "" {
		return practice.Mark{}, nil
	}
	if q.Type == "mcq" {
		return practice.Mark{Right: q.Correct(answer)}, nil
	}
	stem := q.Stem
	if q.Passage != nil {
		stem = *q.Passage + "\n" + stem
	}
	p := askedBy(stem)
	p.order = q.ListOrder
	return s.grade(ctx, p, q.Accepted, answer)
}

func (s *Service) grade(ctx context.Context, q prompt, accepted []string, answer string) (practice.Mark, error) {
	var best practice.Mark
	var down error
	// x = 3; y = 2 is compared with the accepted answer that has the names, not
	// with 2; 3 beside it.
	if namesOf(items(blanks.ReplaceAllString(oneSign.Replace(answer), " "), 0)) != nil {
		if named := slices.DeleteFunc(slices.Clone(accepted), func(a string) bool { return namesOf(items(plain(a), 0)) == nil }); len(named) > 0 {
			accepted = named
		}
	}
	for _, want := range accepted {
		m, err := s.same(ctx, q, want, answer)
		switch {
		case m.Right:
			return m, nil
		case err != nil:
			down = err
		case best.Note == "":
			best = m
		}
	}
	return best, down
}

// equal says whether two answers are the same, whichever was the right one:
// the PDF's own and a solution's.
func (s *Service) equal(ctx context.Context, a, b string) bool {
	for _, x := range [][2]string{{a, b}, {b, a}} {
		if m, err := s.same(ctx, prompt{}, x[0], x[1]); err == nil && m.Right {
			return true
		}
	}
	return false
}

// same compares an accepted answer with a typed one.
func (s *Service) same(ctx context.Context, q prompt, want, given string) (practice.Mark, error) {
	ok := practice.Mark{Right: true}
	w, g := plain(want), plain(given)
	kind := q.kindOne(w)
	if q.product(w) {
		g = strings.ToLower(g) // a phone begins with a capital
	}
	if tight(w) == tight(g) && (kind != kindText || !hasWord(w)) {
		return ok, nil
	}
	if (kind == kindExpression || kind == kindEquation) && asLine(w) == asLine(g) {
		return ok, nil // 2*x is 2x
	}
	if kind != kindText && q.typedBack(g) {
		_, told := q.task()
		if told == "" {
			told = "Work it out to the end."
		}
		return notFinished(told), nil
	}
	switch kind {
	case practice.AnswerNumber:
		return s.sameQuantity(ctx, q, w, g)
	case kindList:
		return s.sameList(ctx, q, w, g)
	case kindEquation:
		m, err := s.mark(ctx, "free", "same_equation", "eq", w, g)
		return practice.Mark{Right: m.Result == marker.Right || m.Result == marker.Form}, err
	case kindText:
		if p := pair.FindStringSubmatch(w); p != nil {
			return s.samePair(ctx, q, p, g)
		}
		if a, b := relation(w), relation(g); a != nil && b != nil {
			return practice.Mark{Right: slices.EqualFunc(a, b, sameSide)}, nil
		}
		return practice.Mark{Right: q.bareText(w) == q.bareText(g)}, nil
	}
	if core, unit := q.splitMaths(w); unit != "" {
		w = core
		if typed, typedUnit := q.splitMaths(g); typedUnit != "" {
			if typedUnit != unit {
				return practice.Mark{}, nil
			}
			g = typed
		}
		if asLine(w) == asLine(g) {
			return ok, nil
		}
	}
	if q.onlyPrimes() && !primes(g) && primes(w) {
		m, err := s.mark(ctx, "free", "equal", "expr", w, g)
		if err != nil || (m.Result != marker.Right && m.Result != marker.Form) {
			return practice.Mark{}, err
		}
		return notFinished("Write it as a product of prime numbers."), nil
	}
	if strings.Contains(w, "10^") && !strings.Contains(g, "10") && standardForm.MatchString(q.words) && len(readings(g)) > 0 {
		m, err := s.mark(ctx, "free", "equal", "expr", w, g)
		if err != nil || (m.Result != marker.Right && m.Result != marker.Form) {
			return practice.Mark{}, err
		}
		return notFinished("Write it in standard form, as 3.2*10^4."), nil
	}
	if k := q.kindOne(g); k == kindText || k == kindList || hasUnknown(w) != hasUnknown(g) || (oneLetter.MatchString(w) && oneLetter.MatchString(g)) {
		return practice.Mark{}, nil // no maths to compare
	}
	return s.sameExpression(ctx, q, w, g)
}

var oneLetter = regexp.MustCompile(`^[A-Za-z]$`)

// hasUnknown: a letter that stands for a number.
func hasUnknown(s string) bool {
	return strings.ContainsFunc(words.ReplaceAllString(s, ""), unicode.IsLetter)
}

// sameQuantity compares numbers, with their units. The unit may be left out;
// another one is another answer.
func (s *Service) sameQuantity(ctx context.Context, q prompt, want, given string) (practice.Mark, error) {
	core, unit := q.split(want)
	typed, typedUnit := q.split(given)
	n, _ := number(core)
	if typedUnit != "" && typedUnit != unit && (unit != "" || !q.takes(typedUnit)) {
		return practice.Mark{}, nil
	}
	if len(readings(typed)) > 0 {
		if !sameNumber(n, typed) {
			return practice.Mark{}, nil
		}
		if told := q.otherForm(core, typed); told != "" {
			return notFinished(told), nil
		}
		return practice.Mark{Right: true}, nil
	}
	// A calculation in place of its result: 4+1 for 5, √16 for 4.
	if hasUnknown(typed) || !strings.ContainsAny(typed, "+-*/^²³√(") || q.kindOne(typed) != kindExpression {
		return practice.Mark{}, nil
	}
	m, err := s.mark(ctx, "free", "equal", "expr", n.RatString(), typed)
	if err == nil && (m.Result == marker.Right || m.Result == marker.Form) {
		return notFinished("Work it out to one number."), nil
	}
	return practice.Mark{}, err
}

var (
	asDecimal    = regexp.MustCompile(`as (?:a|an exact) decimal|десятичн\p{L}* дроб|o'nli kasr`)
	asFraction   = regexp.MustCompile(`as (?:a|an improper|a common|a simple) (?:fraction|mixed number)|обыкновенн\p{L}* дроб|oddiy kasr`)
	standardForm = regexp.MustCompile(`standard form|scientific notation|стандартн\p{L}* вид|standart shakl`)
	ofPrimes     = regexp.MustCompile(`prime factor|product of (?:its )?prime|просты\p{L}* множител|tub ko'paytuvchi`)
)

// otherForm is what a student is told whose number is right, but written as a
// fraction where a decimal is asked for, or the other way round. Only where the
// right answer is written as asked itself, and the question asks for one form.
func (q prompt) otherForm(want, given string) string {
	decimal, fraction := asDecimal.MatchString(q.words), asFraction.MatchString(q.words)
	if decimal == fraction || strings.Contains(q.words, "fraction or") || strings.Contains(q.words, "decimal or") {
		return ""
	}
	switch {
	case decimal && !strings.Contains(want, "/") && strings.Contains(given, "/"):
		return "Write it as a decimal."
	case fraction && strings.Contains(want, "/") && !strings.Contains(given, "/") && strings.ContainsAny(given, ".,"):
		return "Write it as a fraction."
	}
	return ""
}

func (q prompt) onlyPrimes() bool { return ofPrimes.MatchString(q.words) }

var factorOf = regexp.MustCompile(`^(\d+)(?:\^\d+)?$`)

// primes: a product of prime numbers and their powers.
func primes(s string) bool {
	for _, f := range strings.Split(strings.ReplaceAll(tight(s), " ", "*"), "*") {
		m := factorOf.FindStringSubmatch(f)
		if m == nil || len(m[1]) > 9 {
			return false
		}
		n, _ := new(big.Int).SetString(m[1], 10)
		if !n.ProbablyPrime(0) {
			return false
		}
	}
	return true
}

var relationSign = regexp.MustCompile(`<=|>=|<|>`)

// relation is an inequality read from its smaller side: 5 < x and x > 5 are
// the same. Nil: not one.
func relation(s string) []string {
	signs := relationSign.FindAllString(s, -1)
	sides := relationSign.Split(s, -1)
	if len(signs) == 0 || len(signs) > 2 || strings.ContainsAny(s, ";!") || hasWord(s) {
		return nil
	}
	if len(signs) == 2 && signs[0][0] != signs[1][0] {
		return nil
	}
	if signs[0][0] == '>' {
		slices.Reverse(signs)
		slices.Reverse(sides)
	}
	out := []string{}
	for i, x := range sides {
		out = append(out, tight(x))
		if i < len(signs) {
			out = append(out, strings.Replace(signs[i], ">", "<", 1))
		}
	}
	return out
}

func sameSide(a, b string) bool {
	if a == b {
		return true
	}
	n, ok := number(a)
	return ok && sameNumber(n, b)
}

// items cuts a list, in one of the ways it can be read (way 0 to 2).
func items(s string, way int) []string {
	for _, or := range []string{" or ", " and ", " или ", " и ", " yoki ", " va "} {
		s = strings.ReplaceAll(s, or, ";")
	}
	if !strings.Contains(s, ";") {
		switch {
		case way == 0 && strings.Contains(s, ", "):
			s = strings.ReplaceAll(s, ", ", ";") // 0,5, 1,5
		case way <= 1:
			s = strings.ReplaceAll(s, ",", ";") // 2,3
		}
	}
	var out []string
	for _, p := range strings.Split(s, ";") {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
		case strings.Contains(p, "±"): // ±2 is 2 and -2, 1±√2 both of them
			p = plain(p)
			out = append(out, strings.TrimPrefix(strings.Replace(p, "±", "+", 1), "+"), strings.Replace(p, "±", "-", 1))
		default:
			out = append(out, p)
		}
	}
	return out
}

// How a list is compared.
const (
	orderAny   = "any"     // the solutions of an equation
	orderGiven = "ordered" // the order is the answer: sorted, matched, the next terms
	orderNamed = "named"   // x = 2; y = 3: each by its name
)

var ordering = regexp.MustCompile(`\barrange|\border\b|\bascending|\bdescending|\bsort\b|\brank\b|\bmatch|\bsequence|next \p{L}+ (?:terms|numbers)|располож|упорядоч|возрастани|убывани|порядк|соотнес|сопостав|последовательност|tartib|o'sish|kamayish|ketma-ket|moslashtir|moslang`)

// listOrder is how a list answer is compared: as it was decided, else by its
// own form and the question's words. "" for no list.
func (q prompt) listOrder(want string) string {
	if q.kindOne(want) != kindList {
		return ""
	}
	return q.orderOf(plain(want))
}

func (q prompt) orderOf(want string) string {
	switch {
	case namesOf(items(want, 0)) != nil:
		return orderNamed // names decide, whatever is stored
	case q.order != "" && q.order != orderNamed:
		return q.order
	case ordering.MatchString(strings.NewReplacer("in order to", "", "order of operations", "").Replace(q.words)) && !strings.Contains(want, "±"):
		return orderGiven
	}
	return orderAny
}

var nameAndValue = regexp.MustCompile(`^([A-Za-z][0-9₁₂₃]?)\s*=\s*([^=]+)$`)

// namesOf are the names of values that each have one of their own, in their
// order; nil otherwise (x = 2; x = -3 are two values of one name).
func namesOf(items []string) []string {
	var out []string
	for _, x := range items {
		m := nameAndValue.FindStringSubmatch(strings.TrimSpace(x))
		if m == nil || slices.Contains(out, m[1]) {
			return nil
		}
		out = append(out, m[1])
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// byName puts typed values in the order of the names asked for. Without names
// they are taken as they are written; other names are another answer.
func byName(names, given []string) []string {
	if g := pair.FindStringSubmatch(strings.Join(given, ";")); g != nil {
		given = []string{strings.TrimSpace(g[1]), strings.TrimSpace(g[2])} // x = 2; y = 3 as the point (2; 3)
	}
	has := namesOf(given)
	if has == nil {
		if slices.ContainsFunc(given, func(x string) bool { return nameAndValue.MatchString(x) }) {
			return nil
		}
		return given
	}
	out := make([]string, 0, len(given))
	for _, n := range names {
		i := slices.Index(has, n)
		if i < 0 {
			return nil
		}
		out = append(out, given[i])
	}
	if len(out) != len(given) {
		return nil
	}
	return out
}

// sameList: the same values, compared as listOrder says.
func (s *Service) sameList(ctx context.Context, q prompt, want, given string) (practice.Mark, error) {
	w := items(want, 0)
	order := q.orderOf(want)
	var best practice.Mark
	var down error
	for way := range 2 {
		g := items(given, way)
		if order == orderNamed {
			g = byName(namesOf(w), g)
		}
		m, err := s.sameItems(ctx, q, w, g, order != orderAny)
		if m.Right {
			return m, nil
		}
		if err != nil {
			down = err
		}
		if best.Note == "" {
			best = m
		}
	}
	return best, down
}

func (s *Service) samePair(ctx context.Context, q prompt, want []string, given string) (practice.Mark, error) {
	g := pair.FindStringSubmatch(given)
	if g == nil {
		return practice.Mark{}, nil
	}
	return s.sameItems(ctx, q, want[1:], g[1:], true)
}

func (s *Service) sameItems(ctx context.Context, q prompt, want, given []string, inOrder bool) (practice.Mark, error) {
	if len(want) != len(given) || len(want) > 10 {
		return practice.Mark{}, nil
	}
	left := slices.Clone(given)
	note := ""
	for _, x := range want {
		found := -1
		for i, y := range left {
			m, err := s.same(ctx, q, x, y)
			if err != nil {
				return practice.Mark{}, err
			}
			if m.Right || m.Note != "" {
				found = i
				if m.Note != "" {
					note = m.Note
				}
				break
			}
			if inOrder {
				break
			}
		}
		if found < 0 {
			return practice.Mark{}, nil
		}
		left = slices.Delete(left, found, found+1)
	}
	return practice.Mark{Right: note == "", Note: note}, nil
}

// hasWord: letters that make a word, not an unknown or two.
func hasWord(s string) bool { return longRun.MatchString(s) }

var aroundMark = regexp.MustCompile(`\s*([;,:<>=()])\s*`)

// aboutArticles: the article is part of the answer where the question asks for
// one, or a sentence has a blank for the words.
var aboutArticles = regexp.MustCompile(`\barticles?\b|\ba, an\b|\ba/an\b|артикл|artikl|_{3,}`)

// bareText is words as they are compared: small letters, no full stop or
// quotes around them, no article in front.
func (q prompt) bareText(s string) string {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), `.,!?"'“”`))
	s = aroundMark.ReplaceAllString(s, "$1")
	if aboutArticles.MatchString(q.whole) {
		return s
	}
	for _, a := range []string{"the ", "a ", "an "} {
		s = strings.TrimPrefix(s, a)
	}
	return s
}

// sameExpression asks the marker, in the form the question asks for. Where
// the accepted answer itself isn't in that form, any equal one is right.
func (s *Service) sameExpression(ctx context.Context, q prompt, want, given string) (practice.Mark, error) {
	form, told := q.task()
	if form != "" {
		m, err := s.mark(ctx, form, "equal", "expr", want, want)
		if err != nil {
			return practice.Mark{}, err
		}
		if m.Result != marker.Right {
			form = ""
		}
	}
	if form == "" {
		m, err := s.mark(ctx, "free", "equal", "expr", want, given)
		return practice.Mark{Right: m.Result == marker.Right || m.Result == marker.Form}, err
	}
	m, err := s.mark(ctx, form, "equal", "expr", want, given)
	if err != nil {
		return practice.Mark{}, err
	}
	if form == "simplify" && m.Result != marker.Wrong && strings.Contains(given, "/") && hasUnknown(given) {
		// Its rule goes by length, and lets x^3/x pass for x^2.
		r, err := s.mark(ctx, "reduce", "equal", "expr", want, given)
		if err != nil {
			return practice.Mark{}, err
		}
		if r.Result == marker.Form && len(r.Parts) > 0 && r.Parts[0].Message == "Reduce the fraction." {
			return notFinished("Reduce the fraction."), nil
		}
	}
	switch m.Result {
	case marker.Right:
		return practice.Mark{Right: true}, nil
	case marker.Form:
		if len(m.Parts) > 0 && m.Parts[0].Message != "" {
			told = m.Parts[0].Message
		}
		if form == "simplify" && !slices.Contains(notSimple, told) && (told != "Open the brackets." || oneProduct(given)) {
			return practice.Mark{Right: true}, nil // another simple form: 4(x+2) for 4x+8
		}
		return notFinished(told), nil
	}
	return practice.Mark{}, nil
}

// oneProduct: 4(x+2) is as simple as 4x+8; 3+2(x+1) isn't finished.
func oneProduct(s string) bool {
	depth := 0
	for i, r := range tight(s) {
		switch {
		case r == '(':
			depth++
		case r == ')':
			depth--
		case depth == 0 && i > 0 && (r == '+' || r == '-' || r == '/'):
			return false
		}
	}
	return true
}

// notSimple are the marker's reasons that something is still to be done. Its
// others are matters of taste, which a teacher's sheet doesn't settle.
var notSimple = []string{"Calculate the numbers to the end.", "Collect like terms.", "Use the rules of powers: write each base once.", "Use the rules of powers to remove the brackets.",
	"Reduce the fraction.", "Simplify the root.", "Simplify it more.", "Write it as one fraction.", "This is the exercise. Write the answer in the asked form."}

var (
	bars    = regexp.MustCompile(`\|([^|]+)\|`)
	rootOf  = regexp.MustCompile(`√\s*(\d+(?:\.\d+)?|[A-Za-z])`)
	rootAll = regexp.MustCompile(`√\s*\(`)
)

// asCheck writes an accepted answer as the marker's checks are written: a
// teacher may have typed √3, x² or |x|.
func asCheck(s string) string {
	s = bars.ReplaceAllString(s, "Abs($1)")
	s = rootAll.ReplaceAllString(rootOf.ReplaceAllString(s, "sqrt($1)"), "sqrt(")
	return products(strings.NewReplacer("²", "^2", "³", "^3", "π", " pi ", "÷", "/").Replace(s))
}

var factorRun = regexp.MustCompile(`(?i)sqrt|cbrt|root|abs|pi|oo|[a-z]_?\d*|\d+(?:\.\d+)?|.`)

// products writes the signs of products that are left out: 2 pi r is 2*pi*r.
func products(s string) string {
	var b strings.Builder
	value, function := false, false // what stood before
	for _, t := range factorRun.FindAllString(s, -1) {
		if t == " " {
			continue
		}
		starts := t == "(" || t[0] >= '0' && t[0] <= '9' || t[0] >= 'a' && t[0] <= 'z' || t[0] >= 'A' && t[0] <= 'Z'
		if starts && value && !function {
			b.WriteString("*")
		}
		b.WriteString(t)
		l := strings.ToLower(t)
		function = l == "sqrt" || l == "cbrt" || l == "root" || l == "abs"
		value = t == ")" || (starts && t != "(")
	}
	return b.String()
}

// mark asks the marker whether given is the same maths as want, and in the
// form. Without a marker only what was compared before counts; one that
// doesn't answer is practice.ErrMarkerUnavailable.
func (s *Service) mark(ctx context.Context, form, task, field, want, given string) (marker.Mark, error) {
	no := marker.Mark{Result: marker.Wrong}
	if !s.marker.On() || len([]rune(given)) > maxTyped {
		return no, nil
	}
	want = asCheck(want)
	expr := want
	if task == "equal" {
		expr = "0+(" + want + ")" // the exercise, which an answer in its form may not be
	}
	sym, _ := json.Marshal(map[string]string{"task": task, field: expr, "answer": want})
	m, err := s.marker.Mark(ctx, marker.Request{Item: "homework", Form: form, Sym: sym, Parts: []string{given}})
	if errors.Is(err, marker.ErrRejected) {
		return no, nil // the accepted answer is no maths it knows: only the comparisons before count
	}
	if errors.Is(err, marker.ErrUnavailable) {
		return no, practice.ErrMarkerUnavailable
	}
	if err != nil {
		return no, err
	}
	return m, nil
}
