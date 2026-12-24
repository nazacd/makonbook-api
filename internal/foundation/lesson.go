package foundation

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Setting the group's lesson (spec 42.3): the "Where is your group?" setup
// at rollout (any lesson, no reason) and a teacher's later change to any
// lesson. The places before the lesson become done (taught outside the app
// when they were not), the lesson learning, the places after it not yet (an
// extra stop's content is kept). A preview says what a change would do; the
// change is an action like any (undone with Undo) and keeps the delays'
// record of it. A change of LargeJump lessons or more after the setup needs
// a reason, applies at once and waits for a manager's review; the admins'
// chat is told.

// maxReason bounds a change's reason.
const maxReason = 500

// WithNotifier tells the admins' chat (alert.Notifier) of large jumps, with
// a link to the panel at adminURL (empty: no link).
func (s *Service) WithNotifier(n alert.Notifier, adminURL string) *Service {
	s.notifier, s.adminURL = n, adminURL
	return s
}

// Snapshot is a flow's course start and ends at a moment (spec 42.6).
type Snapshot struct {
	StartedOn      *string `json:"started_on"`
	PlannedEnd     *string `json:"planned_end"`
	ExpectedEnd    *string `json:"expected_end"`
	LateDays       *int    `json:"late_days"`
	BeyondSchedule bool    `json:"beyond_schedule"`
}

func snapshot(e ends) Snapshot {
	return Snapshot{StartedOn: e.Start, PlannedEnd: e.Planned, ExpectedEnd: e.Expected, LateDays: e.Late, BeyondSchedule: e.Beyond}
}

// LessonChange is what setting the group's lesson does: the preview's answer,
// and the change's (with the flow after it).
type LessonChange struct {
	Lesson      string  `json:"lesson"` // the lesson set
	Number      int     `json:"number"`
	Title       string  `json:"title"`
	From        *string `json:"from"` // the place the group is at (null for a course without places)
	FromTitle   *string `json:"from_title"`
	FromLesson  int     `json:"from_lesson"`
	Jump        int     `json:"jump"`  // lessons moved; back is negative
	Setup       bool    `json:"setup"` // the first setup: any size, no reason, no review
	NeedsReason bool    `json:"needs_reason"`
	NeedsReview bool    `json:"needs_review"`
	// Outside become done, taught outside the app; Reopened were learning or
	// done and go back (the lesson set becomes learning, the rest not yet);
	// ExtraStops are the reopened extra stops (their content kept).
	Outside    []string  `json:"outside"`
	Reopened   []string  `json:"reopened"`
	ExtraStops []string  `json:"extra_stops"`
	Before     Snapshot  `json:"before"`
	After      Snapshot  `json:"after"`
	LateChange *int      `json:"late_change"` // after's late days less before's
	Students   int       `json:"students"`    // the group's students told of it
	Flow       *FlowView `json:"flow,omitempty"`
}

// LessonInput is a change of the group's lesson.
type LessonInput struct {
	Lesson string `json:"lesson"` // a lesson id
	Reason string `json:"reason"`
}

