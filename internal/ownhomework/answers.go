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

func number(s string) (*big.Rat, bool) {
	return practice.ParseNumber(strings.ReplaceAll(plain(s), " ", ""))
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
	if q.Correct(answer) {
		return true, nil
	}
	if q.Type == "mcq" {
		return false, nil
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
	tight := func(x string) string { return strings.ToLower(strings.ReplaceAll(x, " ", "")) }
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

// mark asks the marker whether given is the same maths as want. Without a
// marker only what was compared above counts; one that doesn't answer is
// practice.ErrMarkerUnavailable.
func (s *Service) mark(ctx context.Context, task, field, want, given string) (bool, error) {
	if !s.marker.On() || len([]rune(given)) > maxTyped {
		return false, nil
	}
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
