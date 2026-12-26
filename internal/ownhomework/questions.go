package ownhomework

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/examtests"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/roadmap"
)

// flagNoAnswer: a question the teacher wrote or changed that has no answer
// yet. The other flags are the import's (examtests).
const flagNoAnswer = "no_answer"

// flagOrder: it isn't sure whether the order of a list answer counts.
const flagOrder = "list_order"

// A question's state.
const (
	questionToCheck = "to_check"
	questionOK      = "ok"
	questionLeftOut = "left_out"
)

const (
	maxQuestions = 120 // of a set
	maxTextBytes = 20000
	maxChoice    = 4000
	maxAccepted  = 10
	maxFigures   = 8
	unreadText   = "?" // the import's stand-in for what it couldn't read
)

var letters = []string{"A", "B", "C", "D"}

// Question is a question of a set, as its teacher sees it.
type Question struct {
	ID          string              `json:"id"`
	Number      int                 `json:"number"`
	Label       *string             `json:"label"` // its number in the PDF, with its letter
	State       string              `json:"state"` // to_check | ok | left_out
	Type        string              `json:"type"`
	AnswerKind  string              `json:"answer_kind"`
	Passage     *string             `json:"passage"`
	Stem        string              `json:"stem"`
	Choices     map[string]string   `json:"choices"`
	Figures     []practice.Figure   `json:"figures"`
	Correct     *string             `json:"correct"`
	Accepted    []string            `json:"accepted"`
	Answer      *string             `json:"answer"`     // the letter, or the first accepted
	Counts      *Counts             `json:"counts"`     // a typed answer: which forms of it are right
	ListOrder   *string             `json:"list_order"` // a list: any | ordered | named; null: no list
	Explanation string              `json:"explanation"`
	Domain      string              `json:"domain"`
	Skill       string              `json:"skill"`
	Difficulty  *string             `json:"difficulty"`
	Why         []Why               `json:"why"`
	Suggestions []Suggestion        `json:"suggestions"`
	Page        *int                `json:"page"`
	Cut         *practice.ImageLink `json:"cut"`
	Edited      bool                `json:"edited"`
}

// Why is one reason to look at a question.
type Why struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// Suggestion is an answer somebody gave: the PDF's own key, or a solution.
type Suggestion struct {
	Answer string   `json:"answer"`
	From   []string `json:"from"` // key | solution
}

// own is a row's figures and solutions, read.
type own struct {
	ownhomeworkdb.HomeworkSetQuestion
	figures []examtests.Figure
	solves  []examtests.Solve
	choices map[string]string
	// orderNow: the teacher says with this change how a list is compared.
	orderNow bool
}

// listKind is what kind of list an answer is: named values, others, none.
func (x own) listKind() string {
	if len(x.Accepted) == 0 {
		return ""
	}
	switch askedBy(x.asks()).listOrder(x.Accepted[0]) {
	case "":
		return ""
	case orderNamed:
		return orderNamed
	}
	return kindList
}

// newOrder decides the order of a changed answer anew, unless the teacher chose
// it for an answer of this kind.
func (x *own) newOrder(was own) {
	if x.orderNow || slices.Equal(x.Accepted, was.Accepted) || (x.ListOrderSet && x.listKind() == was.listKind()) {
		return
	}
	x.ListOrder, x.ListOrderSet = pgtype.Text{}, false
	if len(x.Accepted) > 0 {
		order, _ := decideOrder(x.asks(), x.Accepted[0], x.solves)
		x.ListOrder = text(order)
	}
}

// decideOrder decides how a list answer is compared. The question's words and
// who solved it both have a say; where they differ the order counts, and it
// isn't sure.
func decideOrder(asks, accepted string, solves []examtests.Solve) (order string, sure bool) {
	order = askedBy(asks).listOrder(accepted)
	if order != orderAny && order != orderGiven {
		return order, true
	}
	for _, sv := range solves {
		if sv.Error == "" && (sv.Ordered == "yes" || sv.Ordered == "no") {
			if (sv.Ordered == "yes") != (order == orderGiven) {
				return orderGiven, false
			}
			break
		}
	}
	return order, true
}

