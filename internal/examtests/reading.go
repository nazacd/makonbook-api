package examtests

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Reading a homework (spec 46.3). A test says how many questions it has, and
// is read against its numbers; a worksheet doesn't, and the first look at it
// can be wrong. So its pages are counted a second time, after they were read:
// what is on the list and wasn't read is asked for once more, and what is
// still missing is told to the teacher, with a place for it among the
// questions. Nothing is lost without a word.

// Listed is a question somebody saw on a page: its label is its number as
// printed, with its letter ("5", "3a"), or "".
type Listed struct {
	Page  int    `json:"page"`
	Label string `json:"label"`
	// Lost: nobody listed it. Its page couldn't be read, and this is where to
	// look (onGone).
	Lost bool `json:"lost,omitempty"`
}

// CountInput asks for the questions on pages. Quick: by the cheapest model,
// for pages the first look left out.
type CountInput struct {
	Subject string
	Pages   int
	Quick   bool
}

// Counter lists the questions on a PDF's pages without copying them.
type Counter interface {
	Count(ctx context.Context, pdf []byte, in CountInput) ([]Listed, Usage, error)
}

// partRead is how far the reading of one part of a homework is: kept, so that
// a reading that stopped goes on without asking again.
type partRead struct {
	Pages   []int          `json:"pages"` // read
	Read    []ReadQuestion `json:"read"`
	Counted bool           `json:"counted"`
	Listed  []Listed       `json:"listed,omitempty"`
	Again   []int          `json:"again,omitempty"` // pages asked again
	Gone    []int          `json:"gone,omitempty"`  // pages that couldn't be read
}

// tidy makes an outline's parts the page ranges that hold questions, in
// order: parts of a homework mean nothing to it, and two that touch would
// have a page read twice.
func (o *Outline) tidy(pages int) {
	var parts []OutlineModule
	for _, m := range o.Modules {
		m.First, m.Last = max(m.First, 1), min(m.Last, pages)
		if m.First <= m.Last {
			parts = append(parts, m)
		}
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].First < parts[j].First })
	o.Modules = nil
	for _, m := range parts {
		if n := len(o.Modules); n > 0 && m.First <= o.Modules[n-1].Last+1 {
			last := &o.Modules[n-1]
			last.Last, last.Questions, last.Title = max(last.Last, m.Last), last.Questions+m.Questions, ""
			last.FirstNumber, last.LastNumber = 0, 0
			continue
		}
		o.Modules = append(o.Modules, m)
	}
}

// leftOut looks at the pages the outline's parts don't have, and makes those
// with questions parts too.
func (s *Importer) leftOut(ctx context.Context, b Book, pdf []byte, o *Outline, pages int) error {
	in := func(p int) bool {
		return slices.ContainsFunc(o.Modules, func(m OutlineModule) bool { return p >= m.First && p <= m.Last })
	}
	var more []OutlineModule
	for first := 1; first <= pages; first++ {
		if in(first) {
			continue
		}
		last := first
		for last < pages && !in(last+1) {
			last++
		}
		part, err := s.Tools.Extract(ctx, pdf, first, last)
		if err != nil {
			return err
		}
		found, _, err := s.Counter.Count(ctx, part, CountInput{Subject: b.Subject(), Pages: last - first + 1, Quick: true})
		if err != nil {
			if stops(ctx, err) {
				return err
			}
			// Nobody knows what is on them: they are read like the others.
			s.Log.Warn("homework: pages not looked at again", "first", first, "last", last, "err", err)
			for p := first; p <= last; p++ {
				if p < o.KeyFirst || p > o.KeyLast {
					found = append(found, Listed{Page: p - first + 1})
				}
			}
		}
		for _, l := range found {
			if p := first + l.Page - 1; p >= first && p <= last {
				more = append(more, OutlineModule{First: p, Last: p, Questions: 1})
			}
		}
		first = last
	}
	if len(more) > 0 {
		o.Modules = append(o.Modules, more...)
		o.tidy(pages)
	}
	return nil
}

// stops says whether an error ends the import: nothing more may be asked, or
// nobody answers. Any other request that failed is done without.
func stops(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, ErrStop) || errors.Is(err, ErrAway) || errors.Is(err, ErrOffice)
}

