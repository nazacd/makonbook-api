package foundation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
)

// Practice (spec 41.8): attempts at a lesson's practice, a unit's
// checkpoint and the month tests; "your turn" checks; the live preview.

// OwnPaceTries is how many wrong answers an item of an own-pace set takes.
const OwnPaceTries = 2

// MaxSeconds bounds the time a student says they spent on one item.
const MaxSeconds = 6 * 60 * 60

// Extra practice: up to this many items of each set with a wrong answer,
// and this many in all.
const (
	extraPerSet = 3
	extraMax    = 10
)

// minutesPerItem is a timed test's time per item; the limit is rounded up
// to whole five minutes.
const minutesPerItem = 3

// TimeLimit is a checkpoint's or month test's time for n items.
func TimeLimit(n int) time.Duration {
	m := (n*minutesPerItem + 4) / 5 * 5
	return time.Duration(max(m, 5)) * time.Minute
}

// Errors of practice; the handler maps them to codes.
var (
	ErrStudentsOnly    = errors.New("only students practise")
	ErrLessonLocked    = errors.New("this lesson opens when your teacher starts it or marks the lesson before done (without a group: when you have done the lesson before)")
	ErrNotMarkable     = errors.New("this practice cannot be marked yet: the course needs a newer import")
	ErrNoItems         = errors.New("this practice has no exercises")
	ErrNoExtraPractice = errors.New("extra practice comes after a level check with wrong answers, and needs exercises of the same sets")
	ErrFinished        = errors.New("this attempt is finished")
	ErrNotOwnPace      = errors.New("this is a test: save the answers and submit it")
	ErrNotTest         = errors.New("this practice is checked item by item")
	ErrItemFinal       = errors.New("this exercise is finished")
	ErrSelfItem        = errors.New("this exercise is checked by the student: say whether you got it")
	ErrNotSelfItem     = errors.New("this exercise is marked by the machine")
	ErrBadKind         = errors.New("unknown practice kind")
)

// AnswerError is an answer that can't be taken; Fields says what is wrong,
// by field ("parts", "parts.1", "answers.<item>", "seconds.<item>").
type AnswerError struct{ Fields map[string]string }

func (e *AnswerError) Error() string { return "the answer can't be taken" }

// markItem is an item with everything marking needs.
type markItem struct {
	ItemStudent
	answer   ItemAnswer
	note     string
	sym      json.RawMessage
	fast     []*string
	key      string   // a multiple choice item's letter
	accepted []string // a grid-in item's answers
}

func (it markItem) self() bool {
	return it.Input != nil && len(it.Input.Parts) == 1 && it.Input.Parts[0].Kind == KindSelf
}

// bookAnswer is the book's answer sent with every mark: answer_corrected
// when there is one, else answer (the marker's form rules read it; items
// without sym are marked against it).
func (it markItem) bookAnswer() string {
	if it.answer.AnswerCorrected != "" {
		return it.answer.AnswerCorrected
	}
	return it.answer.Answer
}

func (s *Service) loadItems(ctx context.Context, q *foundationdb.Queries, version int32, ids []string) (map[string]markItem, error) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	rows, err := q.MarkItems(ctx, foundationdb.MarkItemsParams{Version: version, Ids: slices.Compact(ids)})
	if err != nil {
		return nil, err
	}
	out := make(map[string]markItem, len(rows))
	for _, r := range rows {
		var it markItem
		if err := json.Unmarshal(r.Student, &it.ItemStudent); err != nil {
			return nil, fmt.Errorf("item %s: %w", r.ItemID, err)
		}
		if err := json.Unmarshal(r.Reveal, &it.answer); err != nil {
			return nil, fmt.Errorf("item %s: %w", r.ItemID, err)
		}
		if len(r.Fast) > 0 {
			if err := json.Unmarshal(r.Fast, &it.fast); err != nil {
				return nil, fmt.Errorf("item %s: %w", r.ItemID, err)
			}
		}
		it.sym, it.note, it.key, it.accepted = r.Sym, r.Note.String, r.ChoiceKey.String, r.Accepted
		out[r.ItemID] = it
	}
	return out, nil
}

// How often one person may reach the marker (spec 41.7): "your turn" and
// own-pace checks together; previews apart, so typing never uses up the
// checks. Marks the API answers itself (the fast path) or from its cache,
// and readings from its cache, don't count; a test's submit is never limited.
const (
	MarkerCallsPerMinute = 60
	PreviewsPerMinute    = 120
)

// ErrTooManyMarks: the person has reached the marker too often this minute.
var ErrTooManyMarks = errors.New("too many answers checked in a minute; wait a little and try again")

// ErrTooManyPreviews: the person has asked for too many previews this minute.
var ErrTooManyPreviews = errors.New("too many previews in a minute; wait a little")

// allowMarker counts a check's call to the marker for who; an empty key is
// not limited.
func (s *Service) allowMarker(key string) error {
	if key == "" || s.limiter.Allow(key, s.now()) {
		return nil
	}
	return ErrTooManyMarks
}

// limitKey is the key who's marker calls are counted under.
func limitKey(who Who) string { return fmt.Sprintf("%s:%d", who.Kind, who.ID) }

// mark marks what a student typed: in Go when it can, else from the cache,
// else by the marker, counting the call against limit (a person's key;
// empty: not limited).
func (s *Service) mark(ctx context.Context, limit string, it markItem, parts []string) (marker.Mark, error) {
	if m, ok := goMark(it, parts); ok {
		return m, nil
	}
	if m, ok := fastMark(it, parts); ok {
		return m, nil
	}
	req := marker.Request{Item: it.ID, Form: it.Form, Sym: it.sym, Answer: it.bookAnswer(), Parts: parts}
	if m, ok := s.marker.Cached(req); ok {
		return m, nil
	}
	if err := s.allowMarker(limit); err != nil {
		return marker.Mark{}, err
	}
	return s.marker.Mark(ctx, req)
}