func read(r ownhomeworkdb.HomeworkSetQuestion) own {
	x := own{HomeworkSetQuestion: r}
	_ = json.Unmarshal(r.Figures, &x.figures)
	_ = json.Unmarshal(r.Solves, &x.solves)
	if len(r.Choices) > 0 {
		_ = json.Unmarshal(r.Choices, &x.choices)
	}
	return x
}

// figureRef is a picture's place in a stored text, by the figure's name.
var figureRef = regexp.MustCompile(`!\[([^\]]*)\]\(fig:([^)\s]*)\)`)

// shown is a text as the apps draw it: figures by key (![alt](r2:<key>)),
// those with no picture left out.
func (x own) shown(text string) string {
	return figureRef.ReplaceAllStringFunc(text, func(m string) string {
		p := figureRef.FindStringSubmatch(m)
		for _, f := range x.figures {
			if f.Name == p[2] && f.Key != "" {
				return "![" + p[1] + "](r2:" + f.Key + ")"
			}
		}
		return ""
	})
}

// kept is a text from an app as it is stored: figures by name.
func (x own) kept(text string) string {
	for _, f := range x.figures {
		if f.Key != "" {
			text = strings.ReplaceAll(text, "(r2:"+f.Key+")", "(fig:"+f.Name+")")
		}
	}
	return text
}

func (x own) shownPassage() *string {
	if !x.Passage.Valid {
		return nil
	}
	p := x.shown(x.Passage.String)
	return &p
}

func (x own) shownChoices() map[string]string {
	if x.Type != "mcq" {
		return nil
	}
	out := make(map[string]string, len(x.choices))
	for l, c := range x.choices {
		out[l] = x.shown(c)
	}
	return out
}

func (x own) shownFigures() []practice.Figure {
	out := []practice.Figure{}
	for _, f := range x.figures {
		if f.Key != "" {
			out = append(out, practice.Figure{Key: f.Key, Kind: f.Kind, Alt: f.Alt})
		}
	}
	return out
}

func (x own) answered() bool {
	if x.Type == "mcq" {
		return x.Correct.Valid && x.choices[x.Correct.String] != ""
	}
	return len(x.Accepted) > 0
}

// unread: part of it is still the import's "?".
func (x own) unread() bool {
	if strings.TrimSpace(x.Stem) == unreadText {
		return true
	}
	return x.Type == "mcq" && x.choices["A"] == unreadText && x.choices["B"] == unreadText
}

// complete: students could answer it, and it can be marked.
func (x own) complete() bool { return x.answered() && !x.unread() }

func (x own) toCheck() bool { return !x.LeftOut && !x.CheckedAt.Valid && len(x.Flags) > 0 }

func (x own) state() string {
	switch {
	case x.LeftOut:
		return questionLeftOut
	case x.toCheck():
		return questionToCheck
	}
	return questionOK
}

// asks is the question's text, what its answers are read by.
func (x own) asks() string { return x.Passage.String + "\n" + x.Stem }

// prompt is the question as its answers are marked by.
func (x own) prompt() prompt {
	p := askedBy(x.asks())
	p.order = x.ListOrder.String
	return p
}

func (x own) answerKind() string {
	if x.Type == "mcq" {
		return practice.AnswerChoice
	}
	if k := x.prompt().kindOf(x.Accepted); k != "" {
		return k
	}
	return practice.AnswerNumber
}

func (x own) answer() *string {
	switch {
	case x.Type == "mcq":
		return textPtr(x.Correct)
	case len(x.Accepted) > 0:
		return &x.Accepted[0]
	}
	return nil
}

