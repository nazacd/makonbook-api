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
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// The check (spec 43.3). Each lesson day of a group whose teacher (on that
// day's schedule) has a support teacher has one check for that support
// teacher, from OpensBefore its lesson's start to the end of the day: they
// mark each student enrolled done or not done, can take the last mark back,
// and finish it (the parents of the students not done are told). Left
// unfinished, it is closed after its day without alerts. Online lessons have
// none (no classroom). A check covers the homework given since the group's
// previous finished check: the app's homework of the lessons the group's
// flow started (or set) since then, and paper or PDF homework, which the
// support teacher checks by hand.

// Statuses of a check.
const (
	StatusOpen     = "open"
	StatusFinished = "finished"
	StatusClosed   = "closed"
)

// Plan lays out today's checks: one for each lesson day today (not online)
// of a group whose teacher has a support teacher who works and is on. A
// check nothing was marked in follows the schedule and the attachments; one
// for a group that no longer has one goes. Checks of past days left open are
// closed first.
func (s *Service) Plan(ctx context.Context) error {
	q := homeworkdb.New(s.pool)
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
		if lessons.Online(d.LearningType, d.Office) {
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
	ID          string     `json:"id"`
	Group       Group      `json:"group"`
	Day         string     `json:"day"`
	StartsAt    time.Time  `json:"starts_at"`
	EndsAt      time.Time  `json:"ends_at"`
	OpensAt     time.Time  `json:"opens_at"`
	Status      string     `json:"status"` // open, finished, closed
	CoversFrom  *time.Time `json:"covers_from"`
	FinishedAt  *time.Time `json:"finished_at"`
	Students    int        `json:"students"`
	Marked      int        `json:"marked"`
	NotDone     int        `json:"not_done"`
	CanMarkNow  bool       `json:"can_mark_now"`
	SupportedBy *Person    `json:"support_teacher,omitempty"`
}

func (s *Service) canMark(status string, day, starts time.Time) bool {
	return status == StatusOpen && day.Equal(s.today()) && !s.now().Before(starts.Add(-OpensBefore))
}

// SupportDay is a support teacher's checks of a day.
type SupportDay struct {
	Day    string         `json:"day"`
	Checks []CheckSummary `json:"checks"`
}

// Today lists a support teacher's checks of a day (today by default), by
// time.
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
		out.Checks = append(out.Checks, CheckSummary{ID: uuidString(r.ID), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Day: dayString(r.Day), StartsAt: r.StartsAt.Time, EndsAt: r.EndsAt.Time, OpensAt: r.StartsAt.Time.Add(-OpensBefore),
			Status: r.Status, CoversFrom: timep(r.CoversFrom), FinishedAt: timep(r.FinishedAt), Students: len(roster),
			Marked: int(r.Marked), NotDone: int(r.NotDone), CanMarkNow: s.canMark(r.Status, r.Day.Time, r.StartsAt.Time)})
	}
	return out, nil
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
}

