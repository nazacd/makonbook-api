package foundation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
)

// Homework done in the app (spec 43.1; the curriculum's workflow plan,
// section 4). A lesson's core homework is done in the app when:
//
//  1. every exercise is final;
//  2. every mistake is revised: its solution opened, and gone over with Mako
//     (one explanation of that exercise, grounded on it, its answer and the
//     lesson's hints and solutions of its set);
//  3. three similar problems are right for each mistake: exercises of the
//     same set (so the same topic), never harder, unseen, never one the
//     course names anywhere (lc.reserved) nor one of an extra stop of the
//     student's groups, one at a time until three are right (chooseSimilar
//     holds the order they are given in, and what happens when they run out).
//
// A mistake is an exercise whose first final result (over the student's core
// homework attempts of the lesson) is wrong after its two tries; an exercise
// a person marks (self-checked) is never a mistake. When no similar problem
// is left at all, the mistake counts as done (exhausted), so nobody is ever
// stuck; how many were right stays visible.
//
// Mako is needed only where he is: for an enrolled student while he is set
// up (mako_required); otherwise a mistake is revised once its solution is
// opened. So it is, too, when the student asked him and he couldn't answer
// (out of reach, or the school's day used up: asked), and for a student who
// doesn't let the AI read what they write (spec 44.1).

// KindHomeworkSimilar is a similar problem's attempt: one exercise, place
// "<lesson>/<mistake>". Started by the revision (Similar), never by POST
// …/attempts; checked as any own-pace exercise.
const KindHomeworkSimilar = "homework_similar"

// SimilarNeeded similar problems are right for each mistake.
const SimilarNeeded = 3

// Errors of the revision.
var (
	ErrSimilarDone      = errors.New("three similar problems are right already")
	ErrTutorLimit       = errors.New("your questions to Mako are used up for today")
	ErrSimilarOpen      = errors.New("finish the practice you have open with the last similar problems first")
	ErrTutorBusy        = errors.New("the tutor is very busy today; try again tomorrow")
	ErrTutorUnavailable = errors.New("the tutor isn't available just now")
)

// TutorLimitError is ErrTutorLimit with when the student may go on.
type TutorLimitError struct{ Next time.Time }

func (e *TutorLimitError) Error() string { return ErrTutorLimit.Error() }

// Is makes errors.Is(err, ErrTutorLimit) true.
func (e *TutorLimitError) Is(target error) bool { return target == ErrTutorLimit }

// SimilarOpenError is ErrSimilarOpen with the open attempt: another
// mistake's similar problem (place "<lesson>/<mistake>"), or other practice.
type SimilarOpenError struct{ Attempt, Kind, Place string }

func (e *SimilarOpenError) Error() string { return ErrSimilarOpen.Error() }

// Is makes errors.Is(err, ErrSimilarOpen) true.
func (e *SimilarOpenError) Is(target error) bool { return target == ErrSimilarOpen }

// Explainer is Mako on a course's exercise (internal/tutor): one explanation
// of a homework mistake, kept, with the tutor's limits and logging. The
// errors it returns are a TutorLimitError, ErrTutorBusy, ErrTutorUnavailable or
// ErrEnrolledOnly (or anything else, a 500).
type Explainer interface {
	On() bool
	// NextAt is when the student may ask again, their day's messages used
	// up; nil when they may ask now.
	NextAt(ctx context.Context, student int32) (*time.Time, error)
	Explain(ctx context.Context, r ExplainRequest) (Explanation, error)
}

// ExplainRequest is a mistake as Mako is told it.
type ExplainRequest struct {
	Student    int32
	Registered bool
	Course     string
	Subject    string // math, english
	Item       string
	Lesson     string // "Lesson 3: Ratios"
	Set        string // the set's instruction
	Problem    string
	Choices    map[string]string
	Answer     string // the book's answer (answer_corrected when there is one)
	Typed      []string
	Grounding  string // the lesson's worked examples, hints and solutions of the same set
	Difficulty string
}

// Explanation is Mako's explanation and the thread it is kept in.
type Explanation struct {
	ThreadID string
	Text     string
}

// WithExplainer lets Mako explain homework mistakes.
func (s *Service) WithExplainer(e Explainer) *Service { s.explainer = e; return s }

// makoOn says whether Mako explains mistakes now.
func (s *Service) makoOn() bool { return s.explainer != nil && s.explainer.On() }

// makoFor says whom of these students Mako explains mistakes to: not those
// who don't let the AI read what they write (spec 44.1). Their mistakes are
// revised by the solution alone.
func (s *Service) makoFor(ctx context.Context, students ...int32) (func(int32) bool, error) {
	if !s.makoOn() {
		return func(int32) bool { return false }, nil
	}
	refused, err := permissions.AIRefusedAmong(ctx, s.pool, people.KindStudent, students)
	if err != nil {
		return nil, err
	}
	return func(id int32) bool { return !refused[id] }, nil
}

