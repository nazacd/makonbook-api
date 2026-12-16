package foundation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/people"
)

// What teachers see of their groups (spec 41.10–41.11): the group's place,
// its progress table, a student's work (read only: nobody changes a
// student's work, D62), Today's lesson and due dates.

// Errors of the teachers' side.
var (
	ErrTeachersOnly       = errors.New("only teachers see this")
	ErrNotYourGroup       = errors.New("you don't teach this group")
	ErrNotFoundationGroup = errors.New("this group does not study the Foundation course")
)

// teacherGroup checks that who teaches a Foundation group and returns it.
func (s *Service) teacherGroup(ctx context.Context, q *foundationdb.Queries, who Who, groupID int32) (foundationdb.GroupInfoRow, error) {
	if who.Kind != people.KindTeacher {
		return foundationdb.GroupInfoRow{}, ErrTeachersOnly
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
	if !isFoundationGroup(g.Discipline, g.Level) {
		return g, ErrNotFoundationGroup
	}
	return g, nil
}

// GroupHead names a group.
type GroupHead struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// GroupView is a Foundation group's page for its teachers.
type GroupView struct {
	Group    GroupHead      `json:"group"`
	Version  int32          `json:"version"`
	Position Position       `json:"position"`
	Lessons  []GroupLesson  `json:"lessons"`
	Units    []GroupUnit    `json:"units"`
	Tests    []GroupTest    `json:"tests"`
	Students []GroupStudent `json:"students"`
	DueDates []DueDateView  `json:"due_dates"`
}

// GroupLesson is a column of the table.
type GroupLesson struct {
	ID                    string `json:"id"`
	Number                int    `json:"number"`
	Title                 string `json:"title"`
	Unit                  string `json:"unit"`
	LevelCheckPassPercent int    `json:"level_check_pass_percent"`
	HomeworkCore          int    `json:"homework_core"`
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
// (in course order), checkpoint and month test.
type GroupStudent struct {
	ClientID    int32                `json:"client_id"`
	FirstName   string               `json:"first_name"`
	LastName    string               `json:"last_name"`
	DoneLessons int                  `json:"done_lessons"`
	Lessons     []StudentLesson      `json:"lessons"`
	Checkpoints map[string]CheckCell `json:"checkpoints"` // by unit id
	Tests       map[string]CheckCell `json:"tests"`       // by test id
}

// StudentLesson is a cell of the table.
type StudentLesson struct {
	State        string  `json:"state"`
	Lock         *string `json:"lock"`
	LevelCheck   *int    `json:"level_check_best"`
	Passed       bool    `json:"level_check_passed"`
	Tries        int     `json:"level_check_tries"`
	HomeworkCore Count   `json:"homework_core"`
}

// CheckCell is a student's checkpoint or month test.
type CheckCell struct {
	Best   *int `json:"best"`
	Passed bool `json:"passed"`
	Tries  int  `json:"tries"`
}

// rosterAttempts reads the attempts of a group's students.
func rosterAttempts(ctx context.Context, q *foundationdb.Queries, roster []foundationdb.RosterRow) (map[int32][]attempt, error) {
	ids := make([]int32, len(roster))
	for i, r := range roster {
		ids[i] = r.ClientID
	}
	out := map[int32][]attempt{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.StudentsAttempts(ctx, foundationdb.StudentsAttemptsParams{Ids: ids, Course: CourseID})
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

// Group is a group's place, its progress table and its due dates.
func (s *Service) Group(ctx context.Context, who Who, groupID int32) (*GroupView, error) {
	q := foundationdb.New(s.pool)
	g, err := s.teacherGroup(ctx, q, who, groupID)
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	pos, err := s.position(ctx, q, g, lc)
	if err != nil {
		return nil, err
	}
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: groupID, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	attempts, err := rosterAttempts(ctx, q, roster)
	if err != nil {
		return nil, err
	}
	dues, err := q.GroupDues(ctx, foundationdb.GroupDuesParams{GroupIds: []int32{groupID}, Course: CourseID})
	if err != nil {
		return nil, err
	}
	v := &GroupView{Group: GroupHead{ID: g.ID, Name: g.Name}, Version: lc.version, Position: pos,
		Lessons: []GroupLesson{}, Units: []GroupUnit{}, Tests: []GroupTest{}, Students: []GroupStudent{}, DueDates: []DueDateView{}}
	for _, l := range lc.route.Lessons {
		m := lc.metas[l.ID]
		v.Lessons = append(v.Lessons, GroupLesson{ID: l.ID, Number: l.Number, Title: l.Title, Unit: l.Unit,
			LevelCheckPassPercent: percent(m.Practice.LevelCheck.Pass), HomeworkCore: len(m.Practice.HomeworkCore)})
	}
	for _, u := range lc.route.Units {
		v.Units = append(v.Units, GroupUnit{ID: u.ID, Number: u.Number, Title: u.Title, Lessons: u.Lessons, PassPercent: percent(u.Checkpoint.Pass)})
	}
	for _, t := range lc.route.Tests {
		v.Tests = append(v.Tests, GroupTest{ID: t.ID, Month: t.Month, AfterLesson: t.AfterLesson, PassPercent: percent(t.Pass)})
	}
	for _, r := range roster {
		st := computeStanding(lc, attempts[r.ClientID], pos.Lesson, false, dues)
		row := GroupStudent{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName, DoneLessons: st.doneCount(),
			Lessons: []StudentLesson{}, Checkpoints: map[string]CheckCell{}, Tests: map[string]CheckCell{}}
		for _, l := range lc.route.Lessons {
			lp := st.lessons[l.ID]
			state, lock := st.state(l.ID)
			cell := StudentLesson{State: state, LevelCheck: lp.LevelCheck.Best, Passed: lp.LevelCheck.Passed,
				Tries: lp.LevelCheck.Tries, HomeworkCore: lp.HomeworkCore}
			if lock != "" {
				cell.Lock = &lock
			}
			row.Lessons = append(row.Lessons, cell)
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

// SetPosition is a teacher's "Today: lesson N" for a group: a new anchor.
func (s *Service) SetPosition(ctx context.Context, who Who, groupID int32, lesson int) (*Position, error) {
	q := foundationdb.New(s.pool)
	g, err := s.teacherGroup(ctx, q, who, groupID)
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	if lesson < 1 || lesson > len(lc.route.Lessons) {
		return nil, &AnswerError{Fields: map[string]string{"lesson": fmt.Sprintf("a lesson number from 1 to %d", len(lc.route.Lessons))}}
	}
	if err := q.SetPosition(ctx, foundationdb.SetPositionParams{GroupID: groupID, Course: CourseID, Lesson: int16(lesson), //nolint:gosec // checked
		Since: date(s.today()), TeacherID: pgtype.Int4{Int32: who.ID, Valid: true}}); err != nil {
		return nil, err
	}
	p, err := s.position(ctx, q, g, lc)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// TodayGroup is a teacher's Foundation group with a lesson today, and the
// lesson it is at.
type TodayGroup struct {
	Group    GroupHead `json:"group"`
	Position Position  `json:"position"`
}

// Today lists who's Foundation groups with a lesson today, each with its
// lesson: what the teacher's Today screen shows ("Today: lesson 7").
func (s *Service) Today(ctx context.Context, who Who) ([]TodayGroup, error) {
	if who.Kind != people.KindTeacher {
		return nil, ErrTeachersOnly
	}
	lc, err := s.live(ctx)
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
		if !isFoundationGroup(r.Discipline, r.Level) {
			continue
		}
		g, err := q.GroupInfo(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		p, err := s.position(ctx, q, g, lc)
		if err != nil {
			return nil, err
		}
		out = append(out, TodayGroup{Group: GroupHead{ID: r.ID, Name: r.Name}, Position: p})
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

// Student is one student's work, for a teacher of their group.
func (s *Service) Student(ctx context.Context, who Who, groupID, studentID int32) (*StudentWork, error) {
	q := foundationdb.New(s.pool)
	if _, err := s.teacherGroup(ctx, q, who, groupID); err != nil {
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
	lc, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.StudentAttempts(ctx, foundationdb.StudentAttemptsParams{StudentClientID: studentID, Course: CourseID})
	if err != nil {
		return nil, err
	}
	logs, err := q.StudentAnswers(ctx, foundationdb.StudentAnswersParams{StudentClientID: studentID, Course: CourseID, MaxRows: maxAnswerLog})
	if err != nil {
		return nil, err
	}
	w := &StudentWork{Student: GroupStudentHead{ClientID: studentID, FirstName: roster[i].FirstName, LastName: roster[i].LastName},
		Attempts: []TeacherAttempt{}, Answers: []AnswerLog{}, Items: map[string]ItemView{},
		Sets: map[string]json.RawMessage{}, Figures: map[string]string{}}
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
	var setIDs, figures []string
	for id, it := range items {
		ans := it.answer
		w.Items[id] = ItemView{ItemStudent: it.ItemStudent, ItemAnswer: &ans, Note: it.note}
		setIDs = append(setIDs, it.Set)
		for _, f := range []string{it.Figure, ans.AnswerFigure} {
			if f != "" {
				figures = append(figures, f)
			}
		}
	}
	if err := s.fillSetsFigures(ctx, q, lc.version, setIDs, figures, w.Sets, w.Figures); err != nil {
		return nil, err
	}
	return w, nil
}
