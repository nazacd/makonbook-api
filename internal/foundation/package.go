// Package foundation is the school's course model (spec 41, 42; D62, D63,
// D72), named after its first course, Foundation Math: lessons in units,
// each lesson written as steps of blocks with worked examples, "your turn"
// exercises, class work, homework, a level check, a stop checkpoint per unit
// and a month test per month, and the lesson flow its teachers drive. Every
// course (Foundation, Pre-SAT, Advanced; Math and English) comes from SAT
// MAKON's private curriculum repository as one course package
// (satmakon.package/1) and is loaded with `makonbook foundation import`. It
// is never committed: the repository is public and the content is not.
package foundation

import (
	"encoding/json"
	"fmt"
	"math/big"
	"slices"
	"strings"
)

// PackageSchema is the course package's format, written by the curriculum
// repository's tools/export_course.py (docs/package-schema.md there).
const PackageSchema = "satmakon.package/1"

// CourseID is the Foundation course's id in the API; the old Foundation
// roadmap is "math-foundation" (spec 22) and shares lesson ids with this
// one. The /v1/me/foundation… and teachers' …/foundation… paths are this
// course's (spec 42.4).
const CourseID = "math-foundation-v2"

// OldCourseID is the old Foundation roadmap's id (spec 22). This course
// replaces it: whoever had it (their group's course or their onboarding
// choice) has this one, and while this course is live the roadmaps hide it
// (spec 41.5).
const OldCourseID = "math-foundation"

// Lesson statuses, from the curriculum's lesson files.
var Statuses = []string{"draft", "review", "final"}

// Package is a course package as the exporter writes it.
type Package struct {
	Schema    string                     `json:"schema"`
	Built     Built                      `json:"built"`
	Hash      string                     `json:"hash"`
	Course    CourseInfo                 `json:"course"`
	Countries []Country                  `json:"countries"`
	Units     []Unit                     `json:"units"`
	Tests     []Test                     `json:"tests"`
	Lessons   []Lesson                   `json:"lessons"`
	Sets      map[string]json.RawMessage `json:"sets"`
	Items     map[string]Item            `json:"items"`
	Figures   map[string]string          `json:"figures"`
	Macros    map[string]string          `json:"macros"`
	// Passages are the reading passages exercises name (passage), by id:
	// {id, title?, text, text_ru?}. Optional.
	Passages map[string]json.RawMessage `json:"passages,omitempty"`
}

// Def is the package's course in the registry (course.subject and
// course.level), if it is one.
func (p *Package) Def() (CourseDef, bool) { return Course(p.Course.Subject, p.Course.Level) }

// Built says where a package comes from.
type Built struct {
	Commit     string `json:"commit"`
	CommitDate string `json:"commit_date"`
	Dirty      bool   `json:"dirty"` // made from a working tree with uncommitted changes
	Tool       string `json:"tool"`
}

// CourseInfo is the course as a whole.
type CourseInfo struct {
	ID             string   `json:"id"`
	Subject        string   `json:"subject"`
	Level          string   `json:"level"`
	Title          string   `json:"title"`
	Weeks          int      `json:"weeks"`
	LessonsPerWeek int      `json:"lessons_per_week"`
	Books          []string `json:"books"`
	Lessons        int      `json:"lessons"`
	Units          int      `json:"units"`
	Minutes        int      `json:"minutes"`
	Exercises      int      `json:"exercises"`
}

// Country is a stretch of the route.
type Country struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Units []string `json:"units"`
}