// CheckView is a check with its students' cards.
type CheckView struct {
	CheckSummary
	Teachers []Person `json:"teachers"`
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
	names, err := s.names(ctx, q, append(slices.Clone(c.TeacherIds), c.SupportTeacherID))
	if err != nil {
		return nil, err
	}
	sp := Person{c.SupportTeacherID, names[c.SupportTeacherID]}
	v := &CheckView{CheckSummary: CheckSummary{ID: uuidString(c.ID), Group: Group{ID: c.GroupID, Name: c.GroupName, Office: c.OfficeName},
		Day: dayString(c.Day), StartsAt: c.StartsAt.Time, EndsAt: c.EndsAt.Time, OpensAt: c.StartsAt.Time.Add(-OpensBefore), Status: c.Status,
		CoversFrom: timep(c.CoversFrom), FinishedAt: timep(c.FinishedAt), Students: len(roster), CanMarkNow: s.canMark(c.Status, c.Day.Time, c.StartsAt.Time),
		SupportedBy: &sp}, Teachers: []Person{}, Lessons: []foundation.CheckLesson{}, Cards: []Card{}, Alerts: []AlertCount{}}
	for _, t := range c.TeacherIds {
		v.Teachers = append(v.Teachers, Person{t, names[t]})
	}
	byStudent := map[int32]MarkView{}
	for _, m := range marks {
		byStudent[m.StudentClientID] = MarkView{Done: m.Done, By: Person{m.MarkedBy, name(m.ByFirstName, m.ByLastName)}, MarkedAt: m.MarkedAt.Time}
		v.Marked++
		if !m.Done {
			v.NotDone++
		}
		id := m.StudentClientID
		v.Last = &id // marks come in order: the last wins
	}
	var hw *foundation.CheckHomework
	if app && s.app != nil {
		ids := make([]int32, len(roster))
		for i, r := range roster {
			ids[i] = r.ClientID
		}
		if hw, err = s.app.GroupHomework(ctx, c.GroupID, timep(c.CoversFrom), c.StartsAt.Time, ids); err != nil {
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

// Check is one of the support teacher's checks, with its cards.
func (s *Service) Check(ctx context.Context, support int32, id string) (*CheckView, error) {
	q := homeworkdb.New(s.pool)
	c, err := s.check(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if c.SupportTeacherID != support {
		return nil, ErrNotFound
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

// changeMarks runs a change of a check's marks by its support teacher: the
// check locked, open, today, opened.
func (s *Service) changeMarks(ctx context.Context, support int32, id string, student int32,
	fn func(q *homeworkdb.Queries, c homeworkdb.HomeworkCheck) error) (*MarkResult, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return nil, ErrNotFound
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		c, err := q.LockCheck(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if c.SupportTeacherID != support {
			return ErrNotFound
		}
		switch {
		case c.Status != StatusOpen || !c.Day.Time.Equal(s.today()):
			return &StateError{CodeClosed, "this check is over: it was finished, or its day has passed"}
		case s.now().Before(c.StartsAt.Time.Add(-OpensBefore)):
			return &StateError{CodeNotOpen, "this check opens at the lesson's start"}
		}
		roster, err := q.RosterOn(ctx, homeworkdb.RosterOnParams{GroupID: c.GroupID, Day: c.Day})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(roster, func(r homeworkdb.RosterOnRow) bool { return r.ClientID == student }) {
			return ErrNotFound
		}
		return fn(q, c)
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
	return s.changeMarks(ctx, support, id, student, func(q *homeworkdb.Queries, c homeworkdb.HomeworkCheck) error {
		return q.SetMark(ctx, homeworkdb.SetMarkParams{CheckID: c.ID, StudentClientID: student, Done: done, MarkedBy: support})
	})
}

// TakeBack takes back the check's last mark (the return button). The
// request names that mark's student, so a second tap never takes back a
// second mark (409 mark_changed; 409 nothing_to_take_back with none).
func (s *Service) TakeBack(ctx context.Context, support int32, id string, student int32) (*MarkResult, error) {
	return s.changeMarks(ctx, support, id, student, func(q *homeworkdb.Queries, c homeworkdb.HomeworkCheck) error {
		last, err := q.LastMark(ctx, c.ID)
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

// Finish finishes a check (students left unmarked stay unmarked: nobody is
// told about them) and tells the parents of each student marked not done
// (spec 43.4).
func (s *Service) Finish(ctx context.Context, support int32, id string) (*CheckView, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return nil, ErrNotFound
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := homeworkdb.New(tx)
		c, err := q.LockCheck(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if c.SupportTeacherID != support {
			return ErrNotFound
		}
		switch {
		case c.Status != StatusOpen || !c.Day.Time.Equal(s.today()):
			return &StateError{CodeClosed, "this check is over: it was finished, or its day has passed"}
		case s.now().Before(c.StartsAt.Time.Add(-OpensBefore)):
			return &StateError{CodeNotOpen, "this check opens at the lesson's start"}
		}
		if err := q.FinishCheck(ctx, c.ID); err != nil {
			return err
		}
		return s.alertParents(ctx, tx, c)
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
	for _, m := range marks {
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
			CoversFrom: timep(r.CoversFrom), FinishedAt: timep(r.FinishedAt), Students: len(roster), SupportedBy: &sp}, Students: []StudentMark{}}
		seen := map[int32]bool{}
		for _, st := range roster {
			sm := StudentMark{ClientID: st.ClientID, FirstName: st.FirstName, LastName: st.LastName}
			if m, ok := byCheck[r.ID.Bytes][st.ClientID]; ok {
				sm.Mark = &m
				gc.Marked++
				if !m.Done {
					gc.NotDone++
				}
			}
			seen[st.ClientID] = true
			gc.Students = append(gc.Students, sm)
		}
		for id, m := range byCheck[r.ID.Bytes] { // marked, but no longer on the list
			if !seen[id] {
				gc.Students = append(gc.Students, StudentMark{ClientID: id, Mark: &m})
				gc.Marked++
				if !m.Done {
					gc.NotDone++
				}
			}
		}
		out = append(out, gc)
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
		sp := Person{r.SupportTeacherID, name(r.SupportFirstName, r.SupportLastName)}
		out = append(out, CheckSummary{ID: uuidString(r.ID), Group: Group{ID: r.GroupID, Name: r.GroupName, Office: r.OfficeName},
			Day: dayString(r.Day), StartsAt: r.StartsAt.Time, EndsAt: r.EndsAt.Time, OpensAt: r.StartsAt.Time.Add(-OpensBefore), Status: r.Status,
			CoversFrom: timep(r.CoversFrom), FinishedAt: timep(r.FinishedAt), Students: len(roster), Marked: int(r.Marked),
			NotDone: int(r.NotDone), SupportedBy: &sp})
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
