package foundation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
)

// The lesson flow (spec 42.3, D72): the teacher drives the group through the
// course. A group's places are the course's lessons in order, each followed
// by the extra stops its teachers added after it; each place is not yet,
// learning or done for the group. A teacher of the group starts the next
// place once every place before it is done (one at a time), confirms the
// learning place done, adds an extra stop, or undoes the last of these.
// Every action is kept. The state is the replay of the actions not undone.

// Flow states of a place.
const (
	FlowNotYet   = "not_yet"
	FlowLearning = "learning"
	FlowDone     = "done"
)

// Place kinds.
const (
	PlaceLesson    = "lesson"
	PlaceExtraStop = "extra_stop"
)

// Actions of the flow.
const (
	ActionStart     = "start"
	ActionDone      = "done"
	ActionExtraStop = "extra_stop"
	ActionUndo      = "undo"
	// ActionSet sets the group's lesson (the setup at rollout, or a later
	// change): the places before it done (taught outside the app when they
	// were not), it learning, the places after it not yet.
	ActionSet = "set"
)

// LargeJump is how many lessons a change of the group's lesson (after its
// setup) may move, forward or back, before it needs a reason and a
// manager's review.
const LargeJump = 3

// Errors of the flow; the handler maps them to codes.
var (
	ErrPlaceNotReady    = errors.New("this place can't start: every place before it must be done, and no other place learning")
	ErrPlaceNotLearning = errors.New("only the place that is learning can be confirmed done")
	ErrExtraStopNotHere = errors.New("an extra stop goes after the place that is learning, or the last done one when the next has not started")
	ErrNothingToUndo    = errors.New("there is nothing to undo")
	ErrFlowChanged      = errors.New("the group's flow has changed since you looked: reload it")
	ErrReasonRequired   = errors.New("a change of three lessons or more needs a reason; a manager reviews it")
)

// Place is a place of a group's flow.
type Place struct {
	ID        string `json:"id"`   // the lesson id, or the extra stop's id
	Kind      string `json:"kind"` // lesson or extra_stop
	LessonID  string `json:"lesson_id"`
	Lesson    int    `json:"lesson"`     // the lesson's number
	ExtraStop *int   `json:"extra_stop"` // the extra stop's number after its lesson (1, 2…); null for a lesson
	Title     string `json:"title"`
	State     string `json:"state"` // not_yet, learning, done
	// Skipped: not yet, behind the furthest place the group has reached (a
	// lesson a new version put among lessons the group had passed). It stays
	// open to the students; the group goes on from where it is.
	Skipped bool      `json:"skipped"`
	Started *FlowMark `json:"started"`
	Done    *FlowMark `json:"done"`
}

// FlowMark is who moved a place on, and when.
type FlowMark struct {
	At          time.Time   `json:"at"`
	Teacher     *TeacherRef `json:"teacher"`      // null for the seed
	ByMigration bool        `json:"by_migration"` // the seed from the old count (41.10)
	// Outside: done because the group's lesson was set past it (taught
	// outside the app): its students owe nothing there.
	Outside bool `json:"outside"`
}

// TeacherRef names a teacher.
type TeacherRef struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// FlowLogEntry is an action of the flow.
type FlowLogEntry struct {
	ID          int64       `json:"id"`
	Action      string      `json:"action"` // start, done, extra_stop, undo
	Place       string      `json:"place"`
	PlaceTitle  string      `json:"place_title"`
	Teacher     *TeacherRef `json:"teacher"`
	ByMigration bool        `json:"by_migration"`
	At          time.Time   `json:"at"`
	Undoes      *int64      `json:"undoes"`    // an undo: the action it undid
	UndoneAt    *time.Time  `json:"undone_at"` // the action was undone
	ByAdmin     *string     `json:"by_admin"`  // an admin's (a manager's undo of a large jump)
	// A set of the group's lesson: where it was, how far it moved (lessons,
	// back is negative), whether it was the setup, why, and the review.
	Setup       bool       `json:"setup"`
	From        *string    `json:"from"`
	FromTitle   *string    `json:"from_title"`
	Jump        *int       `json:"jump"`
	Reason      *string    `json:"reason"`
	NeedsReview bool       `json:"needs_review"`
	ReviewedAt  *time.Time `json:"reviewed_at"`
	ReviewedBy  *string    `json:"reviewed_by"`
}

