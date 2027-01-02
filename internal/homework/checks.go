package homework

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// The check (spec 43.3). Each lesson day of a group whose teacher (on that
// day's schedule) has a support teacher has one check for that support
// teacher, from OpensBefore its lesson's start to the end of the day: they
// mark each student enrolled done or not done, can take the last mark back,
// and finish it (the parents of the students not done are told). Left
// unfinished, it is closed after its day without alerts. Only group lessons
// in a classroom have one: an individual lesson (one to one) or an online one
// has none. A check covers the homework given since the group's
// previous finished check: the app's homework of the lessons the group's
// flow started (or set) from that check's day until the day before this
// one (a lesson started on a lesson day is that day's, whatever the minute:
// its homework is for the next lesson), and paper or PDF homework, which the
// support teacher checks by hand. Only the support teacher attached now
// marks and reads it; another attached during the day takes it over with
// its marks.

// Statuses of a check.
const (
	StatusOpen     = "open"
	StatusFinished = "finished"
	StatusClosed   = "closed"
)

// Plan lays out today's checks: one for each lesson day today of a group
// (never an individual or online one) whose teacher has a support teacher who works and is on. An
// open check follows the attachments (its marks go with it) and, while
// nothing is marked in it, the schedule; one nothing was marked in for a
// group that no longer has a support teacher goes. Checks of past days left
// open are closed first.
func (s *Service) Plan(ctx context.Context) error {
	return postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error { return s.plan(ctx, homeworkdb.New(tx)) })
}

func (s *Service) plan(ctx context.Context, q *homeworkdb.Queries) error {
	if err := q.LockPlan(ctx, planLock); err != nil {
		return err
	}
	today := s.today()
	if _, err := q.CloseOld(ctx, date(today)); err != nil {
		return err
	}
	atts, err := q.LiveAttachments(ctx)
	if err != nil {
		return err
	}
	supportOf := map[int32]int32{}
	for _, a := range atts {
		supportOf[a.TeacherID] = a.SupportTeacherID
	}
	days, err := q.DayLessons(ctx, date(today))
	if err != nil {
		return err
	}
	planned := []int32{}
	for _, d := range days {
		if !lessons.AttendanceEnabled(d.LearningType, d.Office) {
			continue
		}
		var support int32
		for _, t := range d.TeacherIds { // the first of the day's teachers with one
			if sp, ok := supportOf[t]; ok {
				support = sp
				break
			}
		}
		if support == 0 {
			continue
		}
		if err := q.PlanCheck(ctx, homeworkdb.PlanCheckParams{GroupID: d.GroupID, Day: date(today), SupportTeacherID: support,
			TeacherIds: d.TeacherIds, StartsAt: ts(s.at(today, d.BeginTime)), EndsAt: ts(s.at(today, d.EndTime))}); err != nil {
			return err
		}
		planned = append(planned, d.GroupID)
	}
	_, err = q.DropUnplanned(ctx, homeworkdb.DropUnplannedParams{Day: date(today), Planned: planned})
	return err
}

