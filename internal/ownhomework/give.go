package ownhomework

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/assignments"
	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
)

const (
	tooSoon    = 3 * time.Hour // a lesson that begins sooner is no deadline to propose
	noLessonIn = 2             // days until the deadline proposed with no lesson on the schedule…
	noLessonAt = 20 * time.Hour
	maxGroups  = 40 // in one "give"
	recentSets = 5
)

// Home is the "give homework" screen (Home), all of it.
type Home struct {
	Import Limits  `json:"import"`
	Groups []Group `json:"groups"`
	Sets   []Set   `json:"sets"`
}

// Group is a group of the teacher's, and its homework.
type Group struct {
	ID           int32        `json:"id"`
	Name         string       `json:"name"`
	Subject      *string      `json:"subject"`
	Needs        bool         `json:"needs"`
	Lesson       *GroupLesson `json:"lesson"`
	NextLessonAt *time.Time   `json:"next_lesson_at"`
	Give         GiveDefault  `json:"give"`
	LastGiven    *LastGiven   `json:"last_given"`
	HadSetAt     *time.Time   `json:"had_set_at"`
}

// GroupLesson is the last lesson that has begun.
type GroupLesson struct {
	Day      string    `json:"day"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Homework string    `json:"homework"` // given | course | paper | skipped | none | not_asked
}

// GiveDefault is the deadline to propose.
type GiveDefault struct {
	DueAt time.Time `json:"due_at"`
	Why   string    `json:"why"` // next_lesson | no_lesson
}

// LastGiven is a group's latest homework.
type LastGiven struct {
	AssignmentID string    `json:"assignment_id"`
	SetID        *string   `json:"set_id"`
	Title        string    `json:"title"`
	Questions    int       `json:"questions"`
	GivenAt      time.Time `json:"given_at"`
	DueAt        time.Time `json:"due_at"`
}

// Home is what the screen shows: group first (0: none), and with set (""),
// which groups had it.
func (s *Service) Home(ctx context.Context, teacher, group int32, set string) (Home, error) {
	var out Home
	q := s.q()
	var err error
	if out.Import, err = s.limits(ctx, q, teacher); err != nil {
		return out, err
	}
	var setID pgtype.UUID
	if set != "" {
		r, err := s.row(ctx, q, teacher, set)
		if err != nil {
			return out, err
		}
		setID = r.ID
	}
	if out.Groups, err = s.groups(ctx, teacher, setID); err != nil {
		return out, err
	}
	rank := func(g Group) int {
		switch {
		case g.ID == group:
			return 0
		case g.Needs:
			return 1
		}
		return 2
	}
	sort.SliceStable(out.Groups, func(i, j int) bool { return rank(out.Groups[i]) < rank(out.Groups[j]) })
	rows, err := q.RecentSets(ctx, ownhomeworkdb.RecentSetsParams{TeacherID: teacher, Lim: recentSets})
	if err != nil {
		return out, err
	}
	out.Sets, err = s.views(ctx, rows)
	return out, err
}

// groups are the teacher's groups with their homework, by name.
func (s *Service) groups(ctx context.Context, teacher int32, set pgtype.UUID) ([]Group, error) {
	q := s.q()
	rows, err := q.TeacherGroups(ctx, ownhomeworkdb.TeacherGroupsParams{TeacherID: teacher, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	ids := make([]int32, len(rows))
	for i, g := range rows {
		ids[i] = g.ID
	}
	now := s.now()
	f, err := s.gather(ctx, ids, s.today().AddDate(0, 0, -daysBack))
	if err != nil {
		return nil, err
	}
	last, err := q.LastGiven(ctx, ids)
	if err != nil {
		return nil, err
	}
	had := map[int32]time.Time{}
	if set.Valid {
		hs, err := q.HadSet(ctx, ownhomeworkdb.HadSetParams{SetID: set, Groups: ids})
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			had[h.GroupID] = h.At.Time.UTC()
		}
	}
	out := make([]Group, 0, len(rows))
	for _, r := range rows {
		x := f[r.ID]
		g := Group{ID: r.ID, Name: r.Name, Give: s.giveDefault(x, now)}
		if sub := subjectOf(r.Name, r.Discipline, r.Level); sub != "" {
			g.Subject = &sub
		}
		if i := x.last(now); i >= 0 {
			l := x.lessons[i]
			g.Lesson = &GroupLesson{Day: l.day.Format(time.DateOnly), StartsAt: l.begin.UTC(), EndsAt: l.end.UTC(), Homework: s.homework(x, i, now)}
			if g.Lesson.Homework == hwNone {
				if asked(r.ID, r.Name, r.LearningType) {
					g.Needs = now.After(l.end)
				} else {
					g.Lesson.Homework = hwNotAsked
				}
			}
		}
		if n := x.next(now); n != nil {
			at := n.begin.UTC()
			g.NextLessonAt = &at
		}
		for _, a := range last {
			if a.GroupID == r.ID {
				g.LastGiven = &LastGiven{AssignmentID: uuidText(a.ID), SetID: uuidPtr(a.SetID), Title: a.Title, Questions: int(a.Questions),
					GivenAt: a.CreatedAt.Time.UTC(), DueAt: a.DueAt.Time.UTC()}
			}
		}
		if at, ok := had[r.ID]; ok {
			g.HadSetAt = &at
		}
		out = append(out, g)
	}
	return out, nil
}

// giveDefault proposes a deadline: the start of the group's next lesson.
func (s *Service) giveDefault(f *facts, now time.Time) GiveDefault {
	if l := f.next(now.Add(tooSoon)); l != nil {
		return GiveDefault{DueAt: l.begin.UTC(), Why: "next_lesson"}
	}
	return GiveDefault{DueAt: s.at(s.dayOf(now).AddDate(0, 0, noLessonIn), noLessonAt).UTC(), Why: "no_lesson"}
}

// Giving --------------------------------------------------------------------------------

// GiveInput is a set (or a homework given before) for one or more groups.
type GiveInput struct {
	Key          string      `json:"key"`
	SetID        string      `json:"set_id"`
	AssignmentID string      `json:"assignment_id"`
	GroupIDs     []int32     `json:"group_ids"`
	Groups       []GiveGroup `json:"groups"`
	QuestionIDs  []string    `json:"question_ids"`
	Title        string      `json:"title"`
	Instructions string      `json:"instructions"`
	OpensAt      *time.Time  `json:"opens_at"`
	DueAt        *time.Time  `json:"due_at"`
}

// GiveGroup is a group with dates of its own.
type GiveGroup struct {
	ID      int32      `json:"id"`
	OpensAt *time.Time `json:"opens_at"`
	DueAt   *time.Time `json:"due_at"`
}

// GiveResult is how it went for one group.
type GiveResult struct {
	GroupID      int32      `json:"group_id"`
	GroupName    string     `json:"group_name"`
	Status       string     `json:"status"` // given | refused
	AssignmentID *string    `json:"assignment_id"`
	DueAt        *time.Time `json:"due_at"`
	HadBeforeAt  *time.Time `json:"had_before_at"`
	Code         *string    `json:"code"`
	Message      *string    `json:"message"`
}

// Give gives a set to groups, each on its own: one refused stops no other.
// The same key again answers what was given with it.
func (s *Service) Give(ctx context.Context, teacher int32, in GiveInput) ([]GiveResult, error) {
	key, ok := parseUUID(in.Key)
	if !ok {
		return nil, &InputError{"key: a UUID the app makes for this tap"}
	}
	groups := in.Groups
	for _, id := range in.GroupIDs {
		groups = append(groups, GiveGroup{ID: id})
	}
	seen := map[int32]bool{}
	groups = slices.DeleteFunc(slices.Clone(groups), func(g GiveGroup) bool {
		twice := seen[g.ID]
		seen[g.ID] = true
		return twice
	})
	switch {
	case len(groups) == 0:
		return nil, &InputError{"Choose at least one group."}
	case len(groups) > maxGroups:
		return nil, &InputError{fmt.Sprintf("At most %d groups at a time.", maxGroups)}
	case (in.SetID == "") == (in.AssignmentID == ""):
		return nil, &InputError{"Send set_id or assignment_id."}
	}
	q := s.q()
	base := assignments.Input{Title: strings.TrimSpace(in.Title), Instructions: in.Instructions, QuestionIDs: in.QuestionIDs}
	set := pgtype.UUID{}
	if in.SetID != "" {
		r, err := s.row(ctx, q, teacher, in.SetID)
		if err != nil {
			return nil, err
		}
		if set, err = r.ID, s.fill(ctx, q, r, &base); err != nil {
			return nil, err
		}
	} else if r, err := s.setOf(ctx, q, teacher, in.AssignmentID, &base); err != nil {
		return nil, err
	} else if r != nil {
		set = r.ID // it was made from a set of theirs: the set is given
	}

	mine, err := s.groups(ctx, teacher, set)
	if err != nil {
		return nil, err
	}
	before, err := q.GivenWith(ctx, ownhomeworkdb.GivenWithParams{TeacherID: teacher, Key: key})
	if err != nil {
		return nil, err
	}
	out := make([]GiveResult, 0, len(groups))
	for _, g := range groups {
		res := GiveResult{GroupID: g.ID, Status: "refused"}
		refuse := func(code, message string) { res.Code, res.Message = &code, &message }
		i := slices.IndexFunc(mine, func(m Group) bool { return m.ID == g.ID })
		if i < 0 {
			refuse("forbidden", "You don't teach this group.")
			out = append(out, res)
			continue
		}
		res.GroupName = mine[i].Name
		if j := slices.IndexFunc(before, func(b ownhomeworkdb.GivenWithRow) bool { return b.GroupID == g.ID }); j >= 0 {
			due := before[j].DueAt.Time.UTC()
			res.Status, res.AssignmentID, res.DueAt, res.HadBeforeAt = "given", uuidPtr(before[j].AssignmentID), &due, timePtr(before[j].HadBeforeAt)
			out = append(out, res)
			continue
		}
		one := base
		one.GroupID, one.OpensAt, one.DueAt = g.ID, first(g.OpensAt, in.OpensAt), first(g.DueAt, in.DueAt, &mine[i].Give.DueAt)
		if one.OpensAt != nil && !one.DueAt.After(*one.OpensAt) && first(g.DueAt, in.DueAt) == nil {
			// It opens after the deadline proposed for now: the lesson after
			// it opens is the deadline then.
			f, err := s.gather(ctx, []int32{g.ID}, s.today())
			if err != nil {
				return nil, err
			}
			due := s.giveDefault(f[g.ID], *one.OpensAt).DueAt
			one.DueAt = &due
		}
		res.HadBeforeAt = mine[i].HadSetAt
		also := func(tx pgx.Tx, given assignments.Given) error {
			had := pgtype.Timestamptz{}
			if res.HadBeforeAt != nil {
				had = stamp(*res.HadBeforeAt)
			}
			return ownhomeworkdb.New(tx).InsertGive(ctx, ownhomeworkdb.InsertGiveParams{TeacherID: teacher, Key: key, GroupID: g.ID,
				AssignmentID: given.ID, HadBeforeAt: had})
		}
		var given assignments.Given
		if set.Valid {
			given, err = s.give.GiveSet(ctx, teacher, uuidText(set), one, s.today(), also)
		} else {
			given, err = s.give.GiveAgain(ctx, teacher, in.AssignmentID, one, s.today(), also)
		}
		var bad *assignments.InvalidError
		switch {
		case err == nil:
			id, due := uuidText(given.ID), given.DueAt.UTC()
			res.Status, res.AssignmentID, res.DueAt = "given", &id, &due
		case errors.As(err, &bad):
			refuse(assignments.CodeInvalidAssignment, bad.Error())
		case errors.Is(err, assignments.ErrForbidden):
			refuse("forbidden", "You don't teach this group.")
		case isTwice(err):
			// The same tap arrived twice at the same moment: the other one
			// gave it.
			again, err := q.GivenWith(ctx, ownhomeworkdb.GivenWithParams{TeacherID: teacher, Key: key})
			if err != nil {
				return nil, err
			}
			for _, b := range again {
				if b.GroupID == g.ID {
					due := b.DueAt.Time.UTC()
					res.Status, res.AssignmentID, res.DueAt, res.HadBeforeAt = "given", uuidPtr(b.AssignmentID), &due, timePtr(b.HadBeforeAt)
				}
			}
		default:
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

// isTwice: the group was given with this key already.
func isTwice(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "homework_gives_pkey"
}

func first(ts ...*time.Time) *time.Time {
	for _, t := range ts {
		if t != nil {
			return t
		}
	}
	return nil
}

// fill makes the assignment's input from a set: its title, subject and
// questions, or those of them that were asked for.
func (s *Service) fill(ctx context.Context, q *ownhomeworkdb.Queries, r ownhomeworkdb.HomeworkSet, in *assignments.Input) error {
	if r.State != dbRead {
		return &StateError{Status: 409, Code: CodeSetNotReady, Message: "This homework isn't read yet.", More: map[string]any{"to_check": 0}}
	}
	qs, err := s.own(ctx, q, r.ID)
	if err != nil {
		return err
	}
	var ids []string
	can := map[string]own{}
	toCheck := 0
	for _, x := range qs {
		if x.LeftOut {
			continue
		}
		ids = append(ids, uuidText(x.ID))
		can[uuidText(x.ID)] = x
		if x.toCheck() {
			toCheck++
		}
	}
	if len(in.QuestionIDs) > 0 {
		toCheck = 0
		chosen := map[string]bool{}
		for i, id := range in.QuestionIDs {
			u, _ := parseUUID(id)
			x, ok := can[uuidText(u)]
			if !ok || chosen[uuidText(u)] {
				return &InputError{"A question isn't in this set, was left out, or is chosen twice."}
			}
			in.QuestionIDs[i], chosen[uuidText(u)] = uuidText(u), true
			if x.toCheck() {
				toCheck++
			}
		}
		ids = in.QuestionIDs
	}
	switch {
	case len(ids) == 0:
		return &InputError{"There are no questions to give."}
	case toCheck > 0:
		return &StateError{Status: 409, Code: CodeSetNotReady, Message: fmt.Sprintf("Look at %s first.", count(toCheck, "question")), More: map[string]any{"to_check": toCheck}}
	case len(ids) > maxGiven:
		return &InputError{fmt.Sprintf("One homework has at most %d questions, and this set has %d. Choose some of them.", maxGiven, len(ids))}
	}
	in.Subject, in.QuestionIDs, in.Skills = r.Subject, ids, []string{}
	for _, id := range ids {
		if sk := can[id].Skill; sk != "" && !slices.Contains(in.Skills, sk) {
			in.Skills = append(in.Skills, sk)
		}
	}
	if in.Title == "" {
		in.Title = r.Title
	}
	return nil
}

// setOf is the set an assignment was made from, its questions filled in; nil
// when it was made from the bank or the curriculum. Another teacher's set is
// private to them, also to a colleague of the same group.
func (s *Service) setOf(ctx context.Context, q *ownhomeworkdb.Queries, teacher int32, id string, in *assignments.Input) (*ownhomeworkdb.HomeworkSet, error) {
	d, err := s.give.Get(ctx, teacher, id, s.today())
	switch {
	case errors.Is(err, assignments.ErrNotFound), errors.Is(err, assignments.ErrForbidden):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	case d.Kind != assignments.KindHomework:
		return nil, ErrNotFound
	case d.SetID == nil:
		return nil, nil //nolint:nilnil // no set: said above
	}
	r, err := s.row(ctx, q, teacher, *d.SetID)
	if errors.Is(err, ErrNotFound) {
		return nil, ErrForbiddenSet
	}
	if err != nil {
		return nil, err
	}
	// The questions given then, without those left out since.
	if len(in.QuestionIDs) == 0 {
		qs, err := s.own(ctx, q, r.ID)
		if err != nil {
			return nil, err
		}
		for _, item := range d.Items {
			if slices.ContainsFunc(qs, func(x own) bool { return uuidText(x.ID) == item.ID && !x.LeftOut }) {
				in.QuestionIDs = append(in.QuestionIDs, item.ID)
			}
		}
	}
	if in.Title == "" {
		in.Title = d.Title
	}
	if in.Instructions == "" {
		in.Instructions = d.Instructions
	}
	return &r, s.fill(ctx, q, r, in)
}

// ErrForbiddenSet: the homework was made from another teacher's own set.
var ErrForbiddenSet = errors.New("this homework is from another teacher's own set")

// AnswerLesson keeps "given on paper" or "no homework this time" for a
// group's lesson; "" takes it back.
func (s *Service) AnswerLesson(ctx context.Context, teacher, group int32, day time.Time, answer string) (Group, error) {
	if answer != "" && answer != hwPaper && answer != hwSkipped {
		return Group{}, &InputError{"answer is paper, skipped or null"}
	}
	mine, err := s.groups(ctx, teacher, pgtype.UUID{})
	if err != nil {
		return Group{}, err
	}
	if !slices.ContainsFunc(mine, func(g Group) bool { return g.ID == group }) {
		return Group{}, ErrForbidden
	}
	q := s.q()
	if answer == "" {
		err = q.DropLessonAnswer(ctx, ownhomeworkdb.DropLessonAnswerParams{GroupID: group, Day: date(day)})
	} else {
		var days []ownhomeworkdb.LessonsRow
		if days, err = q.Lessons(ctx, ownhomeworkdb.LessonsParams{Groups: []int32{group}, FromDay: date(day), ToDay: date(day)}); err != nil {
			return Group{}, err
		}
		if len(days) == 0 || day.After(s.today()) || day.Before(s.today().AddDate(0, 0, -daysBack)) {
			return Group{}, &StateError{Status: 409, Code: CodeNoLesson, Message: "The group had no lesson that day."}
		}
		err = q.SaveLessonAnswer(ctx, ownhomeworkdb.SaveLessonAnswerParams{GroupID: group, Day: date(day), Answer: answer, TeacherID: teacher})
	}
	if err != nil {
		return Group{}, err
	}
	if mine, err = s.groups(ctx, teacher, pgtype.UUID{}); err != nil {
		return Group{}, err
	}
	i := slices.IndexFunc(mine, func(g Group) bool { return g.ID == group })
	if i < 0 {
		return Group{}, ErrForbidden
	}
	return mine[i], nil
}