// shortOf is what a part's reading leaves to the teacher: the labels of what
// was listed and isn't there, each with its place among the questions; the
// pages that couldn't be read, with a place too, blank where nothing is known
// of what is on it; and the numbers the sheet's own row leaves out and nobody
// saw, which are told and are no question.
type shortOf struct {
	missing, skipped []string
	gone             []int
	blank            int
}

// readPart reads a part of a homework: page by page, then what a second count
// says is missing.
func (s *Importer) readPart(ctx context.Context, part []byte, subject string, index int, m OutlineModule, st *partRead, room int, keep func(pages int) error) (read []ReadQuestion, short shortOf, err error) {
	pages := m.Last - m.First + 1
	base := ReadInput{Subject: subject, Module: index + 1, Title: strings.TrimSpace(m.Title), Pages: pages, FirstPage: m.First, Questions: m.Questions}
	var spent Usage // each request is written down where it is made
	var asks []ReadInput
	for p := 1; p <= pages; p++ {
		if !slices.Contains(st.Pages, p) {
			in := base
			in.Page = p
			asks = append(asks, in)
		}
	}
	onPage := func(in ReadInput, read []ReadQuestion) error {
		for i := range read {
			if read[i].Page < 1 || read[i].Page > pages {
				read[i].Page = in.Page
			}
		}
		st.Read = append(st.Read, read...)
		st.Pages = append(st.Pages, in.Page)
		return keep(len(st.Pages))
	}
	gone := func(in ReadInput) { st.Gone = append(st.Gone, in.Page) }
	// The first page alone, so that the others find the PDF kept.
	if len(asks) > 0 {
		if err := s.ask(ctx, part, asks[:1], &spent, onPage, gone); err != nil {
			return nil, short, err
		}
		if err := s.ask(ctx, part, asks[1:], &spent, onPage, gone); err != nil {
			return nil, short, err
		}
	}
	sort.SliceStable(st.Read, func(i, j int) bool { return st.Read[i].Page < st.Read[j].Page })
	st.Read = noDoubles(st.Read)
	if s.MaxQuestions > 0 && len(st.Read) > room {
		return nil, short, &ImportError{Code: ImportTooMany, Message: fmt.Sprintf("the PDF has more than %d questions", s.MaxQuestions)}
	}

	if !st.Counted {
		first, note := asked(ctx, fmt.Sprintf("count/%d", m.First), 0)
		listed, _, err := s.Counter.Count(first, part, CountInput{Subject: subject, Pages: pages})
		note(err)
		if err != nil {
			if stops(ctx, err) {
				return nil, short, err
			}
			s.Log.Warn("homework: not counted again", "part", index+1, "err", err)
			listed = nil
		}
		st.Counted, st.Listed = true, listed
		if err := keep(pages); err != nil {
			return nil, short, err
		}
	}

	labels := make([]string, len(st.Listed))
	for i, l := range st.Listed {
		labels[i] = l.Label
	}
	readAs := make([]string, len(st.Read))
	for i, r := range st.Read {
		readAs[i] = r.Label
	}
	labels, _ = aligned(labels, readAs)
	for i := range st.Listed {
		st.Listed[i].Label = labels[i]
	}
	st.Listed = questionsOnly(st.Read, st.Listed)
	if lost := onGone(st.Read, st.Listed, st.Gone); len(lost) > 0 {
		st.Listed = append(st.Listed, lost...)
		sort.SliceStable(st.Listed, func(i, j int) bool { return st.Listed[i].Page < st.Listed[j].Page })
	}

	// What is missing, or was read only in part, once more.
	want := append(notRead(st.Read, st.Listed), gaps(st.Read, st.Listed)...)
	for _, r := range st.Read {
		if !whole(r) {
			want = append(want, Listed{Page: r.Page, Label: r.Label})
		}
	}
	asks = nil
	for p := 1; p <= pages; p++ {
		in := base
		in.Page = p
		for _, l := range want {
			if l.Page == p {
				in.Labels = append(in.Labels, l.Label)
			}
		}
		if len(in.Labels) == 0 || slices.Contains(st.Again, p) || slices.Contains(st.Gone, p) {
			continue
		}
		for _, r := range st.Read {
			if abs(r.Page-p) <= 1 && whole(r) {
				in.Have = append(in.Have, opening(r))
			}
		}
		asks = append(asks, in)
	}
	if err := s.ask(ctx, part, asks, &spent, func(in ReadInput, read []ReadQuestion) error {
		for _, r := range read {
			if r.Page < 1 || r.Page > pages {
				r.Page = in.Page
			}
			st.Read = add(st.Read, r)
		}
		st.Again = append(st.Again, in.Page)
		return keep(pages)
	}, nil); err != nil {
		return nil, short, err
	}

	// Only what was read says whether the sheet can be read: a list that
	// doesn't agree with it is no reason to refuse it.
	if got := wholeCount(st.Read); (got == 0 && len(st.Gone) == 0) || got*100 < len(st.Read)*s.readWhole() {
		return nil, short, &ImportError{Code: ImportUnread, Message: fmt.Sprintf("Pages %d to %d: %s", m.First, m.Last, s.short(st.Read, len(st.Read)))}
	}
	lost := notRead(st.Read, st.Listed)
	read, short.missing = inOrder(st.Read, st.Listed, lost, m.First-1)
	short.gone = slices.Sorted(slices.Values(st.Gone))
	for _, l := range lost {
		if l.Lost && l.Label == "" {
			short.blank++
		}
	}
	for _, l := range gaps(st.Read, st.Listed) {
		short.skipped = append(short.skipped, l.Label) // nobody saw it, asked for twice
	}
	return read, short, nil
}

