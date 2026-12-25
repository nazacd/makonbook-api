package foundation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
)

// Practice kinds (spec 41.8, 42.5): a lesson's, a unit's checkpoint, a month
// test, an extra stop's.
const (
	KindWarmUp        = "warm_up"
	KindClasswork     = "classwork"
	KindHomeworkCore  = "homework_core"
	KindHomeworkExtra = "homework_extra"
	KindLevelCheck    = "level_check"
	KindExtraPractice = "extra_practice" // items of the same sets, after a level check with wrong answers
	KindCheckpoint    = "checkpoint"
	KindMonthTest     = "month_test"
	// An extra stop's (spec 42.5): the exercises the group got wrong most
	// often, a fresh set, a new level check. Their place is the extra stop.
	KindStopReview     = "stop_review"
	KindStopFresh      = "stop_fresh"
	KindStopLevelCheck = "stop_level_check"
)

// StopKinds are an extra stop's practice kinds.
var StopKinds = []string{KindStopReview, KindStopFresh, KindStopLevelCheck}

// LessonKinds are the practice kinds of a lesson, in the lesson's order.
var LessonKinds = []string{KindWarmUp, KindClasswork, KindHomeworkCore, KindHomeworkExtra, KindLevelCheck, KindExtraPractice}

// Kinds are every practice kind.
var Kinds = append(append(slices.Clone(LessonKinds), KindCheckpoint, KindMonthTest), StopKinds...)

// OwnPace says whether a kind is checked item by item (two tries each);
// the others are tests, answered whole and submitted.
func OwnPace(kind string) bool {
	return kind != KindLevelCheck && kind != KindCheckpoint && kind != KindMonthTest && kind != KindStopLevelCheck
}

// Lesson states and why a lesson is locked.
const (
	StateDone = "done"
	// LockPreviousLesson: the lesson before is not done (a student without
	// a group of the course goes in order).
	LockPreviousLesson = "previous_lesson"
	// LockNotStarted: the student's group has not started this place, nor
	// done the place before it (spec 42.3).
	LockNotStarted = "not_started"
)

// Practice statuses.
const (
	StatusNew        = "new"
	StatusInProgress = "in_progress"
	StatusDone       = "done"
)

// itemState is what an attempt keeps of one item.
type itemState struct {
	Parts   []string      `json:"parts,omitempty"` // what the student typed last
	Tries   int           `json:"tries"`           // wrong answers (own pace: two at most)
	Result  string        `json:"result,omitempty"`
	Final   bool          `json:"final"`
	Marks   []marker.Part `json:"marks,omitempty"` // per part: result, how it was read, what is asked
	Seconds int           `json:"seconds,omitempty"`
}

// attempt is a stored attempt with its state read.
type attempt struct {
	foundationdb.FoundationAttempt
	items map[string]*itemState
}

func decodeAttempt(row foundationdb.FoundationAttempt) (attempt, error) {
	a := attempt{FoundationAttempt: row, items: map[string]*itemState{}}
	if len(row.State) > 0 {
		if err := json.Unmarshal(row.State, &a.items); err != nil {
			return a, fmt.Errorf("attempt %s: %w", uuidString(row.ID), err)
		}
	}
	for _, id := range row.ItemIds {
		if a.items[id] == nil {
			a.items[id] = &itemState{}
		}
	}
	return a, nil
}