// KeepRevised is for a student who lets the AI read what they write again: a
// mistake that was revised by its solution alone stays revised, as when Mako
// was asked and couldn't answer (asked_at), so no homework done meanwhile
// opens again.
func (s *Service) KeepRevised(ctx context.Context, tx pgx.Tx, student int32) error {
	return foundationdb.New(tx).KeepRevised(ctx, student)
}

// HomeworkProgress is a student's core homework of a lesson, by the rule.
type HomeworkProgress struct {
	Final       int `json:"final"`
	Total       int `json:"total"`
	Mistakes    int `json:"mistakes"`
	Revised     int `json:"revised"`      // solution opened, and explained (or asked and Mako couldn't, or Mako not needed)
	SimilarDone int `json:"similar_done"` // three similar right, or none left
	Done        int `json:"done"`         // both: mistakes done with
	// SimilarRight: per mistake, the similar problems right so far.
	SimilarRight map[string]int `json:"similar_right"`
	// Exhausted: the mistakes no similar problem is left for, short of
	// three right (they count as done; SimilarRight says how many were).
	Exhausted    []string `json:"exhausted"`
	DoneInApp    bool     `json:"done_in_app"`
	MakoRequired bool     `json:"mako_required"`
}

// Mistake is one mistake and where its revision is.
type Mistake struct {
	Item           string   `json:"item"`
	Parts          []string `json:"parts"` // what the student typed last
	SolutionOpened bool     `json:"solution_opened"`
	Explained      bool     `json:"explained"`
	// Asked: Mako was asked and couldn't answer; the solution is the
	// revision then (asking again later may still get his explanation).
	Asked         bool    `json:"asked"`
	Revised       bool    `json:"revised"`
	SimilarRight  int     `json:"similar_right"`
	SimilarNeeded int     `json:"similar_needed"`
	SimilarTried  int     `json:"similar_tried"`
	Exhausted     bool    `json:"exhausted"` // no similar problem left: counts as done
	Done          bool    `json:"done"`
	AttemptID     *string `json:"attempt_id"` // the similar problem open now
}

func similarPlace(lesson, item string) string { return lesson + "/" + item }

// coreMistake: a final exercise that ended wrong after its tries (a
// self-checked one has no tries, so never counts).
func coreMistake(x *itemState) bool {
	return x != nil && x.Final && x.Result != marker.Right && x.Tries >= OwnPaceTries
}

// mistakeItems are a lesson's mistakes, in the homework's order.
func (st *standing) mistakeItems(lessonID string) []string {
	var out []string
	for _, id := range st.lc.metas[lessonID].Practice.HomeworkCore {
		if coreMistake(st.coreFirst[lessonID][id]) {
			out = append(out, id)
		}
	}
	return out
}

// mistake is a mistake's revision.
func (st *standing) mistake(lessonID, item string) Mistake {
	m := Mistake{Item: item, SimilarNeeded: SimilarNeeded, Parts: []string{}}
	if x := st.coreFirst[lessonID][item]; x != nil && x.Parts != nil {
		m.Parts = x.Parts
	}
	rev, ok := st.revisions[similarPlace(lessonID, item)]
	if ok {
		m.SolutionOpened, m.Explained, m.Asked, m.Exhausted = rev.SolutionOpenedAt.Valid, rev.ExplainedAt.Valid, rev.AskedAt.Valid, rev.ExhaustedAt.Valid
	}
	m.Revised = m.SolutionOpened && (m.Explained || m.Asked || !st.makoRequired)
	for _, a := range st.similar[similarPlace(lessonID, item)] {
		if !a.finished() {
			id := uuidString(a.ID)
			m.AttemptID = &id
			continue
		}
		m.SimilarTried++
		for _, id := range a.ItemIds {
			if a.items[id].Result == marker.Right {
				m.SimilarRight++
			}
		}
	}
	m.Done = m.Revised && (m.SimilarRight >= SimilarNeeded || m.Exhausted)
	return m
}

// homework is the lesson's core homework by the rule.
func (st *standing) homework(lessonID string) HomeworkProgress {
	lp := st.lessons[lessonID]
	hp := HomeworkProgress{Total: lp.HomeworkCore.Total, Final: lp.HomeworkCore.Final, MakoRequired: st.makoRequired,
		SimilarRight: map[string]int{}, Exhausted: []string{}}
	for _, id := range st.mistakeItems(lessonID) {
		m := st.mistake(lessonID, id)
		hp.Mistakes++
		hp.SimilarRight[id] = m.SimilarRight
		if m.Revised {
			hp.Revised++
		}
		if m.SimilarRight >= SimilarNeeded || m.Exhausted {
			hp.SimilarDone++
		}
		if m.Done {
			hp.Done++
		}
		if m.Exhausted && m.SimilarRight < SimilarNeeded {
			hp.Exhausted = append(hp.Exhausted, id)
		}
	}
	hp.DoneInApp = hp.Total > 0 && hp.Final == hp.Total && hp.Revised == hp.Mistakes && hp.SimilarDone == hp.Mistakes
	return hp
}