// FlowSetup is the "Where is your group?" setup: whether the group's lesson
// was set (a set, or a teacher's own start or done), and the setup's guess
// to offer: the seed's lesson, else lesson 1 (where the group is now is the
// flow's at).
type FlowSetup struct {
	Done      bool   `json:"done"`
	Suggested string `json:"suggested"` // a lesson id
	Lesson    int    `json:"lesson"`
	Title     string `json:"title"`
}

// FlowAt is the place a group is at.
type FlowAt struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // lesson or extra_stop
	LessonID string `json:"lesson_id"`
	Lesson   int    `json:"lesson"` // its lesson's number
	Title    string `json:"title"`
	State    string `json:"state"` // learning, or not_yet (the next to start), or done (all done)
}

// FlowNext is what each action would apply to now (null: it can't).
type FlowNext struct {
	Start          *string       `json:"start"`
	Done           *string       `json:"done"`
	ExtraStopAfter *string       `json:"extra_stop_after"`
	Undo           *FlowLogEntry `json:"undo"`
}

// FlowView is a group's flow in a course.
type FlowView struct {
	Group   GroupHead `json:"group"`
	Course  string    `json:"course"`
	Places  []Place   `json:"places"`
	Current *string   `json:"current"` // the place learning
	// At is the place the group is at now: the place learning, else the next
	// to start (the last once everything is done); null for no places.
	At           *FlowAt        `json:"at"`
	Setup        FlowSetup      `json:"setup"`
	Next         FlowNext       `json:"next"`
	StartedOn    *string        `json:"started_on"`    // the course start, a date: the first place started, or the seed's
	SeededLesson *int           `json:"seeded_lesson"` // the old count's lesson the flow was seeded at
	Log          []FlowLogEntry `json:"log"`           // newest first
}

// flow is a group's flow, laid over the live version.
type flow struct {
	row     foundationdb.FoundationGroupFlow
	places  []Place
	index   map[string]int // place id → its index
	actions []foundationdb.FoundationFlowAction
	undone  map[int64]foundationdb.FoundationFlowAction // action id → its undo
	stops   map[string]foundationdb.FoundationExtraStop // every extra stop of the group, removed ones too
	// virtual: not stored yet (no row): a read lays the seed out without
	// writing it; the seed job or the group's first action stores it.
	virtual bool
}

// buildFlow replays a group's actions over the course's places.
func buildFlow(lc *liveCourse, row foundationdb.FoundationGroupFlow, actions []foundationdb.FoundationFlowAction,
	stops []foundationdb.FoundationExtraStop, names map[int32]string) *flow {
	f := &flow{row: row, index: map[string]int{}, actions: actions, undone: map[int64]foundationdb.FoundationFlowAction{},
		stops: map[string]foundationdb.FoundationExtraStop{}}
	after := map[string][]foundationdb.FoundationExtraStop{}
	for _, st := range stops {
		f.stops[uuidString(st.ID)] = st
		if !st.RemovedAt.Valid {
			after[st.LessonID] = append(after[st.LessonID], st)
		}
	}
	for _, l := range lc.route.Lessons {
		f.places = append(f.places, Place{ID: l.ID, Kind: PlaceLesson, LessonID: l.ID, Lesson: l.Number,
			Title: fmt.Sprintf("Lesson %d: %s", l.Number, l.Title), State: FlowNotYet})
		for i, st := range after[l.ID] {
			n := i + 1
			f.places = append(f.places, Place{ID: uuidString(st.ID), Kind: PlaceExtraStop, LessonID: l.ID, Lesson: l.Number,
				ExtraStop: &n, Title: fmt.Sprintf("Extra stop %d after lesson %d", n, l.Number), State: FlowNotYet})
		}
	}
	for i, p := range f.places {
		f.index[p.ID] = i
	}
	for _, a := range actions {
		if a.Action == ActionUndo && a.Undoes.Valid {
			f.undone[a.Undoes.Int64] = a
		}
	}
	for _, a := range actions {
		if _, gone := f.undone[a.ID]; gone {
			continue
		}
		i, ok := f.index[a.Place] // by the place's id: a lesson gone from the course is left out
		if !ok {
			continue
		}
		mark := &FlowMark{At: a.CreatedAt.Time, ByMigration: a.ByMigration, Teacher: teacherRef(a.TeacherID, names)}
		switch a.Action {
		case ActionStart:
			f.places[i].State, f.places[i].Started, f.places[i].Done = FlowLearning, mark, nil
		case ActionDone:
			f.places[i].State, f.places[i].Done = FlowDone, mark
		case ActionSet:
			outside := *mark
			outside.Outside = true
			for j := range f.places {
				p := &f.places[j]
				switch {
				case j < i && p.State != FlowDone:
					if p.Started == nil {
						p.Started = &outside
					}
					p.State, p.Done = FlowDone, &outside
				case j == i:
					p.State, p.Started, p.Done = FlowLearning, mark, nil
				case j > i:
					p.State, p.Started, p.Done = FlowNotYet, nil, nil
				}
			}
		}
	}
	for i := range f.reach() {
		if f.places[i].State == FlowNotYet {
			f.places[i].Skipped = true
		}
	}
	return f
}

