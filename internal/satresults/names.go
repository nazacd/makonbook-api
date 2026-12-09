package satresults

import (
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Names (spec 37.3). College Board prints the name the student typed, in
// English letters; HolliHop has the name the office typed, often in
// capitals, sometimes surname first, sometimes in Cyrillic, and Uzbek has
// several ways of writing the same sound in Latin letters (x, kh, h; q, k;
// o', u; -yev, -ev). So names are compared as sets of words, each word
// folded to one spelling first, whatever their order. Initials and
// patronymics are left out; a name typed as one word in one place and two in
// the other (Muhammad Yusuf, Muhammadyusuf) is tried both ways.

// cyrillic is Uzbek and Russian Cyrillic in Uzbek Latin letters.
var cyrillic = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i",
	'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t",
	'у': "u", 'ф': "f", 'х': "x", 'ц': "s", 'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "", 'ы': "i", 'ь': "",
	'э': "e", 'ю': "yu", 'я': "ya", 'ў': "o", 'қ': "q", 'ғ': "g", 'ҳ': "h",
}

// fold lowercases, writes Cyrillic in Latin, drops apostrophes (o', g') and
// accents, and turns everything that isn't a letter into a space.
func fold(s string) string {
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

func key(word string) string {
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

// words is a name as folded words: no initials, no patronymics ("Bahodir
// qizi" goes with the father's name).
func words(name string) []string {
	var out []string
	for _, w := range strings.Fields(fold(name)) {
		switch {
		case w == "ogli" || w == "ugli" || w == "qizi" || w == "kizi":
			if len(out) > 1 {
				out = out[:len(out)-1]
			}
			continue
		case len(w) < 2 || patronymic(w):
			continue
		}
		out = append(out, key(w))
	}
	if len(out) > 5 {
		out = out[:5]
	}
	return out
}

// spellings is a name's words, and the same with each pair of neighbouring
// words written as one.
func spellings(ws []string) [][]string {
	out := [][]string{ws}
	for i := 0; i+1 < len(ws); i++ {
		v := append(append(append([]string{}, ws[:i]...), ws[i]+ws[i+1]), ws[i+2:]...)
		out = append(out, v)
	}
	return out
}

// honorific endings a first name has on one paper and not on the other
// (Sardorbek, Sardor; Nozimaxon, Nozima; Umarjon, Umar; Robiyabonu, Robiya;
// Behruzxo'ja, Behruz).
func plain(w string) string {
	for _, end := range []string{"bek", "jon", "xon", "bonu", "bibi", "xoja", "xuja"} {
		if strings.HasSuffix(w, end) && len(w)-len(end) >= 3 {
			return strings.TrimSuffix(w, end)
		}
	}
	return w
}

// wordSimilarity is 1 for the same word and falls with each letter changed,
// added, dropped or swapped.
func wordSimilarity(a, b string) float64 {
	s := editSimilarity(a, b)
	if pa, pb := plain(a), plain(b); pa != a || pb != b {
		s = max(s, editSimilarity(pa, pb)-0.02)
	}
	return s
}

func editSimilarity(a, b string) float64 {
	if a == b {
		return 1
	}
	ra, rb := []rune(a), []rune(b)
	n := max(len(ra), len(rb))
	if n == 0 {
		return 1
	}
	return 1 - distance(ra, rb)/float64(n)
}

// near are letters one transliteration or another writes for the same
// sound (G'o'zal, Guzal; Dilmurod, Dilmurat; Ergashev, Ergashov; Yusupov,
// Yusufov): swapping one for the other costs half a letter.
var near [128][128]bool

func init() {
	for _, p := range []string{"ou", "ao", "iu", "ei", "eo", "td", "pf", "pb", "sz", "kg"} {
		a, b := p[0], p[1]
		near[a][b], near[b][a] = true, true
	}
}

func isNear(a, b rune) bool { return a < 128 && b < 128 && near[a][b] }

// distance is the optimal string alignment distance (Levenshtein with
// swaps of neighbouring letters), near letters costing half. It keeps the
// last three rows of the table only: it runs for every student a name is
// compared with.
func distance(a, b []rune) float64 {
	m := len(b) + 1
	buf := make([]float64, 3*m)
	before, prev, cur := buf[:m], buf[m:2*m], buf[2*m:]
	for j := range prev {
		prev[j] = float64(j)
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = float64(i)
		for j := 1; j <= len(b); j++ {
			cost := 1.0
			switch {
			case a[i-1] == b[j-1]:
				cost = 0
			case isNear(a[i-1], b[j-1]):
				cost = 0.5
			}
			v := min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				v = min(v, before[j-2]+1)
			}
			cur[j] = v
		}
		before, prev, cur = prev, cur, before
	}
	return prev[len(b)]
}

// Likeness is how alike two names are: the mean of the best pairing of
// their words (every word of the shorter name paired), and the weakest pair.
type Likeness struct {
	Score   float64
	Weakest float64
}

func (l Likeness) better(o Likeness) bool {
	if l.Score != o.Score {
		return l.Score > o.Score
	}
	return l.Weakest > o.Weakest
}

// likeness compares two names already split into words and written each
// way (spellings), words compared by sim.
func likeness(as, bs [][]string, sim func(a, b string) float64) Likeness {
	var best Likeness
	for _, va := range as {
		for _, vb := range bs {
			if l := pairWords(va, vb, sim); l.better(best) {
				best = l
			}
		}
	}
	return best
}

// wordSims remembers the words already compared in one search: many
// students share a first name or a surname, and the comparison is the
// same either way round.
type wordSims map[[2]string]float64

func (m wordSims) of(a, b string) float64 {
	k := [2]string{a, b}
	if b < a {
		k = [2]string{b, a}
	}
	if s, ok := m[k]; ok {
		return s
	}
	s := wordSimilarity(a, b)
	m[k] = s
	return s
}

// pairWords pairs every word of the shorter list with a different word of
// the longer one, the pairing with the highest total.
func pairWords(a, b []string, similarity func(a, b string) float64) Likeness {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) == 0 {
		return Likeness{}
	}
	sim := make([][]float64, len(a))
	for i := range a {
		sim[i] = make([]float64, len(b))
		for j := range b {
			sim[i][j] = similarity(a[i], b[j])
		}
	}
	used := make([]bool, len(b))
	bestSum, bestMin := -1.0, 0.0
	var walk func(i int, sum, low float64)
	walk = func(i int, sum, low float64) {
		if i == len(a) {
			if sum > bestSum || (sum == bestSum && low > bestMin) {
				bestSum, bestMin = sum, low
			}
			return
		}
		for j := range b {
			if !used[j] {
				used[j] = true
				walk(i+1, sum+sim[i][j], min(low, sim[i][j]))
				used[j] = false
			}
		}
	}
	walk(0, 0, 1)
	l := Likeness{Score: bestSum / float64(len(a)), Weakest: bestMin}
	// A word one name has and the other hasn't counts a little against it,
	// so the same full name ranks above a shorter one.
	l.Score -= 0.03 * float64(len(b)-len(a))
	if len(a) == 1 { // one word alone (a first name) says little
		l.Score *= 0.6
		l.Weakest *= 0.6
	}
	return l
}

