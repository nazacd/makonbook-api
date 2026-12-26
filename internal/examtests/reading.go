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
			s.Log.Warn("homework: pages not looked at again", "first", first, "last", last, "err", err)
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
	return ctx.Err() != nil || errors.Is(err, ErrStop) || errors.Is(err, ErrAway)
}

// readPart reads a part of a homework: page by page, then what a second count
// says is missing. missing are the labels of what still isn't there; each has
// its place among the questions, for the teacher to copy in.
func (s *Importer) readPart(ctx context.Context, part []byte, subject string, index int, m OutlineModule, st *partRead, room int, keep func(pages int) error) (read []ReadQuestion, missing []string, err error) {
	pages := m.Last - m.First + 1
	base := ReadInput{Subject: subject, Module: index + 1, Title: strings.TrimSpace(m.Title), Pages: pages, Questions: m.Questions}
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
	// The first page alone, so that the others find the PDF kept.
	if len(asks) > 0 {
		if err := s.ask(ctx, part, asks[:1], &spent, onPage); err != nil {
			return nil, nil, err
		}
		if err := s.ask(ctx, part, asks[1:], &spent, onPage); err != nil {
			return nil, nil, err
		}
	}
	sort.SliceStable(st.Read, func(i, j int) bool { return st.Read[i].Page < st.Read[j].Page })
	st.Read = noDoubles(st.Read)
	if s.MaxQuestions > 0 && len(st.Read) > room {
		return nil, nil, &ImportError{Code: ImportTooMany, Message: fmt.Sprintf("the PDF has more than %d questions", s.MaxQuestions)}
	}

	if !st.Counted {
		listed, _, err := s.Counter.Count(ctx, part, CountInput{Subject: subject, Pages: pages})
		if err != nil {
			if stops(ctx, err) {
				return nil, nil, err
			}
			s.Log.Warn("homework: not counted again", "part", index+1, "err", err)
		}
		st.Counted, st.Listed = true, listed
		if err := keep(pages); err != nil {
			return nil, nil, err
		}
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
		if len(in.Labels) == 0 || slices.Contains(st.Again, p) {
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
	}); err != nil {
		return nil, nil, err
	}

	lost := append(notRead(st.Read, st.Listed), gaps(st.Read, st.Listed)...)
	got := wholeCount(st.Read)
	if seen := len(st.Read) + len(lost); got == 0 || got*100 < seen*s.readWhole() {
		short := s.short(st.Read, seen)
		*st = partRead{} // tried again, all of it is
		return nil, nil, &ImportError{Code: ImportUnread, Message: fmt.Sprintf("Pages %d to %d: %s", m.First, m.Last, short)}
	}
	read, missing = inOrder(st.Read, st.Listed, lost)
	return read, missing, nil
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

// sameLabel writes a label in one way: "3 a)", "3.a" and "3a" are 3a, "№ 7."
// is 7, "Exercise 4" is 4, "2.1" stays 2.1.
func sameLabel(s string) string {
	runs := labelRE.FindAllString(strings.ToLower(s), -1)
	digits := slices.ContainsFunc(runs, func(r string) bool { return r[0] >= '0' && r[0] <= '9' })
	out, last := "", false
	for _, r := range runs {
		number := r[0] >= '0' && r[0] <= '9'
		if !number && digits && len([]rune(r)) > 2 {
			continue // a word beside the number
		}
		if number && last {
			out += "."
		}
		out, last = out+r, number
	}
	return out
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

// matched pairs each listed question with one that was read, by page and
// label, else by label a page away: the index in read, or -1.
func matched(read []ReadQuestion, listed []Listed) []int {
	out := make([]int, len(listed))
	used := make([]bool, len(read))
	for i := range out {
		out[i] = -1
	}
	for _, far := range []int{0, 1} {
		for i, l := range listed {
			if out[i] >= 0 {
				continue
			}
			for j, r := range read {
				if !used[j] && abs(r.Page-l.Page) <= far && sameLabel(r.Label) == sameLabel(l.Label) {
					out[i], used[j] = j, true
					break
				}
			}
		}
	}
	// One with no label may have been given one by the other look.
	for i, l := range listed {
		if out[i] >= 0 {
			continue
		}
		for j, r := range read {
			if !used[j] && r.Page == l.Page && (r.Label == "" || l.Label == "") {
				out[i], used[j] = j, true
				break
			}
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
		for l, page := range letters[n] {
			have[int(l)] = page
			for d := rune(0); d < 30; d++ {
				names[int(l+d)] = string(l + d)
			}
		}
		row(have, func(l int) string { return strconv.Itoa(n) + names[l] })
	}
	return out
}

// inOrder puts the questions in the order they are listed in, with a place
// for each that is missing, and gives the labels of those in that order.
func inOrder(read []ReadQuestion, listed, lost []Listed) (all []ReadQuestion, missing []string) {
	type placed struct {
		at   float64
		q    ReadQuestion
		lost bool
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
		if l.Label != "" {
			q.Unclear = "Question " + l.Label + " couldn't be read. Copy it from the page, or leave it out."
		}
		at := float64(len(listed) + n)
		if i := slices.Index(listed, l); i >= 0 {
			at = float64(i)
		} else if before, ok := byLabel[beforeLabel(l.Label)]; ok {
			at = before + 0.0005
		}
		byLabel[sameLabel(l.Label)] = at
		places = append(places, placed{at, q, true})
	}
	sort.SliceStable(places, func(i, j int) bool { return places[i].at < places[j].at })
	for _, p := range places {
		all = append(all, p.q)
		if p.lost {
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
	byLabel := map[string][]Question{}
	for _, x := range qs {
		l := sameLabel(x.Label)
		byLabel[l] = append(byLabel[l], x)
	}
	given := map[string][]KeyAnswer{}
	for _, a := range answers {
		l := sameLabel(a.Label)
		given[l] = append(given[l], a)
	}
	for l, all := range given {
		if len(all) != len(byLabel[l]) {
			continue
		}
		for i, a := range all {
			ans := strings.TrimSpace(a.Answer)
			if ans == "" || len([]rune(ans)) > s.maxAnswer() {
				continue
			}
			if err := b.SetSourceKey(ctx, byLabel[l][i].Number, ans); err != nil {
				return err
			}
		}
	}
	return nil
}