// CheckSummary is a check in a list.
type CheckSummary struct {
	ID       string    `json:"id"`
	Group    Group     `json:"group"`
	Day      string    `json:"day"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	OpensAt  time.Time `json:"opens_at"`
	Status   string    `json:"status"` // open, finished, closed
	// CoversFrom is the day of the group's previous finished check (null:
	// the first): the lessons started from that day until this check's day.
	CoversFrom *string    `json:"covers_from"`
	FinishedAt *time.Time `json:"finished_at"`
	// Students are those on the group's list; Marked and NotDone count
	// their marks only.
	Students    int     `json:"students"`
	Marked      int     `json:"marked"`
	NotDone     int     `json:"not_done"`
	CanMarkNow  bool    `json:"can_mark_now"`
	SupportedBy *Person `json:"support_teacher,omitempty"`
	// Teachers are the lesson's; Room is where the schedule has it ("": not
	// said).
	Teachers []Person `json:"teachers"`
	Room     string   `json:"room"`
}

// addPlaces fills in the checks' teachers and rooms.
func (s *Service) addPlaces(ctx context.Context, q *homeworkdb.Queries, checks ...*CheckSummary) error {
	ids := make([]pgtype.UUID, len(checks))
	for i, c := range checks {
		ids[i], _ = parseUUID(c.ID)
	}
	rows, err := q.CheckPlaces(ctx, ids)
	if err != nil {
		return err
	}
	teachers := []int32{}
	byID := map[string]homeworkdb.CheckPlacesRow{}
	for _, r := range rows {
		teachers = append(teachers, r.TeacherIds...)
		byID[uuidString(r.ID)] = r
	}
	names, err := s.names(ctx, q, teachers)
	if err != nil {
		return err
	}
	for _, c := range checks {
		c.Teachers, c.Room = []Person{}, byID[c.ID].Room
		for _, t := range byID[c.ID].TeacherIds {
			c.Teachers = append(c.Teachers, Person{t, names[t]})
		}
	}
	return nil
}

func (s *Service) canMark(status string, day, starts time.Time) bool {
	return status == StatusOpen && day.Equal(s.today()) && !s.now().Before(starts.Add(-OpensBefore))
}

// SupportDay is a support teacher's checks of a day.
type SupportDay struct {
	Day    string         `json:"day"`
	Checks []CheckSummary `json:"checks"`
}

// tally counts the marks of the students on the list now; last is the
// student of the last of them. A student who left the group since has no
// part in the check: not counted, not told about, not "last".
func tally(roster []homeworkdb.RosterOnRow, marks []homeworkdb.CheckMarksRow) (marked, notDone int, last *int32) {
	on := map[int32]bool{}
	for _, r := range roster {
		on[r.ClientID] = true
	}
	for _, m := range marks { // in order: the last wins
		if !on[m.StudentClientID] {
			continue
		}
		marked++
		if !m.Done {
			notDone++
		}
		id := m.StudentClientID
		last = &id
	}
	return marked, notDone, last
}

// unmarked counts the students on the list with no mark who aren't absent.
func unmarked(roster []homeworkdb.RosterOnRow, marks []homeworkdb.CheckMarksRow, attendance map[int32]string) int {
	marked := map[int32]bool{}
	for _, m := range marks {
		marked[m.StudentClientID] = true
	}
	n := 0
	for _, r := range roster {
		if !marked[r.ClientID] && attendance[r.ClientID] != StateAbsent {
			n++
		}
	}
	return n
}

// attendanceOf is what the attendance of a group's lesson says so far, by
// student: present, late or absent.
func attendanceOf(ctx context.Context, q *homeworkdb.Queries, group int32, day pgtype.Date) (map[int32]string, error) {
	rows, err := q.AttendanceOf(ctx, homeworkdb.AttendanceOfParams{GroupID: group, Day: day})
	if err != nil {
		return nil, err
	}
	out := make(map[int32]string, len(rows))
	for _, r := range rows {
		out[r.StudentClientID] = r.State
	}
	return out, nil
}

// Today lists a support teacher's checks of a day (today by default) for the
// teachers they serve now, by time.
func (s *Service) Today(ctx context.Context, support int32, day time.Time) (*SupportDay, error) {
	if day.IsZero() {
		day = s.today()
	}
	q := homeworkdb.New(s.pool)
	rows, err := q.SupportChecks(ctx, homeworkdb.SupportChecksParams{SupportTeacherID: support, Day: date(day)})
	if err != nil {
		return nil, err
	}
	out := &SupportDay{Day: day.Format(time.DateOnly), Checks: []CheckSummary{}}
	for _, r := range rows {
		roster, err := q.RosterOn(ctx, homeworkdb.RosterOnParams{GroupID: r.GroupID, Day: r.Day})
		if err != nil {
			return nil, err
		}
		marks, err := q.CheckMarks(ctx, []pgtype.UUID{r.ID})
		if err != nil {
			return nil, err
		}
		marked, notDone, _ := tally(roster, marks)
		out.Checks = append(out.Checks, CheckSummary{ID: uuidString(r.ID), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Day: dayString(r.Day), StartsAt: r.StartsAt.Time, EndsAt: r.EndsAt.Time, OpensAt: r.StartsAt.Time.Add(-OpensBefore),
			Status: r.Status, CoversFrom: dayStringp(r.CoversFrom), FinishedAt: timep(r.FinishedAt), Students: len(roster),
			Marked: marked, NotDone: notDone, CanMarkNow: s.canMark(r.Status, r.Day.Time, r.StartsAt.Time)})
	}
	if err := s.addPlaces(ctx, q, pointers(out.Checks)...); err != nil {
		return nil, err
	}
	return out, nil
}

// pointers are a list's elements, to change them in place.
func pointers[T any](list []T) []*T {
	out := make([]*T, len(list))
	for i := range list {
		out[i] = &list[i]
	}
	return out
}

// MarkView is a student's mark in a check.
type MarkView struct {
	Done     bool      `json:"done"`
	By       Person    `json:"by"`
	MarkedAt time.Time `json:"marked_at"`
}

// LessonHomework is a student's app homework of a lesson the check covers.
type LessonHomework struct {
	Lesson        foundation.CheckLesson      `json:"lesson"`
	TaughtOutside bool                        `json:"taught_outside"`
	Homework      foundation.HomeworkProgress `json:"homework"`
}

// AppState is a student's app homework since the group's previous check.
type AppState struct {
	Lessons []LessonHomework `json:"lessons"`
	// DoneInApp: every lesson's (those taught outside the app aside) is done
	// in the app; null when there is no app homework to do.
	DoneInApp *bool `json:"done_in_app"`
}

// Card is a student as the support teacher's card shows them.
type Card struct {
	ClientID  int32     `json:"client_id"`
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	PhotoURL  *string   `json:"photo_url"`
	App       *AppState `json:"app"` // null: the group's course isn't in the app
	Mark      *MarkView `json:"mark"`
	// Attendance: what the lesson's attendance says so far (present, late,
	// absent; null: nothing yet). An absent student needs no mark, and their
	// parents are told of the absence instead.
	Attendance *string `json:"attendance"`
}

// CheckView is a check with its students' cards.
type CheckView struct {
	CheckSummary
	// Course is the group's course in the app (null: none), and Lessons the
	// lessons whose app homework the check covers.
	Course  *string                  `json:"course"`
	Lessons []foundation.CheckLesson `json:"lessons"`
	Cards   []Card                   `json:"cards"`
	// Last is the student of the last mark: what take back takes back.
	Last *int32 `json:"last"`
	// Alerts: a finished check's alerts by channel and status.
	Alerts []AlertCount `json:"alerts"`
}

// AlertCount is how many of a check's alerts of a channel are in a status.
type AlertCount struct {
	Channel string `json:"channel"`
	Status  string `json:"status"`
	Count   int    `json:"count"`
}

// view lays out a check with its cards; app says whether to read the app's
// homework (the support teacher's view and the panel's; not for a mark's
// answer).
func (s *Service) view(ctx context.Context, q *homeworkdb.Queries, c homeworkdb.GetCheckRow, app bool) (*CheckView, error) {
	roster, err := q.RosterOn(ctx, homeworkdb.RosterOnParams{GroupID: c.GroupID, Day: c.Day})
	if err != nil {
		return nil, err
	}
	marks, err := q.CheckMarks(ctx, []pgtype.UUID{c.ID})
	if err != nil {
		return nil, err
	}
	names, err := s.names(ctx, q, []int32{c.SupportTeacherID})
	if err != nil {
		return nil, err
	}
	sp := Person{c.SupportTeacherID, names[c.SupportTeacherID]}
	v := &CheckView{CheckSummary: CheckSummary{ID: uuidString(c.ID), Group: Group{ID: c.GroupID, Name: c.GroupName, Office: c.OfficeName},
		Day: dayString(c.Day), StartsAt: c.StartsAt.Time, EndsAt: c.EndsAt.Time, OpensAt: c.StartsAt.Time.Add(-OpensBefore), Status: c.Status,
		CoversFrom: dayStringp(c.CoversFrom), FinishedAt: timep(c.FinishedAt), Students: len(roster), CanMarkNow: s.canMark(c.Status, c.Day.Time, c.StartsAt.Time),
		SupportedBy: &sp}, Lessons: []foundation.CheckLesson{}, Cards: []Card{}, Alerts: []AlertCount{}}
	if err := s.addPlaces(ctx, q, &v.CheckSummary); err != nil {
		return nil, err
	}
	byStudent := map[int32]MarkView{}
	for _, m := range marks {
		byStudent[m.StudentClientID] = MarkView{Done: m.Done, By: Person{m.MarkedBy, name(m.ByFirstName, m.ByLastName)}, MarkedAt: m.MarkedAt.Time}
	}
	v.Marked, v.NotDone, v.Last = tally(roster, marks)
	attendance, err := attendanceOf(ctx, q, c.GroupID, c.Day)
	if err != nil {
		return nil, err
	}
	var hw *foundation.CheckHomework
	if app && s.app != nil {
		students := make([]foundation.CheckStudent, len(roster))
		for i, r := range roster {
			students[i] = foundation.CheckStudent{ID: r.ClientID, Joined: dayp(r.Joined)}
		}
		if hw, err = s.app.GroupHomework(ctx, c.GroupID, dayp(c.CoversFrom), c.Day.Time, students); err != nil {
			return nil, err
		}
	}
	if hw != nil {
		course := hw.Course
		v.Course, v.Lessons = &course, hw.Lessons
	}
	lessonOf := map[string]foundation.CheckLesson{}
	for _, l := range v.Lessons {
		lessonOf[l.ID] = l
	}
	for _, r := range roster {
		card := Card{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName, PhotoURL: photoURL(r.PhotoID)}
		if m, ok := byStudent[r.ClientID]; ok {
			card.Mark = &m
		}
		if state, ok := attendance[r.ClientID]; ok {
			card.Attendance = &state
		}
		if hw != nil {
			st := &AppState{Lessons: []LessonHomework{}}
			owed, done := 0, true
			for _, h := range hw.Students[r.ClientID] {
				st.Lessons = append(st.Lessons, LessonHomework{Lesson: lessonOf[h.Lesson], TaughtOutside: h.TaughtOutside, Homework: h.Homework})
				if h.TaughtOutside || h.Homework.Total == 0 {
					continue
				}
				owed++
				done = done && h.Homework.DoneInApp
			}
			if owed > 0 {
				st.DoneInApp = &done
			}
			card.App = st
		}
		v.Cards = append(v.Cards, card)
	}
	if c.Status == StatusFinished {
		counts, err := q.CheckAlertCounts(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range counts {
			v.Alerts = append(v.Alerts, AlertCount{Channel: a.Channel, Status: a.Status, Count: int(a.N)})
		}
	}
	return v, nil
}

func (s *Service) check(ctx context.Context, q *homeworkdb.Queries, id string) (homeworkdb.GetCheckRow, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return homeworkdb.GetCheckRow{}, ErrNotFound
	}
	c, err := q.GetCheck(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// serves: the check is this support teacher's, and they still work, are on
// and are attached to one of its teachers (ErrNotFound otherwise).
func serves(ctx context.Context, q *homeworkdb.Queries, owner, support int32, teachers []int32) error {
	if owner != support {
		return ErrNotFound
	}
	ok, err := q.Serves(ctx, homeworkdb.ServesParams{SupportTeacherID: support, TeacherIds: teachers})
	if err == nil && !ok {
		err = ErrNotFound
	}
	return err
}

// Check is one of the support teacher's checks, with its cards.
func (s *Service) Check(ctx context.Context, support int32, id string) (*CheckView, error) {
	q := homeworkdb.New(s.pool)
	c, err := s.check(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if err := serves(ctx, q, c.SupportTeacherID, support, c.TeacherIds); err != nil {
		return nil, err
	}
	return s.view(ctx, q, c, true)
}

// MarkResult is a check's marks after a mark or a take back.
type MarkResult struct {
	ClientID int32     `json:"client_id"`
	Mark     *MarkView `json:"mark"` // null: taken back
	Students int       `json:"students"`
	Marked   int       `json:"marked"`
	NotDone  int       `json:"not_done"`
	Last     *int32    `json:"last"`
}

// hold keeps a support teacher's account from being joined to their HolliHop
// card while something is marked (people.HoldTeacher), before the check is
// locked: the join takes the two in the same order.
func hold(ctx context.Context, tx pgx.Tx, support int32) (int32, error) {
	id, err := people.HoldTeacher(ctx, tx, support)
	if errors.Is(err, people.ErrNotFound) {
		return 0, ErrNotFound
	}
	return id, err
}

// lockOpen locks a check to change it and gives its students now: it is the
// support teacher's (serves), open, of today, and has opened.
func (s *Service) lockOpen(ctx context.Context, q *homeworkdb.Queries, support int32, id pgtype.UUID) (homeworkdb.HomeworkCheck, []homeworkdb.RosterOnRow, error) {
	c, err := q.LockCheck(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil, ErrNotFound
	}
	if err != nil {
		return c, nil, err
	}
	if err := serves(ctx, q, c.SupportTeacherID, support, c.TeacherIds); err != nil {
		return c, nil, err
	}
	switch {
	case c.Status != StatusOpen || !c.Day.Time.Equal(s.today()):
		return c, nil, &StateError{CodeClosed, "this check is over: it was finished, or its day has passed"}
	case s.now().Before(c.StartsAt.Time.Add(-OpensBefore)):
		return c, nil, &StateError{CodeNotOpen, "this check opens at the lesson's start"}
	}
	roster, err := q.RosterOn(ctx, homeworkdb.RosterOnParams{GroupID: c.GroupID, Day: c.Day})
	return c, roster, err
}

// changeMarks runs a change of a check's marks by its support teacher, for a
// student on the group's list.
func (s *Service) changeMarks(ctx context.Context, support int32, id string, student int32,
	fn func(q *homeworkdb.Queries, c homeworkdb.HomeworkCheck, students []int32) error) (*MarkResult, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return nil, ErrNotFound
	}
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		support, err := hold(ctx, tx, support)
		if err != nil {
			return err
		}
		c, roster, err := s.lockOpen(ctx, q, support, uid)
		if err != nil {
			return err
		}
		students := make([]int32, len(roster))
		for i, r := range roster {
			students[i] = r.ClientID
		}
		if !slices.Contains(students, student) {
			return ErrNotFound
		}
		return fn(q, c, students)
	})
	if err != nil {
		return nil, err
	}
	q := homeworkdb.New(s.pool)
	c, err := q.GetCheck(ctx, uid)
	if err != nil {
		return nil, err
	}
	v, err := s.view(ctx, q, c, false)
	if err != nil {
		return nil, err
	}
	out := &MarkResult{ClientID: student, Students: v.Students, Marked: v.Marked, NotDone: v.NotDone, Last: v.Last}
	for _, card := range v.Cards {
		if card.ClientID == student {
			out.Mark = card.Mark
		}
	}
	return out, nil
}

// Mark marks a student of the check done or not done (again: the new mark
// wins, and it is the last).
func (s *Service) Mark(ctx context.Context, support int32, id string, student int32, done bool) (*MarkResult, error) {
	return s.changeMarks(ctx, support, id, student, func(q *homeworkdb.Queries, c homeworkdb.HomeworkCheck, _ []int32) error {
		return q.SetMark(ctx, homeworkdb.SetMarkParams{CheckID: c.ID, StudentClientID: student, Done: done, MarkedBy: c.SupportTeacherID})
	})
}

// TakeBack takes back the check's last mark (the return button). The
// request names that mark's student, so a second tap never takes back a
// second mark (409 mark_changed; 409 nothing_to_take_back with none).
func (s *Service) TakeBack(ctx context.Context, support int32, id string, student int32) (*MarkResult, error) {
	return s.changeMarks(ctx, support, id, student, func(q *homeworkdb.Queries, c homeworkdb.HomeworkCheck, students []int32) error {
		last, err := q.LastMark(ctx, homeworkdb.LastMarkParams{CheckID: c.ID, Students: students})
		if errors.Is(err, pgx.ErrNoRows) {
			return &StateError{CodeNothingToTake, "nothing is marked in this check"}
		}
		if err != nil {
			return err
		}
		if last.StudentClientID != student {
			return &StateError{CodeMarkChanged, "the last mark is another student's"}
		}
		_, err = q.DeleteMark(ctx, homeworkdb.DeleteMarkParams{CheckID: c.ID, StudentClientID: student})
		return err
	})
}

// Finish finishes a check and tells the parents of each student marked not
// done (spec 43.4), once the attendance says they are there (tellWaiting). With
// students left unmarked it wants confirm (UnmarkedError otherwise; an absent
// student needs no mark): they stay unmarked, nobody is told about them,
// and the check can't be opened again.
func (s *Service) Finish(ctx context.Context, support int32, id string, confirm bool) (*CheckView, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return nil, ErrNotFound
	}
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		var err error
		if support, err = hold(ctx, tx, support); err != nil {
			return err
		}
		c, roster, err := s.lockOpen(ctx, q, support, uid)
		if err != nil {
			return err
		}
		marks, err := q.CheckMarks(ctx, []pgtype.UUID{c.ID})
		if err != nil {
			return err
		}
		attendance, err := attendanceOf(ctx, q, c.GroupID, c.Day)
		if err != nil {
			return err
		}
		if n := unmarked(roster, marks, attendance); n > 0 && !confirm {
			return &UnmarkedError{Unmarked: n}
		}
		if err := q.FinishCheck(ctx, homeworkdb.FinishCheckParams{ID: c.ID, Now: ts(s.now())}); err != nil {
			return err
		}
		return s.alertParents(ctx, tx, c, roster, marks)
	})
	if err != nil {
		return nil, err
	}
	return s.Check(ctx, support, id)
}

// Teachers and students ---------------------------------------------------------

// StudentMark is a student's mark in a group's check, for its teachers.
type StudentMark struct {
	ClientID  int32     `json:"client_id"`
	FirstName string    `json:"first_name"`
	LastName  string    `json:"last_name"`
	Mark      *MarkView `json:"mark"` // null: not marked
	// Attendance: as on the support teacher's card.
	Attendance *string `json:"attendance"`
}

// GroupCheck is a check of a group as its teachers see it.
type GroupCheck struct {
	CheckSummary
	Students []StudentMark `json:"students"`
}

// GroupChecks lists a group's checks of the last 60 days for a teacher of the
// group (ErrForbidden for anyone else), newest first.
func (s *Service) GroupChecks(ctx context.Context, teacher, groupID int32) ([]GroupCheck, error) {
	q := homeworkdb.New(s.pool)
	today := s.today()
	ok, err := q.TeachesGroup(ctx, homeworkdb.TeachesGroupParams{GroupID: groupID, TeacherID: teacher, Today: date(today)})
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrForbidden
	}
	rows, err := q.GroupChecks(ctx, homeworkdb.GroupChecksParams{GroupID: groupID, FromDay: date(today.AddDate(0, 0, -historyDays)), ToDay: date(today)})
	if err != nil {
		return nil, err
	}
	ids := make([]pgtype.UUID, len(rows))
	sps := []int32{}
	for i, r := range rows {
		ids[i] = r.ID
		sps = append(sps, r.SupportTeacherID)
	}
	marks, err := q.CheckMarks(ctx, ids)
	if err != nil {
		return nil, err
	}
	names, err := s.names(ctx, q, sps)
	if err != nil {
		return nil, err
	}
	byCheck := map[[16]byte]map[int32]MarkView{}
	marksOf := map[[16]byte][]homeworkdb.CheckMarksRow{}
	for _, m := range marks {
		marksOf[m.CheckID.Bytes] = append(marksOf[m.CheckID.Bytes], m)
		if byCheck[m.CheckID.Bytes] == nil {
			byCheck[m.CheckID.Bytes] = map[int32]MarkView{}
		}
		byCheck[m.CheckID.Bytes][m.StudentClientID] = MarkView{Done: m.Done, By: Person{m.MarkedBy, name(m.ByFirstName, m.ByLastName)}, MarkedAt: m.MarkedAt.Time}
	}
	out := make([]GroupCheck, 0, len(rows))
	for _, r := range rows {
		roster, err := q.RosterOn(ctx, homeworkdb.RosterOnParams{GroupID: r.GroupID, Day: r.Day})
		if err != nil {
			return nil, err
		}
		sp := Person{r.SupportTeacherID, names[r.SupportTeacherID]}
		gc := GroupCheck{CheckSummary: CheckSummary{ID: uuidString(r.ID), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Day: dayString(r.Day), StartsAt: r.StartsAt.Time, EndsAt: r.EndsAt.Time, OpensAt: r.StartsAt.Time.Add(-OpensBefore), Status: r.Status,
			CoversFrom: dayStringp(r.CoversFrom), FinishedAt: timep(r.FinishedAt), Students: len(roster), SupportedBy: &sp}, Students: []StudentMark{}}
		attendance, err := attendanceOf(ctx, q, r.GroupID, r.Day)
		if err != nil {
			return nil, err
		}
		seen := map[int32]bool{}
		for _, st := range roster {
			sm := StudentMark{ClientID: st.ClientID, FirstName: st.FirstName, LastName: st.LastName}
			if m, ok := byCheck[r.ID.Bytes][st.ClientID]; ok {
				sm.Mark = &m
			}
			seen[st.ClientID] = true
			gc.Students = append(gc.Students, sm)
		}
		for _, m := range marksOf[r.ID.Bytes] { // marked, but no longer on the list: shown, not counted
			if !seen[m.StudentClientID] {
				mv := byCheck[r.ID.Bytes][m.StudentClientID]
				gc.Students = append(gc.Students, StudentMark{ClientID: m.StudentClientID, FirstName: m.FirstName, LastName: m.LastName, Mark: &mv})
			}
		}
		for i := range gc.Students {
			if state, ok := attendance[gc.Students[i].ClientID]; ok {
				gc.Students[i].Attendance = &state
			}
		}
		gc.Marked, gc.NotDone, _ = tally(roster, marksOf[r.ID.Bytes])
		out = append(out, gc)
	}
	sums := make([]*CheckSummary, len(out))
	for i := range out {
		sums[i] = &out[i].CheckSummary
	}
	if err := s.addPlaces(ctx, q, sums...); err != nil {
		return nil, err
	}
	return out, nil
}

// MyMark is a student's homework mark of a lesson day.
type MyMark struct {
	CheckID string    `json:"check_id"`
	Day     string    `json:"day"`
	Group   Group     `json:"group"`
	Done    bool      `json:"done"`
	By      string    `json:"by"`
	At      time.Time `json:"marked_at"`
}

// StudentMarks are a student's marks of the last 60 days (finished or closed
// checks), newest first.
func (s *Service) StudentMarks(ctx context.Context, student int32) ([]MyMark, error) {
	rows, err := homeworkdb.New(s.pool).StudentMarks(ctx, homeworkdb.StudentMarksParams{StudentClientID: student,
		Since: date(s.today().AddDate(0, 0, -historyDays))})
	if err != nil {
		return nil, err
	}
	out := make([]MyMark, 0, len(rows))
	for _, r := range rows {
		out = append(out, MyMark{CheckID: uuidString(r.CheckID), Day: dayString(r.Day), Group: Group{ID: r.GroupID, Name: r.GroupName},
			Done: r.Done, By: name(r.ByFirstName, r.ByLastName), At: r.MarkedAt.Time})
	}
	return out, nil
}

// ParentCheck is a finished check of a child's homework as their parents see
// it: nothing of who marked it, nor of anyone else.
type ParentCheck struct {
	ID    string `json:"id"`
	Day   string `json:"day"`
	Group Group  `json:"group"`
	// Subject is math or english, as the alerts name it; null when the group
	// says neither.
	Subject *satresults.Subject `json:"subject"`
	Done    bool                `json:"done"`
	// Lessons are the course's lessons whose homework the check covered,
	// those taught before the child joined left out; empty when the group's
	// course isn't in the app.
	Lessons []foundation.CheckLesson `json:"lessons"`
}

// ParentChecks are a child's marks in the finished checks of the last 60 days,
// newest first: as the alerts (presence), not those of a lesson the child was
// absent from, nor before it is decided whether they were.
func (s *Service) ParentChecks(ctx context.Context, student int32) ([]ParentCheck, error) {
	q := homeworkdb.New(s.pool)
	rows, err := q.ParentChecks(ctx, homeworkdb.ParentChecksParams{StudentClientID: student,
		Since: date(s.today().AddDate(0, 0, -historyDays))})
	if err != nil {
		return nil, err
	}
	out := make([]ParentCheck, 0, len(rows))
	for _, r := range rows {
		at, err := s.presence(ctx, q, r.GroupID, r.Day, r.EndsAt.Time, student)
		if err != nil {
			return nil, err
		}
		if at == notKnown || at == wasAbsent {
			continue
		}
		c := ParentCheck{ID: uuidString(r.ID), Day: dayString(r.Day), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Done: r.Done, Lessons: []foundation.CheckLesson{}}
		subject, err := s.subject(ctx, q, r.GroupID, r.GroupName)
		if err != nil {
			return nil, err
		}
		if subject != "" {
			c.Subject = &subject
		}
		if s.app != nil {
			hw, err := s.app.GroupHomework(ctx, r.GroupID, dayp(r.CoversFrom), r.Day.Time, nil)
			if err != nil {
				return nil, err
			}
			if hw != nil {
				joined := dayp(r.Joined)
				for _, l := range hw.Lessons {
					if joined == nil || !l.Taught.Before(*joined) {
						c.Lessons = append(c.Lessons, l)
					}
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// The admin panel (read only) ---------------------------------------------------

// AdminChecks lists a day's checks of the admin's branches (an office's
// alone with office).
func (s *Service) AdminChecks(ctx context.Context, sc scope.Offices, day time.Time, office *int32) ([]CheckSummary, error) {
	if day.IsZero() {
		day = s.today()
	}
	q := homeworkdb.New(s.pool)
	p := homeworkdb.AdminChecksParams{Day: date(day), AllOffices: sc.All, OfficeIds: sc.List()}
	if office != nil {
		p.OfficeID = pgtype.Int4{Int32: *office, Valid: true}
	}
	rows, err := q.AdminChecks(ctx, p)
	if err != nil {
		return nil, err
	}
	out := make([]CheckSummary, 0, len(rows))
	for _, r := range rows {
		roster, err := q.RosterOn(ctx, homeworkdb.RosterOnParams{GroupID: r.GroupID, Day: r.Day})
		if err != nil {
			return nil, err
		}
		marks, err := q.CheckMarks(ctx, []pgtype.UUID{r.ID})
		if err != nil {
			return nil, err
		}
		marked, notDone, _ := tally(roster, marks)
		sp := Person{r.SupportTeacherID, name(r.SupportFirstName, r.SupportLastName)}
		out = append(out, CheckSummary{ID: uuidString(r.ID), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Day: dayString(r.Day), StartsAt: r.StartsAt.Time, EndsAt: r.EndsAt.Time, OpensAt: r.StartsAt.Time.Add(-OpensBefore), Status: r.Status,
			CoversFrom: dayStringp(r.CoversFrom), FinishedAt: timep(r.FinishedAt), Students: len(roster), Marked: marked,
			NotDone: notDone, SupportedBy: &sp})
	}
	if err := s.addPlaces(ctx, q, pointers(out)...); err != nil {
		return nil, err
	}
	return out, nil
}

// AdminCheck is a check with its cards for the panel (read only), in the
// admin's branches.
func (s *Service) AdminCheck(ctx context.Context, sc scope.Offices, id string) (*CheckView, error) {
	q := homeworkdb.New(s.pool)
	c, err := s.check(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if !sc.Has(c.OfficeID) {
		return nil, ErrNotFound
	}
	v, err := s.view(ctx, q, c, true)
	if err != nil {
		return nil, err
	}
	v.CanMarkNow = false
	return v, nil
}
