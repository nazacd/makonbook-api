package ownhomework

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"unicode"

	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// Typed answers. A question's accepted answers say what kind of answer it
// asks for (kindOf), which is the field the app shows and how it is marked:
// numbers, words and lists of numbers here; expressions and equations by the
// marker the courses use (spec 41.7), which compares them as maths.

const (
	kindExpression = "expression" // x^2 - 9, 2sqrt(3)
	kindList       = "list"       // 2; -3
	kindEquation   = "equation"   // y = 2x + 3
	kindText       = "text"       // a word or a few
)

const maxTyped = 100 // characters of an answer

var (
	// named is a value given its letter: "x = 5" is 5.
	named = regexp.MustCompile(`^[A-Za-z]\s*=\s*([^=]+)$`)
	// words are the letters of a maths answer that aren't unknowns.
	words   = regexp.MustCompile(`(?i)sqrt|cbrt|root|abs|pi|oo`)
	longRun = regexp.MustCompile(`[A-Za-z]{3,}`)
	blanks  = regexp.MustCompile(`\s+`)
	// commaDecimal is a decimal written with a comma.
	commaDecimal = regexp.MustCompile(`^-?\d+,\d+$`)
)

// plain is an answer as it is compared: no spaces around, one kind of minus,
// "x = 5" as 5, 0,5 as 0.5.
func plain(s string) string {
	s = blanks.ReplaceAllString(strings.TrimSpace(s), " ")
	s = strings.NewReplacer("−", "-", "–", "-", "≤", "<=", "≥", ">=", "≠", "!=", "·", "*", "×", "*", "’", "'").Replace(s)
	if m := named.FindStringSubmatch(s); m != nil {
		if rest := strings.TrimSpace(m[1]); !strings.ContainsFunc(words.ReplaceAllString(rest, ""), unicode.IsLetter) {
			s = rest
		}
	}
	if commaDecimal.MatchString(s) {
		s = strings.Replace(s, ",", ".", 1)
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

var (
	mixed     = regexp.MustCompile(`^(-?)(\d+) (\d+/\d+)$`)        // 2 1/3
	thousands = regexp.MustCompile(`^-?\d{1,3}( \d{3})+(\.\d+)?$`) // 12 500
)

func number(s string) (*big.Rat, bool) {
	s = tight(s)
	if m := mixed.FindStringSubmatch(s); m != nil {
		whole, ok1 := practice.ParseNumber(m[2])
		part, ok2 := practice.ParseNumber(m[3])
		if !ok1 || !ok2 {
			return nil, false
		}
		n := whole.Add(whole, part)
		if m[1] == "-" {
			n.Neg(n)
		}
		return n, true
	}
	if thousands.MatchString(s) {
		s = strings.ReplaceAll(s, " ", "")
	}
	return practice.ParseNumber(s)
}

// kindOne is the kind of one accepted answer.
func kindOne(s string) string {
	s = plain(s)
	if strings.Contains(s, ";") {
		for _, part := range strings.Split(s, ";") {
			if k := kindOne(part); k != practice.AnswerNumber && k != kindExpression {
				return kindText
			}
		}
		return kindList
	}
	if _, ok := number(s); ok {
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
func kindOf(accepted []string) string {
	rank := []string{practice.AnswerNumber, kindExpression, kindEquation, kindList, kindText}
	best := -1
	for _, a := range accepted {
		k := kindOne(a)
		for i, r := range rank {
			if r == k {
				best = max(best, i)
			}
		}
	}
	if best < 0 {
		return ""
	}
	return rank[best]
}

// Grade says whether an answer to a teacher's own question is right.
func (s *Service) Grade(ctx context.Context, q practice.PackageQuestion, answer string) (bool, error) {
	if strings.TrimSpace(answer) == "" {
		return false, nil
	}
	if q.Type == "mcq" {
		return q.Correct(answer), nil
	}
	var down error
	for _, want := range q.Accepted {
		right, err := s.same(ctx, want, answer)
		if right {
			return true, nil
		}
		if err != nil {
			down = err
		}
	}
	return false, down
}

// same compares an accepted answer with a typed one.
func (s *Service) same(ctx context.Context, want, given string) (bool, error) {
	w, g := plain(want), plain(given)
	if tight(w) == tight(g) {
		return true, nil
	}
	a, okA := number(w)
	b, okB := number(g)
	if okA && okB {
		return a.Cmp(b) == 0, nil
	}
	switch kindOne(w) {
	case kindText:
		return bareText(w) == bareText(g), nil
	case kindList:
		return s.sameList(ctx, w, g)
	case kindEquation:
		return s.mark(ctx, "same_equation", "eq", w, g)
	}
	if kindOne(g) == kindText || strings.Contains(g, ";") {
		return false, nil // no maths to compare
	}
	return s.mark(ctx, "equal", "expr", w, g)
}

// sameList: the same values, in any order. ";" separates them; a comma does
// too where it isn't a decimal's.
func (s *Service) sameList(ctx context.Context, want, given string) (bool, error) {
	split := func(x string) []string {
		x = strings.ReplaceAll(strings.ReplaceAll(x, " or ", ";"), " and ", ";")
		if !strings.Contains(x, ";") {
			x = strings.ReplaceAll(x, ",", ";")
		}
		var out []string
		for _, p := range strings.Split(x, ";") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	w, g := split(want), split(given)
	if len(w) != len(g) || len(w) > 10 {
		return false, nil
	}
	for _, x := range w {
		found := -1
		for i, y := range g {
			right, err := s.same(ctx, x, y)
			if err != nil {
				return false, err
			}
			if right {
				found = i
				break
			}
		}
		if found < 0 {
			return false, nil
		}
		g = append(g[:found], g[found+1:]...)
	}
	return true, nil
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

// mark asks the marker whether given is the same maths as want. Without a
// marker only what was compared above counts; one that doesn't answer is
// practice.ErrMarkerUnavailable.
func (s *Service) mark(ctx context.Context, task, field, want, given string) (bool, error) {
	if !s.marker.On() || len([]rune(given)) > maxTyped {
		return false, nil
	}
	want = asCheck(want)
	sym, _ := json.Marshal(map[string]string{"task": task, field: want, "answer": want})
	m, err := s.marker.Mark(ctx, marker.Request{Item: "homework", Form: "free", Sym: sym, Parts: []string{given}})
	if errors.Is(err, marker.ErrRejected) {
		return false, nil // the accepted answer is no maths it knows: only the comparisons above count
	}
	if errors.Is(err, marker.ErrUnavailable) {
		return false, practice.ErrMarkerUnavailable
	}
	if err != nil {
		return false, err
	}
	return m.Result == marker.Right || m.Result == marker.Form, nil
}