func decodeAttempts(rows []foundationdb.FoundationAttempt) ([]attempt, error) {
	out := make([]attempt, 0, len(rows))
	for _, r := range rows {
		a, err := decodeAttempt(r)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (a attempt) finished() bool { return a.FinishedAt.Valid }

// finals counts the attempt's final items.
func (a attempt) finals() int {
	n := 0
	for _, id := range a.ItemIds {
		if a.items[id].Final {
			n++
		}
	}
	return n
}

// LessonProgress is a student's standing in a lesson.
type LessonProgress struct {
	LevelCheck   LevelCheckProgress        `json:"level_check"`
	HomeworkCore Count                     `json:"homework_core"`
	Practice     map[string]PracticeStatus `json:"practice"` // by kind
	// HomeworkDueAt: a teacher of the student's group set a due date for
	// the core homework.
	HomeworkDueAt *time.Time `json:"homework_due_at"`
	// Homework is the core homework by the homework rule (spec 43.1):
	// mistakes revised, three similar problems right each.
	Homework HomeworkProgress `json:"homework"`
}

// LevelCheckProgress is how the level checks of a lesson went.
type LevelCheckProgress struct {
	Best        *int `json:"best"` // the best percent; null before the first
	Passed      bool `json:"passed"`
	Tries       int  `json:"tries"`
	PassPercent int  `json:"pass_percent"`
}

// Count is how many of a list are final.
type Count struct {
	Final int `json:"final"`
	Total int `json:"total"`
}

// PracticeStatus is a practice kind's latest attempt: the open one, else
// the last finished.
type PracticeStatus struct {
	Status    string  `json:"status"` // new, in_progress, done
	AttemptID *string `json:"attempt_id"`
	Final     int     `json:"final"`
	Total     int     `json:"total"`
	Correct   *int    `json:"correct"`
	Percent   *int    `json:"percent"`
}

// CheckProgress is a student's standing in a checkpoint or a month test.
type CheckProgress struct {
	Open      bool       `json:"open"` // the lesson it follows is open
	Best      *int       `json:"best"`
	Passed    bool       `json:"passed"`
	Tries     int        `json:"tries"`
	AttemptID *string    `json:"attempt_id"` // an open attempt
	DueAt     *time.Time `json:"due_at"`
}

// standing is everything a student has done in a course, laid over its
// live version: what each lesson, extra stop, checkpoint and test stands
// at, and which places are open.
type standing struct {
	teacher    bool
	registered bool
	// gate is what the student's groups of the course open (the lesson flow,
	// spec 42.3); nil without such a group.
	gate *gate
	// yours: the course is the student's own (a group of the course, or its
	// subject and level chosen in onboarding), as the old roadmap was; group
	// is their group's name.
	yours       bool
	group       *string
	lc          *liveCourse
	attempts    []attempt
	lessons     map[string]*LessonProgress
	done        map[string]bool
	checkpoints map[string]*CheckProgress
	tests       map[string]*CheckProgress
	dues        map[string]foundationdb.FoundationDueDate // kind:place → the earliest due date
	// extraStops are every extra stop named (the groups' and the attempts'),
	// by id; stopProgress the student's standing in each.
	extraStops   map[string]foundationdb.FoundationExtraStop
	stopProgress map[string]*ExtraStopProgress
	// The homework rule (spec 43.1): each core homework exercise's first
	// final state, by lesson; the similar problems' attempts, by place
	// (lesson/mistake); the revisions, by the same; whether Mako's
	// explanation is needed.
	coreFirst    map[string]map[string]*itemState
	similar      map[string][]attempt
	revisions    map[string]foundationdb.FoundationRevision
	makoRequired bool
}

// gate is what a student's groups open: a place started by a teacher, or
// whose place before is done (spec 42.3), over all their groups of the course.
type gate struct {
	open     map[string]bool
	state    map[string]string // the furthest state of each place over the groups
	furthest int               // the furthest lesson any group has started
	stops    []Place           // the groups' extra stops, in their places' order
	// outside are the places a group's lesson was set past (taught outside
	// the app): its students owe nothing there, and they count as done.
	outside map[string]bool
}

var flowRank = map[string]int{FlowNotYet: 0, FlowLearning: 1, FlowDone: 2}

// gateOf merges the flows of a student's groups; nil for none.
func gateOf(flows []*flow) *gate {
	if len(flows) == 0 {
		return nil
	}
	g := &gate{open: map[string]bool{}, state: map[string]string{}, outside: map[string]bool{}}
	for _, f := range flows {
		for id := range f.outside() {
			g.outside[id] = true
		}
		for id := range f.open() {
			g.open[id] = true
		}
		for _, p := range f.places {
			if old, ok := g.state[p.ID]; !ok || flowRank[p.State] > flowRank[old] {
				g.state[p.ID] = p.State
			}
			if p.Kind == PlaceExtraStop {
				g.stops = append(g.stops, p)
			}
		}
		g.furthest = max(g.furthest, f.furthest())
	}
	return g
}

// ExtraStopProgress is a student's standing in an extra stop.
type ExtraStopProgress struct {
	Practice   map[string]PracticeStatus `json:"practice"` // by kind: stop_review, stop_fresh, stop_level_check
	LevelCheck LevelCheckProgress        `json:"level_check"`
	Done       bool                      `json:"done"` // its level check passed (or, without one, everything finished)
}

// courseGroup says whether a group studies the course (its discipline, or
// HolliHop's level, as the roadmaps read them).
func courseGroup(discipline, level, course string) bool {
	c, ok := GroupCourse(discipline, level)
	return ok && c.ID == course
}

// standing reads who's work and groups. A teacher's standing opens
// everything and has no progress.
func (s *Service) standing(ctx context.Context, who Who, lc *liveCourse) (*standing, error) {
	if who.Kind != people.KindStudent {
		return &standing{teacher: true, lc: lc}, nil
	}
	q := foundationdb.New(s.pool)
	rows, err := q.StudentAttempts(ctx, foundationdb.StudentAttemptsParams{StudentClientID: who.ID, Course: lc.id})
	if err != nil {
		return nil, err
	}
	attempts, err := decodeAttempts(rows)
	if err != nil {
		return nil, err
	}
	var infos []foundationdb.GroupInfoRow
	var group *string
	if !who.Registered {
		groups, err := q.StudentGroups(ctx, foundationdb.StudentGroupsParams{ClientID: who.ID, Today: date(s.today())})
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			if !courseGroup(g.Discipline, g.Level, lc.id) {
				continue
			}
			info, err := q.GroupInfo(ctx, g.ID)
			if err != nil {
				return nil, err
			}
			infos = append(infos, info)
			if group == nil {
				name := g.Name
				group = &name
			}
		}
	}
	flows, _, err := s.groupFlows(ctx, lc, infos)
	if err != nil {
		return nil, err
	}
	var fl []*flow
	groupIDs := []int32{}
	for _, g := range infos {
		fl = append(fl, flows[g.ID])
		groupIDs = append(groupIDs, g.ID)
	}
	yours := len(infos) > 0
	if who.Registered {
		def, _ := CourseByID(lc.id)
		if yours, err = q.ChoseRoadmap(ctx, foundationdb.ChoseRoadmapParams{Student: who.ID, RoadmapID: def.OldID}); err != nil {
			return nil, err
		}
	}
	var dues []foundationdb.FoundationDueDate
	if len(groupIDs) > 0 {
		if dues, err = q.GroupDues(ctx, foundationdb.GroupDuesParams{GroupIds: groupIDs, Course: lc.id}); err != nil {
			return nil, err
		}
	}
	stops, err := extraStopsOf(ctx, q, fl, attempts)
	if err != nil {
		return nil, err
	}
	st := computeStanding(lc, attempts, gateOf(fl), who.Registered, dues, stops)
	st.yours, st.group = yours, group
	revs, err := q.StudentRevisions(ctx, foundationdb.StudentRevisionsParams{StudentClientID: who.ID, Course: lc.id})
	if err != nil {
		return nil, err
	}
	mako, err := s.makoFor(ctx, who.ID)
	if err != nil {
		return nil, err
	}
	st.setRevisions(revs, !who.Registered && mako(who.ID))
	return st, nil
}

// extraStopsOf is every extra stop the flows and the attempts name, by id.
func extraStopsOf(ctx context.Context, q *foundationdb.Queries, flows []*flow, attempts []attempt) (map[string]foundationdb.FoundationExtraStop, error) {
	out := map[string]foundationdb.FoundationExtraStop{}
	for _, f := range flows {
		for id, st := range f.stops {
			out[id] = st
		}
	}
	var missing []pgtype.UUID
	for _, a := range attempts {
		if _, ok := out[a.Place]; ok || !slices.Contains(StopKinds, a.Kind) {
			continue
		}
		if id, ok := parseUUID(a.Place); ok {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		rows, err := q.ExtraStopsByID(ctx, missing)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out[uuidString(r.ID)] = r
		}
	}
	return out, nil
}

// computeStanding lays attempts over the course.
func computeStanding(lc *liveCourse, attempts []attempt, gt *gate, registered bool, dues []foundationdb.FoundationDueDate,
	stops map[string]foundationdb.FoundationExtraStop) *standing {
	st := &standing{registered: registered, gate: gt, lc: lc, attempts: attempts,
		lessons: map[string]*LessonProgress{}, done: map[string]bool{}, checkpoints: map[string]*CheckProgress{},
		tests: map[string]*CheckProgress{}, dues: map[string]foundationdb.FoundationDueDate{},
		extraStops: stops, stopProgress: map[string]*ExtraStopProgress{},
		coreFirst: map[string]map[string]*itemState{}, similar: map[string][]attempt{}}
	if st.extraStops == nil {
		st.extraStops = map[string]foundationdb.FoundationExtraStop{}
	}
	for _, d := range dues {
		key := d.Kind + ":" + d.Place
		if old, ok := st.dues[key]; !ok || d.DueAt.Time.Before(old.DueAt.Time) {
			st.dues[key] = d
		}
	}
	dueAt := func(kind, place string) *time.Time {
		if d, ok := st.dues[kind+":"+place]; ok {
			t := d.DueAt.Time
			return &t
		}
		return nil
	}
	for _, l := range lc.route.Lessons {
		m := lc.metas[l.ID]
		lp := &LessonProgress{
			LevelCheck:   LevelCheckProgress{PassPercent: percent(m.Practice.LevelCheck.Pass)},
			HomeworkCore: Count{Total: len(m.Practice.HomeworkCore)},
			Practice:     map[string]PracticeStatus{}, HomeworkDueAt: dueAt(KindHomeworkCore, l.ID),
		}
		for _, k := range LessonKinds {
			lp.Practice[k] = PracticeStatus{Status: StatusNew}
		}
		st.lessons[l.ID] = lp
	}
	for id, x := range st.extraStops {
		sp := &ExtraStopProgress{Practice: map[string]PracticeStatus{}, LevelCheck: LevelCheckProgress{PassPercent: percent(float64(x.Pass))}}
		for _, k := range StopKinds {
			sp.Practice[k] = PracticeStatus{Status: StatusNew}
		}
		st.stopProgress[id] = sp
	}
	for _, u := range lc.route.Units {
		st.checkpoints[u.ID] = &CheckProgress{DueAt: dueAt(KindCheckpoint, u.ID)}
	}
	for _, t := range lc.route.Tests {
		st.tests[t.ID] = &CheckProgress{DueAt: dueAt(KindMonthTest, t.ID)}
	}
	status := func(old PracticeStatus, a attempt) PracticeStatus {
		ps := PracticeStatus{Status: StatusInProgress, Final: a.finals(), Total: len(a.ItemIds)}
		id := uuidString(a.ID)
		ps.AttemptID = &id
		if a.finished() {
			ps.Status = StatusDone
			ps.Correct, ps.Percent = int2p(a.Correct), int2p(a.Percent)
		}
		if ps.Status == StatusDone && old.Status == StatusInProgress {
			return old // an open attempt stays the one to show
		}
		return ps
	}
	levelCheck := func(lcp *LevelCheckProgress, a attempt) {
		if a.finished() {
			lcp.Tries++
			lcp.Best = maxp(lcp.Best, int2p(a.Percent))
			lcp.Passed = lcp.Passed || (a.Passed.Valid && a.Passed.Bool)
		}
	}
	coreFinal := map[string]map[string]bool{}
	had := map[string]bool{}     // the items of the attempts before this one
	for _, a := range attempts { // oldest first: the last one of a kind wins
		fresh := !slices.ContainsFunc(a.ItemIds, func(id string) bool { return had[id] })
		for _, id := range a.ItemIds {
			had[id] = true
		}
		var cp *CheckProgress
		switch a.Kind {
		case KindCheckpoint:
			cp = st.checkpoints[a.Place]
		case KindMonthTest:
			cp = st.tests[a.Place]
		case KindHomeworkSimilar:
			st.similar[a.Place] = append(st.similar[a.Place], a)
			continue
		case KindStopReview, KindStopFresh, KindStopLevelCheck:
			sp := st.stopProgress[a.Place]
			if sp == nil {
				continue
			}
			sp.Practice[a.Kind] = status(sp.Practice[a.Kind], a)
			if a.Kind == KindStopLevelCheck {
				levelCheck(&sp.LevelCheck, a)
				// A new level check of the lesson passes the lesson's when it is
				// passed (the lesson's pass mark), has at least two thirds of
				// the lesson's exercises (countsNeeded) and every item was new
				// to the student.
				x := st.extraStops[a.Place]
				_, m, ok := lc.lesson(x.LessonID)
				if lp := st.lessons[x.LessonID]; lp != nil && ok && a.finished() && a.Passed.Valid && a.Passed.Bool && fresh &&
					len(a.ItemIds) >= countsNeeded(len(m.Practice.LevelCheck.Items)) {
					lp.LevelCheck.Passed = true
				}
			}
			continue
		default:
			lp := st.lessons[a.Place]
			if lp == nil {
				continue
			}
			lp.Practice[a.Kind] = status(lp.Practice[a.Kind], a)
			switch a.Kind {
			case KindLevelCheck:
				levelCheck(&lp.LevelCheck, a)
			case KindHomeworkCore:
				if coreFinal[a.Place] == nil {
					coreFinal[a.Place] = map[string]bool{}
				}
				if st.coreFirst[a.Place] == nil {
					st.coreFirst[a.Place] = map[string]*itemState{}
				}
				for id, x := range a.items {
					if x.Final {
						coreFinal[a.Place][id] = true
						if st.coreFirst[a.Place][id] == nil {
							st.coreFirst[a.Place][id] = x
						}
					}
				}
			}
			continue
		}
		if cp == nil {
			continue
		}
		if a.finished() {
			cp.Tries++
			cp.Best = maxp(cp.Best, int2p(a.Percent))
			cp.Passed = cp.Passed || (a.Passed.Valid && a.Passed.Bool)
		} else {
			id := uuidString(a.ID)
			cp.AttemptID = &id
		}
	}
	for _, l := range lc.route.Lessons {
		lp := st.lessons[l.ID]
		for _, id := range lc.metas[l.ID].Practice.HomeworkCore {
			if coreFinal[l.ID][id] {
				lp.HomeworkCore.Final++
			}
		}
		st.done[l.ID] = lp.LevelCheck.Passed && lp.HomeworkCore.Final == lp.HomeworkCore.Total
	}
	for id, sp := range st.stopProgress {
		x := st.extraStops[id]
		if len(x.LevelCheck) > 0 {
			sp.Done = sp.LevelCheck.Passed
			continue
		}
		sp.Done = (len(x.Review) > 0 || len(x.Fresh) > 0) &&
			(len(x.Review) == 0 || sp.Practice[KindStopReview].Status == StatusDone) &&
			(len(x.Fresh) == 0 || sp.Practice[KindStopFresh].Status == StatusDone)
	}
	for _, u := range lc.route.Units {
		if len(u.Lessons) > 0 {
			st.checkpoints[u.ID].Open = st.open(u.Lessons[len(u.Lessons)-1])
		}
	}
	for _, t := range lc.route.Tests {
		st.tests[t.ID].Open = st.open(t.AfterLesson)
	}
	st.setRevisions(nil, false)
	return st
}

// groupStopItems are every item of the extra stops of the student's groups
// (not removed): they are met there, so nothing else draws them.
func (st *standing) groupStopItems() map[string]bool {
	out := map[string]bool{}
	if st.gate == nil {
		return out
	}
	for _, p := range st.gate.stops {
		x := st.extraStops[p.ID]
		for _, list := range [][]string{x.Review, x.Fresh, x.LevelCheck} {
			for _, id := range list {
				out[id] = true
			}
		}
	}
	return out
}

// state is a lesson's state for the student: done, open or locked (and
// why). Teachers open every lesson. A student of a group of the course opens
// what the group's flow opens (spec 42.3); one without such a group goes in
// order, by their own lessons done.
func (st *standing) state(lessonID string) (string, string) {
	if st.teacher {
		return StateOpen, ""
	}
	i, ok := st.lc.lessons[lessonID]
	if !ok {
		return StateLocked, LockPreviousLesson
	}
	n := st.lc.route.Lessons[i].Number
	switch {
	case st.done[lessonID]:
		return StateDone, ""
	case st.registered && n > FreeLessons:
		return StateLocked, LockEnrolledOnly
	case st.gate != nil && st.gate.open[lessonID]:
		return StateOpen, ""
	case st.gate != nil:
		return StateLocked, LockNotStarted
	case i == 0, st.done[st.lc.route.Lessons[i-1].ID]:
		return StateOpen, ""
	}
	return StateLocked, LockPreviousLesson
}

// stopState is an extra stop's state for the student: done, open (the
// group's flow opens it) or locked (not_started). Teachers open every one;
// a stop of no group of the student's is locked.
func (st *standing) stopState(id string) (string, string) {
	switch {
	case st.teacher:
		return StateOpen, ""
	case st.stopProgress[id] != nil && st.stopProgress[id].Done:
		return StateDone, ""
	case st.gate != nil && st.gate.open[id]:
		return StateOpen, ""
	}
	return StateLocked, LockNotStarted
}

func (st *standing) open(lessonID string) bool {
	state, _ := st.state(lessonID)
	return state != StateLocked
}

// doneCount is how many lessons the student has done, those their group
// was taught outside the app included (spec 42.3: they owe nothing there).
func (st *standing) doneCount() int {
	n := 0
	for id, d := range st.done {
		if d || st.taughtOutside(id) {
			n++
		}
	}
	return n
}

// taughtOutside says whether the student's group was taught a lesson outside
// the app (its lesson was set past it).
func (st *standing) taughtOutside(id string) bool { return st.gate != nil && st.gate.outside[id] }

func int2p(v pgtype.Int2) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int16)
	return &n
}

func maxp(a, b *int) *int {
	switch {
	case a == nil:
		return b
	case b == nil || *a >= *b:
		return a
	}
	return b
}

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func uuidString(u pgtype.UUID) string {
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return u, false
	}
	return u, u.Valid
}