// Unit is a university stop with its lessons and its checkpoint.
type Unit struct {
	ID         string   `json:"id"`
	Number     int      `json:"number"`
	Week       int      `json:"week"`
	Month      int      `json:"month"`
	Book       string   `json:"book"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Stop       Stop     `json:"stop"`
	Lessons    []string `json:"lessons"`
	Checkpoint Check    `json:"checkpoint"`
}

// Stop is the university a unit is set at.
type Stop struct {
	University string `json:"university"`
	City       string `json:"city"`
	Country    string `json:"country"`
}

// Check is a list of exercises with a pass mark (a fraction, 0.8).
type Check struct {
	Items []string `json:"items"`
	Pass  float64  `json:"pass"`
}

// Test is a month test.
type Test struct {
	ID          string   `json:"id"`
	Month       int      `json:"month"`
	Book        string   `json:"book"`
	AfterLesson string   `json:"after_lesson"`
	Items       []string `json:"items"`
	Pass        float64  `json:"pass"`
}

// Lesson is one lesson: the outline's plan and the written lesson.
type Lesson struct {
	ID            string                     `json:"id"`
	Number        int                        `json:"number"`
	Unit          string                     `json:"unit"`
	Week          int                        `json:"week"`
	Title         string                     `json:"title"`
	Minutes       int                        `json:"minutes"`
	Pace          string                     `json:"pace"`
	Status        string                     `json:"status"`
	SATSkills     []string                   `json:"sat_skills"`
	Prerequisites []string                   `json:"prerequisites"`
	Objectives    []string                   `json:"objectives"`
	Steps         []Step                     `json:"steps"`
	Practice      Practice                   `json:"practice"`
	Content       json.RawMessage            `json:"content"`
	Reveal        map[string]json.RawMessage `json:"reveal"`
	Teacher       json.RawMessage            `json:"teacher"`
}

// Step is a step of a lesson in the outline: its sets, worked examples and
// "your turn" exercises.
type Step struct {
	Title    string     `json:"title"`
	Sets     []SetRange `json:"sets"`
	Examples []string   `json:"examples"`
	Try      []string   `json:"try"`
}

// SetRange is a set of the book, or a part of it (exercises from–to).
type SetRange struct {
	ID   string `json:"id"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

// Practice is a lesson's practice: lists of item ids.
type Practice struct {
	WarmUp        []string `json:"warm_up"`
	Classwork     []string `json:"classwork"`
	HomeworkCore  []string `json:"homework_core"`
	HomeworkExtra []string `json:"homework_extra"`
	LevelCheck    Check    `json:"level_check"`
}

// Item is an exercise of the bank. Only the fields of ItemStudent may go to
// a student before they answer; Answer… come with the answer; Note is for
// teachers; Sym is the machine check and never leaves the server.
type Item struct {
	ItemStudent
	Answer          string          `json:"answer"`
	AnswerFigure    string          `json:"answer_figure,omitempty"`
	AnswerCorrected string          `json:"answer_corrected,omitempty"`
	Verified        string          `json:"verified,omitempty"`
	Note            string          `json:"note,omitempty"`
	Sym             json.RawMessage `json:"sym,omitempty"`
	// Fast is, per answer part, the expected value as an exact rational
	// ("-3/4") or null: the API's fast path marks such a part itself.
	// Server only, like Sym; absent in packages made before marking.
	Fast []*string `json:"fast,omitempty"`
	// Key is a multiple choice exercise's right letter; Accepted a grid-in
	// exercise's accepted answers (numbers, compared exactly). Server only.
	Key      string   `json:"key,omitempty"`
	Accepted []string `json:"accepted,omitempty"`
}

// ItemStudent is the exercise as printed: what a student may see.
type ItemStudent struct {
	ID         string `json:"id"`
	Set        string `json:"set"`
	Number     int    `json:"number"`
	Page       int    `json:"page"`
	Difficulty string `json:"difficulty"`
	Check      string `json:"check"` // auto, or teacher (marked by a person)
	Problem    string `json:"problem"`
	Text       string `json:"text,omitempty"`
	TextRU     string `json:"text_ru,omitempty"`
	Figure     string `json:"figure,omitempty"`
	Lesson     string `json:"lesson,omitempty"`
	Step       int    `json:"step,omitempty"`
	Excluded   string `json:"excluded,omitempty"`
	// Form is what the answer must look like (value, expand, factor, …:
	// Forms); Input the answer's fields. Absent in packages made before
	// marking: such an item cannot be practised.
	Form  string `json:"form,omitempty"`
	Input *Input `json:"input,omitempty"`
	// Choices are a multiple choice exercise's options, in order; Passage
	// names the reading passage the exercise is about (Package.Passages).
	Choices []Choice `json:"choices,omitempty"`
	Passage string   `json:"passage,omitempty"`
}

// Choice is an option of a multiple choice exercise: its letter (A, B…)
// and its text (LaTeX in \( \) as everywhere), with a figure if it has one.
type Choice struct {
	Letter string `json:"letter"`
	Text   string `json:"text"`
	Figure string `json:"figure,omitempty"`
}

// Input is an item's answer fields: one part per machine check
// (docs/marking.md section 2 in the curriculum repository).
type Input struct {
	Parts []InputPart `json:"parts"`
}

// InputPart is one answer field: its kind chooses the help and the keys;
// label names it when there are several; vars are the letters the keyboard
// offers.
type InputPart struct {
	Kind  string   `json:"kind"`
	Label string   `json:"label,omitempty"`
	Vars  []string `json:"vars,omitempty"`
}

// Forms are the answer forms a set or an item may ask for.
var Forms = []string{"value", "expand", "factor", "reduce", "simplify", "solutions", "interval", "pairs", "line", "free"}

// InputKinds are the kinds of answer field.
var InputKinds = []string{"number", "expression", "solutions", "interval", "pairs", "values", "line", "points", "sign", "yesno", "self",
	KindMCQ, KindGridIn}

// KindSelf is the field of an item a person marks (check: teacher): the
// student compares with the answer and says whether they got it.
const KindSelf = "self"

// KindMCQ is a multiple choice exercise's field (one letter of its
// choices); KindGridIn a grid-in's (one number: an integer, a decimal or a
// fraction). Both are marked in Go, never by the marker (spec 42.2).
const (
	KindMCQ    = "mcq"
	KindGridIn = "grid_in"
)

// ItemAnswer is an item's answer: shown with the answer.
type ItemAnswer struct {
	Answer          string `json:"answer"`
	AnswerFigure    string `json:"answer_figure,omitempty"`
	AnswerCorrected string `json:"answer_corrected,omitempty"`
	Verified        string `json:"verified,omitempty"`
}

// answer is an item's answer part.
func (it Item) answer() ItemAnswer {
	return ItemAnswer{Answer: it.Answer, AnswerFigure: it.AnswerFigure, AnswerCorrected: it.AnswerCorrected, Verified: it.Verified}
}

// ParsePackage reads a course package.
func ParsePackage(data []byte) (*Package, error) {
	p := new(Package)
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("not a course package: %w", err)
	}
	return p, nil
}