// badText says what is wrong with typed text: too long, or holding control
// characters (which no field takes).
func badText(text string) string {
	if utf8.RuneCountInString(text) > marker.MaxPart {
		return fmt.Sprintf("at most %d characters", marker.MaxPart)
	}
	for _, r := range text {
		if r < 0x20 || r == 0x7f {
			return "no control characters"
		}
	}
	return ""
}

// checkParts checks typed parts against an item's fields; blank parts are
// refused unless blank is allowed (a test's answers saved as one goes).
func checkParts(it markItem, parts []string, field string, blank bool) map[string]string {
	bad := map[string]string{}
	if it.Input == nil || len(parts) != len(it.Input.Parts) {
		want := 0
		if it.Input != nil {
			want = len(it.Input.Parts)
		}
		bad[field] = fmt.Sprintf("give %d part(s)", want)
		return bad
	}
	for i, p := range parts {
		switch msg := badText(p); {
		case msg != "":
			bad[fmt.Sprintf("%s.%d", field, i)] = msg
		case !blank && strings.TrimSpace(p) == "":
			bad[fmt.Sprintf("%s.%d", field, i)] = "type an answer"
		}
	}
	return bad
}

// AttemptView is an attempt as the student (or a teacher) sees it.
type AttemptView struct {
	ID               string                     `json:"id"`
	Kind             string                     `json:"kind"`
	Place            string                     `json:"place"` // the lesson, unit or test id
	Version          int32                      `json:"version"`
	OwnPace          bool                       `json:"own_pace"`
	TriesPerItem     int                        `json:"tries_per_item"`
	PassPercent      *int                       `json:"pass_percent"`
	StartedAt        time.Time                  `json:"started_at"`
	TimeLimitMinutes *int                       `json:"time_limit_minutes"`
	DeadlineAt       *time.Time                 `json:"deadline_at"`
	FinishedAt       *time.Time                 `json:"finished_at"`
	Late             bool                       `json:"late"`
	DueAt            *time.Time                 `json:"due_at"`
	Result           *AttemptResult             `json:"result"`
	Items            []AttemptItem              `json:"items"`
	Sets             map[string]json.RawMessage `json:"sets"`
	Figures          map[string]string          `json:"figures"`
	Passages         map[string]json.RawMessage `json:"passages"` // the reading passages its exercises name
	Course           string                     `json:"course"`
	// XPAwarded is the XP the request that finished the attempt earned (its
	// own events and the quests they finished); 0 on any other response.
	XPAwarded int `json:"xp_awarded"`
}

// viewAwarded is view with the XP the request earned.
func (s *Service) viewAwarded(ctx context.Context, q *foundationdb.Queries, a attempt, xp int) (*AttemptView, error) {
	v, err := s.view(ctx, q, a)
	if err != nil {
		return nil, err
	}
	v.XPAwarded = xp
	return v, nil
}

// AttemptResult is a finished attempt's score: right items of the items
// the machine marks (self-checked ones never count).
type AttemptResult struct {
	Correct int   `json:"correct"`
	Total   int   `json:"total"`
	Percent int   `json:"percent"`
	Passed  *bool `json:"passed"` // tests only
}

// AttemptItem is an exercise of an attempt and where the student is with it.
type AttemptItem struct {
	Item  ItemView      `json:"item"`
	State ItemStateView `json:"state"`
}

// ItemStateView is an item's state: what was typed, wrong tries, the last
// result and how each part was read; final once it is right, out of tries,
// self-checked, or its test submitted.
type ItemStateView struct {
	Parts     []string      `json:"parts"`
	Tries     int           `json:"tries"`
	TriesLeft int           `json:"tries_left"`
	Result    *string       `json:"result"`
	Final     bool          `json:"final"`
	Marks     []marker.Part `json:"marks"`
	Seconds   int           `json:"seconds"`
}