func teacherRef(id pgtype.Int4, names map[int32]string) *TeacherRef {
	if !id.Valid {
		return nil
	}
	return &TeacherRef{ID: id.Int32, Name: names[id.Int32]}
}

// current is the index of the place learning, or -1.
func (f *flow) current() int {
	return slices.IndexFunc(f.places, func(p Place) bool { return p.State == FlowLearning })
}

// reach is the index of the furthest place the group has reached (started or
// done), or -1. The flow is kept by lesson and extra stop ids, so a new
// version that inserts or reorders lessons keeps every place's state: a not
// yet place behind the reach is skipped, and the group goes on after it.
func (f *flow) reach() int {
	for i := len(f.places) - 1; i >= 0; i-- {
		if f.places[i].State != FlowNotYet {
			return i
		}
	}
	return -1
}

// next is the index of the next place to start (len(places) at the end).
func (f *flow) next() int { return f.reach() + 1 }

// startable is the place start learning applies to, or -1: the place after
// the furthest reached, when nothing is learning.
func (f *flow) startable() int {
	if i := f.next(); i < len(f.places) && f.current() < 0 {
		return i
	}
	return -1
}

// extraStopAfter is the place an extra stop would follow, or -1: the place
// learning, else the furthest done one (the next is not started then).
func (f *flow) extraStopAfter() int {
	if c := f.current(); c >= 0 {
		return c
	}
	return f.reach()
}

// left is how many places the group has still to go through: the place
// learning and every place after the furthest reached.
func (f *flow) left() int {
	n := len(f.places) - f.next()
	if f.current() >= 0 {
		n++
	}
	return n
}

// lastAction is the last action that undo would undo, or nil.
func (f *flow) lastAction() *foundationdb.FoundationFlowAction {
	for i := len(f.actions) - 1; i >= 0; i-- {
		a := f.actions[i]
		if _, gone := f.undone[a.ID]; a.Action != ActionUndo && !gone {
			return &f.actions[i]
		}
	}
	return nil
}

// open is what the flow opens to the group's students: a place started by
// the teacher, one whose place before is done, or one the group has passed.
func (f *flow) open() map[string]bool {
	out := map[string]bool{}
	for i, p := range f.places {
		// Lesson 1 is always open: a group not set up yet waits for nobody.
		if i == 0 || p.State != FlowNotYet || p.Skipped || f.places[i-1].State == FlowDone {
			out[p.ID] = true
		}
	}
	return out
}

// furthest is the highest lesson number the group has started, or 0.
func (f *flow) furthest() int {
	n := 0
	for _, p := range f.places {
		if p.State != FlowNotYet {
			n = max(n, p.Lesson)
		}
	}
	return n
}

