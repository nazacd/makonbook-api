package staff

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nazacd/makonbook-api/internal/platform/names"
)

// How a name on the staff list is compared with HolliHop's (spec 44.3).
// Offices type names in either order, in capitals, with the spellings the
// Latin alphabet allows (Xolmatov, Holmatov, Kholmatov): the same
// words in any order are one person; spellings that differ only that way are
// one person when nobody else has the name; a phone in common is one person
// only when the surnames agree too, since an intern may give their mentor's
// number.

// surnameEnds are how Uzbek and Russian surnames end; -zoda ends first
// names too (Shahzoda), so it counts for less.
var surnameEnds = []string{"ova", "eva", "ov", "ev"}

// surnameness is how much a word reads as a surname: 2 for -ov and the
// like, 1 for -zoda, 0 for none.
func surnameness(w string) int {
	w = names.Plain(w)
	if utf8.RuneCountInString(w) < 4 {
		return 0
	}
	for _, end := range surnameEnds {
		if strings.HasSuffix(w, end) {
			return 2
		}
	}
	if strings.HasSuffix(w, "zoda") || strings.HasSuffix(w, "zade") {
		return 1
	}
	return 0
}

// splitName is a name's first name and surname: the surname is whichever
// end reads more as one (the last word when they read alike).
func splitName(name string) (first, last string) {
	w := strings.Fields(name)
	switch {
	case len(w) == 0:
		return "", ""
	case len(w) == 1:
		return w[0], ""
	case surnameness(w[0]) > surnameness(w[len(w)-1]):
		return strings.Join(w[1:], " "), w[0]
	default:
		return strings.Join(w[:len(w)-1], " "), w[len(w)-1]
	}
}

// displayName writes a name as people do: "KAMRON YUSUPOV" is "Kamron
// Yusupov"; one already in mixed case stays.
func displayName(s string) string {
	s = oneSpace(s)
	if strings.ToUpper(s) != s {
		return s
	}
	var b strings.Builder
	start := true
	for _, r := range strings.ToLower(s) {
		if start && unicode.IsLetter(r) {
			b.WriteRune(unicode.ToUpper(r))
			start = false
			continue
		}
		b.WriteRune(r)
		if r == ' ' || r == '-' {
			start = true
		} else if unicode.IsLetter(r) {
			start = false
		}
	}
	return b.String()
}

// fold writes a plain word the way its other spellings are written too.
func fold(w string) string {
	w = strings.NewReplacer("kh", "x", "sh", "$", "ch", "%", "dj", "j", "w", "v", "yev", "ev", "iy", "i", "q", "k").Replace(w)
	w = strings.ReplaceAll(w, "h", "x")
	var b strings.Builder
	var last rune
	for _, r := range w {
		if r != last {
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

func nameWords(name string, f func(string) string) []string {
	w := strings.Fields(names.Plain(name))
	for i := range w {
		w[i] = f(w[i])
	}
	slices.Sort(w)
	return w
}

func same(s string) string { return s }

// sameName reports whether two names have the same words, in any order
// (exact), or the same once other spellings are folded (near).
func sameName(a, b string) (exact, near bool) {
	if !names.HasLetter(a) || !names.HasLetter(b) {
		return false, false
	}
	if slices.Equal(nameWords(a, same), nameWords(b, same)) {
		return true, true
	}
	return false, slices.Equal(nameWords(a, fold), nameWords(b, fold))
}

// commonPrefix counts the letters two folded words start with alike.
func commonPrefix(a, b string) int {
	a, b = fold(names.Plain(a)), fold(names.Plain(b))
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// namesAgree reports whether two names are one person's when something
// else says so too (a phone in common, the same № on the list): the same
// name, the surnames start alike (Tolibov and Tolibekov), or the first names
// do and the surnames at least begin with the same letters (a misspelt
// surname). Jamshid Oripov with Jamshid Temirov's number is someone else.
func namesAgree(a, b string) bool {
	if exact, near := sameName(a, b); exact || near {
		return true
	}
	af, al := splitName(a)
	bf, bl := splitName(b)
	if al == "" || bl == "" {
		return false
	}
	surnames := commonPrefix(al, bl)
	return surnames >= 4 || (surnames >= 2 && commonPrefix(af, bf) >= 4)
}