func (x own) suggestions() []Suggestion {
	out := []Suggestion{}
	add := func(answer, from string) {
		answer = strings.TrimSpace(answer)
		if x.Type == "mcq" {
			answer = strings.ToUpper(answer)
			if x.choices[answer] == "" {
				return
			}
		}
		if answer == "" {
			return
		}
		for i := range out {
			if alike(out[i].Answer, answer) {
				if !slices.Contains(out[i].From, from) {
					out[i].From = append(out[i].From, from)
				}
				return
			}
		}
		out = append(out, Suggestion{Answer: answer, From: []string{from}})
	}
	if x.SourceKey.Valid {
		add(x.SourceKey.String, "key")
	}
	for _, sv := range x.solves {
		if sv.Error == "" {
			add(sv.Answer, "solution")
		}
	}
	return out
}

// alike: the same answer as far as can be told without the marker.
func alike(a, b string) bool {
	if tight(a) == tight(b) {
		return true
	}
	x, unitX := prompt{}.split(a)
	y, unitY := prompt{}.split(b)
	n, ok := number(x)
	return ok && (unitX == unitY || unitX == "" || unitY == "") && sameNumber(n, y)
}

func (x own) why() []Why {
	out := []Why{}
	if x.state() != questionToCheck {
		return out
	}
	var solved []string
	for _, sv := range x.solves {
		if sv.Error == "" && !slices.Contains(solved, sv.Answer) {
			solved = append(solved, sv.Answer)
		}
	}
	for _, f := range x.Flags {
		switch f {
		case examtests.FlagSolversDisagree:
			text := "Two solutions gave different answers."
			if len(solved) == 2 {
				text = fmt.Sprintf("Two solutions gave different answers: %s and %s.", solved[0], solved[1])
			}
			out = append(out, Why{"answers_differ", text})
		case examtests.FlagKeyDiffers:
			out = append(out, Why{"key_differs", fmt.Sprintf("The PDF's own answers say %s.", x.SourceKey.String)})
		case examtests.FlagNotSolved:
			if x.unread() {
				continue // it was never tried: the reason is that it couldn't be read
			}
			out = append(out, Why{"not_solved", "The answer couldn't be checked twice. Is it right?"})
		case flagOrder:
			text := "Do the values count in any order, or in this one?"
			if x.ListOrder.String == orderGiven {
				text = "The values count in this order only. Is that right?"
			}
			out = append(out, Why{"list_order", text})
		case examtests.FlagFigureCut:
			text := "See if the picture is right."
			if slices.ContainsFunc(x.figures, func(f examtests.Figure) bool { return f.Key == "" }) {
				text = "A picture couldn't be cut out of the page. Add it, or leave the question out."
			}
			out = append(out, Why{"picture", text})
		case examtests.FlagUnclear:
			text := "Part of it couldn't be read."
			if x.Unclear != "" {
				text = x.Unclear
			}
			out = append(out, Why{"unreadable", text})
		}
	}
	if !x.answered() && !x.unread() {
		out = append(out, Why{"no_answer", "It has no answer yet."})
	}
	return out
}

// view is a question as its teacher sees it.
func (s *Service) view(x own) Question {
	q := Question{ID: uuidText(x.ID), Number: int(x.Number), State: x.state(), Type: x.Type, AnswerKind: x.answerKind(), Passage: x.shownPassage(),
		Stem: x.shown(x.Stem), Choices: x.shownChoices(), Figures: x.shownFigures(), Correct: textPtr(x.Correct), Accepted: x.Accepted,
		Answer: x.answer(), Explanation: x.shown(x.Explanation), Domain: x.Domain, Skill: x.Skill, Difficulty: textPtr(x.Difficulty),
		Why: x.why(), Suggestions: x.suggestions(), Cut: s.picture(x.Cut.String), Edited: x.EditedAt.Valid}
	if x.Page.Valid {
		n := int(x.Page.Int32)
		q.Page = &n
	}
	if x.Label != "" {
		q.Label = &x.Label
	}
	if x.Type != "mcq" {
		p := x.prompt()
		q.Counts = p.counts(x.Accepted)
		if len(x.Accepted) > 0 {
			if order := p.listOrder(x.Accepted[0]); order != "" {
				q.ListOrder = &order
			}
		}
	}
	return q
}

