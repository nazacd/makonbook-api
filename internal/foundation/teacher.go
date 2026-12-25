package foundation

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/people"
)

// What teachers see of their groups (spec 41.11, 42.3): the group's flow,
// its progress table, a student's work (read only: nobody changes a
// student's work, D62), Today's lessons and due dates.

// Errors of the teachers' side.
var (
	ErrTeachersOnly       = errors.New("only teachers see this")
	ErrNotYourGroup       = errors.New("you don't teach this group")
	ErrNotFoundationGroup = errors.New("this group does not study this course")
	// ErrPositionRetired: the one-tap position (41.10) gave way to the
	// lesson flow (42.3).
	ErrPositionRetired = errors.New("the group's lesson is set by the lesson flow now: start learning a lesson, confirm it done")
)

// teacherGroup checks that who teaches a group of the course and returns it.
func (s *Service) teacherGroup(ctx context.Context, q *foundationdb.Queries, who Who, groupID int32, course string) (foundationdb.GroupInfoRow, error) {
	if who.Kind != people.KindTeacher {
		return foundationdb.GroupInfoRow{}, ErrTeachersOnly
	}
	if _, ok := CourseByID(course); !ok {
		return foundationdb.GroupInfoRow{}, ErrNotFound
	}
	g, err := q.GroupInfo(ctx, groupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	ok, err := q.TeachesGroup(ctx, foundationdb.TeachesGroupParams{GroupID: groupID, TeacherID: who.ID, Today: date(s.today())})
	if err != nil {
		return g, err
	}
	if !ok {
		return g, ErrNotYourGroup
	}
	if !courseGroup(g.Discipline, g.Level, course) {
		return g, ErrNotFoundationGroup
	}
	return g, nil
}

// GroupHead names a group.
type GroupHead struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Position is where a group is (what Today shows, "Today: lesson 7"): the
// lesson of the place learning, else of the next place to start (the last
// lesson once everything is done). Anchor, Held and Counted are the old
// count's fields (41.10), kept for the apps released before the flow and
// filled from it: the anchor is the lesson's start (who, when), held 0.
type Position struct {
	Lesson      int     `json:"lesson"` // 0 for a course without lessons
	LessonID    string  `json:"lesson_id"`
	Title       string  `json:"title"`
	Place       *string `json:"place"`       // the place learning; null when none is
	PlaceTitle  *string `json:"place_title"` // its title ("Extra stop 1 after lesson 6")
	LessonToday bool    `json:"lesson_today"`
	// Deprecated: the old count's (41.10), filled from the flow.
	Anchor  Anchor `json:"anchor"`
	Held    int    `json:"held"`    // always 0
	Counted string `json:"counted"` // always "schedule"
}

// Anchor is the old count's anchor (41.10), filled from the flow: the
// position's lesson, the day its place started (else the course start, else
// today), set_by "teacher" (or "schedule" for the seed's start), by whom, and
// the last change of the flow.
type Anchor struct {
	Lesson    int       `json:"lesson"`
	Since     string    `json:"since"` // a date
	SetBy     string    `json:"set_by"`
	TeacherID *int32    `json:"teacher_id"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Who set an anchor (the old count's values).
const (
	SetBySchedule = "schedule"
	SetByTeacher  = "teacher"
)

// position lays a group's flow out as its position.
func (s *Service) position(ctx context.Context, q *foundationdb.Queries, lc *liveCourse, groupID int32, f *flow) (Position, error) {
	today := s.today()
	p := Position{Counted: SetBySchedule, Anchor: Anchor{Since: today.Format(time.DateOnly), SetBy: SetBySchedule, UpdatedAt: s.now()}}
	cals, err := calendars(ctx, q, []int32{groupID})
	if err != nil {
		return p, err
	}
	p.LessonToday = cals[groupID].lesson(today)
	i := f.current()
	if i >= 0 {
		p.Place, p.PlaceTitle = &f.places[i].ID, &f.places[i].Title
	} else {
		i = min(f.next(), len(f.places)-1)
	}
	if d, ok := f.startedOn(s.loc); ok {
		p.Anchor.Since = d.Format(time.DateOnly)
	}
	if len(f.actions) > 0 {
		p.Anchor.UpdatedAt = f.actions[len(f.actions)-1].CreatedAt.Time
	}
	if i < 0 {
		return p, nil
	}
	if m := f.places[i].Started; m != nil {
		p.Anchor.Since = s.dayOf(m.At).Format(time.DateOnly)
		if m.Teacher != nil {
			p.Anchor.SetBy, p.Anchor.TeacherID = SetByTeacher, &m.Teacher.ID
		}
	}
	l, _, _ := lc.lesson(f.places[i].LessonID)
	p.Lesson, p.LessonID, p.Title = l.Number, l.ID, l.Title
	p.Anchor.Lesson = l.Number
	return p, nil
}

// GroupView is a group's page in a course for its teachers.
type GroupView struct {
	Group      GroupHead       `json:"group"`
	Course     string          `json:"course"`
	Version    int32           `json:"version"`
	Position   Position        `json:"position"`
	Flow       *FlowView       `json:"flow"`
	ExtraStops []ExtraStopView `json:"extra_stops"` // in the flow's order (removed ones left out)
	Lessons    []GroupLesson   `json:"lessons"`
	Units      []GroupUnit     `json:"units"`
	Tests      []GroupTest     `json:"tests"`
	Students   []GroupStudent  `json:"students"`
	DueDates   []DueDateView   `json:"due_dates"`
}

// GroupLesson is a column of the table.
type GroupLesson struct {
	ID                    string `json:"id"`
	Number                int    `json:"number"`
	Title                 string `json:"title"`
	Unit                  string `json:"unit"`
	LevelCheckPassPercent int    `json:"level_check_pass_percent"`
	HomeworkCore          int    `json:"homework_core"`
	GroupState            string `json:"group_state"` // the flow's: not_yet, learning, done
}

// GroupUnit is a unit and its checkpoint.
type GroupUnit struct {
	ID          string   `json:"id"`
	Number      int      `json:"number"`
	Title       string   `json:"title"`
	Lessons     []string `json:"lessons"`
	PassPercent int      `json:"pass_percent"`
}

// GroupTest is a month test.
type GroupTest struct {
	ID          string `json:"id"`
	Month       int    `json:"month"`
	AfterLesson string `json:"after_lesson"`
	PassPercent int    `json:"pass_percent"`
}

// GroupStudent is a row of the table: a student's standing in every lesson
// (in course order), extra stop, checkpoint and month test.
type GroupStudent struct {
	ClientID    int32                      `json:"client_id"`
	FirstName   string                     `json:"first_name"`
	LastName    string                     `json:"last_name"`
	DoneLessons int                        `json:"done_lessons"`
	Lessons     []StudentLesson            `json:"lessons"`
	ExtraStops  map[string]StudentStopCell `json:"extra_stops"` // by extra stop id
	Checkpoints map[string]CheckCell       `json:"checkpoints"` // by unit id
	Tests       map[string]CheckCell       `json:"tests"`       // by test id
}

// StudentLesson is a cell of the table.
type StudentLesson struct {
	State        string  `json:"state"`
	Lock         *string `json:"lock"`
	LevelCheck   *int    `json:"level_check_best"`
	Passed       bool    `json:"level_check_passed"`
	Tries        int     `json:"level_check_tries"`
	HomeworkCore Count   `json:"homework_core"`
	// Homework is the core homework by the homework rule (spec 43.1).
	Homework HomeworkProgress `json:"homework"`
	// TaughtOutside: the group was taught it outside the app: the student
	// owes nothing there (never missing), whatever their own state.
	TaughtOutside bool `json:"taught_outside"`
}

// StudentStopCell is a student's extra stop in the table.
type StudentStopCell struct {
	State      string                    `json:"state"`
	Lock       *string                   `json:"lock"`
	Practice   map[string]PracticeStatus `json:"practice"` // stop_review, stop_fresh, stop_level_check
	LevelCheck LevelCheckProgress        `json:"level_check"`
}

// CheckCell is a student's checkpoint or month test.
type CheckCell struct {
	Best   *int `json:"best"`
	Passed bool `json:"passed"`
	Tries  int  `json:"tries"`
}

// rosterAttempts reads the attempts of a group's students in a course.
func rosterAttempts(ctx context.Context, q *foundationdb.Queries, course string, roster []foundationdb.RosterRow) (map[int32][]attempt, error) {
	ids := make([]int32, len(roster))
	for i, r := range roster {
		ids[i] = r.ClientID
	}
	out := map[int32][]attempt{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.StudentsAttempts(ctx, foundationdb.StudentsAttemptsParams{Ids: ids, Course: course})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		a, err := decodeAttempt(r)
		if err != nil {
			return nil, err
		}
		out[r.StudentClientID] = append(out[r.StudentClientID], a)
	}
	return out, nil
}

// Group is a group's flow, its progress table and its due dates.
func (s *Service) Group(ctx context.Context, who Who, groupID int32, course string) (*GroupView, error) {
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
	pos, err := s.position(ctx, q, lc, groupID, f)
	if err != nil {
		return nil, err
	}
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: groupID, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	attempts, err := rosterAttempts(ctx, q, course, roster)
	if err != nil {
		return nil, err
	}
	dues, err := q.GroupDues(ctx, foundationdb.GroupDuesParams{GroupIds: []int32{groupID}, Course: course})
	if err != nil {
		return nil, err
	}
	head := GroupHead{ID: g.ID, Name: g.Name}
	v := &GroupView{Group: head, Course: course, Version: lc.version, Position: pos, Flow: f.view(lc, head, names, s.loc),
		ExtraStops: []ExtraStopView{}, Lessons: []GroupLesson{}, Units: []GroupUnit{}, Tests: []GroupTest{}, Students: []GroupStudent{},
		DueDates: []DueDateView{}}
	gt := gateOf([]*flow{f})
	for _, p := range f.places {
		if p.Kind == PlaceExtraStop {
			v.ExtraStops = append(v.ExtraStops, stopView(lc, f, head, f.stops[p.ID], names))
		}
	}
	for _, l := range lc.route.Lessons {
		m := lc.metas[l.ID]
		v.Lessons = append(v.Lessons, GroupLesson{ID: l.ID, Number: l.Number, Title: l.Title, Unit: l.Unit,
			LevelCheckPassPercent: percent(m.Practice.LevelCheck.Pass), HomeworkCore: len(m.Practice.HomeworkCore), GroupState: gt.state[l.ID]})
	}
	for _, u := range lc.route.Units {
		v.Units = append(v.Units, GroupUnit{ID: u.ID, Number: u.Number, Title: u.Title, Lessons: u.Lessons, PassPercent: percent(u.Checkpoint.Pass)})
	}
	for _, t := range lc.route.Tests {
		v.Tests = append(v.Tests, GroupTest{ID: t.ID, Month: t.Month, AfterLesson: t.AfterLesson, PassPercent: percent(t.Pass)})
	}
	var all []attempt
	for _, as := range attempts {
		all = append(all, as...)
	}
	stops, err := extraStopsOf(ctx, q, []*flow{f}, all)
	if err != nil {
		return nil, err
	}
	ids := make([]int32, len(roster))
	for i, r := range roster {
		ids[i] = r.ClientID
	}
	revs, err := q.StudentsRevisions(ctx, foundationdb.StudentsRevisionsParams{Ids: ids, Course: course})
	if err != nil {
		return nil, err
	}
	revsOf := map[int32][]foundationdb.FoundationRevision{}
	for _, r := range revs {
		revsOf[r.StudentClientID] = append(revsOf[r.StudentClientID], r)
	}
	mako, err := s.makoFor(ctx, ids...)
	if err != nil {
		return nil, err
	}
	for _, r := range roster {
		st := computeStanding(lc, attempts[r.ClientID], gt, false, dues, stops)
		st.setRevisions(revsOf[r.ClientID], mako(r.ClientID))
		row := GroupStudent{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName, DoneLessons: st.doneCount(),
			Lessons: []StudentLesson{}, ExtraStops: map[string]StudentStopCell{}, Checkpoints: map[string]CheckCell{}, Tests: map[string]CheckCell{}}
		for _, l := range lc.route.Lessons {
			lp := st.lessons[l.ID]
			state, lock := st.state(l.ID)
			cell := StudentLesson{State: state, LevelCheck: lp.LevelCheck.Best, Passed: lp.LevelCheck.Passed,
				Tries: lp.LevelCheck.Tries, HomeworkCore: lp.HomeworkCore, Homework: lp.Homework, TaughtOutside: st.taughtOutside(l.ID)}
			if lock != "" {
				cell.Lock = &lock
			}
			row.Lessons = append(row.Lessons, cell)
		}
		for _, x := range v.ExtraStops {
			sp := st.stopProgress[x.ID]
			state, lock := st.stopState(x.ID)
			cell := StudentStopCell{State: state, Practice: sp.Practice, LevelCheck: sp.LevelCheck}
			if lock != "" {
				cell.Lock = &lock
			}
			row.ExtraStops[x.ID] = cell
		}
		for id, c := range st.checkpoints {
			row.Checkpoints[id] = CheckCell{Best: c.Best, Passed: c.Passed, Tries: c.Tries}
		}
		for id, c := range st.tests {
			row.Tests[id] = CheckCell{Best: c.Best, Passed: c.Passed, Tries: c.Tries}
		}
		v.Students = append(v.Students, row)
	}
	for _, d := range dues {
		v.DueDates = append(v.DueDates, dueView(lc, d, roster, attempts))
	}
	return v, nil
}

// TodayGroup is a teacher's group of a course with a lesson today, and
// where it is.
type TodayGroup struct {
	Group    GroupHead `json:"group"`
	Course   string    `json:"course"`
	Position Position  `json:"position"`
}

// Today lists who's groups of a course with a lesson today (spec 29.7),
// each with where it is: what the teacher's Today screen shows.
func (s *Service) Today(ctx context.Context, who Who, course string) ([]TodayGroup, error) {
	if who.Kind != people.KindTeacher {
		return nil, ErrTeachersOnly
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	q := foundationdb.New(s.pool)
	rows, err := q.TeacherDayGroups(ctx, foundationdb.TeacherDayGroupsParams{Day: date(s.today()), TeacherID: who.ID})
	if err != nil {
		return nil, err
	}
	out := []TodayGroup{}
	for _, r := range rows {
		if !courseGroup(r.Discipline, r.Level, course) {
			continue
		}
		g, err := q.GroupInfo(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		f, _, err := s.groupFlow(ctx, lc, g)
		if err != nil {
			return nil, err
		}
		p, err := s.position(ctx, q, lc, r.ID, f)
		if err != nil {
			return nil, err
		}
		p.LessonToday = true
		out = append(out, TodayGroup{Group: GroupHead{ID: r.ID, Name: r.Name}, Course: course, Position: p})
	}
	return out, nil
}

// StudentWork is a student's attempts and answers, for their teacher: read
// only.
type StudentWork struct {
	Student  GroupStudentHead           `json:"student"`
	Attempts []TeacherAttempt           `json:"attempts"`
	Answers  []AnswerLog                `json:"answers"`
	Items    map[string]ItemView        `json:"items"` // every item named, with its answer
	Sets     map[string]json.RawMessage `json:"sets"`
	Figures  map[string]string          `json:"figures"`
	Passages map[string]json.RawMessage `json:"passages"`
}

// GroupStudentHead names a student.
type GroupStudentHead struct {
	ClientID  int32  `json:"client_id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

// TeacherAttempt is an attempt with every item's state.
type TeacherAttempt struct {
	AttemptBrief
	Version    int32                    `json:"version"`
	DeadlineAt *time.Time               `json:"deadline_at"`
	ItemIDs    []string                 `json:"item_ids"`
	States     map[string]ItemStateView `json:"states"`
}

// AnswerLog is an answer as it was checked.
type AnswerLog struct {
	ID        int64           `json:"id"`
	AttemptID *string         `json:"attempt_id"`
	LessonID  *string         `json:"lesson_id"`
	ItemID    string          `json:"item_id"`
	Kind      string          `json:"kind"` // try, self, or the attempt's kind
	Parts     []string        `json:"parts"`
	Result    string          `json:"result"`
	Marks     json.RawMessage `json:"marks"`
	Fast      bool            `json:"fast"`
	At        time.Time       `json:"at"`
}

// maxAnswerLog is how many of a student's latest answers a teacher sees.
const maxAnswerLog = 500

// Student is one student's work in a course, for a teacher of their group.
func (s *Service) Student(ctx context.Context, who Who, groupID int32, course string, studentID int32) (*StudentWork, error) {
	q := foundationdb.New(s.pool)
	if _, err := s.teacherGroup(ctx, q, who, groupID, course); err != nil {
		return nil, err
	}
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: groupID, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(roster, func(r foundationdb.RosterRow) bool { return r.ClientID == studentID })
	if i < 0 {
		return nil, ErrNotFound
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	rows, err := q.StudentAttempts(ctx, foundationdb.StudentAttemptsParams{StudentClientID: studentID, Course: course})
	if err != nil {
		return nil, err
	}
	logs, err := q.StudentAnswers(ctx, foundationdb.StudentAnswersParams{StudentClientID: studentID, Course: course, MaxRows: maxAnswerLog})
	if err != nil {
		return nil, err
	}
	w := &StudentWork{Student: GroupStudentHead{ClientID: studentID, FirstName: roster[i].FirstName, LastName: roster[i].LastName},
		Attempts: []TeacherAttempt{}, Answers: []AnswerLog{}, Items: map[string]ItemView{},
		Sets: map[string]json.RawMessage{}, Figures: map[string]string{}, Passages: map[string]json.RawMessage{}}
	var ids []string
	for _, r := range rows {
		a, err := decodeAttempt(r)
		if err != nil {
			return nil, err
		}
		ta := TeacherAttempt{AttemptBrief: brief(a), Version: a.Version, ItemIDs: a.ItemIds, States: map[string]ItemStateView{}}
		if a.DeadlineAt.Valid {
			t := a.DeadlineAt.Time
			ta.DeadlineAt = &t
		}
		for _, id := range a.ItemIds {
			x := a.items[id]
			sv := ItemStateView{Parts: nonNil(x.Parts), Tries: x.Tries, Final: x.Final, Marks: x.Marks, Seconds: x.Seconds}
			if x.Result != "" {
				r := x.Result
				sv.Result = &r
			}
			ta.States[id] = sv
		}
		ids = append(ids, a.ItemIds...)
		w.Attempts = append(w.Attempts, ta)
	}
	for _, r := range logs {
		l := AnswerLog{ID: r.ID, ItemID: r.ItemID, Kind: r.Kind, Parts: nonNil(r.Parts), Result: r.Result, Marks: r.Marks, Fast: r.Fast, At: r.CreatedAt.Time}
		if r.AttemptID.Valid {
			id := uuidString(r.AttemptID)
			l.AttemptID = &id
		}
		if r.LessonID.Valid {
			id := r.LessonID.String
			l.LessonID = &id
		}
		ids = append(ids, r.ItemID)
		w.Answers = append(w.Answers, l)
	}
	items, err := s.loadItems(ctx, q, lc.version, ids)
	if err != nil {
		return nil, err
	}
	var setIDs, figures, passages []string
	for id, it := range items {
		ans := it.answer
		w.Items[id] = ItemView{ItemStudent: it.ItemStudent, ItemAnswer: &ans, Note: it.note}
		setIDs = append(setIDs, it.Set)
		figures = append(figures, itemFigures(it.ItemStudent, &ans)...)
		if it.Passage != "" {
			passages = append(passages, it.Passage)
		}
	}
	if err := s.fillSetsFigures(ctx, q, lc.version, setIDs, figures, w.Sets, w.Figures); err != nil {
		return nil, err
	}
	if err := fillPassages(ctx, q, lc.version, passages, w.Passages); err != nil {
		return nil, err
	}
	return w, nil
}
