// Package names says whether two names are surely one person's.
package names

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// cyrillic is Uzbek (and Russian) Cyrillic as Uzbek Latin writes it; е is
// handled in plain, since it is ye after a vowel and at a word's start.
var cyrillic = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i",
	'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t",
	'у': "u", 'ф': "f", 'х': "x", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'ъ': "", 'ы': "i", 'ь': "",
	'э': "e", 'ю': "yu", 'я': "ya", 'ў': "o", 'қ': "q", 'ғ': "g", 'ҳ': "h",
}

const cyrillicVowels = "аеёиоуўыэюяъь"

// plain writes a name one way: small letters, single spaces, no apostrophes,
// Cyrillic in Latin letter by letter. Everything else stays as it is, so it
// tells names apart.
func plain(s string) string {
	var b strings.Builder
	last := ' '
	for _, r := range strings.ToLower(norm.NFC.String(strings.Join(strings.Fields(s), " "))) {
		switch latin, ok := cyrillic[r]; {
		case strings.ContainsRune("'`´ʻʼ’‘", r):
			continue
		case ok:
			b.WriteString(latin)
		case r == 'е' && (last == ' ' || strings.ContainsRune(cyrillicVowels, last)):
			b.WriteString("ye")
		case r == 'е':
			b.WriteByte('e')
		default:
			b.WriteRune(r)
		}
		last = r
	}
	return b.String()
}

// Name is a person's first name and surname (with a patronymic, where the
// office typed it).
type Name struct{ First, Last string }

// Same reports whether two names are surely one person's: the same first
// name and the same surname, each in its place, whatever the case, the
// spaces, the apostrophes and whether it is written in Latin or Cyrillic
// letters. Anything else is for a person to decide: another spelling of the
// same sound, the two swapped, a patronymic only one has or another one.
func Same(a, b Name) bool {
	first, last := plain(a.First), plain(a.Last)
	return HasLetter(first) && HasLetter(last) && first == plain(b.First) && last == plain(b.Last)
}

// Plain writes a name one way, to compare it: small letters, single spaces,
// no apostrophes, Cyrillic in Latin letter by letter.
func Plain(s string) string { return plain(s) }

// HasLetter reports whether there is a letter in s: a name needs one.
func HasLetter(s string) bool { return strings.ContainsFunc(s, unicode.IsLetter) }