func (s *Service) images(qs ...own) map[string]practice.ImageLink {
	out := map[string]practice.ImageLink{}
	for _, x := range qs {
		for _, f := range x.figures {
			if l := s.picture(f.Key); l != nil {
				out[f.Key] = *l
			}
		}
	}
	return out
}

func (s *Service) own(ctx context.Context, q *ownhomeworkdb.Queries, set pgtype.UUID) ([]own, error) {
	rows, err := q.Questions(ctx, set)
	if err != nil {
		return nil, err
	}
	out := make([]own, 0, len(rows))
	for _, r := range rows {
		out = append(out, read(r))
	}
	return out, nil
}

// All is a set with every question.
type All struct {
	Set       Set                           `json:"set"`
	Questions []Question                    `json:"questions"`
	Images    map[string]practice.ImageLink `json:"images"`
}

func (s *Service) Questions(ctx context.Context, teacher int32, id string) (All, error) {
	r, err := s.row(ctx, s.q(), teacher, id)
	if err != nil {
		return All{}, err
	}
	qs, err := s.own(ctx, s.q(), r.ID)
	if err != nil {
		return All{}, err
	}
	set, err := s.Set(ctx, teacher, id)
	out := All{Set: set, Questions: make([]Question, 0, len(qs)), Images: s.images(qs...)}
	for _, x := range qs {
		out.Questions = append(out.Questions, s.view(x))
	}
	return out, err
}

// Preview is what students would get: no answers.
type Preview struct {
	Title     string                        `json:"title"`
	Subject   string                        `json:"subject"`
	Questions []roadmap.AssessmentQuestion  `json:"questions"`
	Images    map[string]practice.ImageLink `json:"images"`
}

func (s *Service) Preview(ctx context.Context, teacher int32, id string) (Preview, error) {
	r, err := s.row(ctx, s.q(), teacher, id)
	if err != nil {
		return Preview{}, err
	}
	qs, err := s.own(ctx, s.q(), r.ID)
	if err != nil {
		return Preview{}, err
	}
	qs = slices.DeleteFunc(qs, func(x own) bool { return x.LeftOut })
	out := Preview{Title: r.Title, Subject: r.Subject, Questions: []roadmap.AssessmentQuestion{}, Images: s.images(qs...)}
	for i, x := range qs {
		out.Questions = append(out.Questions, roadmap.AssessmentQuestion{ID: uuidText(x.ID), Position: i + 1, Type: x.Type, Passage: x.shownPassage(),
			Stem: x.shown(x.Stem), Choices: x.shownChoices(), Figures: x.shownFigures(), Domain: x.Domain, Skill: x.Skill,
			Difficulty: textPtr(x.Difficulty), AnswerKind: x.answerKind(), Own: true})
	}
	return out, nil
}

// Checking ------------------------------------------------------------------------------

// Check is the next question to look at (null: none), and how it stands.
type Check struct {
	Left     int                           `json:"left"`
	Done     int                           `json:"done"`
	State    string                        `json:"state"`
	Question *Question                     `json:"question"`
	Images   map[string]practice.ImageLink `json:"images"`
	// Checked is the question just answered (after a tap), and MarkedAgain
	// how many finished works its new answer changed.
	Checked     *Question `json:"checked,omitempty"`
	MarkedAgain int       `json:"marked_again"`
}