// setRevisions lays a student's revisions over the standing and fills each
// lesson's homework. makoRequired: Mako explains mistakes for this student.
func (st *standing) setRevisions(revs []foundationdb.FoundationRevision, makoRequired bool) {
	st.revisions = map[string]foundationdb.FoundationRevision{}
	for _, r := range revs {
		st.revisions[similarPlace(r.LessonID, r.ItemID)] = r
	}
	st.makoRequired = makoRequired
	for id, lp := range st.lessons {
		lp.Homework = st.homework(id)
	}
}

// HomeworkView is a lesson's homework revision for its student.
type HomeworkView struct {
	Course   string           `json:"course"`
	Lesson   string           `json:"lesson"`
	Version  int32            `json:"version"`
	Progress HomeworkProgress `json:"progress"`
	Mistakes []Mistake        `json:"mistakes"`
	// MakoNextAt: the student's own daily limit is used up, and when they
	// can ask Mako again; null when they can now (or Mako isn't for them).
	MakoNextAt *time.Time                 `json:"mako_next_at"`
	Items      map[string]ItemView        `json:"items"` // the mistakes' exercises, with their answers
	Sets       map[string]json.RawMessage `json:"sets"`
	Figures    map[string]string          `json:"figures"`
	Passages   map[string]json.RawMessage `json:"passages"`
}

// revision reads a student's standing in a course for the revision of a
// lesson's homework (its own work: whatever the lesson's lock now).
func (s *Service) revision(ctx context.Context, who Who, course, lessonID string) (*liveCourse, *standing, error) {
	if who.Kind != people.KindStudent {
		return nil, nil, ErrStudentsOnly
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, nil, err
	}
	if _, _, ok := lc.lesson(lessonID); !ok {
		return nil, nil, ErrNotFound
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, nil, err
	}
	return lc, st, nil
}

// Homework is a lesson's homework by the rule, with its mistakes.
func (s *Service) Homework(ctx context.Context, who Who, course, lessonID string) (*HomeworkView, error) {
	lc, st, err := s.revision(ctx, who, course, lessonID)
	if err != nil {
		return nil, err
	}
	v := &HomeworkView{Course: course, Lesson: lessonID, Version: lc.version, Progress: st.lessons[lessonID].Homework,
		Mistakes: []Mistake{}, Items: map[string]ItemView{}, Sets: map[string]json.RawMessage{}, Figures: map[string]string{},
		Passages: map[string]json.RawMessage{}}
	ids := st.mistakeItems(lessonID)
	for _, id := range ids {
		v.Mistakes = append(v.Mistakes, st.mistake(lessonID, id))
	}
	if st.makoRequired {
		if v.MakoNextAt, err = s.explainer.NextAt(ctx, who.ID); err != nil {
			return nil, err
		}
	}
	if err := s.fillItems(ctx, foundationdb.New(s.pool), lc.version, ids, v.Items, v.Sets, v.Figures, v.Passages); err != nil {
		return nil, err
	}
	return v, nil
}

// fillItems lays exercises out with their answers, their sets, figures and
// passages.
func (s *Service) fillItems(ctx context.Context, q *foundationdb.Queries, version int32, ids []string, items map[string]ItemView,
	sets map[string]json.RawMessage, figs map[string]string, passages map[string]json.RawMessage) error {
	if len(ids) == 0 {
		return nil
	}
	loaded, err := s.loadItems(ctx, q, version, ids)
	if err != nil {
		return err
	}
	var setIDs, figures, pass []string
	for _, id := range ids {
		it, ok := loaded[id]
		if !ok {
			continue
		}
		ans := it.answer
		items[id] = ItemView{ItemStudent: it.ItemStudent, ItemAnswer: &ans}
		setIDs = append(setIDs, it.Set)
		figures = append(figures, itemFigures(it.ItemStudent, &ans)...)
		if it.Passage != "" {
			pass = append(pass, it.Passage)
		}
	}
	if err := s.fillSetsFigures(ctx, q, version, setIDs, figures, sets, figs); err != nil {
		return err
	}
	return fillPassages(ctx, q, version, pass, passages)
}

// mistakeOf reads a student's mistake: ErrNotFound when the exercise isn't
// one of the lesson's mistakes.
func (s *Service) mistakeOf(ctx context.Context, who Who, course, lessonID, itemID string) (*liveCourse, *standing, error) {
	lc, st, err := s.revision(ctx, who, course, lessonID)
	if err != nil {
		return nil, nil, err
	}
	if !slices.Contains(st.mistakeItems(lessonID), itemID) {
		return nil, nil, ErrNotFound
	}
	return lc, st, nil
}