// startedOn is the course start, from the first start or set not undone:
// the seed's estimate for the seed's, the course start a set implies (its
// day less the lessons before its lesson), else the start's day; false
// before any.
func (f *flow) startedOn(loc *time.Location) (time.Time, bool) {
	for _, a := range f.actions {
		if _, gone := f.undone[a.ID]; gone || (a.Action != ActionStart && a.Action != ActionSet) {
			continue
		}
		switch {
		case a.ByMigration && f.row.StartedOn.Valid:
			return f.row.StartedOn.Time, true
		case a.Action == ActionSet && a.EstStart.Valid:
			return a.EstStart.Time, true
		}
		y, m, d := a.CreatedAt.Time.In(loc).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), true
	}
	return time.Time{}, false
}

// setUp says whether the group's lesson was set: a set, or a teacher's own
// start or done, not undone.
func (f *flow) setUp() bool {
	for _, a := range f.actions {
		if _, gone := f.undone[a.ID]; !gone && (a.Action == ActionSet || ((a.Action == ActionStart || a.Action == ActionDone) && !a.ByMigration)) {
			return true
		}
	}
	return false
}

// at is the place the group is at: the place learning, else the next to
// start (the last at the end); -1 for a course without places.
func (f *flow) at() int {
	if c := f.current(); c >= 0 {
		return c
	}
	return min(f.next(), len(f.places)-1)
}

// outside are the places done because the group's lesson was set past them.
func (f *flow) outside() map[string]bool {
	out := map[string]bool{}
	for _, p := range f.places {
		if p.State == FlowDone && p.Done != nil && p.Done.Outside {
			out[p.ID] = true
		}
	}
	return out
}

// placeTitle names a place, even an extra stop that is gone.
func (f *flow) placeTitle(lc *liveCourse, id string) string {
	if i, ok := f.index[id]; ok {
		return f.places[i].Title
	}
	if st, ok := f.stops[id]; ok {
		if l, _, ok := lc.lesson(st.LessonID); ok {
			return fmt.Sprintf("Extra stop after lesson %d (removed)", l.Number)
		}
	}
	if l, _, ok := lc.lesson(id); ok {
		return fmt.Sprintf("Lesson %d: %s", l.Number, l.Title)
	}
	return id
}

func (f *flow) logEntry(lc *liveCourse, a foundationdb.FoundationFlowAction, names map[int32]string) FlowLogEntry {
	e := FlowLogEntry{ID: a.ID, Action: a.Action, Place: a.Place, PlaceTitle: f.placeTitle(lc, a.Place),
		Teacher: teacherRef(a.TeacherID, names), ByMigration: a.ByMigration, At: a.CreatedAt.Time}
	if a.Undoes.Valid {
		id := a.Undoes.Int64
		e.Undoes = &id
	}
	if u, ok := f.undone[a.ID]; ok {
		t := u.CreatedAt.Time
		e.UndoneAt = &t
	}
	if a.ByAdmin.Valid {
		e.ByAdmin = &a.ByAdmin.String
	}
	if a.Action == ActionSet {
		e.Setup = a.Setup
		_, undone := f.undone[a.ID]
		e.NeedsReview = a.NeedsReview && !undone // an undone jump left the review
		if a.FromPlace.Valid {
			from, title := a.FromPlace.String, f.placeTitle(lc, a.FromPlace.String)
			e.From, e.FromTitle = &from, &title
		}
		if a.Jump.Valid {
			n := int(a.Jump.Int16)
			e.Jump = &n
		}
		if a.Reason.Valid {
			e.Reason = &a.Reason.String
		}
		if a.ReviewedAt.Valid {
			t := a.ReviewedAt.Time
			e.ReviewedAt = &t
		}
		if a.ReviewedBy.Valid {
			e.ReviewedBy = &a.ReviewedBy.String
		}
	}
	return e
}

