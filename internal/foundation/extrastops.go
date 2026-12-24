package foundation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
)

// Extra stops (spec 42.5): a revision lesson a teacher adds for a group after
// a lesson (no limit). The API chooses its exercises when it is added, from
// the live version, and keeps them:
//
//  1. review: the lesson's exercises the group's students (enrolled now) got
//     wrong most often in its own-pace work (warm-up, class work, homework;
//     never a test's item), by how many students, then how many wrong
//     answers; own pace, each shown with its answer once final;
//  2. fresh set: exercises of the lesson's sets that the course names nowhere
//     (the free pool, as retakes: lessonCandidates) and none of the group's
//     students has had in any attempt, nor an earlier extra stop of the
//     group, spread over the sets;
//  3. level check: for each of the lesson's level check exercises, one such
//     exercise of the same set and difficulty, with the lesson's pass mark. A
//     retake swaps them like the lesson's; it passes the lesson's level check
//     only when it has at least two thirds of the lesson's exercises and every
//     item is new to the student.
//
// The level check is chosen first, then the fresh set from what is left.
// When a pool runs short the stop takes fewer, and says so (short).

// Sizes of an extra stop.
const (
	reviewMax = 8
	freshMax  = 12
)

// countsNeeded is how many exercises an extra stop's level check needs to
// count for the lesson's level check: two thirds of the lesson's, rounded up
// (10 → 7, 1 → 1). A smaller one is practice only.
func countsNeeded(lesson int) int { return (2*lesson + 2) / 3 }

// LevelCheckCount says whether an extra stop's level check counts for the
// lesson's (passed, with the lesson's pass mark, its exercises all new to
// the student): its size and the size it needs.
type LevelCheckCount struct {
	CountsForLesson bool `json:"counts_for_lesson"`
	Size            int  `json:"level_check_size"`
	Needed          int  `json:"level_check_needed"` // two thirds of the lesson's, rounded up
}

func stopCount(lc *liveCourse, x foundationdb.FoundationExtraStop) LevelCheckCount {
	n := len(x.LevelCheck)
	need := n
	if _, m, ok := lc.lesson(x.LessonID); ok {
		need = countsNeeded(len(m.Practice.LevelCheck.Items))
	}
	return LevelCheckCount{CountsForLesson: n > 0 && n >= need, Size: n, Needed: need}
}

// Parts of an extra stop that can come out short.
const (
	ShortReview     = "review"
	ShortFresh      = "fresh"
	ShortLevelCheck = "level_check"
)

// reviewKinds are the answers an extra stop's review counts: own-pace work
// only, whose answers a student sees once their own item is final. A test's
// item (a level check's, a checkpoint's, a month test's, an extra stop's level
// check) never goes into a review, where a groupmate who has not taken that
// test would see its answer.
var reviewKinds = []string{KindWarmUp, KindClasswork, KindHomeworkCore, KindHomeworkExtra}

// ExtraStopView is an extra stop: its lesson, its exercises and what came
// out short. For the teacher's own view it also has the exercises with their
// answers, and how often the group missed each review exercise.
type ExtraStopView struct {
	ID          string      `json:"id"`
	LessonID    string      `json:"lesson_id"`
	Lesson      int         `json:"lesson"`
	LessonTitle string      `json:"lesson_title"`
	Number      *int        `json:"number"` // its number after the lesson; null once removed
	Group       GroupHead   `json:"group"`
	Teacher     *TeacherRef `json:"teacher"`
	CreatedAt   time.Time   `json:"created_at"`
	RemovedAt   *time.Time  `json:"removed_at"`
	State       string      `json:"state"` // the group's: not_yet, learning, done
	Version     int32       `json:"version"`
	Review      []string    `json:"review"`
	Fresh       []string    `json:"fresh"`
	LevelCheck  []string    `json:"level_check"`
	PassPercent int         `json:"pass_percent"`
	Short       []string    `json:"short"` // review, fresh, level_check: fewer than asked
	Notes       []string    `json:"notes"` // what short means, in words
	LevelCheckCount
	// The teacher's view.
	Missed   map[string]Missed          `json:"missed,omitempty"` // by review exercise
	Items    map[string]ItemView        `json:"items,omitempty"`
	Sets     map[string]json.RawMessage `json:"sets,omitempty"`
	Figures  map[string]string          `json:"figures,omitempty"`
	Passages map[string]json.RawMessage `json:"passages,omitempty"`
}

// Missed is how often the group got an exercise wrong.
type Missed struct {
	Students int `json:"students"`
	Wrong    int `json:"wrong"`
}

