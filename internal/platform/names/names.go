// Package names compares people's names however they are written. HolliHop
// has the name the office typed, often in capitals, sometimes surname first,
// sometimes in Cyrillic, and Uzbek has several ways of writing the same sound
// in Latin letters (x, kh, h; q, k; o', u; -yev, -ev). So names are compared
// as sets of words, each word folded to one spelling first. Initials and
// patronymics are left out.
package names

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// cyrillic is Uzbek and Russian Cyrillic in Uzbek Latin letters.
var cyrillic = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i",
	'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t",
	'у': "u", 'ф': "f", 'х': "x", 'ц': "s", 'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "", 'ы': "i", 'ь': "",
	'э': "e", 'ю': "yu", 'я': "ya", 'ў': "o", 'қ': "q", 'ғ': "g", 'ҳ': "h",
}

// Fold lowercases, writes Cyrillic in Latin, drops apostrophes (o', g') and
// accents, and turns everything that isn't a letter into a space.
func Fold(s string) string {
	// Cyrillic first: decomposing would turn й into и and a breve.
	var latin strings.Builder
	for _, r := range strings.ToLower(s) {
		if l, ok := cyrillic[r]; ok {
			latin.WriteString(l)
		} else {
			latin.WriteRune(r)
		}
	}
	var b strings.Builder
	for _, r := range norm.NFKD.String(latin.String()) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case r == '\'' || r == '`' || r == '´' || r == 'ʻ' || r == 'ʼ' || r == '’' || r == '‘':
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// spelling writes one word the same way however it was transliterated.
var spelling = strings.NewReplacer(
	"kh", "x", "gh", "g", "zh", "j", "dj", "j", "ts", "s", "ck", "k",
	"sh", "S", "ch", "C", // kept apart from the h that follows
)

var vowels = strings.NewReplacer(
	"iy", "i", "yi", "i", "ye", "e", "ie", "e", "yo", "o", "io", "o",
	"ya", "a", "ia", "a", "yu", "u", "iu", "u", "oo", "u", "ou", "u",
)

// Key is a folded word however it was transliterated.
func Key(word string) string {
	w := spelling.Replace(word)
	w = strings.NewReplacer("h", "x", "q", "k", "w", "S").Replace(w)
	w = vowels.Replace(w)
	w = strings.ReplaceAll(w, "y", "i")
	// Double letters count once (Muhammad, Muhamad).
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

// patronymic: Alisherovich, Karimovna, Ulug'bekovich, Serikuly.
func patronymic(w string) bool {
	for _, end := range []string{"ovich", "evich", "ovna", "evna", "ogli", "ugli", "qizi", "kizi", "uly", "kyzy"} {
		if strings.HasSuffix(w, end) {
			return true
		}
	}
	return false
}

// Words is a name as folded words: no initials, no patronymics ("Bahodir
// qizi" goes with the father's name).
func Words(name string) []string {
	var out []string
	for _, w := range strings.Fields(Fold(name)) {
		switch {
		case w == "ogli" || w == "ugli" || w == "qizi" || w == "kizi":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			continue
		case len(w) < 2 || patronymic(w):
			continue
		}
		out = append(out, Key(w))
	}
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

// Same reports whether two names are surely one person's: at least two words
// each (a first name and a surname), the same words in any order, whatever
// the case, the apostrophes and the script. A letter more or less is another
// name (Karimov, Karimova; Hasan, Husan), and so is one with a number in it:
// who isn't sure asks a person.
func Same(a, b string) bool {
	if strings.ContainsFunc(a+b, unicode.IsDigit) {
		return false
	}
	x, y := Words(a), Words(b)
	if len(x) < 2 {
		return false
	}
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}