// Worked is one of the lesson's exercises of a mistake's set, with what the
// lesson gives with it: a worked example (its lines) or a "your turn"
// exercise (its hint and solution).
type Worked struct {
	Item     ItemView        `json:"item"`
	Kind     string          `json:"kind"` // example, try
	Hint     *string         `json:"hint"`
	Solution json.RawMessage `json:"solution"`
}

// MistakeSolution is a mistake's solution: the exercise with its answer and
// what the student typed, and the lesson's worked exercises of its set.
type MistakeSolution struct {
	Item     ItemView                   `json:"item"`
	Parts    []string                   `json:"parts"`
	Worked   []Worked                   `json:"worked"`
	Sets     map[string]json.RawMessage `json:"sets"`
	Figures  map[string]string          `json:"figures"`
	Passages map[string]json.RawMessage `json:"passages"`
	Mistake  Mistake                    `json:"mistake"`
}

// worked reads the lesson's worked examples and "your turn" exercises of a
// set, with their hints and solutions.
func (s *Service) worked(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, lessonID, set string) ([]Worked, error) {
	_, m, _ := lc.lesson(lessonID)
	var examples, tries []string
	for _, st := range m.Steps {
		if !slices.ContainsFunc(st.Sets, func(r SetRange) bool { return r.ID == set }) {
			continue
		}
		examples = append(examples, st.Examples...)
		tries = append(tries, st.Try...)
	}
	if len(examples)+len(tries) == 0 {
		return []Worked{}, nil
	}
	row, err := q.Lesson(ctx, foundationdb.LessonParams{Version: lc.version, LessonID: lessonID})
	if err != nil {
		return nil, err
	}
	var reveal map[string]struct {
		Hint     *string         `json:"hint"`
		Solution json.RawMessage `json:"solution"`
	}
	if len(row.Reveal) > 0 {
		if err := json.Unmarshal(row.Reveal, &reveal); err != nil {
			return nil, fmt.Errorf("lesson %s: %w", lessonID, err)
		}
	}
	lines, err := exampleLines(row.Content)
	if err != nil {
		return nil, fmt.Errorf("lesson %s: %w", lessonID, err)
	}
	items, err := s.loadItems(ctx, q, lc.version, append(slices.Clone(examples), tries...))
	if err != nil {
		return nil, err
	}
	out := []Worked{}
	add := func(id, kind string) {
		it, ok := items[id]
		if !ok || it.Set != set {
			return
		}
		ans := it.answer
		w := Worked{Item: ItemView{ItemStudent: it.ItemStudent, ItemAnswer: &ans}, Kind: kind}
		if r, ok := reveal[id]; ok {
			w.Hint, w.Solution = r.Hint, r.Solution
		}
		if kind == "example" {
			w.Solution = lines[id]
		}
		out = append(out, w)
	}
	for _, id := range examples {
		add(id, "example")
	}
	for _, id := range tries {
		add(id, "try")
	}
	return out, nil
}