// view lays the flow out for its teachers and managers.
func (f *flow) view(lc *liveCourse, g GroupHead, names map[int32]string, loc *time.Location) *FlowView {
	v := &FlowView{Group: g, Course: lc.id, Places: f.places, Log: []FlowLogEntry{}}
	if v.Places == nil {
		v.Places = []Place{}
	}
	if c := f.current(); c >= 0 {
		v.Current, v.Next.Done = &f.places[c].ID, &f.places[c].ID
	}
	if i := f.startable(); i >= 0 {
		v.Next.Start = &f.places[i].ID
	}
	if i := f.extraStopAfter(); i >= 0 {
		v.Next.ExtraStopAfter = &f.places[i].ID
	}
	if a := f.lastAction(); a != nil && !f.virtual {
		e := f.logEntry(lc, *a, names)
		v.Next.Undo = &e
	}
	if d, ok := f.startedOn(loc); ok {
		s := d.Format(time.DateOnly)
		v.StartedOn = &s
	}
	if f.row.SeededLesson.Valid {
		n := int(f.row.SeededLesson.Int16)
		v.SeededLesson = &n
	}
	v.Setup.Done = f.setUp()
	guess := 0 // the setup's guess: the seed's lesson, else lesson 1
	if f.row.SeededLesson.Valid {
		guess = int(f.row.SeededLesson.Int16) - 1
	}
	if guess >= 0 && guess < len(lc.route.Lessons) {
		l := lc.route.Lessons[guess]
		v.Setup.Suggested, v.Setup.Lesson, v.Setup.Title = l.ID, l.Number, l.Title
	}
	if i := f.at(); i >= 0 {
		p := f.places[i]
		v.At = &FlowAt{ID: p.ID, Kind: p.Kind, LessonID: p.LessonID, Lesson: p.Lesson, Title: p.Title, State: p.State}
	}
	for i := len(f.actions) - 1; i >= 0; i-- {
		v.Log = append(v.Log, f.logEntry(lc, f.actions[i], names))
	}
	return v
}

// names reads the names of the teachers of actions and extra stops.
func teacherNames(ctx context.Context, q *foundationdb.Queries, ids []int32) (map[int32]string, error) {
	out := map[int32]string{}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.TeacherNames(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.ID] = r.FirstName + " " + r.LastName
	}
	return out, nil
}

// flowTeachers lists the teachers named in actions and extra stops.
func flowTeachers(actions []foundationdb.FoundationFlowAction, stops []foundationdb.FoundationExtraStop) []int32 {
	var ids []int32
	for _, a := range actions {
		if a.TeacherID.Valid {
			ids = append(ids, a.TeacherID.Int32)
		}
	}
	for _, s := range stops {
		if s.TeacherID.Valid {
			ids = append(ids, s.TeacherID.Int32)
		}
	}
	return ids
}