// InvalidError lists everything wrong with a package.
type InvalidError struct{ Problems []string }

func (e *InvalidError) Error() string {
	return fmt.Sprintf("the course package has %d problem(s):\n  %s", len(e.Problems), strings.Join(e.Problems, "\n  "))
}

// ImportOptions say what an import accepts.
type ImportOptions struct {
	MinStatus  string // the lowest lesson status taken: draft, review or final
	AllowDirty bool   // accept a package made from uncommitted changes
}

// Validate lists the package's problems: everything named must exist, the
// route must hold every unit once and in order, lessons must be numbered
// 1…n, pass marks must be fractions, and each lesson's status must be at
// least opts.MinStatus.
func (p *Package) Validate(opts ImportOptions) []string {
	var out []string
	bad := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	if p.Schema != PackageSchema {
		bad("schema is %q, not %q", p.Schema, PackageSchema)
		return out
	}
	if len(p.Hash) != 64 {
		bad("hash is missing")
	}
	if p.Built.Commit == "" {
		bad("built.commit is missing")
	}
	if p.Built.Dirty && !opts.AllowDirty {
		bad("the package was made from uncommitted changes (allow it with --allow-dirty, for testing only)")
	}
	minRank := slices.Index(Statuses, opts.MinStatus)
	if minRank < 0 {
		bad("unknown lowest status %q", opts.MinStatus)
	}
	if _, ok := p.Def(); !ok {
		bad("course: subject %q and level %q are not a course of the school (subjects %s; levels %s)",
			p.Course.Subject, p.Course.Level, strings.Join(Subjects, ", "), strings.Join(Levels, ", "))
	}
	if len(p.Lessons) == 0 || len(p.Units) == 0 {
		bad("no lessons or no units")
		return out
	}
	item := func(id, where string) {
		if _, ok := p.Items[id]; !ok {
			bad("%s: item %s is not in the package", where, id)
		}
	}
	pass := func(v float64, where string) {
		if v <= 0 || v > 1 {
			bad("%s: pass mark %v is not a fraction above 0", where, v)
		}
	}
	lessons := map[string]*Lesson{}
	for i := range p.Lessons {
		l := &p.Lessons[i]
		where := "lesson " + l.ID
		if _, dup := lessons[l.ID]; dup || l.ID == "" {
			bad("%s: the id is empty or used twice", where)
		}
		lessons[l.ID] = l
		if l.Number != i+1 {
			bad("%s: number %d, expected %d", where, l.Number, i+1)
		}
		rank := slices.Index(Statuses, l.Status)
		switch {
		case rank < 0:
			bad("%s: unknown status %q", where, l.Status)
		case minRank >= 0 && rank < minRank:
			bad("%s: status %q is below %q (allow it with --min-status %s)", where, l.Status, opts.MinStatus, l.Status)
		}
		if l.Title == "" || l.Minutes <= 0 || len(l.Steps) == 0 {
			bad("%s: no title, minutes or steps", where)
		}
		if !json.Valid(l.Content) || !json.Valid(l.Teacher) || len(l.Content) < 2 || len(l.Teacher) < 2 {
			bad("%s: content or teacher notes missing", where)
		}
		tries := map[string]bool{}
		for n, st := range l.Steps {
			for _, id := range st.Examples {
				item(id, fmt.Sprintf("%s step %d", where, n+1))
			}
			for _, id := range st.Try {
				item(id, fmt.Sprintf("%s step %d", where, n+1))
				tries[id] = true
			}
		}
		for id := range l.Reveal {
			if !tries[id] {
				bad("%s: reveal holds %s, which is not a 'your turn' item of the lesson", where, id)
			}
		}
		pr := l.Practice
		for _, list := range [][]string{pr.WarmUp, pr.Classwork, pr.HomeworkCore, pr.HomeworkExtra, pr.LevelCheck.Items} {
			for _, id := range list {
				item(id, where+" practice")
			}
		}
		if len(pr.LevelCheck.Items) == 0 {
			bad("%s: no level check", where)
		}
		pass(pr.LevelCheck.Pass, where+" level check")
		for _, src := range figureRefs(l.Content) {
			if _, ok := p.Figures[src]; !ok {
				bad("%s: figure %s is not in the package", where, src)
			}
		}
	}
	units := map[string]bool{}
	inUnit := map[string]string{}
	for i, u := range p.Units {
		where := "unit " + u.ID
		if units[u.ID] {
			bad("%s: used twice", where)
		}
		units[u.ID] = true
		if u.Number != i+1 {
			bad("%s: number %d, expected %d", where, u.Number, i+1)
		}
		for _, lid := range u.Lessons {
			l, ok := lessons[lid]
			switch {
			case !ok:
				bad("%s: lesson %s is not in the package", where, lid)
			case l.Unit != u.ID:
				bad("%s: lesson %s says its unit is %s", where, lid, l.Unit)
			}
			if o, dup := inUnit[lid]; dup {
				bad("%s: lesson %s is also in %s", where, lid, o)
			}
			inUnit[lid] = u.ID
		}
		for _, id := range u.Checkpoint.Items {
			item(id, where+" checkpoint")
		}
		pass(u.Checkpoint.Pass, where+" checkpoint")
	}
	for id := range lessons {
		if _, ok := inUnit[id]; !ok {
			bad("lesson %s is in no unit", id)
		}
	}
	var route []string
	for _, c := range p.Countries {
		route = append(route, c.Units...)
	}
	var order []string
	for _, u := range p.Units {
		order = append(order, u.ID)
	}
	if !slices.Equal(route, order) {
		bad("the countries must list every unit once, in the units' order")
	}
	for _, t := range p.Tests {
		where := "test " + t.ID
		if _, ok := lessons[t.AfterLesson]; !ok {
			bad("%s: lesson %s is not in the package", where, t.AfterLesson)
		}
		for _, id := range t.Items {
			item(id, where)
		}
		pass(t.Pass, where)
	}
	for id, it := range p.Items {
		if it.ID != id {
			bad("item %s: its id is %q", id, it.ID)
		}
		if _, ok := p.Sets[it.Set]; !ok {
			bad("item %s: set %s is not in the package", id, it.Set)
		}
		figs := []string{it.Figure, it.AnswerFigure}
		for _, c := range it.Choices {
			figs = append(figs, c.Figure)
		}
		for _, f := range figs {
			if _, ok := p.Figures[f]; f != "" && !ok {
				bad("item %s: figure %s is not in the package", id, f)
			}
		}
		if _, ok := p.Passages[it.Passage]; it.Passage != "" && !ok {
			bad("item %s: passage %s is not in the package", id, it.Passage)
		}
		for _, problem := range it.answerProblems() {
			bad("item %s: %s", id, problem)
		}
	}
	for id, raw := range p.Passages {
		var ps struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		}
		if json.Unmarshal(raw, &ps) != nil || ps.ID != id || strings.TrimSpace(ps.Text) == "" {
			bad("passage %s: not an object with its id and a text", id)
		}
	}
	for id, raw := range p.Sets {
		var set struct {
			AnswerForm *string `json:"answer_form"`
		}
		if json.Unmarshal(raw, &set) != nil {
			bad("set %s: not an object", id)
		} else if set.AnswerForm != nil && !slices.Contains(Forms, *set.AnswerForm) {
			bad("set %s: unknown answer_form %q", id, *set.AnswerForm)
		}
	}
	slices.Sort(out)
	return out
}

