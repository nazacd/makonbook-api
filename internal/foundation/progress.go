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
	"github.com/nazacd/makonbook-api/internal/roadmap"
)

// Practice kinds (spec 41.8): a lesson's, a unit's checkpoint, a month test.
const (
	KindWarmUp        = "warm_up"
	KindClasswork     = "classwork"
	KindHomeworkCore  = "homework_core"
	KindHomeworkExtra = "homework_extra"
	KindLevelCheck    = "level_check"
	KindExtraPractice = "extra_practice" // items of the same sets, after a level check with wrong answers
	KindCheckpoint    = "checkpoint"
	KindMonthTest     = "month_test"
)

// LessonKinds are the practice kinds of a lesson, in the lesson's order.
var LessonKinds = []string{KindWarmUp, KindClasswork, KindHomeworkCore, KindHomeworkExtra, KindLevelCheck, KindExtraPractice}

// Kinds are every practice kind.
var Kinds = append(slices.Clone(LessonKinds), KindCheckpoint, KindMonthTest)

// OwnPace says whether a kind is checked item by item (two tries each);
// the others are tests, answered whole and submitted.
func OwnPace(kind string) bool {
	return kind != KindLevelCheck && kind != KindCheckpoint && kind != KindMonthTest
}

// Lesson states and why a lesson is locked.
const (
	StateDone = "done"
	// LockPreviousLesson: the lesson before is not done and the student's
	// group has not reached this one in class.
	LockPreviousLesson = "previous_lesson"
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

// standing is everything a student has done in the course, laid over the
// live version: what each lesson, checkpoint and test stands at, and which
// lessons are open.
type standing struct {
	teacher     bool
	registered  bool
	groupLesson int // the furthest lesson a Foundation group of the student has reached; 0: none
	// yours: the course is the student's own (a Foundation group, or chosen in
	// onboarding), as the old roadmap was; group is their Foundation group's name.
	yours       bool
	group       *string
	lc          *liveCourse
	attempts    []attempt
	lessons     map[string]*LessonProgress
	done        map[string]bool
	checkpoints map[string]*CheckProgress
	tests       map[string]*CheckProgress
	dues        map[string]foundationdb.FoundationDueDate // kind:place → the earliest due date
}

// isFoundationGroup says whether a group teaches the Foundation course (its
// discipline, or HolliHop's level, as the roadmaps read them).
func isFoundationGroup(discipline, level string) bool {
	id, ok := roadmap.GroupCourse(discipline, level)
	return ok && id == OldCourseID
}

// standing reads who's work and group position. A teacher's standing opens
// everything and has no progress.
func (s *Service) standing(ctx context.Context, who Who, lc *liveCourse) (*standing, error) {
	if who.Kind != people.KindStudent {
		return &standing{teacher: true, lc: lc}, nil
	}
	q := foundationdb.New(s.pool)
	rows, err := q.StudentAttempts(ctx, foundationdb.StudentAttemptsParams{StudentClientID: who.ID, Course: CourseID})
	if err != nil {
		return nil, err
	}
	attempts, err := decodeAttempts(rows)
	if err != nil {
		return nil, err
	}
	groupLesson, groupIDs := 0, []int32{}
	var group *string
	if !who.Registered {
		groups, err := q.StudentGroups(ctx, foundationdb.StudentGroupsParams{ClientID: who.ID, Today: date(s.today())})
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			if !isFoundationGroup(g.Discipline, g.Level) {
				continue
			}
			info, err := q.GroupInfo(ctx, g.ID)
			if err != nil {
				return nil, err
			}
			pos, err := s.position(ctx, q, info, lc)
			if err != nil {
				return nil, err
			}
			groupLesson = max(groupLesson, pos.Lesson)
			groupIDs = append(groupIDs, g.ID)
			if group == nil {
				name := g.Name
				group = &name
			}
		}
	}
	yours := len(groupIDs) > 0
	if who.Registered {
		if yours, err = q.ChoseFoundation(ctx, who.ID); err != nil {
			return nil, err
		}
	}
	var dues []foundationdb.FoundationDueDate
	if len(groupIDs) > 0 {
		if dues, err = q.GroupDues(ctx, foundationdb.GroupDuesParams{GroupIds: groupIDs, Course: CourseID}); err != nil {
			return nil, err
		}
	}
	st := computeStanding(lc, attempts, groupLesson, who.Registered, dues)
	st.yours, st.group = yours, group
	return st, nil
}