// groupFlows reads the flows of groups of a course. It never writes: a
// group whose flow is not stored yet gets it laid out as its seed would be
// (virtual), until the seed job (SeedFlows) or its first action stores it.
func (s *Service) groupFlows(ctx context.Context, lc *liveCourse, groups []foundationdb.GroupInfoRow) (map[int32]*flow, map[int32]string, error) {
	q := foundationdb.New(s.pool)
	ids := make([]int32, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	out := map[int32]*flow{}
	if len(ids) == 0 {
		return out, map[int32]string{}, nil
	}
	rows, err := q.GroupFlows(ctx, foundationdb.GroupFlowsParams{GroupIds: ids, Course: lc.id})
	if err != nil {
		return nil, nil, err
	}
	have := map[int32]foundationdb.FoundationGroupFlow{}
	for _, r := range rows {
		have[r.GroupID] = r
	}
	virtual := map[int32][]foundationdb.FoundationFlowAction{}
	for _, g := range groups {
		if _, ok := have[g.ID]; ok {
			continue
		}
		row, acts, err := s.virtualFlow(ctx, q, g, lc)
		if err != nil {
			return nil, nil, err
		}
		have[g.ID], virtual[g.ID] = row, acts
	}
	actions, err := q.FlowActions(ctx, foundationdb.FlowActionsParams{GroupIds: ids, Course: lc.id})
	if err != nil {
		return nil, nil, err
	}
	stops, err := q.GroupExtraStops(ctx, foundationdb.GroupExtraStopsParams{GroupIds: ids, Course: lc.id})
	if err != nil {
		return nil, nil, err
	}
	names, err := teacherNames(ctx, q, flowTeachers(actions, stops))
	if err != nil {
		return nil, nil, err
	}
	byGroup := map[int32][]foundationdb.FoundationFlowAction{}
	for _, a := range actions {
		byGroup[a.GroupID] = append(byGroup[a.GroupID], a)
	}
	stopsOf := map[int32][]foundationdb.FoundationExtraStop{}
	for _, st := range stops {
		stopsOf[st.GroupID] = append(stopsOf[st.GroupID], st)
	}
	for _, g := range groups {
		acts, isVirtual := virtual[g.ID]
		if !isVirtual {
			acts = byGroup[g.ID]
		}
		out[g.ID] = buildFlow(lc, have[g.ID], acts, stopsOf[g.ID], names)
		out[g.ID].virtual = isVirtual
	}
	return out, names, nil
}

// seedSteps are the seed's actions for a group at lesson n: the lessons
// before it started and done, lesson n started.
func seedSteps(lc *liveCourse, n int) [][2]string {
	var out [][2]string
	for _, l := range lc.route.Lessons[:n] {
		out = append(out, [2]string{ActionStart, l.ID})
		if l.Number != n {
			out = append(out, [2]string{ActionDone, l.ID})
		}
	}
	return out
}

// virtualFlow is a group's flow before it is stored: its seed, or nothing.
func (s *Service) virtualFlow(ctx context.Context, q *foundationdb.Queries, g foundationdb.GroupInfoRow, lc *liveCourse) (
	foundationdb.FoundationGroupFlow, []foundationdb.FoundationFlowAction, error) {
	row := foundationdb.FoundationGroupFlow{GroupID: g.ID, Course: lc.id}
	lesson, start, ok, err := s.seedLesson(ctx, q, g, lc)
	if err != nil || !ok {
		return row, nil, err
	}
	cut, err := q.FlowCutover(ctx)
	if err != nil {
		return row, nil, err
	}
	row.SeededLesson = pgtype.Int2{Int16: int16(lesson), Valid: true} //nolint:gosec // a lesson number
	row.StartedOn = date(start)
	var acts []foundationdb.FoundationFlowAction
	for i, st := range seedSteps(lc, lesson) {
		acts = append(acts, foundationdb.FoundationFlowAction{ID: int64(-1 - i), GroupID: g.ID, Course: lc.id, Action: st[0], Place: st[1],
			ByMigration: true, CreatedAt: cut})
	}
	return row, acts, nil
}

// SeedFlows stores the flow of every group of every live course that has
// none yet, seeding it from the old count when it should be (ensureFlow):
// the worker runs it as it starts, and `makonbook foundation seed` on the
// deploy. It returns how many flows it stored and how many of them it seeded.
func (s *Service) SeedFlows(ctx context.Context) (made, seeded int, err error) {
	q := foundationdb.New(s.pool)
	live, err := s.LiveCourses(ctx)
	if err != nil {
		return 0, 0, err
	}
	rows, err := q.CourseGroups(ctx, foundationdb.CourseGroupsParams{Today: date(s.today()), AllOffices: true, OfficeIds: []int32{}})
	if err != nil {
		return 0, 0, err
	}
	for _, c := range live {
		lc, err := s.live(ctx, c.ID)
		if err != nil {
			return made, seeded, err
		}
		var ids []int32
		for _, r := range rows {
			if gc, ok := GroupCourse(r.Discipline, r.Level); ok && gc.ID == c.ID {
				ids = append(ids, r.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		stored, err := q.GroupFlows(ctx, foundationdb.GroupFlowsParams{GroupIds: ids, Course: c.ID})
		if err != nil {
			return made, seeded, err
		}
		have := map[int32]bool{}
		for _, r := range stored {
			have[r.GroupID] = true
		}
		for _, r := range rows {
			if gc, ok := GroupCourse(r.Discipline, r.Level); !ok || gc.ID != c.ID || have[r.ID] {
				continue
			}
			row, err := s.ensureFlow(ctx, foundationdb.GroupInfoRow{ID: r.ID, Name: r.Name, Discipline: r.Discipline, Level: r.Level,
				StartsOn: r.StartsOn}, lc)
			if err != nil {
				return made, seeded, err
			}
			made++
			if row.SeededLesson.Valid {
				seeded++
			}
		}
	}
	return made, seeded, nil
}

// groupFlow is one group's flow.
func (s *Service) groupFlow(ctx context.Context, lc *liveCourse, g foundationdb.GroupInfoRow) (*flow, map[int32]string, error) {
	flows, names, err := s.groupFlows(ctx, lc, []foundationdb.GroupInfoRow{g})
	if err != nil {
		return nil, nil, err
	}
	return flows[g.ID], names, nil
}

// ensureFlow makes a group's flow row, seeding it from the old count
// (41.10) once when the group should be (seedLesson): the lessons before the
// old count's lesson started and done, that one started, all by migration.
func (s *Service) ensureFlow(ctx context.Context, g foundationdb.GroupInfoRow, lc *liveCourse) (foundationdb.FoundationGroupFlow, error) {
	var out foundationdb.FoundationGroupFlow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := foundationdb.New(tx)
		if err := q.EnsureFlow(ctx, foundationdb.EnsureFlowParams{GroupID: g.ID, Course: lc.id}); err != nil {
			return err
		}
		row, err := q.LockFlow(ctx, foundationdb.LockFlowParams{GroupID: g.ID, Course: lc.id})
		if err != nil {
			return err
		}
		out = row
		if row.SeededLesson.Valid {
			return nil
		}
		actions, err := q.FlowActions(ctx, foundationdb.FlowActionsParams{GroupIds: []int32{g.ID}, Course: lc.id})
		if err != nil || len(actions) > 0 {
			return err
		}
		lesson, start, ok, err := s.seedLesson(ctx, q, g, lc)
		if err != nil || !ok {
			return err
		}
		for _, st := range seedSteps(lc, lesson) {
			if err := s.logAction(ctx, q, g.ID, lc.id, st[0], st[1], nil); err != nil {
				return err
			}
		}
		out.SeededLesson = pgtype.Int2{Int16: int16(lesson), Valid: true} //nolint:gosec // a lesson number
		out.StartedOn = date(start)
		return q.SeedFlow(ctx, foundationdb.SeedFlowParams{GroupID: g.ID, Course: lc.id, SeededLesson: out.SeededLesson, StartedOn: out.StartedOn})
	})
	return out, err
}

// logAction keeps an action; teacher nil: by migration (the seed).
func (s *Service) logAction(ctx context.Context, q *foundationdb.Queries, group int32, course, action, place string, teacher *int32) error {
	_, err := s.insertAction(ctx, q, group, course, action, place, teacher, pgtype.Int8{})
	return err
}

func (s *Service) insertAction(ctx context.Context, q *foundationdb.Queries, group int32, course, action, place string, teacher *int32,
	undoes pgtype.Int8) (foundationdb.FoundationFlowAction, error) {
	p := foundationdb.InsertActionParams{GroupID: group, Course: course, Action: action, Place: place, Undoes: undoes, ByMigration: teacher == nil}
	if teacher != nil {
		p.TeacherID = pgtype.Int4{Int32: *teacher, Valid: true}
	}
	return q.InsertAction(ctx, p)
}

// Flow is a group's flow for its teachers.
func (s *Service) Flow(ctx context.Context, who Who, groupID int32, course string) (*FlowView, error) {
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
	return f.view(lc, GroupHead{ID: g.ID, Name: g.Name}, names, s.loc), nil
}

// act runs a teacher's action on a group's flow, locked: fn sees the flow
// as it is and writes through q. The answer is the flow after it.
func (s *Service) act(ctx context.Context, who Who, groupID int32, course string,
	fn func(q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, f *flow) error) (*FlowView, error) {
	q := foundationdb.New(s.pool)
	g, err := s.teacherGroup(ctx, q, who, groupID, course)
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	if _, err := s.ensureFlow(ctx, g, lc); err != nil { // stored (and seeded) before the first action
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tq := foundationdb.New(tx)
		row, err := tq.LockFlow(ctx, foundationdb.LockFlowParams{GroupID: groupID, Course: course})
		if err != nil {
			return err
		}
		actions, err := tq.FlowActions(ctx, foundationdb.FlowActionsParams{GroupIds: []int32{groupID}, Course: course})
		if err != nil {
			return err
		}
		stops, err := tq.GroupExtraStops(ctx, foundationdb.GroupExtraStopsParams{GroupIds: []int32{groupID}, Course: course})
		if err != nil {
			return err
		}
		return fn(tq, lc, g, buildFlow(lc, row, actions, stops, nil))
	})
	if err != nil {
		return nil, err
	}
	return s.Flow(ctx, who, groupID, course)
}

// StartPlace is a teacher's "start learning" of a place: the first place
// not done, when nothing is learning. The group's students are told.
func (s *Service) StartPlace(ctx context.Context, who Who, groupID int32, course, place string) (*FlowView, error) {
	return s.act(ctx, who, groupID, course, func(q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, f *flow) error {
		i, ok := f.index[place]
		if !ok {
			return ErrNotFound
		}
		if f.startable() != i {
			return ErrPlaceNotReady
		}
		a, err := s.insertAction(ctx, q, groupID, course, ActionStart, place, &who.ID, pgtype.Int8{})
		if err != nil {
			return err
		}
		p := f.places[i]
		title, link := p.Title+" started", webBase(course)+"/lessons/"+p.LessonID
		if p.Kind == PlaceExtraStop {
			link = webBase(course) + "/extra-stops/" + p.ID
		}
		return s.notifyGroup(ctx, q, g, a.ID, title, link)
	})
}

// DonePlace is a teacher's "confirm done" of the place learning: the
// teacher's approval is enough.
func (s *Service) DonePlace(ctx context.Context, who Who, groupID int32, course, place string) (*FlowView, error) {
	return s.act(ctx, who, groupID, course, func(q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, f *flow) error {
		i, ok := f.index[place]
		if !ok {
			return ErrNotFound
		}
		if f.places[i].State != FlowLearning {
			return ErrPlaceNotLearning
		}
		return s.logAction(ctx, q, groupID, course, ActionDone, place, &who.ID)
	})
}

// Undo undoes the group's last action (a start, a done, an extra stop
// added), which action must name (next.undo.id): a second tap names an
// action already undone and is refused. An undone extra stop leaves the
// flow; its students' work stays theirs.
func (s *Service) Undo(ctx context.Context, who Who, groupID int32, course string, action int64) (*FlowView, error) {
	return s.act(ctx, who, groupID, course, func(q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, f *flow) error {
		last := f.lastAction()
		switch {
		case last == nil:
			return ErrNothingToUndo
		case action != last.ID:
			return ErrFlowChanged
		}
		if last.Action == ActionExtraStop {
			id, ok := parseUUID(last.Place)
			if !ok {
				return fmt.Errorf("extra stop action %d: bad place %q", last.ID, last.Place)
			}
			if err := q.RemoveExtraStop(ctx, id); err != nil {
				return err
			}
		}
		_, err := s.insertAction(ctx, q, groupID, course, ActionUndo, last.Place, &who.ID, pgtype.Int8{Int64: last.ID, Valid: true})
		return err
	})
}

// notifyGroup tells the group's students (enrolled now) of a step of the
// flow, once per action.
func (s *Service) notifyGroup(ctx context.Context, q *foundationdb.Queries, g foundationdb.GroupInfoRow, action int64, title, link string) error {
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: g.ID, Today: date(s.today())})
	if err != nil {
		return err
	}
	for _, r := range roster {
		if err := q.Notify(ctx, foundationdb.NotifyParams{PersonID: r.ClientID, Title: title, Body: g.Name,
			Link:     pgtype.Text{String: link, Valid: true},
			DedupKey: pgtype.Text{String: fmt.Sprintf("course-flow:%d:%d", action, r.ClientID), Valid: true}}); err != nil {
			return err
		}
	}
	return nil
}