// stopNotes says what came out short.
func stopNotes(lc *liveCourse, x foundationdb.FoundationExtraStop) []string {
	out := []string{}
	for _, s := range x.Short {
		switch s {
		case ShortReview:
			if len(x.Review) == 0 {
				out = append(out, "No exercise of the lesson was answered wrong by the group: the extra stop has no review.")
			}
		case ShortFresh:
			out = append(out, fmt.Sprintf("Only %d unused exercises were left in the lesson's sets for the fresh set (of %d).", len(x.Fresh), freshMax))
		case ShortLevelCheck:
			out = append(out, fmt.Sprintf("Only %d unseen exercises of the level check's sets and difficulties were left for the new level check.", len(x.LevelCheck)))
			if c := stopCount(lc, x); !c.CountsForLesson {
				out = append(out, fmt.Sprintf("It needs %d to count for the lesson's level check, so it is practice only.", c.Needed))
			}
		}
	}
	return out
}

func stopView(lc *liveCourse, f *flow, g GroupHead, x foundationdb.FoundationExtraStop, names map[int32]string) ExtraStopView {
	id := uuidString(x.ID)
	v := ExtraStopView{ID: id, LessonID: x.LessonID, Group: g, Teacher: teacherRef(x.TeacherID, names), CreatedAt: x.CreatedAt.Time,
		State: FlowNotYet, Version: x.Version, Review: nonNil(x.Review), Fresh: nonNil(x.Fresh), LevelCheck: nonNil(x.LevelCheck),
		PassPercent: percent(float64(x.Pass)), Short: nonNil(x.Short), Notes: stopNotes(lc, x), LevelCheckCount: stopCount(lc, x)}
	if l, _, ok := lc.lesson(x.LessonID); ok {
		v.Lesson, v.LessonTitle = l.Number, l.Title
	}
	if x.RemovedAt.Valid {
		t := x.RemovedAt.Time
		v.RemovedAt = &t
	}
	if f != nil {
		if i, ok := f.index[id]; ok {
			v.Number, v.State = f.places[i].ExtraStop, f.places[i].State
		}
	}
	return v
}

// ExtraStopAdded is the answer to adding an extra stop.
type ExtraStopAdded struct {
	Flow      *FlowView     `json:"flow"`
	ExtraStop ExtraStopView `json:"extra_stop"`
}

// AddExtraStop adds an extra stop after a place (the place learning, or the
// last done one when the next has not started) and tells the group's
// students. The extra stop belongs to that place's lesson, after any extra
// stops it has.
func (s *Service) AddExtraStop(ctx context.Context, who Who, groupID int32, course, after string) (*ExtraStopAdded, error) {
	var made foundationdb.FoundationExtraStop
	fv, err := s.act(ctx, who, groupID, course, func(q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, f *flow) error {
		i, ok := f.index[after]
		if !ok {
			return ErrNotFound
		}
		if f.extraStopAfter() != i {
			return ErrExtraStopNotHere
		}
		lessonID := f.places[i].LessonID
		x, err := s.chooseStop(ctx, q, lc, g, lessonID, f)
		if err != nil {
			return err
		}
		x.TeacherID = pgtype.Int4{Int32: who.ID, Valid: true}
		if made, err = q.InsertExtraStop(ctx, x); err != nil {
			return err
		}
		a, err := s.insertAction(ctx, q, groupID, course, ActionExtraStop, uuidString(made.ID), &who.ID, pgtype.Int8{})
		if err != nil {
			return err
		}
		l, _, _ := lc.lesson(lessonID)
		return s.notifyGroup(ctx, q, g, a.ID, fmt.Sprintf("Extra stop after lesson %d: %s", l.Number, l.Title),
			webBase(course)+"/extra-stops/"+uuidString(made.ID))
	})
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	q := foundationdb.New(s.pool)
	g, err := q.GroupInfo(ctx, groupID)
	if err != nil {
		return nil, err
	}
	f, names, err := s.groupFlow(ctx, lc, g)
	if err != nil {
		return nil, err
	}
	return &ExtraStopAdded{Flow: fv, ExtraStop: stopView(lc, f, GroupHead{ID: g.ID, Name: g.Name}, made, names)}, nil
}