// planChange lays out what setting the group's lesson would do, and the
// flow after it, and the set action to keep.
func (s *Service) planChange(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, g foundationdb.GroupInfoRow, f *flow,
	who Who, in LessonInput) (LessonChange, foundationdb.InsertSetParams, error) {
	var ch LessonChange
	l, _, ok := lc.lesson(in.Lesson)
	if !ok {
		return ch, foundationdb.InsertSetParams{}, ErrNotFound
	}
	if utf8.RuneCountInString(in.Reason) > maxReason {
		return ch, foundationdb.InsertSetParams{}, &AnswerError{Fields: map[string]string{"reason": fmt.Sprintf("at most %d characters", maxReason)}}
	}
	ch.Lesson, ch.Number, ch.Title = l.ID, l.Number, l.Title
	ch.Outside, ch.Reopened, ch.ExtraStops = []string{}, []string{}, []string{}
	ch.Setup = !f.setUp()
	from := ""
	if i := f.at(); i >= 0 {
		p := f.places[i]
		from = p.ID
		ch.From, ch.FromTitle, ch.FromLesson = &p.ID, &p.Title, p.Lesson
	}
	ch.Jump = l.Number - ch.FromLesson
	if ch.From == nil {
		ch.Jump = 0
	}
	large := !ch.Setup && int(math.Abs(float64(ch.Jump))) >= LargeJump
	ch.NeedsReason, ch.NeedsReview = large, large
	cals, err := calendars(ctx, q, []int32{g.ID})
	if err != nil {
		return ch, foundationdb.InsertSetParams{}, err
	}
	cal := cals[g.ID]
	set := foundationdb.FoundationFlowAction{ID: math.MaxInt64, GroupID: g.ID, Course: lc.id, Action: ActionSet, Place: l.ID,
		TeacherID: pgtype.Int4{Int32: who.ID, Valid: true}, Setup: ch.Setup, CreatedAt: pgtype.Timestamptz{Time: s.now(), Valid: true}}
	if _, ok := f.startedOn(s.loc); !ok { // the course starts with it: lessons before it on the lesson days before today
		set.EstStart = date(cal.back(s.today(), l.Number-1))
	}
	stops := mapValues(f.stops)
	after := buildFlow(lc, f.row, append(append([]foundationdb.FoundationFlowAction{}, f.actions...), set), stops, nil)
	for i, p := range f.places {
		j, ok := after.index[p.ID]
		if !ok {
			continue
		}
		a := after.places[j]
		switch {
		case p.State != FlowDone && a.State == FlowDone:
			ch.Outside = append(ch.Outside, p.ID)
		case p.State != FlowNotYet && (a.State == FlowNotYet || (p.State == FlowDone && a.State == FlowLearning)):
			ch.Reopened = append(ch.Reopened, p.ID)
			if f.places[i].Kind == PlaceExtraStop {
				ch.ExtraStops = append(ch.ExtraStops, p.ID)
			}
		}
	}
	before, afterEnds := s.endsOf(f, cal, len(lc.route.Lessons)), s.endsOf(after, cal, len(lc.route.Lessons))
	ch.Before, ch.After = snapshot(before), snapshot(afterEnds)
	if before.Late != nil && afterEnds.Late != nil {
		d := *afterEnds.Late - *before.Late
		ch.LateChange = &d
	}
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: g.ID, Today: date(s.today())})
	if err != nil {
		return ch, foundationdb.InsertSetParams{}, err
	}
	ch.Students = len(roster)
	reason := strings.TrimSpace(in.Reason)
	p := foundationdb.InsertSetParams{GroupID: g.ID, Course: lc.id, Place: l.ID, TeacherID: set.TeacherID, Setup: ch.Setup,
		FromPlace: pgtype.Text{String: from, Valid: from != ""}, Jump: int2(ch.Jump), Reason: pgtype.Text{String: reason, Valid: reason != ""},
		EstStart: set.EstStart, PlannedBefore: dateOf(before.Planned), PlannedAfter: dateOf(afterEnds.Planned),
		ExpectedBefore: dateOf(before.Expected), ExpectedAfter: dateOf(afterEnds.Expected),
		LateBefore: int2p2(before.Late), LateAfter: int2p2(afterEnds.Late), NeedsReview: ch.NeedsReview}
	return ch, p, nil
}

func dateOf(d *string) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	t, err := time.Parse(time.DateOnly, *d)
	return pgtype.Date{Time: t, Valid: err == nil}
}

func int2p2(n *int) pgtype.Int2 {
	if n == nil {
		return pgtype.Int2{}
	}
	return pgtype.Int2{Int16: int16(max(min(*n, 32767), -32768)), Valid: true} //nolint:gosec // clamped
}

// PreviewLesson says what setting the group's lesson would do (a dry run).
func (s *Service) PreviewLesson(ctx context.Context, who Who, groupID int32, course string, in LessonInput) (*LessonChange, error) {
	q := foundationdb.New(s.pool)
	g, err := s.teacherGroup(ctx, q, who, groupID, course)
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	f, _, err := s.groupFlow(ctx, lc, g)
	if err != nil {
		return nil, err
	}
	ch, _, err := s.planChange(ctx, q, lc, g, f, who, in)
	if err != nil {
		return nil, err
	}
	return &ch, nil
}

// SetLesson sets the group's lesson: the setup, or a change (a large one
// with a reason, for a manager's review). The students are told.
func (s *Service) SetLesson(ctx context.Context, who Who, groupID int32, course string, in LessonInput) (*LessonChange, error) {
	var ch LessonChange
	var g foundationdb.GroupInfoRow
	fv, err := s.act(ctx, who, groupID, course, func(q *foundationdb.Queries, lc *liveCourse, grp foundationdb.GroupInfoRow, f *flow) error {
		var p foundationdb.InsertSetParams
		var err error
		if ch, p, err = s.planChange(ctx, q, lc, grp, f, who, in); err != nil {
			return err
		}
		if ch.NeedsReason && !p.Reason.Valid {
			return ErrReasonRequired
		}
		g = grp
		a, err := q.InsertSet(ctx, p)
		if err != nil {
			return err
		}
		return s.notifyGroup(ctx, q, grp, a.ID, fmt.Sprintf("Your group is at lesson %d: %s", ch.Number, ch.Title),
			webBase(course)+"/lessons/"+ch.Lesson)
	})
	if err != nil {
		return nil, err
	}
	ch.Flow = fv
	if ch.NeedsReview && s.notifier != nil {
		msg := fmt.Sprintf("A large lesson change to review: %s, %s moved it from %s to lesson %d (%+d lessons). Reason: %s",
			g.Name, teacherName(ctx, foundationdb.New(s.pool), who.ID), deref(ch.FromTitle), ch.Number, ch.Jump, strings.TrimSpace(in.Reason))
		if s.adminURL != "" {
			msg += "\n" + s.adminURL + "/courses/reviews"
		}
		_ = s.notifier.Notify(ctx, msg) // the change stands; the chat is told when it can be
	}
	return &ch, nil
}

