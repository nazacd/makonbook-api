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