// chooseStop chooses an extra stop's exercises for a group's lesson.
func (s *Service) chooseStop(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, lessonID string,
	f *flow) (foundationdb.InsertExtraStopParams, error) {
	_, m, _ := lc.lesson(lessonID)
	out := foundationdb.InsertExtraStopParams{GroupID: g.ID, Course: lc.id, LessonID: lessonID, Version: lc.version,
		Pass: float32(m.Practice.LevelCheck.Pass), Review: []string{}, Fresh: []string{}, LevelCheck: []string{}, Short: []string{}}
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: g.ID, Today: date(s.today())})
	if err != nil {
		return out, err
	}
	ids := make([]int32, len(roster))
	for i, r := range roster {
		ids[i] = r.ClientID
	}
	// 1. The review.
	misses, err := q.LessonMisses(ctx, foundationdb.LessonMissesParams{Ids: ids, Course: lc.id, LessonID: pgtype.Text{String: lessonID, Valid: true},
		Kinds: reviewKinds})
	if err != nil {
		return out, err
	}
	missIDs := make([]string, len(misses))
	for i, r := range misses {
		missIDs[i] = r.ItemID
	}
	missItems, err := s.loadItems(ctx, q, lc.version, missIDs)
	if err != nil {
		return out, err
	}
	tests := testItems(lc, f)
	for _, r := range misses {
		it, ok := missItems[r.ItemID]
		if ok && it.Markable() && !it.self() && !tests[r.ItemID] && len(out.Review) < reviewMax {
			out.Review = append(out.Review, r.ItemID)
		}
	}
	if len(out.Review) == 0 {
		out.Short = append(out.Short, ShortReview)
	}
	// What the group has had, and what earlier extra stops took.
	used := map[string]bool{}
	if len(ids) > 0 {
		seen, err := q.SeenItems(ctx, foundationdb.SeenItemsParams{Ids: ids, Course: lc.id})
		if err != nil {
			return out, err
		}
		for _, id := range seen {
			used[id] = true
		}
	}
	for _, x := range f.stops {
		for _, list := range [][]string{x.Review, x.Fresh, x.LevelCheck} {
			for _, id := range list {
				used[id] = true
			}
		}
	}
	pool, err := s.lessonCandidates(ctx, q, lc, lessonID)
	if err != nil {
		return out, err
	}
	pool = slices.DeleteFunc(pool, func(c candidate) bool { return used[c.id] })
	take := func(c candidate) { used[c.id] = true }
	// 3. The level check, first: an unseen exercise of the same set and
	// difficulty for each of the lesson's.
	orig, err := s.loadItems(ctx, q, lc.version, m.Practice.LevelCheck.Items)
	if err != nil {
		return out, err
	}
	for _, id := range m.Practice.LevelCheck.Items {
		o, ok := orig[id]
		if !ok {
			continue
		}
		for _, c := range pool {
			if !used[c.id] && c.Set == o.Set && c.Difficulty == o.Difficulty {
				out.LevelCheck = append(out.LevelCheck, c.id)
				take(c)
				break
			}
		}
	}
	if len(out.LevelCheck) < len(m.Practice.LevelCheck.Items) {
		out.Short = append(out.Short, ShortLevelCheck)
	}
	// 2. The fresh set: what is left, a set at a time in turn.
	var sets []string
	bySet := map[string][]candidate{}
	for _, c := range pool {
		if used[c.id] {
			continue
		}
		if _, ok := bySet[c.Set]; !ok {
			sets = append(sets, c.Set)
		}
		bySet[c.Set] = append(bySet[c.Set], c)
	}
	slices.Sort(sets)
	for len(out.Fresh) < freshMax {
		took := false
		for _, set := range sets {
			if len(bySet[set]) > 0 && len(out.Fresh) < freshMax {
				out.Fresh = append(out.Fresh, bySet[set][0].id)
				bySet[set] = bySet[set][1:]
				took = true
			}
		}
		if !took {
			break
		}
	}
	if len(out.Fresh) < freshMax {
		out.Short = append(out.Short, ShortFresh)
	}
	return out, nil
}

// testItems are the course's test items: every lesson's level check, every
// checkpoint and month test, and the level checks of the group's extra stops.
func testItems(lc *liveCourse, f *flow) map[string]bool {
	out := map[string]bool{}
	add := func(ids []string) {
		for _, id := range ids {
			out[id] = true
		}
	}
	for _, m := range lc.metas {
		add(m.Practice.LevelCheck.Items)
	}
	for _, u := range lc.route.Units {
		add(u.Checkpoint.Items)
	}
	for _, t := range lc.route.Tests {
		add(t.Items)
	}
	for _, x := range f.stops {
		add(x.LevelCheck)
	}
	return out
}