func teacherName(ctx context.Context, q *foundationdb.Queries, id int32) string {
	names, err := teacherNames(ctx, q, []int32{id})
	if err != nil || names[id] == "" {
		return "a teacher"
	}
	return names[id]
}

func deref(s *string) string {
	if s == nil {
		return "the start"
	}
	return *s
}

// Jump is a set of a group's lesson on the delays (its record, never
// rewritten): who moved it, from where to where, why, the ends before and
// after, and its review.
type Jump struct {
	ID          int64      `json:"id"`
	Group       GroupHead  `json:"group"`
	Office      *OfficeRef `json:"office"`
	Course      string     `json:"course"`
	Teacher     *string    `json:"teacher"`
	At          time.Time  `json:"at"`
	Setup       bool       `json:"setup"`
	From        *string    `json:"from"`
	FromTitle   *string    `json:"from_title"`
	To          string     `json:"to"`
	ToTitle     string     `json:"to_title"`
	Jump        int        `json:"jump"`
	Reason      *string    `json:"reason"`
	Before      Snapshot   `json:"before"`
	After       Snapshot   `json:"after"`
	NeedsReview bool       `json:"needs_review"`
	ReviewedAt  *time.Time `json:"reviewed_at"`
	ReviewedBy  *string    `json:"reviewed_by"`
	UndoneAt    *time.Time `json:"undone_at"`
}

func dateStr(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	return day(d.Time)
}

func jumpOf(a foundationdb.FoundationFlowAction, title func(string) string, teacher *string, undone pgtype.Timestamptz) Jump {
	j := Jump{ID: a.ID, Course: a.Course, Teacher: teacher, At: a.CreatedAt.Time, Setup: a.Setup, To: a.Place, ToTitle: title(a.Place),
		Jump: int(a.Jump.Int16), NeedsReview: a.NeedsReview,
		Before: Snapshot{PlannedEnd: dateStr(a.PlannedBefore), ExpectedEnd: dateStr(a.ExpectedBefore)},
		After:  Snapshot{PlannedEnd: dateStr(a.PlannedAfter), ExpectedEnd: dateStr(a.ExpectedAfter)}}
	if a.LateBefore.Valid {
		n := int(a.LateBefore.Int16)
		j.Before.LateDays = &n
	}
	if a.LateAfter.Valid {
		n := int(a.LateAfter.Int16)
		j.After.LateDays = &n
	}
	if a.FromPlace.Valid {
		from, t := a.FromPlace.String, title(a.FromPlace.String)
		j.From, j.FromTitle = &from, &t
	}
	if a.Reason.Valid {
		j.Reason = &a.Reason.String
	}
	if a.ReviewedAt.Valid {
		t := a.ReviewedAt.Time
		j.ReviewedAt = &t
	}
	if a.ReviewedBy.Valid {
		j.ReviewedBy = &a.ReviewedBy.String
	}
	if undone.Valid {
		t := undone.Time
		j.UndoneAt = &t
	}
	return j
}

// flowJumps are a group's sets of its lesson, newest first.
func flowJumps(lc *liveCourse, f *flow, g GroupHead, office *OfficeRef, names map[int32]string) []Jump {
	out := []Jump{}
	for i := len(f.actions) - 1; i >= 0; i-- {
		a := f.actions[i]
		if a.Action != ActionSet {
			continue
		}
		var teacher *string
		if a.TeacherID.Valid {
			n := names[a.TeacherID.Int32]
			teacher = &n
		}
		var undone pgtype.Timestamptz
		if u, ok := f.undone[a.ID]; ok {
			undone = u.CreatedAt
		}
		j := jumpOf(a, func(id string) string { return f.placeTitle(lc, id) }, teacher, undone)
		j.Group, j.Office = g, office
		out = append(out, j)
	}
	return out
}

