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
var oneSign = strings.NewReplacer("−", "-", "–", "-", "≤", "<=", "≥", ">=", "≠", "!=", "·", "*", "×", "*", "²", "^2", "³", "^3", "π", "pi",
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
	s = tight(s)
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
var quantity = regexp.MustCompile(`^(-?(?:\d[\d ,.]*|\.\d+)(?:/\d+)?)(\s*)(%|°[CcFf]?|[$€£]|\p{L}[\p{L}'/]*\.?(?:\^?[23²³])?(?: \p{L}[\p{L}']+)?)$`)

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
}

var mathsPart = regexp.MustCompile(`(?s)\\\(.*?\\\)|\\\[.*?\\\]`)

func askedBy(stem string) prompt {
	stem = strings.ToLower(oneSign.Replace(stem))
	return prompt{words: mathsPart.ReplaceAllString(stem, " "), whole: stem}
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
	commaList = regexp.MustCompile(`, |,.*,`)
)

func isList(s string) bool {
	if strings.Contains(s, ";") {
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

// typedBack: the answer is the question's own expression, still to be worked
// out.
func (q prompt) typedBack(given string) bool {
	if form, _ := q.task(); form == "" {
		return false
	}
	g, all := asLine(given), asLine(q.whole)
	if len(g) < 3 || !strings.ContainsAny(g[1:], "+-*/^(") {
		return false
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
		if strings.Contains(" :,;=\n", before) && strings.Contains(" .,;:?!=\n", after) {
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
	return s.grade(ctx, askedBy(stem), q.Accepted, answer)
}

func (s *Service) grade(ctx context.Context, q prompt, accepted []string, answer string) (practice.Mark, error) {
	var best practice.Mark
	var down error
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
	if tight(w) == tight(g) {
		return ok, nil
	}
	kind := q.kindOne(w)
	if (kind == kindExpression || kind == kindEquation) && asLine(w) == asLine(g) {
		return ok, nil // 2*x is 2x
	}
	if kind != kindText && q.typedBack(g) {
		_, told := q.task()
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
		return practice.Mark{Right: bareText(w) == bareText(g)}, nil
	}
	if k := q.kindOne(g); k == kindText || k == kindList || (hasUnknown(w) && !hasUnknown(g)) {
		return practice.Mark{}, nil // no maths to compare
	}
	return s.sameExpression(ctx, q, w, g)
}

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
		return practice.Mark{Right: sameNumber(n, typed)}, nil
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
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// sameList: the same values, in any order.
func (s *Service) sameList(ctx context.Context, q prompt, want, given string) (practice.Mark, error) {
	w := items(want, 0)
	var best practice.Mark
	var down error
	for way := range 2 {
		m, err := s.sameItems(ctx, q, w, items(given, way), false)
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

// bareText is words as they are compared: small letters, no full stop or
// quotes around them, no article in front.
func bareText(s string) string {
	s = strings.ToLower(strings.Trim(strings.TrimSpace(s), `.,!?"'“”`))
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
	switch m.Result {
	case marker.Right:
		return practice.Mark{Right: true}, nil
	case marker.Form:
		if len(m.Parts) > 0 && m.Parts[0].Message != "" {
			told = m.Parts[0].Message
		}
		return notFinished(told), nil
	}
	return practice.Mark{}, nil
}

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
	return strings.NewReplacer("²", "^2", "³", "^3", "π", "pi", "÷", "/").Replace(s)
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