// answerProblems checks an item's answer fields: a known form, known kinds,
// one part per machine check, a self part exactly for items a person marks,
// and a fast value (a rational, or null) per part. An item without input
// (a package made before marking) has none.
func (it Item) answerProblems() []string {
	var out []string
	if it.Form != "" && !slices.Contains(Forms, it.Form) {
		out = append(out, fmt.Sprintf("unknown form %q", it.Form))
	}
	if it.Input == nil {
		if len(it.Fast) > 0 {
			out = append(out, "fast without input")
		}
		if len(it.Choices) > 0 || it.Key != "" || len(it.Accepted) > 0 {
			out = append(out, "choices, key or accepted without input")
		}
		return out
	}
	parts := it.Input.Parts
	if goKind := it.goMarked(); goKind != "" || len(it.Choices) > 0 || it.Key != "" || len(it.Accepted) > 0 {
		return append(out, it.goProblems(goKind)...)
	}
	if want := it.checks(); len(parts) != want {
		out = append(out, fmt.Sprintf("input has %d part(s), the machine check %d", len(parts), want))
	}
	self := 0
	for _, part := range parts {
		if !slices.Contains(InputKinds, part.Kind) {
			out = append(out, fmt.Sprintf("unknown input kind %q", part.Kind))
		}
		if part.Kind == KindSelf {
			self++
		}
	}
	teacher := it.Check == "teacher"
	switch {
	case teacher && (self != 1 || len(parts) != 1):
		out = append(out, "an item a person marks must have one self part")
	case !teacher && self > 0:
		out = append(out, "a self part on an item the machine marks")
	case !teacher && it.Form == "":
		out = append(out, "input without a form")
	}
	if len(it.Fast) > 0 {
		if len(it.Fast) != len(parts) {
			out = append(out, fmt.Sprintf("fast has %d entries for %d part(s)", len(it.Fast), len(parts)))
		}
		for _, v := range it.Fast {
			if v == nil {
				continue
			}
			if _, ok := new(big.Rat).SetString(*v); !ok {
				out = append(out, fmt.Sprintf("fast value %q is not a rational", *v))
			}
		}
	}
	return out
}