// computeStanding lays attempts over the course.
func computeStanding(lc *liveCourse, attempts []attempt, groupLesson int, registered bool, dues []foundationdb.FoundationDueDate) *standing {
	st := &standing{registered: registered, groupLesson: groupLesson, lc: lc, attempts: attempts,
		lessons: map[string]*LessonProgress{}, done: map[string]bool{}, checkpoints: map[string]*CheckProgress{},
		tests: map[string]*CheckProgress{}, dues: map[string]foundationdb.FoundationDueDate{}}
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
	for _, u := range lc.route.Units {
		st.checkpoints[u.ID] = &CheckProgress{DueAt: dueAt(KindCheckpoint, u.ID)}
	}
	for _, t := range lc.route.Tests {
		st.tests[t.ID] = &CheckProgress{DueAt: dueAt(KindMonthTest, t.ID)}
	}
	coreFinal := map[string]map[string]bool{}
	for _, a := range attempts { // oldest first: the last one of a kind wins
		var cp *CheckProgress
		switch a.Kind {
		case KindCheckpoint:
			cp = st.checkpoints[a.Place]
		case KindMonthTest:
			cp = st.tests[a.Place]
		default:
			lp := st.lessons[a.Place]
			if lp == nil {
				continue
			}
			ps := PracticeStatus{Status: StatusInProgress, Final: a.finals(), Total: len(a.ItemIds)}
			id := uuidString(a.ID)
			ps.AttemptID = &id
			if a.finished() {
				ps.Status = StatusDone
				ps.Correct, ps.Percent = int2p(a.Correct), int2p(a.Percent)
			}
			if old := lp.Practice[a.Kind]; ps.Status == StatusDone && old.Status == StatusInProgress {
				ps = old // an open attempt stays the one to show
			}
			lp.Practice[a.Kind] = ps
			switch a.Kind {
			case KindLevelCheck:
				if a.finished() {
					lp.LevelCheck.Tries++
					lp.LevelCheck.Best = maxp(lp.LevelCheck.Best, int2p(a.Percent))
					lp.LevelCheck.Passed = lp.LevelCheck.Passed || (a.Passed.Valid && a.Passed.Bool)
				}
			case KindHomeworkCore:
				if coreFinal[a.Place] == nil {
					coreFinal[a.Place] = map[string]bool{}
				}
				for id, x := range a.items {
					if x.Final {
						coreFinal[a.Place][id] = true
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
	for _, u := range lc.route.Units {
		if len(u.Lessons) > 0 {
			st.checkpoints[u.ID].Open = st.open(u.Lessons[len(u.Lessons)-1])
		}
	}
	for _, t := range lc.route.Tests {
		st.tests[t.ID].Open = st.open(t.AfterLesson)
	}
	return st
}

// state is a lesson's state for the student: done, open or locked (and why).
// Teachers open every lesson.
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
	case i == 0, st.done[st.lc.route.Lessons[i-1].ID], st.groupLesson >= n:
		return StateOpen, ""
	}
	return StateLocked, LockPreviousLesson
}

func (st *standing) open(lessonID string) bool {
	state, _ := st.state(lessonID)
	return state != StateLocked
}

// doneCount is how many lessons the student has done.
func (st *standing) doneCount() int {
	n := 0
	for _, d := range st.done {
		if d {
			n++
		}
	}
	return n
}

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