// onGone is what the pages nobody could read must have besides what is listed
// there: the numbers missing from the row at that place, or else one place, to
// look at the page. It adds nothing a second time.
func onGone(read []ReadQuestion, listed []Listed, gone []int) []Listed {
	var out []Listed
	left := gaps(read, listed)
	for _, p := range slices.Sorted(slices.Values(gone)) {
		before := 0 // the last page before it with a question
		known := false
		for _, r := range read {
			if r.Page < p {
				before = max(before, r.Page)
			}
		}
		for _, l := range listed {
			if l.Page < p {
				before = max(before, l.Page)
			}
			known = known || l.Page == p
		}
		left = slices.DeleteFunc(left, func(l Listed) bool {
			here := l.Page == before || l.Page == p
			if here {
				out, known = append(out, Listed{Page: p, Label: l.Label, Lost: true}), true
			}
			return here
		})
		if !known {
			out = append(out, Listed{Page: p, Lost: true})
		}
	}
	return out
}

func abs(n int) int { return max(n, -n) }

// opening is how a question begins, to say which are there already.
func opening(r ReadQuestion) string {
	return strings.TrimSpace(r.Label + " " + clip(blanksRE.ReplaceAllString(strings.TrimSpace(r.Stem), " "), 60))
}

var (
	blanksRE = regexp.MustCompile(`\s+`)
	labelRE  = regexp.MustCompile(`\d+|\p{L}+`)
)

// oneAlphabet writes Cyrillic letters that look like Latin ones as those: one
// look at a page gives 1а, the other 1a.
var oneAlphabet = strings.NewReplacer("а", "a", "в", "b", "е", "e", "ё", "e", "к", "k", "м", "m", "н", "h", "о", "o", "р", "p", "с", "c", "т", "t", "у", "y", "х", "x", "і", "i")

func isNumber(run string) bool { return run[0] >= '0' && run[0] <= '9' }

// labelRuns are a label's numbers and letters, without the words beside a
// number (Exercise 4, No 7, Q1).
func labelRuns(s string) []string {
	runs := labelRE.FindAllString(oneAlphabet.Replace(strings.ToLower(s)), -1)
	if !slices.ContainsFunc(runs, isNumber) {
		return runs
	}
	first := true
	return slices.DeleteFunc(runs, func(r string) bool {
		if isNumber(r) {
			first = false
			return false
		}
		return len([]rune(r)) > 2 || (first && slices.Contains([]string{"q", "qn", "n", "no", "nr", "ex"}, r))
	})
}

// sameLabel writes a label in one way: "3 a)", "3.a" and "3a" are 3a, "№ 7."
// is 7, "Exercise 4" is 4, "2.1" stays 2.1.
func sameLabel(s string) string {
	out, last := "", false
	for _, r := range labelRuns(s) {
		if isNumber(r) && last {
			out += "."
		}
		out, last = out+r, isNumber(r)
	}
	return out
}