// goMarked is the kind of an item marked in Go (mcq or grid_in), or "".
func (it ItemStudent) goMarked() string {
	if it.Input != nil {
		for _, p := range it.Input.Parts {
			if p.Kind == KindMCQ || p.Kind == KindGridIn {
				return p.Kind
			}
		}
	}
	return ""
}

// goProblems checks a multiple choice or grid-in item: one field; a
// multiple choice one has two or more choices with distinct letters and a
// key among them; a grid-in one has accepted numbers. Neither is marked by a
// person nor has a machine check or fast values.
func (it Item) goProblems(kind string) []string {
	var out []string
	if len(it.Input.Parts) != 1 {
		out = append(out, "a multiple choice or grid-in item has exactly one input part")
	}
	if it.Check == "teacher" {
		out = append(out, "a multiple choice or grid-in item is marked by the machine")
	}
	if (len(it.Sym) > 0 && string(it.Sym) != "null") || len(it.Fast) > 0 {
		out = append(out, "a multiple choice or grid-in item has no sym or fast")
	}
	switch kind {
	case KindMCQ:
		letters := map[string]bool{}
		for _, c := range it.Choices {
			if c.Letter == "" || len(c.Letter) > 2 || letters[c.Letter] || strings.TrimSpace(c.Text) == "" && c.Figure == "" {
				out = append(out, fmt.Sprintf("choice %q: a letter (once) and a text or figure", c.Letter))
			}
			letters[c.Letter] = true
		}
		if len(it.Choices) < 2 {
			out = append(out, "a multiple choice item needs two choices or more")
		}
		if !letters[it.Key] {
			out = append(out, fmt.Sprintf("key %q is not one of the choices' letters", it.Key))
		}
		if len(it.Accepted) > 0 {
			out = append(out, "accepted on a multiple choice item")
		}
	case KindGridIn:
		if len(it.Accepted) == 0 {
			out = append(out, "a grid-in item needs its accepted answers")
		}
		for _, a := range it.Accepted {
			if _, ok := gridNumber(a); !ok {
				out = append(out, fmt.Sprintf("accepted %q is not a number", a))
			}
		}
		if len(it.Choices) > 0 || it.Key != "" {
			out = append(out, "choices or key on a grid-in item")
		}
	default:
		out = append(out, "choices, key or accepted without an mcq or grid_in input")
	}
	return out
}

// checks is how many machine checks an item has: a list of sym checks, one
// check, or (no sym) one.
func (it Item) checks() int {
	var list []json.RawMessage
	if len(it.Sym) > 0 && json.Unmarshal(it.Sym, &list) == nil {
		return len(list)
	}
	return 1
}

// Markable says whether an item can be practised: it has answer fields (a
// package made before marking has none).
func (it ItemStudent) Markable() bool {
	return it.Input != nil && len(it.Input.Parts) > 0 && (it.Form != "" || it.Input.Parts[0].Kind == KindSelf || it.goMarked() != "")
}

// figureRefs lists the src of every figure block in a lesson's content.
func figureRefs(content json.RawMessage) []string {
	var doc any
	if json.Unmarshal(content, &doc) != nil {
		return nil
	}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch v := x.(type) {
		case map[string]any:
			if v["type"] == "figure" {
				if src, ok := v["src"].(string); ok {
					out = append(out, src)
				}
			}
			for _, c := range v {
				walk(c)
			}
		case []any:
			for _, c := range v {
				walk(c)
			}
		}
	}
	walk(doc)
	slices.Sort(out)
	return slices.Compact(out)
}
