package foundation

import (
	"math/big"
	"regexp"
	"strings"

	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// The fast path (docs/marking.md section 5): a number part whose expected
// value is one rational (the package's fast value), with the value form,
// typed as a plain number (an integer, a decimal with a point or a comma,
// a fraction), is marked here. A fraction must be reduced. Anything else
// (a mixed number, a root, a repeating decimal, words) goes to the marker.

// FormValue is the form of a number in simplest form.
const FormValue = "value"

// reduceMessage is what a fraction not in lowest terms is told.
const reduceMessage = "Reduce the fraction."

var (
	commaDecimal = regexp.MustCompile(`(\d),(\d)`)
	// plainNumber is what the fast path takes: an integer, a decimal with
	// digits on both sides of its point, or a fraction of integers. Anything
	// else ("5.", ".5", "+5", a mixed number) goes to the marker, so the
	// fast path only ever marks what the marker reads the same way.
	plainNumber = regexp.MustCompile(`^-?\d+(\.\d+)?$|^-?\d+/\d+$`)
)

// fastMark marks every part of an item in Go, or says it can't.
func fastMark(it markItem, parts []string) (marker.Mark, bool) {
	if it.Form != FormValue || it.Input == nil || len(it.Input.Parts) != len(parts) || len(it.fast) != len(parts) {
		return marker.Mark{}, false
	}
	out := make([]marker.Part, len(parts))
	for i, text := range parts {
		if it.Input.Parts[i].Kind != "number" || it.fast[i] == nil {
			return marker.Mark{}, false
		}
		p, ok := fastPart(*it.fast[i], text)
		if !ok {
			return marker.Mark{}, false
		}
		out[i] = p
	}
	return marker.Mark{Result: marker.Combine(out), Parts: out, Fast: true}, true
}

// fastPart marks one plain number against want (an exact rational).
func fastPart(want, text string) (marker.Part, bool) {
	w, ok := new(big.Rat).SetString(want)
	if !ok {
		return marker.Part{}, false
	}
	s := strings.NewReplacer("−", "-", "–", "-").Replace(strings.TrimSpace(text))
	s = commaDecimal.ReplaceAllString(s, "$1.$2")
	if !plainNumber.MatchString(s) {
		return marker.Part{}, false
	}
	v, ok := practice.ParseNumber(s)
	if !ok {
		return marker.Part{}, false
	}
	read := s
	num, den, frac := strings.Cut(s, "/")
	if frac {
		sign := ""
		if strings.HasPrefix(num, "-") {
			sign, num = "-", num[1:]
		}
		read = sign + `\frac{` + num + "}{" + den + "}"
	}
	switch {
	case v.Cmp(w) != 0:
		return marker.Part{Result: marker.Wrong, Read: read}, true
	case frac && !lowest(num, den):
		return marker.Part{Result: marker.Form, Read: read, Message: reduceMessage}, true
	}
	return marker.Part{Result: marker.Right, Read: read}, true
}

// lowest says whether a fraction of whole numbers has nothing to cancel and
// is not a whole number written as one (4/1).
func lowest(num, den string) bool {
	n, ok1 := new(big.Int).SetString(num, 10)
	d, ok2 := new(big.Int).SetString(den, 10)
	if !ok1 || !ok2 || d.Sign() == 0 || d.Cmp(big.NewInt(1)) == 0 {
		return false
	}
	return new(big.Int).GCD(nil, nil, n, d).Cmp(big.NewInt(1)) == 0
}

// Multiple choice and grid-in (spec 42.2) are marked here, never by the
// marker: a multiple choice answer is one of the choices' letters (any case,
// spaces around it ignored), right when it is the key; a grid-in answer is a
// number (an integer, a decimal with a point or a comma, digits on either side
// of it or both, or a fraction of integers, with a leading minus), right when
// it equals one of the accepted answers exactly. Anything else can't be read
// and uses no try.

var gridPattern = regexp.MustCompile(`^-?(\d+(\.\d*)?|\.\d+|\d+/\d+)$`)

// gridNumber reads a grid-in answer as an exact number.
func gridNumber(text string) (*big.Rat, bool) {
	s := strings.NewReplacer("−", "-", "–", "-", " ", "").Replace(strings.TrimSpace(text))
	s = strings.ReplaceAll(s, ",", ".")
	if !gridPattern.MatchString(s) {
		return nil, false
	}
	if num, den, ok := strings.Cut(strings.TrimPrefix(s, "-"), "/"); ok {
		d, ok2 := new(big.Int).SetString(den, 10)
		n, ok1 := new(big.Int).SetString(num, 10)
		if !ok1 || !ok2 || d.Sign() == 0 {
			return nil, false
		}
		r := new(big.Rat).SetFrac(n, d)
		if strings.HasPrefix(s, "-") {
			r.Neg(r)
		}
		return r, true
	}
	s = strings.TrimSuffix(s, ".")
	if strings.HasPrefix(s, ".") || strings.HasPrefix(s, "-.") {
		s = strings.Replace(s, ".", "0.", 1)
	}
	return new(big.Rat).SetString(s)
}

// Messages of an answer marked in Go that can't be read.
const (
	chooseMessage = "Choose one of the letters."
	gridMessage   = "Type a number: an integer, a decimal or a fraction like 3/4."
)

// goMark marks a multiple choice or grid-in item, or says it isn't one.
func goMark(it markItem, parts []string) (marker.Mark, bool) {
	kind := it.goMarked()
	if kind == "" || len(parts) != 1 {
		return marker.Mark{}, false
	}
	text := strings.TrimSpace(parts[0])
	var p marker.Part
	switch kind {
	case KindMCQ:
		letter := strings.ToUpper(text)
		known := false
		for _, c := range it.Choices {
			if strings.EqualFold(c.Letter, letter) {
				known, letter = true, c.Letter
			}
		}
		switch {
		case !known:
			p = marker.Part{Result: marker.Unreadable, Message: chooseMessage}
		case letter == it.key:
			p = marker.Part{Result: marker.Right, Read: letter}
		default:
			p = marker.Part{Result: marker.Wrong, Read: letter}
		}
	case KindGridIn:
		v, ok := gridNumber(text)
		if !ok {
			p = marker.Part{Result: marker.Unreadable, Message: gridMessage}
			break
		}
		p = marker.Part{Result: marker.Wrong, Read: ratLatex(v)}
		for _, a := range it.accepted {
			if w, ok := gridNumber(a); ok && w.Cmp(v) == 0 {
				p.Result = marker.Right
			}
		}
	}
	return marker.Mark{Result: p.Result, Parts: []marker.Part{p}, Fast: true}, true
}

// goRead is the live preview of a grid-in answer: the number as read.
func goRead(text string) marker.Reading {
	v, ok := gridNumber(text)
	if !ok {
		msg := gridMessage
		return marker.Reading{Message: &msg}
	}
	read := ratLatex(v)
	return marker.Reading{Read: &read}
}

// ratLatex writes an exact number as LaTeX (without \( \)): 3, -7/2 as
// -\frac{7}{2}.
func ratLatex(v *big.Rat) string {
	read := v.RatString()
	if num, den, frac := strings.Cut(read, "/"); frac {
		sign := ""
		if strings.HasPrefix(num, "-") {
			sign, num = "-", num[1:]
		}
		read = sign + `\frac{` + num + "}{" + den + "}"
	}
	return read
}