// NextToCheck is the first question to look at after a number, else from the
// start.
func (s *Service) NextToCheck(ctx context.Context, teacher int32, id string, after int) (Check, error) {
	r, err := s.row(ctx, s.q(), teacher, id)
	if err != nil {
		return Check{}, err
	}
	qs, err := s.own(ctx, s.q(), r.ID)
	if err != nil {
		return Check{}, err
	}
	set, err := s.Set(ctx, teacher, id)
	if err != nil {
		return Check{}, err
	}
	out := Check{State: set.State, Images: map[string]practice.ImageLink{}}
	var next *own
	for i, x := range qs {
		switch {
		case !x.toCheck():
			if len(x.Flags) > 0 {
				out.Done++
			}
			continue
		case next == nil, int(next.Number) <= after && int(x.Number) > after:
			next = &qs[i]
		}
		out.Left++
	}
	if next != nil && r.State == dbRead {
		v := s.view(*next)
		out.Question, out.Images = &v, s.images(*next)
	}
	return out, nil
}

// Tap is a one-tap answer to a question to check.
type Tap struct {
	Do     string `json:"do"` // ok | answer | leave_out | undo
	Answer string `json:"answer"`
}

// CheckQuestion saves a tap and gives the next question.
func (s *Service) CheckQuestion(ctx context.Context, teacher int32, set, id string, in Tap) (Check, error) {
	var done own
	again := 0
	err := s.edit(ctx, teacher, set, id, func(q *ownhomeworkdb.Queries, x *own) (bool, error) {
		switch in.Do {
		case "ok":
			if x.unread() {
				return false, &InputError{"Part of this question couldn't be read. Write it in, or leave it out."}
			}
			if !x.answered() {
				return false, &InputError{"This question has no answer yet. Give the answer, or leave it out."}
			}
			x.LeftOut, x.CheckedAt = false, stamp(s.now())
		case "answer":
			if x.unread() {
				return false, &InputError{"Part of this question couldn't be read. Write it in, or leave it out."}
			}
			if err := x.setAnswer(in.Answer); err != nil {
				return false, err
			}
			x.LeftOut, x.CheckedAt = false, stamp(s.now())
			return true, nil
		case "leave_out":
			x.LeftOut = true
		case "undo":
			x.LeftOut, x.CheckedAt = false, pgtype.Timestamptz{}
		default:
			return false, &InputError{"do is ok, answer, leave_out or undo"}
		}
		return false, nil
	}, &done, &again)
	if err != nil {
		return Check{}, err
	}
	out, err := s.NextToCheck(ctx, teacher, set, int(done.Number))
	if err != nil {
		return Check{}, err
	}
	v := s.view(done)
	out.Checked, out.MarkedAgain = &v, again
	maps.Copy(out.Images, s.images(done))
	return out, nil
}

// setAnswer makes answer the right one. The explanation is then the solution
// that gives it: another's would teach the wrong answer.
func (x *own) setAnswer(answer string) error {
	answer = strings.TrimSpace(answer)
	before := x.answer()
	if x.Type == "mcq" {
		l := strings.ToUpper(answer)
		if x.choices[l] == "" {
			return &InputError{"The answer is one of the choices."}
		}
		x.Correct = text(l)
	} else {
		if answer == "" || len([]rune(answer)) > maxTyped {
			return &InputError{fmt.Sprintf("Type the answer: 1 to %d characters.", maxTyped)}
		}
		x.Accepted = []string{answer}
	}
	if before != nil && alike(*before, *x.answer()) {
		return nil
	}
	x.Explanation = ""
	for _, sv := range x.solves {
		if sv.Error == "" && alike(sv.Answer, *x.answer()) {
			x.Explanation = sv.Solution
			break
		}
	}
	return nil
}