// exampleLines are the lines (do, math, why) of a lesson's worked examples,
// by exercise.
func exampleLines(content json.RawMessage) (map[string]json.RawMessage, error) {
	var c struct {
		Steps []struct {
			Blocks []struct {
				Type  string            `json:"type"`
				Item  string            `json:"item"`
				Lines []json.RawMessage `json:"lines"`
			} `json:"blocks"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(content, &c); err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	for _, s := range c.Steps {
		for _, b := range s.Blocks {
			if b.Type != "example" || b.Item == "" || len(b.Lines) == 0 {
				continue
			}
			raw, err := json.Marshal(b.Lines)
			if err != nil {
				return nil, err
			}
			out[b.Item] = raw
		}
	}
	return out, nil
}

// OpenSolution opens a mistake's solution (the first time counts towards its
// revision).
func (s *Service) OpenSolution(ctx context.Context, who Who, course, lessonID, itemID string) (*MistakeSolution, error) {
	lc, st, err := s.mistakeOf(ctx, who, course, lessonID, itemID)
	if err != nil {
		return nil, err
	}
	q := foundationdb.New(s.pool)
	rev, err := q.OpenSolution(ctx, foundationdb.OpenSolutionParams{StudentClientID: who.ID, Course: course, LessonID: lessonID, ItemID: itemID})
	if err != nil {
		return nil, err
	}
	st.revisions[similarPlace(lessonID, itemID)] = rev
	out := &MistakeSolution{Sets: map[string]json.RawMessage{}, Figures: map[string]string{}, Passages: map[string]json.RawMessage{},
		Mistake: st.mistake(lessonID, itemID)}
	out.Parts = out.Mistake.Parts
	items := map[string]ItemView{}
	if err := s.fillItems(ctx, q, lc.version, []string{itemID}, items, out.Sets, out.Figures, out.Passages); err != nil {
		return nil, err
	}
	it, ok := items[itemID]
	if !ok {
		return nil, ErrNotFound
	}
	out.Item = it
	if out.Worked, err = s.worked(ctx, q, lc, lessonID, it.Set); err != nil {
		return nil, err
	}
	var ids []string
	for _, w := range out.Worked {
		ids = append(ids, w.Item.ID)
	}
	if err := s.fillItems(ctx, q, lc.version, ids, map[string]ItemView{}, out.Sets, out.Figures, out.Passages); err != nil {
		return nil, err
	}
	return out, nil
}

// Explained is Mako's explanation of a mistake; or, when he couldn't give
// one, why (Unavailable: tutor_busy, the school's day is used up;
// tutor_unavailable, he is out of reach). The mistake is then asked, and its
// solution is its revision.
type Explained struct {
	Explanation *string `json:"explanation"`
	ThreadID    *string `json:"thread_id"`
	Unavailable *string `json:"unavailable"`
	Mistake     Mistake `json:"mistake"`
}

// Explain has Mako go over a mistake: once (asked again, the kept
// explanation comes back, free). Mako failing, or the school's day used up,
// never holds the student's homework back: the request counts as asked. The
// student's own daily limit doesn't (TutorLimitError says when they can go
// on).
func (s *Service) Explain(ctx context.Context, who Who, course, lessonID, itemID string) (*Explained, error) {
	lc, st, err := s.mistakeOf(ctx, who, course, lessonID, itemID)
	if err != nil {
		return nil, err
	}
	if who.Registered {
		return nil, ErrEnrolledOnly
	}
	if !s.makoOn() {
		return nil, ErrTutorUnavailable
	}
	q := foundationdb.New(s.pool)
	items, err := s.loadItems(ctx, q, lc.version, []string{itemID})
	if err != nil {
		return nil, err
	}
	it, ok := items[itemID]
	if !ok {
		return nil, ErrNotFound
	}
	l, _, _ := lc.lesson(lessonID)
	def, _ := CourseByID(course)
	req := ExplainRequest{Student: who.ID, Course: course, Subject: def.Subject, Item: itemID,
		Lesson: fmt.Sprintf("Lesson %d: %s", l.Number, l.Title), Problem: strings.TrimSpace(it.Text + "\n" + it.Problem),
		Answer: it.bookAnswer(), Typed: st.mistake(lessonID, itemID).Parts, Difficulty: it.Difficulty}
	if len(it.Choices) > 0 {
		req.Choices = map[string]string{}
		for _, c := range it.Choices {
			req.Choices[c.Letter] = c.Text
		}
	}
	sets := map[string]json.RawMessage{}
	if err := s.fillSetsFigures(ctx, q, lc.version, []string{it.Set}, nil, sets, map[string]string{}); err != nil {
		return nil, err
	}
	var set struct {
		Instruction string `json:"instruction"`
	}
	_ = json.Unmarshal(sets[it.Set], &set)
	req.Set = set.Instruction
	worked, err := s.worked(ctx, q, lc, lessonID, it.Set)
	if err != nil {
		return nil, err
	}
	req.Grounding = grounding(worked)
	ex, err := s.explainer.Explain(ctx, req)
	if busy := errors.Is(err, ErrTutorBusy); busy || errors.Is(err, ErrTutorUnavailable) {
		why := CodeTutorUnavailable
		if busy {
			why = CodeTutorBusy
		}
		slog.WarnContext(ctx, "foundation: Mako couldn't explain a mistake; it counts as asked", "why", why, "err", err)
		rev, err := q.SaveAsked(context.WithoutCancel(ctx), foundationdb.SaveAskedParams{StudentClientID: who.ID, Course: course, LessonID: lessonID, ItemID: itemID})
		if err != nil {
			return nil, err
		}
		st.revisions[similarPlace(lessonID, itemID)] = rev
		return &Explained{Unavailable: &why, Mistake: st.mistake(lessonID, itemID)}, nil
	}
	if err != nil {
		return nil, err
	}
	tid, _ := parseUUID(ex.ThreadID)
	rev, err := q.SaveExplanation(ctx, foundationdb.SaveExplanationParams{StudentClientID: who.ID, Course: course, LessonID: lessonID,
		ItemID: itemID, ThreadID: tid})
	if err != nil {
		return nil, err
	}
	st.revisions[similarPlace(lessonID, itemID)] = rev
	return &Explained{Explanation: &ex.Text, ThreadID: &ex.ThreadID, Mistake: st.mistake(lessonID, itemID)}, nil
}

// grounding is the lesson's worked exercises in words, for Mako.
func grounding(worked []Worked) string {
	var b strings.Builder
	for _, w := range worked {
		switch w.Kind {
		case "example":
			b.WriteString("Worked example: ")
		default:
			b.WriteString("Exercise of the lesson: ")
		}
		b.WriteString(strings.TrimSpace(w.Item.Text + " " + w.Item.Problem))
		if w.Item.ItemAnswer != nil && w.Item.Answer != "" {
			b.WriteString("\nAnswer: " + w.Item.Answer)
		}
		if w.Hint != nil && *w.Hint != "" {
			b.WriteString("\nHint: " + *w.Hint)
		}
		if t := flatten(w.Solution); t != "" {
			b.WriteString("\nSolution: " + t)
		}
		b.WriteString("\n\n")
	}
	return strings.TrimSpace(b.String())
}

// flatten reads a solution's text out of its blocks (strings anywhere in
// the JSON, in order).
func flatten(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var parts []string
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case string:
			if s := strings.TrimSpace(t); s != "" {
				parts = append(parts, s)
			}
		case []any:
			for _, y := range t {
				walk(y)
			}
		case map[string]any:
			for _, k := range sortedKeys(t) {
				walk(t[k])
			}
		}
	}
	walk(v)
	return strings.Join(parts, " ")
}

// SimilarProblem is the similar problem to do now (or none, when the
// mistake is done or nothing is left), and the mistake.
type SimilarProblem struct {
	Attempt *AttemptView `json:"attempt"`
	Mistake Mistake      `json:"mistake"`
}

// Similar gives the student a mistake's similar problem: the one open, else
// the one chooseSimilar picks. With none the mistake is exhausted and counts
// as done. 409 similar_done once three are right; 409 similar_open when all
// that could be left is open as another mistake's similar problem.
func (s *Service) Similar(ctx context.Context, who Who, course, lessonID, itemID string) (*SimilarProblem, error) {
	lc, st, err := s.mistakeOf(ctx, who, course, lessonID, itemID)
	if err != nil {
		return nil, err
	}
	m := st.mistake(lessonID, itemID)
	q := foundationdb.New(s.pool)
	place := similarPlace(lessonID, itemID)
	if m.AttemptID != nil {
		for _, a := range st.similar[place] {
			if !a.finished() {
				v, err := s.view(ctx, q, a)
				if err != nil {
					return nil, err
				}
				return &SimilarProblem{Attempt: v, Mistake: m}, nil
			}
		}
	}
	if m.SimilarRight >= SimilarNeeded {
		return nil, ErrSimilarDone
	}
	if m.Exhausted {
		return &SimilarProblem{Mistake: m}, nil
	}
	pick, err := s.similarPick(ctx, q, lc, st, itemID)
	if err != nil {
		return nil, err
	}
	if pick == "" {
		rev, err := q.SimilarExhausted(ctx, foundationdb.SimilarExhaustedParams{StudentClientID: who.ID, Course: course, LessonID: lessonID, ItemID: itemID})
		if err != nil {
			return nil, err
		}
		st.revisions[place] = rev
		return &SimilarProblem{Mistake: st.mistake(lessonID, itemID)}, nil
	}
	body, _ := json.Marshal(map[string]*itemState{pick: {}})
	row, err := q.InsertAttempt(ctx, foundationdb.InsertAttemptParams{StudentClientID: who.ID, Course: course, Place: place,
		Kind: KindHomeworkSimilar, Version: lc.version, ItemIds: []string{pick}, State: body})
	if errors.Is(err, pgx.ErrNoRows) { // started at the same moment elsewhere
		row, err = q.OpenAttempt(ctx, foundationdb.OpenAttemptParams{StudentClientID: who.ID, Course: course, Place: place, Kind: KindHomeworkSimilar})
	}
	if err != nil {
		return nil, err
	}
	a, err := decodeAttempt(row)
	if err != nil {
		return nil, err
	}
	st.similar[place] = append(st.similar[place], a)
	v, err := s.view(ctx, q, a)
	if err != nil {
		return nil, err
	}
	return &SimilarProblem{Attempt: v, Mistake: st.mistake(lessonID, itemID)}, nil
}

// similarPick chooses a mistake's next similar problem ("" when none is left).
func (s *Service) similarPick(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, st *standing, itemID string) (string, error) {
	orig, err := s.loadItems(ctx, q, lc.version, []string{itemID})
	if err != nil {
		return "", err
	}
	o, ok := orig[itemID]
	if !ok {
		return "", nil // gone from the live version: nothing is like it now
	}
	ids, err := q.SetItemIDs(ctx, foundationdb.SetItemIDsParams{Version: lc.version, SetID: o.Set})
	if err != nil {
		return "", err
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return lc.reserved[id] || id == itemID })
	items, err := s.loadItems(ctx, q, lc.version, ids)
	if err != nil {
		return "", err
	}
	return st.chooseSimilar(o, items)
}

// difficultyRank orders the difficulties; one the course doesn't know ranks
// as medium.
func difficultyRank(d string) int {
	switch strings.ToLower(d) {
	case "easy":
		return 0
	case "hard":
		return 2
	}
	return 1
}

// chooseSimilar is the rule of similar problems, all of it (the default the
// owner may still change): of the free exercises of the mistake's set,
// never a harder one,
//
//  1. an unseen one of the mistake's difficulty;
//  2. an unseen easier one, the nearest difficulty first;
//  3. one the student answered wrong as a similar problem of any mistake of
//     the set and never right since, the one tried longest ago first;
//  4. none: "" (the mistake is exhausted).
//
// Unseen: in no attempt of the student's, nor in an extra stop of their
// groups. While a similar problem of the set is open for another mistake it
// may still end wrong and come back, so instead of 4 the student is asked
// to finish it first (SimilarOpenError); likewise one answered wrong that is
// in another practice open now (its answer would show there).
func (st *standing) chooseSimilar(mistake markItem, items map[string]markItem) (string, error) {
	rank := difficultyRank(mistake.Difficulty)
	seen, stops := st.seen(), st.groupStopItems()
	byRank := map[int][]string{}
	fits := func(id string) bool {
		it, ok := items[id]
		return ok && it.Excluded == "" && it.Markable() && !it.self() && difficultyRank(it.Difficulty) <= rank
	}
	for _, id := range sortedKeys(items) {
		if fits(id) && !seen[id] && !stops[id] {
			r := difficultyRank(items[id].Difficulty)
			byRank[r] = append(byRank[r], id)
		}
	}
	for r := rank; r >= 0; r-- {
		if fresh := byRank[r]; len(fresh) > 0 {
			return fresh[rand.IntN(len(fresh))], nil //nolint:gosec // variety, not secrecy
		}
	}
	// Answered wrong as a similar problem of the set, under any mistake.
	busy := map[string]*SimilarOpenError{}
	for _, a := range st.attempts {
		if !a.finished() {
			for _, id := range a.ItemIds {
				busy[id] = &SimilarOpenError{Attempt: uuidString(a.ID), Kind: a.Kind, Place: a.Place}
			}
		}
	}
	right, last := map[string]bool{}, map[string]time.Time{}
	var wrong []string
	var open *SimilarOpenError
	for _, place := range sortedKeys(st.similar) {
		for _, a := range st.similar[place] {
			for _, id := range a.ItemIds {
				if !fits(id) {
					continue
				}
				if a.items[id].Result == marker.Right {
					right[id] = true
				}
				if !slices.Contains(wrong, id) {
					wrong = append(wrong, id)
				}
				if t := a.StartedAt.Time; t.After(last[id]) {
					last[id] = t
				}
			}
		}
	}
	wrong = slices.DeleteFunc(wrong, func(id string) bool {
		if !right[id] && busy[id] != nil {
			open = busy[id]
		}
		return right[id] || busy[id] != nil
	})
	slices.SortStableFunc(wrong, func(a, b string) int { return last[a].Compare(last[b]) })
	switch {
	case len(wrong) > 0:
		return wrong[0], nil
	case open != nil:
		return "", open
	}
	return "", nil
}

// Group students' homework for the support teacher's check (spec 43.3) ------

// CheckLesson is a lesson a homework check covers.
type CheckLesson struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	// Taught is the lesson day the group was (last) taught it.
	Taught time.Time `json:"-"`
}

// StudentHomework is a student's app homework of one lesson a check covers.
type StudentHomework struct {
	Lesson        string           `json:"lesson"`
	TaughtOutside bool             `json:"taught_outside"` // the group was taught it outside the app: nothing owed
	Homework      HomeworkProgress `json:"homework"`
}

// CheckStudent is a student of a check and the day they joined the group
// (nil: not known, taken as always).
type CheckStudent struct {
	ID     int32
	Joined *time.Time
}

// CheckHomework is the app homework a group's check covers: the lessons the
// group's flow started (or set) since the group's previous check, and each
// student's homework of those started since they joined.
type CheckHomework struct {
	Course   string                      `json:"course"`
	Lessons  []CheckLesson               `json:"lessons"`
	Students map[int32][]StudentHomework `json:"-"`
}

// lessonDays are a group's lesson days, in order.
type lessonDays []time.Time

// onOrAfter is the first lesson day on or after d; d+100 years when none is
// known.
func (l lessonDays) onOrAfter(d time.Time) time.Time {
	i, _ := slices.BinarySearchFunc(l, d, time.Time.Compare)
	if i == len(l) {
		return d.AddDate(100, 0, 0)
	}
	return l[i]
}

// lessonDays reads the group's lesson days from its flow's first action until
// day, with the two checks' own (from, day): a check is of a lesson.
func (s *Service) lessonDays(ctx context.Context, q *foundationdb.Queries, group int32, f *flow, from *time.Time, day time.Time) (lessonDays, error) {
	first := day
	for _, a := range f.actions {
		if d := s.dayOf(a.CreatedAt.Time); d.Before(first) {
			first = d
		}
	}
	rows, err := q.GroupLessonDays(ctx, foundationdb.GroupLessonDaysParams{GroupID: group,
		FromDay: pgtype.Date{Time: first, Valid: true}, ToDay: pgtype.Date{Time: day, Valid: true}})
	if err != nil {
		return nil, err
	}
	out := lessonDays{day}
	if from != nil {
		out = append(out, *from)
	}
	for _, r := range rows {
		out = append(out, r.Time)
	}
	slices.SortFunc(out, time.Time.Compare)
	return out, nil
}

// GroupHomework reads the app homework a group's check covers: the lessons
// taught from the day from (the previous check's; nil: only the last one
// before) until the day before day (the check's), for the students given, each
// from the day they joined. Days are the school's (as midnight UTC). A lesson
// the flow started or set is taught on the group's first lesson day on or
// after that day: the same day whether the teacher pressed Start before,
// during or after it; the next one when they pressed it on a day without a
// lesson. So homework is never asked for before its lesson, and each lesson
// falls in one check: one started late (taught on Monday, pressed on Tuesday)
// is checked one lesson later. The lesson days are the schedule's as planned
// now (GroupLessonDays): when one is cancelled or moved, a start waits for the
// next that stays.
func (s *Service) GroupHomework(ctx context.Context, groupID int32, from *time.Time, day time.Time, students []CheckStudent) (*CheckHomework, error) {
	q := foundationdb.New(s.pool)
	g, err := q.GroupInfo(ctx, groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	def, ok := GroupCourse(g.Discipline, g.Level)
	if !ok {
		return nil, nil
	}
	lc, err := s.live(ctx, def.ID)
	if errors.Is(err, ErrNoCourse) || errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	f, _, err := s.groupFlow(ctx, lc, g)
	if err != nil {
		return nil, err
	}
	var lessons []string
	latest := ""
	taught := map[string]time.Time{} // the day it was (last) taught
	days, err := s.lessonDays(ctx, q, groupID, f, from, day)
	if err != nil {
		return nil, err
	}
	for _, a := range f.actions {
		if a.Action != ActionStart && a.Action != ActionSet {
			continue
		}
		on := days.onOrAfter(s.dayOf(a.CreatedAt.Time))
		if !on.Before(day) || (from != nil && on.Before(*from)) {
			continue
		}
		if _, undone := f.undone[a.ID]; undone {
			continue
		}
		if _, _, ok := lc.lesson(a.Place); !ok {
			continue
		}
		if !slices.Contains(lessons, a.Place) {
			lessons = append(lessons, a.Place)
		}
		latest, taught[a.Place] = a.Place, on
	}
	if from == nil && len(lessons) > 1 {
		lessons = []string{latest}
	}
	out := &CheckHomework{Course: lc.id, Lessons: []CheckLesson{}, Students: map[int32][]StudentHomework{}}
	for _, id := range lessons {
		l, _, _ := lc.lesson(id)
		out.Lessons = append(out.Lessons, CheckLesson{ID: id, Number: l.Number, Title: l.Title, Taught: taught[id]})
	}
	if len(lessons) == 0 || len(students) == 0 {
		return out, nil
	}
	gt := gateOf([]*flow{f})
	roster := make([]foundationdb.RosterRow, len(students))
	ids := make([]int32, len(students))
	for i, st := range students {
		roster[i], ids[i] = foundationdb.RosterRow{ClientID: st.ID}, st.ID
	}
	attempts, err := rosterAttempts(ctx, q, lc.id, roster)
	if err != nil {
		return nil, err
	}
	revs, err := q.StudentsRevisions(ctx, foundationdb.StudentsRevisionsParams{Ids: ids, Course: lc.id})
	if err != nil {
		return nil, err
	}
	byStudent := map[int32][]foundationdb.FoundationRevision{}
	for _, r := range revs {
		byStudent[r.StudentClientID] = append(byStudent[r.StudentClientID], r)
	}
	mako, err := s.makoFor(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for _, student := range students {
		id := student.ID
		st := computeStanding(lc, attempts[id], gt, false, nil, nil)
		st.setRevisions(byStudent[id], mako(id))
		for _, l := range lessons {
			if student.Joined != nil && taught[l].Before(*student.Joined) {
				continue // given before they came
			}
			out.Students[id] = append(out.Students[id], StudentHomework{Lesson: l, TaughtOutside: st.taughtOutside(l), Homework: st.lessons[l].Homework})
		}
	}
	return out, nil
}