// coreLabel is a label without its part's letter: I.1 and A1 are 1, as
// another look may give them.
func coreLabel(s string) string {
	runs := labelRuns(s)
	if i := slices.IndexFunc(runs, isNumber); i > 0 {
		return sameLabel(strings.Join(runs[i:], " "))
	}
	return sameLabel(s)
}

// lastLetter is the letter a label ends in: a of 3a and of a.
func lastLetter(s string) string {
	runs := labelRuns(s)
	if len(runs) == 0 || isNumber(runs[len(runs)-1]) {
		return ""
	}
	return runs[len(runs)-1]
}

// The letters exercises are lettered with, in order.
const (
	latinRow    = "abcdefghijklmnopqrst"
	cyrillicRow = "абвгдежзиклмнопрстуф"
)

// endLetter is the single letter a label ends in, as it is written.
func endLetter(label string) (r rune, at int) {
	runs := labelRE.FindAllStringIndex(label, -1)
	if len(runs) == 0 {
		return 0, 0
	}
	last := runs[len(runs)-1]
	if letters := []rune(strings.ToLower(label[last[0]:last[1]])); len(letters) == 1 && unicode.IsLetter(letters[0]) {
		return letters[0], last[0]
	}
	return 0, 0
}

func cyrillic(labels []string) bool {
	return slices.ContainsFunc(labels, func(l string) bool { r, _ := endLetter(l); return unicode.Is(unicode.Cyrillic, r) })
}

// inCommon counts the labels two lists share.
func inCommon(a, b []string) int {
	left := map[string]int{}
	for _, l := range b {
		left[sameLabel(l)]++
	}
	n := 0
	for _, l := range a {
		if left[sameLabel(l)] > 0 {
			left[sameLabel(l)]--
			n++
		}
	}
	return n
}

// aligned writes a list's labels in the alphabet of another list's. One look
// at a sheet lettered а, б, в, г may give a, b, c, d: the letters go by their
// place in the alphabet where that agrees better than how they look (а is a).
// Not sure: the letters agree in neither way, and nothing may be built on them.
func aligned(list, like []string) (out []string, sure bool) {
	from := cyrillic(list)
	if from == cyrillic(like) {
		return list, true
	}
	a, b := latinRow, cyrillicRow
	if from {
		a, b = b, a
	}
	row, other := []rune(a), []rune(b)
	moved := make([]string, len(list))
	for i, l := range list {
		moved[i] = l
		r, at := endLetter(l)
		if r == 0 {
			continue
		}
		if place := slices.Index(row, r); place >= 0 {
			moved[i] = l[:at] + string(other[place]) + l[at+len(string(r)):]
		}
	}
	out = list
	if inCommon(moved, like) > inCommon(list, like) {
		out = moved
	}
	own, theirs := withLetter(out), withLetter(like)
	return out, inCommon(own, theirs) == min(len(own), len(theirs))
}

func withLetter(labels []string) []string {
	return slices.DeleteFunc(slices.Clone(labels), func(l string) bool { r, _ := endLetter(l); return r == 0 })
}