// edit changes one question of a set that has been read, and saves it:
// fn says whether what students or Mako read changed. When the answer
// changed, the finished work with the question is marked again.
func (s *Service) edit(ctx context.Context, teacher int32, set, id string, fn func(q *ownhomeworkdb.Queries, x *own) (bool, error), out *own, again *int) error {
	u, ok := parseUUID(id)
	if !ok {
		return ErrNotFound
	}
	return s.change(ctx, teacher, set, func(q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet) error {
		if r.State != dbRead {
			return notRead(r)
		}
		row, err := q.QuestionByID(ctx, ownhomeworkdb.QuestionByIDParams{SetID: r.ID, ID: u})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		x := read(row)
		was := read(row)
		content, err := fn(q, &x)
		if err != nil {
			return err
		}
		x.newOrder(was)
		if was.complete() && !x.complete() {
			if given, err := q.QuestionGiven(ctx, ownhomeworkdb.QuestionGivenParams{SetID: r.ID, QuestionID: u}); err != nil {
				return err
			} else if given {
				return &InputError{"Students already have this question, so it needs an answer. Give the right one."}
			}
		}
		if *out, err = s.save(ctx, q, x, content); err != nil {
			return err
		}
		used := figureFiles(out.figures)
		if old := slices.DeleteFunc(figureFiles(was.figures), func(k string) bool { return slices.Contains(used, k) }); len(old) > 0 {
			if err := q.AddOldFiles(ctx, ownhomeworkdb.AddOldFilesParams{ID: r.ID, Files: old}); err != nil {
				return err
			}
		}
		if !out.complete() {
			// Nothing to mark by yet: the finished work keeps its marks.
			return q.TouchSet(ctx, r.ID)
		}
		if x.Type != was.Type || x.Correct != was.Correct || !slices.Equal(x.Accepted, was.Accepted) || x.ListOrder != was.ListOrder {
			if *again, err = s.markAgain(ctx, q, r, *out); err != nil {
				return err
			}
		}
		return q.TouchSet(ctx, r.ID)
	})
}

func notRead(r ownhomeworkdb.HomeworkSet) error {
	if r.State == dbReading {
		return &StateError{Status: 409, Code: CodeSetState, Message: "This homework is still being read."}
	}
	return &StateError{Status: 409, Code: CodeSetState, Message: "This homework wasn't read."}
}

func (s *Service) save(ctx context.Context, q *ownhomeworkdb.Queries, x own, content bool) (own, error) {
	p := ownhomeworkdb.UpdateQuestionParams{ID: x.ID, Type: x.Type, Passage: x.Passage, Stem: x.Stem, Correct: x.Correct, Accepted: x.Accepted,
		Explanation: x.Explanation, Difficulty: x.Difficulty, LeftOut: x.LeftOut, CheckedAt: x.CheckedAt, ListOrder: x.ListOrder, ListOrderSet: x.ListOrderSet, Content: content}
	if x.Type == "mcq" {
		p.Choices, _ = json.Marshal(x.choices)
	}
	if x.figures == nil {
		x.figures = []examtests.Figure{}
	}
	p.Figures, _ = json.Marshal(x.figures)
	row, err := q.UpdateQuestion(ctx, p)
	return read(row), err
}