// ExtraStop is one of a group's extra stops for its teachers: the exercises
// with their answers, and how often the group missed the review's.
func (s *Service) ExtraStop(ctx context.Context, who Who, groupID int32, course, stopID string) (*ExtraStopView, error) {
	q := foundationdb.New(s.pool)
	g, err := s.teacherGroup(ctx, q, who, groupID, course)
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	f, names, err := s.groupFlow(ctx, lc, g)
	if err != nil {
		return nil, err
	}
	x, ok := f.stops[stopID]
	if !ok {
		return nil, ErrNotFound
	}
	v := stopView(lc, f, GroupHead{ID: g.ID, Name: g.Name}, x, names)
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: groupID, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	ids := make([]int32, len(roster))
	for i, r := range roster {
		ids[i] = r.ClientID
	}
	misses, err := q.LessonMisses(ctx, foundationdb.LessonMissesParams{Ids: ids, Course: course, LessonID: pgtype.Text{String: x.LessonID, Valid: true},
		Kinds: reviewKinds})
	if err != nil {
		return nil, err
	}
	v.Missed = map[string]Missed{}
	for _, r := range misses {
		if slices.Contains(x.Review, r.ItemID) {
			v.Missed[r.ItemID] = Missed{Students: int(r.Students), Wrong: int(r.Wrong)}
		}
	}
	all := slices.Concat(x.Review, x.Fresh, x.LevelCheck)
	items, err := s.loadItems(ctx, q, x.Version, all)
	if err != nil {
		return nil, err
	}
	v.Items, v.Sets, v.Figures, v.Passages = map[string]ItemView{}, map[string]json.RawMessage{}, map[string]string{}, map[string]json.RawMessage{}
	var setIDs, figures, passages []string
	for id, it := range items {
		ans := it.answer
		v.Items[id] = ItemView{ItemStudent: it.ItemStudent, ItemAnswer: &ans, Note: it.note}
		setIDs = append(setIDs, it.Set)
		figures = append(figures, itemFigures(it.ItemStudent, &ans)...)
		if it.Passage != "" {
			passages = append(passages, it.Passage)
		}
	}
	if err := s.fillSetsFigures(ctx, q, x.Version, setIDs, figures, v.Sets, v.Figures); err != nil {
		return nil, err
	}
	if err := fillPassages(ctx, q, x.Version, passages, v.Passages); err != nil {
		return nil, err
	}
	return &v, nil
}

// StudentExtraStop is an extra stop as its student sees it: what it holds,
// whether it is open, their progress and attempts in it.
type StudentExtraStop struct {
	ID          string    `json:"id"`
	LessonID    string    `json:"lesson_id"`
	Lesson      int       `json:"lesson"`
	LessonTitle string    `json:"lesson_title"`
	Number      *int      `json:"number"`
	Group       GroupHead `json:"group"`
	State       string    `json:"state"` // open, locked, done
	Lock        *string   `json:"lock"`
	GroupState  string    `json:"group_state"` // not_yet, learning, done
	Review      int       `json:"review"`      // exercises
	Fresh       int       `json:"fresh"`
	LevelCheck  int       `json:"level_check"`
	PassPercent int       `json:"pass_percent"`
	LevelCheckCount
	Progress *ExtraStopProgress `json:"progress"`
	Attempts []AttemptBrief     `json:"attempts"`
}

// StudentStop is an extra stop of one of the student's groups (404 for any
// other).
func (s *Service) StudentStop(ctx context.Context, who Who, course, stopID string) (*StudentExtraStop, error) {
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, err
	}
	x, ok := st.extraStops[stopID]
	if !ok || st.teacher || x.RemovedAt.Valid || st.gate == nil || st.gate.state[stopID] == "" {
		return nil, ErrNotFound
	}
	g, err := foundationdb.New(s.pool).GroupInfo(ctx, x.GroupID)
	if err != nil {
		return nil, err
	}
	out := &StudentExtraStop{ID: stopID, LessonID: x.LessonID, Group: GroupHead{ID: g.ID, Name: g.Name}, GroupState: st.gate.state[stopID],
		Review: len(x.Review), Fresh: len(x.Fresh), LevelCheck: len(x.LevelCheck), PassPercent: percent(float64(x.Pass)), LevelCheckCount: stopCount(lc, x),
		Progress: st.stopProgress[stopID], Attempts: []AttemptBrief{}}
	if l, _, ok := lc.lesson(x.LessonID); ok {
		out.Lesson, out.LessonTitle = l.Number, l.Title
	}
	for _, p := range st.gate.stops {
		if p.ID == stopID {
			out.Number = p.ExtraStop
		}
	}
	state, lock := st.stopState(stopID)
	out.State = state
	if lock != "" {
		out.Lock = &lock
	}
	for _, a := range st.attempts {
		if a.Place == stopID && slices.Contains(StopKinds, a.Kind) {
			out.Attempts = append(out.Attempts, brief(a))
		}
	}
	return out, nil
}