func sameText(r ReadQuestion) string {
	var b strings.Builder
	for _, r := range strings.ToLower(r.Passage + r.Stem + r.Choices["A"] + "|" + r.Choices["B"] + "|" + r.Choices["C"] + "|" + r.Choices["D"]) {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// double: b is a again. A question that runs on to the next page can be
// copied with both.
func double(a, b ReadQuestion) bool {
	if abs(a.Page-b.Page) > 1 || !whole(a) || !whole(b) {
		return false
	}
	return sameText(a) == sameText(b) && (sameLabel(a.Label) == sameLabel(b.Label) || a.Label == "" || b.Label == "")
}

func noDoubles(read []ReadQuestion) []ReadQuestion {
	var out []ReadQuestion
	for _, r := range read {
		out = add(out, r)
	}
	return out
}

// add puts a question among those read: in place of the same one read only in
// part, not at all when it is there already.
func add(read []ReadQuestion, r ReadQuestion) []ReadQuestion {
	for i, old := range read {
		if double(old, r) {
			return read
		}
		if l := sameLabel(r.Label); l != "" && l == sameLabel(old.Label) && abs(old.Page-r.Page) <= 1 && (!whole(old) || !whole(r)) {
			if whole(r) {
				read[i] = r
			}
			return read
		}
	}
	if strings.TrimSpace(r.Stem) == "" && r.Label == "" && r.Unclear == "" {
		return read // nothing at all
	}
	return append(read, r)
}

// matched pairs each listed question with one that was read: the index in
// read, or -1. The two looks can write labels differently, so they are compared
// from the strictest way to the loosest. Where hardly any of a page's labels
// agree, it is the comparison that failed: its questions are paired in order.
func matched(read []ReadQuestion, listed []Listed) []int {
	out := make([]int, len(listed))
	used := make([]bool, len(read))
	for i := range out {
		out[i] = -1
	}
	agree := map[int]int{} // page → labels that agreed
	pass := func(far int, same func(l Listed, r ReadQuestion) bool) {
		for i, l := range listed {
			if out[i] >= 0 {
				continue
			}
			for j, r := range read {
				if !used[j] && abs(r.Page-l.Page) <= far && same(l, r) {
					out[i], used[j] = j, true
					break
				}
			}
		}
	}
	by := func(f func(string) string) func(l Listed, r ReadQuestion) bool {
		return func(l Listed, r ReadQuestion) bool { return f(l.Label) != "" && f(l.Label) == f(r.Label) }
	}
	pass(0, by(sameLabel))
	pass(1, by(sameLabel))
	pass(0, by(coreLabel))
	// a for 3a: one of them has the letter alone.
	pass(0, func(l Listed, r ReadQuestion) bool {
		a, b := sameLabel(l.Label), sameLabel(r.Label)
		return lastLetter(l.Label) != "" && lastLetter(l.Label) == lastLetter(r.Label) && (a == lastLetter(l.Label) || b == lastLetter(r.Label))
	})
	onPage := map[int]int{}
	for i, l := range listed {
		onPage[l.Page]++
		if out[i] >= 0 {
			agree[l.Page]++
		}
	}
	pass(0, func(l Listed, r ReadQuestion) bool { return sameLabel(l.Label) == "" || sameLabel(r.Label) == "" })
	pass(0, func(l Listed, _ ReadQuestion) bool { return agree[l.Page]*4 < onPage[l.Page] })
	return out
}

// questionsOnly drops from a list what is no question of its own: an
// exercise's number beside its parts (3 beside 3a and 3b), unless it was read.
func questionsOnly(read []ReadQuestion, listed []Listed) []Listed {
	isRead := map[string]bool{}
	var all []string
	for _, r := range read {
		isRead[sameLabel(r.Label)] = true
		all = append(all, sameLabel(r.Label))
	}
	for _, l := range listed {
		all = append(all, sameLabel(l.Label))
	}
	var out []Listed
	for _, l := range listed {
		label := sameLabel(l.Label)
		parent := label != "" && !isRead[label] && slices.ContainsFunc(all, func(x string) bool {
			rest, ok := strings.CutPrefix(x, label)
			return ok && rest != "" && !isNumber(rest) && isNumber(label[len(label)-1:])
		})
		if !parent {
			out = append(out, l)
		}
	}
	return out
}

func notRead(read []ReadQuestion, listed []Listed) []Listed {
	var out []Listed
	for i, j := range matched(read, listed) {
		if j < 0 {
			out = append(out, listed[i])
		}
	}
	return out
}

var numberAndLetter = regexp.MustCompile(`^(\d+)(\p{L}?)$`)

// gaps are numbers left out of a row that nobody listed: 1 to 4 and 6 to 10
// have a 5, 3a and 3c a 3b. A sheet that takes every second exercise of a
// book has too many for a gap to mean anything.
func gaps(read []ReadQuestion, listed []Listed) []Listed {
	at := map[int]int{}               // number → page
	letters := map[int]map[rune]int{} // number → letter → page
	seen := func(page int, label string) {
		m := numberAndLetter.FindStringSubmatch(sameLabel(label))
		if m == nil {
			return
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n > 1000 {
			return
		}
		at[n] = page
		if m[2] != "" {
			if letters[n] == nil {
				letters[n] = map[rune]int{}
			}
			letters[n][[]rune(m[2])[0]] = page
		}
	}
	for _, r := range read {
		seen(r.Page, r.Label)
	}
	for _, l := range listed {
		seen(l.Page, l.Label)
	}
	var out []Listed
	row := func(have map[int]int, label func(int) string) {
		if len(have) < 2 {
			return
		}
		low, high := math.MaxInt, 0
		for n := range have {
			low, high = min(low, n), max(high, n)
		}
		var absent []Listed
		page := 0
		for n := low; n <= high && high-low < 300; n++ {
			if p, ok := have[n]; ok {
				page = p
			} else {
				absent = append(absent, Listed{Page: page, Label: label(n)})
			}
		}
		if len(absent)*10 <= (high-low+1)*3 || (len(absent) == 1 && high-low == 2) {
			out = append(out, absent...)
		}
	}
	if len(at) >= 4 {
		row(at, strconv.Itoa)
	}
	numbers := make([]int, 0, len(letters))
	for n := range letters {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	for _, n := range numbers {
		have, names := map[int]int{}, map[int]string{}
		latin := true
		for l, page := range letters[n] {
			latin = latin && l >= 'a' && l <= 'z'
			have[int(l)] = page
			for d := rune(0); d < 30; d++ {
				names[int(l+d)] = string(l + d)
			}
		}
		if latin { // а, б, в: another alphabet's row
			row(have, func(l int) string { return strconv.Itoa(n) + names[l] })
		}
	}
	return out
}

// inOrder puts the questions in the order they are listed in, with a place
// for each that is missing, and gives the labels of those in that order.
// before: the PDF's pages before the part.
func inOrder(read []ReadQuestion, listed, lost []Listed, before int) (all []ReadQuestion, missing []string) {
	type placed struct {
		at   float64
		q    ReadQuestion
		lost bool
		page bool // the whole page is lost: no question of its own is missing
	}
	index := map[int]int{} // read → listed
	for i, j := range matched(read, listed) {
		if j >= 0 {
			index[j] = i
		}
	}
	var places []placed
	at := -1.0
	byLabel := map[string]float64{}
	for j, r := range read {
		if i, ok := index[j]; ok {
			at = float64(i)
		} else {
			at += 0.001
		}
		places = append(places, placed{at: at, q: r})
		byLabel[sameLabel(r.Label)] = at
	}
	for n, l := range lost {
		q := ReadQuestion{Type: "grid_in", Label: l.Label, Page: max(l.Page, 1), Unclear: "There seems to be one more question on this page. Copy it in, or leave it out."}
		if l.Lost && l.Label == "" {
			q.Unclear = fmt.Sprintf("Page %d couldn't be read. Copy its questions in, or leave this place out if it has none.", before+l.Page)
		}
		if l.Label != "" {
			q.Unclear = "Question " + l.Label + " couldn't be read. Copy it from the page, or leave it out."
		}
		at := float64(len(listed) + n)
		if len(index) == 0 {
			// The list is only of what is missing: after the pages before.
			at = -1
			for _, p := range places {
				if !p.lost && p.q.Page < l.Page {
					at = max(at, p.at)
				}
			}
			at += 0.0005 + float64(n)*1e-6
		} else if i := slices.Index(listed, l); i >= 0 {
			at = float64(i)
		} else if before, ok := byLabel[beforeLabel(l.Label)]; ok {
			at = before + 0.0005
		}
		byLabel[sameLabel(l.Label)] = at
		places = append(places, placed{at, q, true, l.Lost && l.Label == ""})
	}
	sort.SliceStable(places, func(i, j int) bool { return places[i].at < places[j].at })
	for _, p := range places {
		all = append(all, p.q)
		if p.lost && !p.page {
			missing = append(missing, p.q.Label)
		}
	}
	return all, missing
}

// beforeLabel is the label before one in its row: 4 for 5, 3a for 3b.
func beforeLabel(label string) string {
	m := numberAndLetter.FindStringSubmatch(sameLabel(label))
	switch {
	case m == nil:
		return ""
	case m[2] != "":
		return m[1] + string([]rune(m[2])[0]-1)
	}
	n, _ := strconv.Atoi(m[1])
	return strconv.Itoa(n - 1)
}

// Pictures the text names --------------------------------------------------------------

var figRef = regexp.MustCompile(`!\[([^\]]*)\]\(fig:([^)]*)\)`)

// allFigures makes the list of a question's pictures and the places its text
// has for them agree: one named only in the text would vanish without a word,
// one only in the list would be shown nowhere.
func allFigures(r ReadQuestion) ReadQuestion {
	listed := map[string]bool{}
	for i := range r.Figures {
		r.Figures[i].Name = safeName(r.Figures[i].Name)
		listed[r.Figures[i].Name] = true
	}
	placed := map[string]bool{}
	fix := func(text string) string {
		return figRef.ReplaceAllStringFunc(text, func(m string) string {
			p := figRef.FindStringSubmatch(m)
			name := safeName(p[2])
			if name == "" {
				name = fmt.Sprintf("fig%d", len(r.Figures)+1)
			}
			if !listed[name] {
				listed[name] = true
				r.Figures = append(r.Figures, ReadFigure{Name: name, Alt: p[1], Page: r.Page})
			}
			placed[name] = true
			return "![" + p[1] + "](fig:" + name + ")"
		})
	}
	r.Passage, r.Stem = fix(r.Passage), fix(r.Stem)
	choices := make(map[string]string, len(r.Choices))
	for l, c := range r.Choices {
		choices[l] = fix(c)
	}
	r.Choices = choices
	for _, f := range r.Figures {
		if f.Name != "" && !placed[f.Name] && strings.TrimSpace(r.Stem) != "" {
			placed[f.Name] = true
			r.Stem += "\n\n![" + strings.NewReplacer("[", "", "]", "").Replace(f.Alt) + "](fig:" + f.Name + ")"
		}
	}
	return r
}

// keyByPage reads the PDF's answers a page at a time, where all of them at
// once gave nothing to use. A page that doesn't either is done without: those
// questions are solved twice.
func (s *Importer) keyByPage(ctx context.Context, part []byte, o *Outline) ([]KeyAnswer, error) {
	var all []KeyAnswer
	pages := o.KeyLast - o.KeyFirst + 1
	for p := 1; p <= pages && pages > 1; p++ {
		one, err := s.Tools.Extract(ctx, part, p, p)
		if err != nil {
			return nil, err
		}
		answers, _, err := s.Reader.ReadKey(withAsking(ctx, o.KeyFirst+p-1, true), one, o.Modules)
		if err != nil && stops(ctx, err) {
			return nil, err
		}
		if err != nil {
			s.Log.Warn("homework: done without a page of answers", "page", o.KeyFirst+p-1, "err", err)
		}
		all = append(all, answers...)
	}
	return all, nil
}

// The PDF's own answers -------------------------------------------------------------------

// keyByLabel keeps the PDF's own answers on the questions with the same label
// (in the same part, where both say one). Those with no label go by their
// order, and only where there are as many answers as questions: one missing
// would move all the others.
func (s *Importer) keyByLabel(ctx context.Context, b Book, answers []KeyAnswer) error {
	qs, err := b.Questions(ctx)
	if err != nil {
		return err
	}
	labels, asRead := make([]string, len(answers)), make([]string, len(qs))
	for i, a := range answers {
		labels[i] = a.Label
	}
	for i, x := range qs {
		asRead[i] = x.Label
	}
	labels, sure := aligned(labels, asRead)
	answers = slices.Clone(answers)
	for i := range answers {
		answers[i].Label = labels[i]
	}
	if !sure {
		// Letters of two alphabets that don't agree: better no answer than
		// another question's.
		answers = slices.DeleteFunc(answers, func(a KeyAnswer) bool { r, _ := endLetter(a.Label); return r != 0 })
	}
	// By the whole label, then without a part's letter for what is left.
	for _, by := range []func(string) string{sameLabel, coreLabel} {
		byLabel := map[string][]Question{}
		for _, x := range qs {
			byLabel[by(x.Label)] = append(byLabel[by(x.Label)], x)
		}
		given := map[string][]KeyAnswer{}
		for _, a := range answers {
			given[by(a.Label)] = append(given[by(a.Label)], a)
		}
		for l, all := range given {
			if len(all) != len(byLabel[l]) {
				continue
			}
			for i, a := range all {
				n := byLabel[l][i].Number
				qs = slices.DeleteFunc(qs, func(x Question) bool { return x.Number == n })
				if ans := strings.TrimSpace(a.Answer); ans != "" && len([]rune(ans)) <= s.maxAnswer() {
					if err := b.SetSourceKey(ctx, n, ans); err != nil {
						return err
					}
				}
			}
			answers = slices.DeleteFunc(slices.Clone(answers), func(a KeyAnswer) bool { return by(a.Label) == l })
		}
	}
	return nil
}