// markAgain marks finished work with the question again, after its answer
// changed; it says how many works came out different.
func (s *Service) markAgain(ctx context.Context, q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet, x own) (int, error) {
	works, err := q.FinishedWith(ctx, ownhomeworkdb.FinishedWithParams{SetID: r.ID, QuestionID: x.ID})
	if err != nil || len(works) == 0 {
		return 0, err
	}
	pq := x.packaged(r.Subject)
	changed := 0
	for _, w := range works {
		answers := map[string]*string{}
		marks, notes := map[string]bool{}, map[string]string{}
		if err := json.Unmarshal(w.Answers, &answers); err != nil {
			return 0, err
		}
		if len(w.Marks) > 0 {
			if err := json.Unmarshal(w.Marks, &marks); err != nil {
				return 0, err
			}
		}
		if len(w.MarkNotes) > 0 {
			if err := json.Unmarshal(w.MarkNotes, &notes); err != nil {
				return 0, err
			}
		}
		var m practice.Mark
		if a := answers[pq.ID]; a != nil {
			if m, err = s.Grade(ctx, pq, *a); err != nil {
				return 0, err
			}
		}
		other := marks[pq.ID] != m.Right
		if !other && notes[pq.ID] == m.Note {
			continue
		}
		marks[pq.ID] = m.Right
		if delete(notes, pq.ID); m.Note != "" {
			notes[pq.ID] = m.Note
		}
		correct := 0
		for _, id := range w.QuestionIds {
			if marks[uuidText(id)] {
				correct++
			}
		}
		var told []byte
		if len(notes) > 0 {
			told = mustJSON(notes)
		}
		if err := q.SaveMarks(ctx, ownhomeworkdb.SaveMarksParams{ID: w.ID, Marks: mustJSON(marks), MarkNotes: told, Correct: small(correct),
			Percent: small(correct * 100 / len(w.QuestionIds))}); err != nil {
			return 0, err
		}
		if other {
			changed++
		}
	}
	return changed, nil
}

func small(n int) pgtype.Int2 { return pgtype.Int2{Int16: int16(n), Valid: true} } //nolint:gosec // at most 100

// packaged is the question as assignments, their work and Mako read it.
func (x own) packaged(subject string) practice.PackageQuestion {
	q := practice.PackageQuestion{ID: uuidText(x.ID), Version: x.Version, Type: x.Type, Passage: x.shownPassage(), Stem: x.shown(x.Stem),
		Choices: x.shownChoices(), Figures: x.shownFigures(), Explanation: x.shown(x.Explanation), Domain: x.Domain, Skill: x.Skill,
		Difficulty: textPtr(x.Difficulty), Own: true, AnswerKind: x.answerKind(), ListOrder: x.ListOrder.String, Subject: subject}
	if x.Type == "mcq" {
		q.Key = textPtr(x.Correct)
	} else {
		q.Accepted = x.Accepted
	}
	return q
}

// ownQuestions are those of ids that are in a teacher's set.
func (s *Service) ownQuestions(ctx context.Context, ids []string) (map[string]practice.PackageQuestion, error) {
	us := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		if u, ok := parseUUID(id); ok {
			us = append(us, u)
		}
	}
	rows, err := s.q().OwnQuestions(ctx, us)
	if err != nil {
		return nil, err
	}
	out := make(map[string]practice.PackageQuestion, len(rows))
	for _, r := range rows {
		x := read(ownhomeworkdb.HomeworkSetQuestion{ID: r.ID, SetID: r.SetID, Number: r.Number, Type: r.Type, Passage: r.Passage, Stem: r.Stem,
			Choices: r.Choices, Figures: r.Figures, Correct: r.Correct, Accepted: r.Accepted, Explanation: r.Explanation, Domain: r.Domain,
			Skill: r.Skill, Difficulty: r.Difficulty, Version: r.Version, ListOrder: r.ListOrder})
		q := x.packaged(r.Subject)
		q.NoAI = r.NoAi
		out[q.ID] = q
	}
	return out, nil
}

// Bank is the sets as practice reads them (practice.WithOwn).
type Bank struct{ S *Service }

func (b Bank) Questions(ctx context.Context, ids []string) (map[string]practice.PackageQuestion, error) {
	return b.S.ownQuestions(ctx, ids)
}

func (b Bank) Grade(ctx context.Context, q practice.PackageQuestion, answer string) (practice.Mark, error) {
	return b.S.Grade(ctx, q, answer)
}

func (b Bank) FigureLinks(_ context.Context, keys []string) (map[string]practice.ImageLink, error) {
	out := map[string]practice.ImageLink{}
	for _, k := range keys {
		if l := b.S.picture(k); l != nil {
			out[k] = *l
		}
	}
	return out, nil
}

var _ practice.Own = Bank{}