// AttemptBrief is an attempt in a list.
type AttemptBrief struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Place      string     `json:"place"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Final      int        `json:"final"`
	Items      int        `json:"items"`
	Correct    *int       `json:"correct"`
	Total      *int       `json:"total"`
	Percent    *int       `json:"percent"`
	Passed     *bool      `json:"passed"`
	Late       bool       `json:"late"`
}

func brief(a attempt) AttemptBrief {
	b := AttemptBrief{ID: uuidString(a.ID), Kind: a.Kind, Place: a.Place, StartedAt: a.StartedAt.Time,
		Final: a.finals(), Items: len(a.ItemIds), Correct: int2p(a.Correct), Total: int2p(a.Total), Percent: int2p(a.Percent), Late: a.Late}
	if a.FinishedAt.Valid {
		t := a.FinishedAt.Time
		b.FinishedAt = &t
	}
	if a.Passed.Valid {
		v := a.Passed.Bool
		b.Passed = &v
	}
	return b
}

// view lays out an attempt for its student. Answers come with final items
// of an own-pace set, with self-checked items (the student compares), and
// with every item of a submitted test.
func (s *Service) view(ctx context.Context, q *foundationdb.Queries, a attempt) (*AttemptView, error) {
	items, err := s.loadItems(ctx, q, a.Version, a.ItemIds)
	if err != nil {
		return nil, err
	}
	own := OwnPace(a.Kind)
	v := &AttemptView{ID: uuidString(a.ID), Kind: a.Kind, Place: a.Place, Version: a.Version, OwnPace: own,
		TriesPerItem: 1, StartedAt: a.StartedAt.Time, Late: a.Late, Items: []AttemptItem{},
		Sets: map[string]json.RawMessage{}, Figures: map[string]string{}, Passages: map[string]json.RawMessage{}, Course: a.Course}
	if own {
		v.TriesPerItem = OwnPaceTries
	}
	if a.Pass.Valid {
		p := percent(float64(a.Pass.Float32))
		v.PassPercent = &p
	}
	if a.DeadlineAt.Valid {
		t := a.DeadlineAt.Time
		m := int(t.Sub(a.StartedAt.Time).Round(time.Minute) / time.Minute)
		v.DeadlineAt, v.TimeLimitMinutes = &t, &m
	}
	if a.FinishedAt.Valid {
		t := a.FinishedAt.Time
		v.FinishedAt = &t
		r := &AttemptResult{Correct: int(a.Correct.Int16), Total: int(a.Total.Int16), Percent: int(a.Percent.Int16)}
		if a.Passed.Valid {
			p := a.Passed.Bool
			r.Passed = &p
		}
		v.Result = r
	}
	if a.DueID.Valid {
		if d, err := q.GetDue(ctx, a.DueID); err == nil {
			t := d.DueAt.Time
			v.DueAt = &t
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	// An exercise of one of the student's open tests keeps its answer back
	// here until the test is submitted (the course never puts one exercise
	// in both, but a test's answer must not come out through practice).
	inTest := map[string]bool{}
	if own {
		ids, err := q.OpenTestItems(ctx, foundationdb.OpenTestItemsParams{StudentClientID: a.StudentClientID, Course: a.Course})
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			inTest[id] = true
		}
	}
	var setIDs, figures, passages []string
	for _, id := range a.ItemIds {
		it, ok := items[id]
		if !ok {
			continue // gone from the version: never happens, versions are kept
		}
		x := a.items[id]
		iv := ItemView{ItemStudent: it.ItemStudent}
		if (own && (x.Final || it.self()) && !inTest[id]) || (!own && a.FinishedAt.Valid) {
			ans := it.answer
			iv.ItemAnswer = &ans
		}
		figures = append(figures, itemFigures(it.ItemStudent, iv.ItemAnswer)...)
		if it.Passage != "" {
			passages = append(passages, it.Passage)
		}
		setIDs = append(setIDs, it.Set)
		sv := ItemStateView{Parts: x.Parts, Tries: x.Tries, Final: x.Final, Marks: x.Marks, Seconds: x.Seconds}
		if sv.Parts == nil {
			sv.Parts = []string{}
		}
		if sv.Marks == nil {
			sv.Marks = []marker.Part{}
		}
		if x.Result != "" {
			r := x.Result
			sv.Result = &r
		}
		if own && !x.Final && !it.self() {
			sv.TriesLeft = OwnPaceTries - x.Tries
		} else if !own && !a.FinishedAt.Valid {
			sv.TriesLeft = 1
		}
		v.Items = append(v.Items, AttemptItem{Item: iv, State: sv})
	}
	if err := s.fillSetsFigures(ctx, q, a.Version, setIDs, figures, v.Sets, v.Figures); err != nil {
		return nil, err
	}
	if err := fillPassages(ctx, q, a.Version, passages, v.Passages); err != nil {
		return nil, err
	}
	return v, nil
}

// itemFigures are the figures an exercise shows: its own, its choices', and
// its answer's when the answer is shown.
func itemFigures(it ItemStudent, ans *ItemAnswer) []string {
	var out []string
	if it.Figure != "" {
		out = append(out, it.Figure)
	}
	for _, c := range it.Choices {
		if c.Figure != "" {
			out = append(out, c.Figure)
		}
	}
	if ans != nil && ans.AnswerFigure != "" {
		out = append(out, ans.AnswerFigure)
	}
	return out
}

// fillPassages reads the passages named into out.
func fillPassages(ctx context.Context, q *foundationdb.Queries, version int32, ids []string, out map[string]json.RawMessage) error {
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	rows, err := q.Passages(ctx, foundationdb.PassagesParams{Version: version, Ids: slices.Compact(ids)})
	if err != nil {
		return err
	}
	for _, r := range rows {
		out[r.PassageID] = r.Data
	}
	return nil
}

func (s *Service) fillSetsFigures(ctx context.Context, q *foundationdb.Queries, version int32, setIDs, figures []string, sets map[string]json.RawMessage, figs map[string]string) error {
	slices.Sort(setIDs)
	rows, err := q.Sets(ctx, foundationdb.SetsParams{Version: version, Ids: slices.Compact(setIDs)})
	if err != nil {
		return err
	}
	for _, r := range rows {
		sets[r.SetID] = r.Data
	}
	slices.Sort(figures)
	frows, err := q.Figures(ctx, foundationdb.FiguresParams{Version: version, Paths: slices.Compact(figures)})
	if err != nil {
		return err
	}
	for _, r := range frows {
		figs[r.Path] = r.Body
	}
	return nil
}

// Start returns the student's open attempt at a practice, or starts one:
// kind is a lesson's practice (place: the lesson), checkpoint (the unit),
// month_test (the test) or an extra stop's (the extra stop).
func (s *Service) Start(ctx context.Context, who Who, course, kind, place string) (*AttemptView, error) {
	if who.Kind != people.KindStudent {
		return nil, ErrStudentsOnly
	}
	if !slices.Contains(Kinds, kind) {
		return nil, ErrBadKind
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, err
	}
	q := foundationdb.New(s.pool)
	var items []string
	var pass *float64
	timed, version, deferSwap := false, lc.version, false
	switch kind {
	case KindStopReview, KindStopFresh, KindStopLevelCheck:
		x, ok := st.extraStops[place]
		if !ok || x.RemovedAt.Valid || st.gate == nil || st.gate.state[place] == "" {
			return nil, ErrNotFound
		}
		if state, lock := st.stopState(place); state == StateLocked {
			return nil, &LockedError{Lock: lock}
		}
		version = x.Version
		switch kind {
		case KindStopReview:
			items = x.Review
		case KindStopFresh:
			items = x.Fresh
		case KindStopLevelCheck:
			items = x.LevelCheck
			p := float64(x.Pass)
			pass = &p
			// A retake swaps its items as the lesson's level check retakes do.
			if slices.ContainsFunc(st.attempts, func(a attempt) bool { return a.Kind == kind && a.Place == place && a.finished() }) {
				deferSwap = true
			}
		}
	case KindCheckpoint:
		u, ok := lc.unit(place)
		if !ok || len(u.Lessons) == 0 {
			return nil, ErrNotFound
		}
		if !st.checkpoints[place].Open {
			return nil, lockError(st, u.Lessons[len(u.Lessons)-1])
		}
		items, pass, timed = u.Checkpoint.Items, &u.Checkpoint.Pass, true
	case KindMonthTest:
		t, ok := lc.test(place)
		if !ok {
			return nil, ErrNotFound
		}
		if !st.tests[place].Open {
			return nil, lockError(st, t.AfterLesson)
		}
		items, pass, timed = t.Items, &t.Pass, true
	default:
		_, m, ok := lc.lesson(place)
		if !ok {
			return nil, ErrNotFound
		}
		if !st.open(place) {
			return nil, lockError(st, place)
		}
		pr := m.Practice
		switch kind {
		case KindWarmUp:
			items = pr.WarmUp
		case KindClasswork:
			items = pr.Classwork
		case KindHomeworkCore:
			items = pr.HomeworkCore
		case KindHomeworkExtra:
			items = pr.HomeworkExtra
		case KindLevelCheck:
			pass = &pr.LevelCheck.Pass
		}
	}
	if open, err := q.OpenAttempt(ctx, foundationdb.OpenAttemptParams{StudentClientID: who.ID, Course: course, Place: place, Kind: kind}); err == nil {
		a, err := decodeAttempt(open)
		if err != nil {
			return nil, err
		}
		return s.view(ctx, q, a)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	switch kind {
	case KindLevelCheck:
		if items, err = s.levelCheckItems(ctx, q, lc, st, place); err != nil {
			return nil, err
		}
	case KindStopLevelCheck:
		if deferSwap {
			if items, err = s.swapItems(ctx, q, lc, st, st.extraStops[place].LessonID, version, items); err != nil {
				return nil, err
			}
			version = lc.version // the swapped items are the live version's
		}
	case KindExtraPractice:
		if items, err = s.extraItems(ctx, q, lc, st, place); err != nil {
			return nil, err
		}
	}
	if len(items) == 0 {
		return nil, ErrNoItems
	}
	loaded, err := s.loadItems(ctx, q, version, items)
	if err != nil {
		return nil, err
	}
	state := map[string]*itemState{}
	for _, id := range items {
		it, ok := loaded[id]
		if !ok || !it.Markable() {
			return nil, ErrNotMarkable
		}
		state[id] = &itemState{}
	}
	body, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	params := foundationdb.InsertAttemptParams{StudentClientID: who.ID, Course: course, Place: place, Kind: kind,
		Version: version, ItemIds: items, State: body}
	if pass != nil {
		params.Pass = pgtype.Float4{Float32: float32(*pass), Valid: true}
	}
	if timed {
		params.DeadlineAt = pgtype.Timestamptz{Time: s.now().Add(TimeLimit(len(items))), Valid: true}
	}
	if d, ok := st.dues[kind+":"+place]; ok {
		params.DueID = d.ID
	}
	row, err := q.InsertAttempt(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) { // started at the same moment elsewhere
		row, err = q.OpenAttempt(ctx, foundationdb.OpenAttemptParams{StudentClientID: who.ID, Course: course, Place: place, Kind: kind})
	}
	if err != nil {
		return nil, err
	}
	a, err := decodeAttempt(row)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, q, a)
}

// LockedError: a lesson (or the lesson a checkpoint or test follows) is
// locked for the student; Lock says why.
type LockedError struct{ Lock string }

func (e *LockedError) Error() string {
	if e.Lock == LockEnrolledOnly {
		return ErrEnrolledOnly.Error()
	}
	return ErrLessonLocked.Error()
}

func lockError(st *standing, lessonID string) error {
	_, lock := st.state(lessonID)
	if st.gate != nil && lock == "" {
		lock = LockNotStarted
	}
	if lock == "" {
		lock = LockPreviousLesson
	}
	return &LockedError{Lock: lock}
}

// candidate is an item a retake or extra practice may use.
type candidate struct {
	id string
	markItem
}

// lessonCandidates are the exercises of a lesson's sets (its pool) that
// the course names nowhere else (lc.reserved): never another practice's,
// a checkpoint's, a month test's, a worked example or "your turn". Only
// such exercises may be drawn for a retake or extra practice, so their
// answers never come out through a fixed list, nor a fixed list's through
// them (spec 41.8).
func (s *Service) lessonCandidates(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, lessonID string) ([]candidate, error) {
	pool, err := q.PoolItems(ctx, foundationdb.PoolItemsParams{Version: lc.version, LessonID: pgtype.Text{String: lessonID, Valid: true}})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(pool))
	for _, r := range pool {
		if !lc.reserved[r.ItemID] {
			ids = append(ids, r.ItemID)
		}
	}
	items, err := s.loadItems(ctx, q, lc.version, ids)
	if err != nil {
		return nil, err
	}
	var out []candidate
	for _, id := range sortedKeys(items) {
		it := items[id]
		if it.Excluded != "" || !it.Markable() || it.self() {
			continue
		}
		out = append(out, candidate{id: id, markItem: it})
	}
	rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] }) //nolint:gosec // variety, not secrecy
	return out, nil
}

// seen is every item of the student's attempts.
func (st *standing) seen() map[string]bool {
	out := map[string]bool{}
	for _, a := range st.attempts {
		for _, id := range a.ItemIds {
			out[id] = true
		}
	}
	return out
}

// levelCheckItems: the level check's items the first time; on a retake each
// item is swapped for an item the student has not had in any attempt, of
// the same set and difficulty, from the lesson's pool (lessonCandidates),
// when there is one: never an item of an extra stop of the student's groups
// (st.groupStopItems), which the student meets there.
func (s *Service) levelCheckItems(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, st *standing, lessonID string) ([]string, error) {
	_, m, _ := lc.lesson(lessonID)
	original := m.Practice.LevelCheck.Items
	retake := slices.ContainsFunc(st.attempts, func(a attempt) bool {
		return a.Kind == KindLevelCheck && a.Place == lessonID && a.finished()
	})
	if !retake {
		return original, nil
	}
	return s.swapItems(ctx, q, lc, st, lessonID, lc.version, original)
}

// swapItems swaps each of items (of version) for a candidate of the lesson's
// pool of the same set and difficulty that the student has not had and no
// extra stop of their groups holds; an item with none left stays.
func (s *Service) swapItems(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, st *standing, lessonID string, version int32,
	original []string) ([]string, error) {
	orig, err := s.loadItems(ctx, q, version, original)
	if err != nil {
		return nil, err
	}
	cands, err := s.lessonCandidates(ctx, q, lc, lessonID)
	if err != nil {
		return nil, err
	}
	seen, stops := st.seen(), st.groupStopItems()
	out := make([]string, 0, len(original))
	for _, id := range original {
		o := orig[id]
		pick := id
		for _, c := range cands {
			if !seen[c.id] && !stops[c.id] && c.Set == o.Set && c.Difficulty == o.Difficulty {
				pick = c.id
				seen[c.id] = true
				break
			}
		}
		out = append(out, pick)
	}
	return out, nil
}

// extraItems: after a level check with wrong answers, exercises of the sets
// of those answers from the lesson's pool and extra homework, unseen first.
func (s *Service) extraItems(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, st *standing, lessonID string) ([]string, error) {
	var last *attempt
	for i := range st.attempts {
		a := &st.attempts[i]
		if a.Kind == KindLevelCheck && a.Place == lessonID && a.finished() {
			last = a
		}
	}
	if last == nil {
		return nil, ErrNoExtraPractice
	}
	items, err := s.loadItems(ctx, q, last.Version, last.ItemIds)
	if err != nil {
		return nil, err
	}
	var sets []string
	for _, id := range last.ItemIds {
		if x := last.items[id]; x.Result != marker.Right && !items[id].self() && !slices.Contains(sets, items[id].Set) {
			sets = append(sets, items[id].Set)
		}
	}
	if len(sets) == 0 {
		return nil, ErrNoExtraPractice
	}
	cands, err := s.lessonCandidates(ctx, q, lc, lessonID)
	if err != nil {
		return nil, err
	}
	// Never an exercise of an open attempt (a retake under way above all).
	busy := map[string]bool{}
	for _, a := range st.attempts {
		if !a.finished() {
			for _, id := range a.ItemIds {
				busy[id] = true
			}
		}
	}
	stops := st.groupStopItems() // met in the extra stops: never shown here first
	cands = slices.DeleteFunc(cands, func(c candidate) bool { return busy[c.id] || stops[c.id] })
	seen := st.seen()
	slices.SortStableFunc(cands, func(a, b candidate) int { // unseen first
		switch {
		case seen[a.id] == seen[b.id]:
			return 0
		case seen[a.id]:
			return 1
		}
		return -1
	})
	var out []string
	for _, set := range sets {
		n := 0
		for _, c := range cands {
			if c.Set == set && n < extraPerSet && len(out) < extraMax && !slices.Contains(last.ItemIds, c.id) {
				out = append(out, c.id)
				n++
			}
		}
	}
	if len(out) == 0 {
		return nil, ErrNoExtraPractice
	}
	return out, nil
}

// Attempt is one of the student's attempts in a course.
func (s *Service) Attempt(ctx context.Context, who Who, course, id string) (*AttemptView, error) {
	q := foundationdb.New(s.pool)
	a, err := s.own(ctx, q, who, course, id)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, q, a)
}

// own reads an attempt of who's in a course (ErrNotFound for anyone
// else's, and another course's).
func (s *Service) own(ctx context.Context, q *foundationdb.Queries, who Who, course, id string) (attempt, error) {
	if who.Kind != people.KindStudent {
		return attempt{}, ErrStudentsOnly
	}
	uid, ok := parseUUID(id)
	if !ok {
		return attempt{}, ErrNotFound
	}
	row, err := q.GetAttempt(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (row.StudentClientID != who.ID || row.Course != course)) {
		return attempt{}, ErrNotFound
	}
	if err != nil {
		return attempt{}, err
	}
	return decodeAttempt(row)
}

// change runs fn on the attempt locked, then saves it, finishing it when
// fn says so; the answers fn logs go in the same transaction.
func (s *Service) change(ctx context.Context, id pgtype.UUID, fn func(a *attempt, log func(foundationdb.InsertAnswerParams)) (finish bool, err error)) (attempt, bool, error) {
	var out attempt
	finished := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := foundationdb.New(tx)
		row, err := q.LockAttempt(ctx, id)
		if err != nil {
			return err
		}
		a, err := decodeAttempt(row)
		if err != nil {
			return err
		}
		if a.finished() {
			return ErrFinished
		}
		var logs []foundationdb.InsertAnswerParams
		finish, err := fn(&a, func(p foundationdb.InsertAnswerParams) { logs = append(logs, p) })
		if err != nil {
			return err
		}
		for _, p := range logs {
			p.StudentClientID, p.Course, p.AttemptID = a.StudentClientID, a.Course, a.ID
			if err := q.InsertAnswer(ctx, p); err != nil {
				return err
			}
		}
		body, err := json.Marshal(a.items)
		if err != nil {
			return err
		}
		if !finish {
			if err := q.SaveAttempt(ctx, foundationdb.SaveAttemptParams{ID: a.ID, State: body}); err != nil {
				return err
			}
			out = a
			return nil
		}
		now := s.now()
		items, err := s.loadItems(ctx, q, a.Version, a.ItemIds)
		if err != nil {
			return err
		}
		correct, total := 0, 0
		for _, id := range a.ItemIds {
			if items[id].self() {
				continue
			}
			total++
			if a.items[id].Result == marker.Right {
				correct++
			}
		}
		pct := 0
		if total > 0 {
			pct = correct * 100 / total
		}
		p := foundationdb.FinishAttemptParams{ID: a.ID, State: body, FinishedAt: pgtype.Timestamptz{Time: now, Valid: true},
			Late: a.DeadlineAt.Valid && now.After(a.DeadlineAt.Time), Correct: int2(correct), Total: int2(total), Percent: int2(pct)}
		if a.Pass.Valid {
			p.Passed = pgtype.Bool{Bool: total > 0 && float64(correct) >= float64(a.Pass.Float32)*float64(total)-1e-6, Valid: true}
		}
		if err := q.FinishAttempt(ctx, p); err != nil {
			return err
		}
		row, err = q.GetAttempt(ctx, a.ID)
		if err != nil {
			return err
		}
		out, err = decodeAttempt(row)
		finished = true
		return err
	})
	return out, finished, err
}

func int2(n int) pgtype.Int2 { return pgtype.Int2{Int16: int16(min(n, 32767)), Valid: true} } //nolint:gosec // clamped

func allFinal(a *attempt) bool {
	for _, id := range a.ItemIds {
		if !a.items[id].Final {
			return false
		}
	}
	return true
}

func marksJSON(parts []marker.Part) []byte {
	b, err := json.Marshal(parts)
	if err != nil || parts == nil {
		return []byte("[]")
	}
	return b
}

// Check marks one item of an own-pace set: two wrong answers at most; a
// wrong form or an answer that can't be read uses no try. The item is final
// once right or after its second wrong answer, and the set once every item
// is final.
func (s *Service) Check(ctx context.Context, who Who, course, attemptID, itemID string, parts []string) (*AttemptView, error) {
	q := foundationdb.New(s.pool)
	a, err := s.own(ctx, q, who, course, attemptID)
	if err != nil {
		return nil, err
	}
	switch {
	case a.finished():
		return nil, ErrFinished
	case !OwnPace(a.Kind):
		return nil, ErrNotOwnPace
	case !slices.Contains(a.ItemIds, itemID):
		return nil, ErrNotFound
	case a.items[itemID].Final:
		return nil, ErrItemFinal
	}
	items, err := s.loadItems(ctx, q, a.Version, []string{itemID})
	if err != nil {
		return nil, err
	}
	it := items[itemID]
	if it.self() {
		return nil, ErrSelfItem
	}
	if bad := checkParts(it, parts, "parts", false); len(bad) > 0 {
		return nil, &AnswerError{Fields: bad}
	}
	m, err := s.mark(ctx, limitKey(who), it, parts)
	if err != nil {
		return nil, err
	}
	les, err := s.answerLesson(ctx, q, a)
	if err != nil {
		return nil, err
	}
	done, finished, err := s.change(ctx, a.ID, func(a *attempt, log func(foundationdb.InsertAnswerParams)) (bool, error) {
		x := a.items[itemID]
		if x.Final {
			return false, ErrItemFinal
		}
		x.Parts, x.Result, x.Marks = parts, m.Result, m.Parts
		if m.Result == marker.Wrong {
			x.Tries++
		}
		x.Final = m.Result == marker.Right || x.Tries >= OwnPaceTries
		log(foundationdb.InsertAnswerParams{ItemID: itemID, Kind: a.Kind, Parts: parts, Result: m.Result, Marks: marksJSON(m.Parts), Fast: m.Fast,
			LessonID: les})
		return allFinal(a), nil
	})
	if err != nil {
		return nil, err
	}
	xp := 0
	if finished {
		xp = s.award(ctx, who, done)
	}
	return s.viewAwarded(ctx, q, done, xp)
}

// SelfCheck is a student's own verdict on an item a person marks (check:
// teacher), in an own-pace set: it finishes the item and never counts in a
// score.
func (s *Service) SelfCheck(ctx context.Context, who Who, course, attemptID, itemID string, right bool) (*AttemptView, error) {
	q := foundationdb.New(s.pool)
	a, err := s.own(ctx, q, who, course, attemptID)
	if err != nil {
		return nil, err
	}
	switch {
	case a.finished():
		return nil, ErrFinished
	case !OwnPace(a.Kind):
		return nil, ErrNotOwnPace
	case !slices.Contains(a.ItemIds, itemID):
		return nil, ErrNotFound
	}
	items, err := s.loadItems(ctx, q, a.Version, []string{itemID})
	if err != nil {
		return nil, err
	}
	if !items[itemID].self() {
		return nil, ErrNotSelfItem
	}
	result := marker.Wrong
	if right {
		result = marker.Right
	}
	les, err := s.answerLesson(ctx, q, a)
	if err != nil {
		return nil, err
	}
	done, finished, err := s.change(ctx, a.ID, func(a *attempt, log func(foundationdb.InsertAnswerParams)) (bool, error) {
		x := a.items[itemID]
		if x.Final {
			return false, ErrItemFinal
		}
		x.Result, x.Final = result, true
		log(foundationdb.InsertAnswerParams{ItemID: itemID, Kind: "self", Parts: []string{}, Result: result, Marks: []byte("[]"), LessonID: les})
		return allFinal(a), nil
	})
	if err != nil {
		return nil, err
	}
	xp := 0
	if finished {
		xp = s.award(ctx, who, done)
	}
	return s.viewAwarded(ctx, q, done, xp)
}

// answerLesson is the lesson an attempt's answers are kept under: its
// place, or an extra stop's lesson; none for a checkpoint or a month test.
func (s *Service) answerLesson(ctx context.Context, q *foundationdb.Queries, a attempt) (pgtype.Text, error) {
	switch {
	case a.Kind == KindCheckpoint || a.Kind == KindMonthTest:
		return pgtype.Text{}, nil
	case a.Kind == KindHomeworkSimilar:
		lesson, _, _ := strings.Cut(a.Place, "/")
		return pgtype.Text{String: lesson, Valid: true}, nil
	case slices.Contains(StopKinds, a.Kind):
		id, ok := parseUUID(a.Place)
		if !ok {
			return pgtype.Text{}, nil
		}
		rows, err := q.ExtraStopsByID(ctx, []pgtype.UUID{id})
		if err != nil || len(rows) == 0 {
			return pgtype.Text{}, err
		}
		return pgtype.Text{String: rows[0].LessonID, Valid: true}, nil
	}
	return pgtype.Text{String: a.Place, Valid: true}, nil
}

// Answers is a test's answers as the student goes: per item the parts
// typed (an empty list clears the item), and seconds spent so far per item.
type Answers struct {
	Answers map[string][]string `json:"answers"`
	Seconds map[string]float64  `json:"seconds"`
}

func (s *Service) checkAnswers(ctx context.Context, q *foundationdb.Queries, a attempt, in Answers) error {
	ids := make([]string, 0, len(in.Answers))
	for id := range in.Answers {
		ids = append(ids, id)
	}
	items, err := s.loadItems(ctx, q, a.Version, ids)
	if err != nil {
		return err
	}
	bad := map[string]string{}
	for id, parts := range in.Answers {
		it, ok := items[id]
		switch {
		case !ok || !slices.Contains(a.ItemIds, id):
			bad["answers."+id] = "not an exercise of this test"
		case it.self():
			bad["answers."+id] = "this exercise takes no answer"
		case len(parts) > 0:
			for k, v := range checkParts(it, parts, "answers."+id, true) {
				bad[k] = v
			}
		}
	}
	for id, sec := range in.Seconds {
		if !slices.Contains(a.ItemIds, id) || sec < 0 || sec > MaxSeconds || sec != float64(int(sec)) {
			bad["seconds."+id] = fmt.Sprintf("whole seconds from 0 to %d, for an exercise of this test", MaxSeconds)
		}
	}
	if len(bad) > 0 {
		return &AnswerError{Fields: bad}
	}
	return nil
}

func applyAnswers(a *attempt, in Answers) {
	for id, parts := range in.Answers {
		x := a.items[id]
		if len(parts) == 0 {
			x.Parts = nil
		} else {
			x.Parts = parts
		}
	}
	for id, sec := range in.Seconds {
		a.items[id].Seconds = int(sec)
	}
}

// SaveAnswers keeps a test's answers as the student goes.
func (s *Service) SaveAnswers(ctx context.Context, who Who, course, attemptID string, in Answers) (*AttemptView, error) {
	q := foundationdb.New(s.pool)
	a, err := s.own(ctx, q, who, course, attemptID)
	if err != nil {
		return nil, err
	}
	switch {
	case a.finished():
		return nil, ErrFinished
	case OwnPace(a.Kind):
		return nil, ErrNotTest
	}
	if err := s.checkAnswers(ctx, q, a, in); err != nil {
		return nil, err
	}
	saved, _, err := s.change(ctx, a.ID, func(a *attempt, _ func(foundationdb.InsertAnswerParams)) (bool, error) {
		applyAnswers(a, in)
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	return s.view(ctx, q, saved)
}

// markWorkers bounds the marks asked of the marker at once for one test.
const markWorkers = 4

// Submit saves a test's last answers, then marks them all and finishes it.
// If the marker is down the answers stay saved and the test open (503): the
// student submits again. A submit after the time limit is marked and
// flagged late.
func (s *Service) Submit(ctx context.Context, who Who, course, attemptID string, in Answers) (*AttemptView, error) {
	q := foundationdb.New(s.pool)
	a, err := s.own(ctx, q, who, course, attemptID)
	if err != nil {
		return nil, err
	}
	switch {
	case a.finished():
		return s.view(ctx, q, a) // submitted already
	case OwnPace(a.Kind):
		return nil, ErrNotTest
	}
	if err := s.checkAnswers(ctx, q, a, in); err != nil {
		return nil, err
	}
	if len(in.Answers) > 0 || len(in.Seconds) > 0 {
		if a, _, err = s.change(ctx, a.ID, func(a *attempt, _ func(foundationdb.InsertAnswerParams)) (bool, error) {
			applyAnswers(a, in)
			return false, nil
		}); err != nil {
			return nil, err
		}
	}
	items, err := s.loadItems(ctx, q, a.Version, a.ItemIds)
	if err != nil {
		return nil, err
	}
	marks := map[string]marker.Mark{}
	var mu sync.Mutex
	var firstErr error
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range markWorkers {
		wg.Go(func() {
			for id := range jobs {
				m, err := s.mark(ctx, "", items[id], a.items[id].Parts)
				mu.Lock()
				if err != nil && firstErr == nil {
					firstErr = err
				}
				marks[id] = m
				mu.Unlock()
			}
		})
	}
	for _, id := range a.ItemIds {
		if x := a.items[id]; !items[id].self() && !blank(x.Parts) {
			jobs <- id
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	les, err := s.answerLesson(ctx, q, a)
	if err != nil {
		return nil, err
	}
	done, finished, err := s.change(ctx, a.ID, func(b *attempt, log func(foundationdb.InsertAnswerParams)) (bool, error) {
		for _, id := range b.ItemIds {
			x := b.items[id]
			x.Final = true
			if items[id].self() {
				continue
			}
			if !slices.Equal(x.Parts, a.items[id].Parts) { // saved again while marking: mark what was marked
				x.Parts = a.items[id].Parts
			}
			m, ok := marks[id]
			if !ok {
				x.Result, x.Marks = "blank", nil
				log(foundationdb.InsertAnswerParams{ItemID: id, Kind: b.Kind, Parts: nonNil(x.Parts), Result: "blank", Marks: []byte("[]"), LessonID: les})
				continue
			}
			x.Result, x.Marks = m.Result, m.Parts
			log(foundationdb.InsertAnswerParams{ItemID: id, Kind: b.Kind, Parts: x.Parts, Result: m.Result, Marks: marksJSON(m.Parts), Fast: m.Fast, LessonID: les})
		}
		return true, nil
	})
	if errors.Is(err, ErrFinished) { // submitted at the same moment elsewhere
		return s.Attempt(ctx, who, course, attemptID)
	}
	if err != nil {
		return nil, err
	}
	xp := 0
	if finished {
		xp = s.award(ctx, who, done)
	}
	return s.viewAwarded(ctx, q, done, xp)
}

func blank(parts []string) bool {
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			return false
		}
	}
	return true
}

func nonNil(parts []string) []string {
	if parts == nil {
		return []string{}
	}
	return parts
}

// TryResult is the mark of a "your turn" exercise.
type TryResult struct {
	Item   string        `json:"item"`
	Result string        `json:"result"`
	Parts  []marker.Part `json:"parts"`
}

// Try marks a "your turn" exercise of a lesson open to who: any number of
// tries, nothing counts; a student's tries are kept for their teachers.
func (s *Service) Try(ctx context.Context, who Who, course, lessonID, itemID string, parts []string) (*TryResult, error) {
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	_, m, ok := lc.lesson(lessonID)
	if !ok {
		return nil, ErrNotFound
	}
	if !slices.ContainsFunc(m.Steps, func(st Step) bool { return slices.Contains(st.Try, itemID) }) {
		return nil, ErrNotFound
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, err
	}
	if !st.open(lessonID) {
		return nil, lockError(st, lessonID)
	}
	q := foundationdb.New(s.pool)
	items, err := s.loadItems(ctx, q, lc.version, []string{itemID})
	if err != nil {
		return nil, err
	}
	it, ok := items[itemID]
	switch {
	case !ok:
		return nil, ErrNotFound
	case !it.Markable():
		return nil, ErrNotMarkable
	case it.self():
		return nil, ErrSelfItem
	}
	if bad := checkParts(it, parts, "parts", false); len(bad) > 0 {
		return nil, &AnswerError{Fields: bad}
	}
	mk, err := s.mark(ctx, limitKey(who), it, parts)
	if err != nil {
		return nil, err
	}
	if who.Kind == people.KindStudent {
		if err := q.InsertAnswer(ctx, foundationdb.InsertAnswerParams{StudentClientID: who.ID, Course: course, ItemID: itemID,
			LessonID: pgtype.Text{String: lessonID, Valid: true}, Kind: "try", Parts: parts, Result: mk.Result,
			Marks: marksJSON(mk.Parts), Fast: mk.Fast}); err != nil {
			return nil, err
		}
	}
	return &TryResult{Item: itemID, Result: mk.Result, Parts: mk.Parts}, nil
}

// Preview is the live preview of what a student types: how the marker
// reads it.
func (s *Service) Preview(ctx context.Context, who Who, kind, text string) (marker.Reading, error) {
	if !slices.Contains(InputKinds, kind) || kind == KindSelf || kind == KindMCQ {
		return marker.Reading{}, &AnswerError{Fields: map[string]string{"kind": "not an answer kind"}}
	}
	if msg := badText(text); msg != "" {
		return marker.Reading{}, &AnswerError{Fields: map[string]string{"text": msg}}
	}
	if strings.TrimSpace(text) == "" {
		empty := ""
		return marker.Reading{Read: &empty}, nil
	}
	if kind == KindGridIn {
		return goRead(text), nil
	}
	if r, ok := s.marker.CachedRead(kind, text); ok {
		return r, nil
	}
	if !s.previews.Allow(limitKey(who), s.now()) {
		return marker.Reading{}, ErrTooManyPreviews
	}
	return s.marker.Read(ctx, kind, text)
}