// Person is someone to find by name: a HolliHop student.
type Person struct {
	ID        int32
	Name      string
	words     []string
	spellings [][]string
}

// Directory finds people by a name written another way.
type Directory struct {
	people []Person
}

// NewDirectory prepares people for finding.
func NewDirectory(people []Person) *Directory {
	d := &Directory{people: make([]Person, len(people))}
	for i, p := range people {
		p.words = words(p.Name)
		p.spellings = spellings(p.words)
		d.people[i] = p
	}
	return d
}

// Len is how many people the directory holds.
func (d *Directory) Len() int { return len(d.people) }

// Found is a person who may be the one named, and how alike the names are.
type Found struct {
	Person
	Likeness
}

// Find returns up to n people whose names look like name, most alike first,
// none below floor.
func (d *Directory) Find(name string, n int, floor float64) []Found {
	q := words(name)
	if len(q) == 0 {
		return nil
	}
	qs, sims := spellings(q), wordSims{}
	var out []Found
	for _, p := range d.people {
		if len(p.words) == 0 {
			continue
		}
		if l := likeness(qs, p.spellings, sims.of); l.Score >= floor {
			out = append(out, Found{p, l})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].better(out[j].Likeness) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// NameKey is a name as the name links keep it: its folded words in order,
// so the same paper name finds the same link however it is capitalised.
func NameKey(name string) string {
	return strings.Join(words(name), " ")
}