// Jumps are the large jumps waiting for a manager's review in the admin's
// branches (every: the reviewed ones too), newest first.
func (s *Service) Jumps(ctx context.Context, sc scope.Offices, every bool) ([]Jump, error) {
	q := foundationdb.New(s.pool)
	rows, err := q.Jumps(ctx, foundationdb.JumpsParams{Every: every, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	out := []Jump{}
	for _, r := range rows {
		lc, err := s.live(ctx, r.Course)
		if errors.Is(err, ErrNoCourse) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		a := foundationdb.FoundationFlowAction{ID: r.ID, GroupID: r.GroupID, Course: r.Course, Action: r.Action, Place: r.Place,
			TeacherID: r.TeacherID, CreatedAt: r.CreatedAt, Setup: r.Setup, FromPlace: r.FromPlace, Jump: r.Jump, Reason: r.Reason,
			PlannedBefore: r.PlannedBefore, PlannedAfter: r.PlannedAfter, ExpectedBefore: r.ExpectedBefore, ExpectedAfter: r.ExpectedAfter,
			LateBefore: r.LateBefore, LateAfter: r.LateAfter, NeedsReview: r.NeedsReview, ReviewedAt: r.ReviewedAt, ReviewedBy: r.ReviewedBy}
		title := func(id string) string {
			if l, _, ok := lc.lesson(id); ok {
				return fmt.Sprintf("Lesson %d: %s", l.Number, l.Title)
			}
			return id
		}
		var teacher *string
		if r.TeacherName != "" {
			teacher = &r.TeacherName
		}
		j := jumpOf(a, title, teacher, r.UndoneAt)
		j.Group = GroupHead{ID: r.GroupID, Name: r.GroupName}
		if r.OfficeID.Valid {
			j.Office = &OfficeRef{ID: r.OfficeID.Int32, Name: r.Office}
		}
		out = append(out, j)
	}
	return out, nil
}

// jumpInScope reads a large jump of a group in the admin's branches.
func (s *Service) jumpInScope(ctx context.Context, sc scope.Offices, id int64) (foundationdb.FoundationFlowAction, error) {
	q := foundationdb.New(s.pool)
	a, err := q.GetAction(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (a.Action != ActionSet || !a.NeedsReview)) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, err
	}
	rows, _, err := s.delays(ctx, sc, a.Course, nil, &a.GroupID)
	if err != nil {
		return a, err
	}
	if len(rows) == 0 {
		return a, ErrNotFound
	}
	return a, nil
}

// ReviewJump marks a large jump reviewed by an admin.
func (s *Service) ReviewJump(ctx context.Context, sc scope.Offices, id int64, by string) error {
	if _, err := s.jumpInScope(ctx, sc, id); err != nil {
		return err
	}
	n, err := foundationdb.New(s.pool).ReviewAction(ctx, foundationdb.ReviewActionParams{ID: id, ReviewedBy: pgtype.Text{String: by, Valid: true}})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrFlowChanged // reviewed already
	}
	return nil
}

// UndoJump is a manager's undo of a large jump: only while it is the group's
// last action (ErrFlowChanged once the group has moved on). The undo is the
// admin's, and the jump is marked reviewed by them.
func (s *Service) UndoJump(ctx context.Context, sc scope.Offices, id int64, by string) error {
	a, err := s.jumpInScope(ctx, sc, id)
	if err != nil {
		return err
	}
	lc, err := s.live(ctx, a.Course)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := foundationdb.New(tx)
		row, err := q.LockFlow(ctx, foundationdb.LockFlowParams{GroupID: a.GroupID, Course: a.Course})
		if err != nil {
			return err
		}
		actions, err := q.FlowActions(ctx, foundationdb.FlowActionsParams{GroupIds: []int32{a.GroupID}, Course: a.Course})
		if err != nil {
			return err
		}
		stops, err := q.GroupExtraStops(ctx, foundationdb.GroupExtraStopsParams{GroupIds: []int32{a.GroupID}, Course: a.Course})
		if err != nil {
			return err
		}
		f := buildFlow(lc, row, actions, stops, nil)
		if last := f.lastAction(); last == nil || last.ID != id {
			return ErrFlowChanged
		}
		if _, err := q.InsertAdminUndo(ctx, foundationdb.InsertAdminUndoParams{GroupID: a.GroupID, Course: a.Course, Place: a.Place,
			Undoes: pgtype.Int8{Int64: id, Valid: true}, ByAdmin: pgtype.Text{String: by, Valid: true}}); err != nil {
			return err
		}
		_, err = q.ReviewAction(ctx, foundationdb.ReviewActionParams{ID: id, ReviewedBy: pgtype.Text{String: by + " (undone)", Valid: true}})
		return err
	})
}
