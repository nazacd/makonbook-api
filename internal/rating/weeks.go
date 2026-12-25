package rating

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// Weekly ratings (spec 29.12): from the Monday the office sets a teacher
// rates each student of a group once a week, 0 to 5 for each of the five
// things, from the week's first lesson until Sunday's midnight. What a week
// is, who is in it and who is due is decided in one place, loadWeek, for the
// teachers' pages, the worker that writes what is due and fines what is
// missed, and the office.

const (
	// LateArrivals is how long after a week closed a rating made before that
	// is still taken (a phone that had no connection). The week is settled
	// after it, so nobody is fined for a rating on its way.
	LateArrivals = 12 * time.Hour
	// WeekBatch is the most students saved in one request.
	WeekBatch = 100
	// pointHalves: a point of 0 to 5 is this many halves of 0 to 10.
	pointHalves = 4
)

// A week's, and a group's week's, state.
const (
	WeekOpen      = "open"
	WeekNotOpen   = "not_open"
	WeekClosed    = "closed"
	WeekNoLessons = "no_lessons"
)

// Why a rating isn't due.
const (
	NotDueNotRequired = "not_required" // the office hasn't switched the group on (or only after its last lesson)
	NotDueNoLessons   = "no_lessons"   // no lesson of the group's, or of the student's days, this week
	NotDueJoinedLate  = "joined_late"  // came on the day of the last lesson, or later
	NotDueAbsent      = "absent"       // absent from every lesson of the week
)

// How a save went for one student.
const (
	SaveSaved   = "saved"
	SaveOlder   = "older"   // a newer rating is there, and stays
	SaveRefused = "refused" // see the code
)

// More reasons a rating is refused.
const (
	CodeNotOpen    = "not_open"
	CodeNoLessons  = "no_lessons"
	CodeNotInGroup = "not_in_group"
	CodeWeeklyOff  = "weekly_off"
)

// ErrWeeklyOff: the week is before weekly ratings begin.
var ErrWeeklyOff = errors.New("rating: weekly ratings aren't on for this week")

// weekOf is a week's Monday and Sunday as the API says them, or nulls.
func weekOf(week pgtype.Date) (monday, sunday *string) {
	if !week.Valid {
		return nil, nil
	}
	return dayp(week), dayp(date(week.Time.AddDate(0, 0, 6)))
}

// span is a week with its limits.
type span struct {
	week, until time.Time // Monday, Sunday (dates)
	closesOn    time.Time // the last day it can be rated on
	closesAt    time.Time // its midnight, school time
	acceptsTill time.Time // when a rating made before closesAt must have come; the week is settled then
}

func (s *Service) spanOf(week time.Time, cfg Settings) span {
	sp := span{week: week, until: week.AddDate(0, 0, 6)}
	sp.closesOn = sp.until.AddDate(0, 0, cfg.EditDays)
	n := sp.closesOn.AddDate(0, 0, 1)
	sp.closesAt = time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, s.loc)
	sp.acceptsTill = sp.closesAt.Add(LateArrivals)
	return sp
}

func (sp span) state(today, now time.Time) string {
	switch {
	case today.Before(sp.week):
		return WeekNotOpen
	case !now.Before(sp.closesAt):
		return WeekClosed
	}
	return WeekOpen
}

// today is the school's date at now, as midnight UTC.
func (s *Service) today(now time.Time) time.Time {
	y, m, d := now.In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// openWeeks are the weeks rated as a whole that can be rated now, newest first.
func (s *Service) openWeeks(cfg Settings, now time.Time) []span {
	var out []span
	for w := monday(s.today(now)); cfg.weekly(w); w = w.AddDate(0, 0, -7) {
		sp := s.spanOf(w, cfg)
		if !now.Before(sp.closesAt) {
			break
		}
		out = append(out, sp)
	}
	return out
}

// weekStudent is a student on a group's list in a week.
type weekStudent struct {
	id          int32
	first, last string
	photo       pgtype.Text
	joined      *time.Time           // nil: not known, taken as always
	days        []time.Time          // the lessons of the week they are in the group for
	marks       map[time.Time]string // of those: present, late, absent; missing: not known
	due         bool
	why         string // why not due
	rating      *ratingdb.WeekRatingsRow
	lessons     []ratingdb.WeekLessonRatingsRow
}

// rated: the week's rating is given, weekly or of any lesson.
func (st *weekStudent) rated() bool { return st.rating != nil || len(st.lessons) > 0 }

// grade is the week's grade, 0 to 5; null without a rating.
func (st *weekStudent) grade() *float64 {
	var v float64
	switch {
	case st.rating != nil:
		v = outOfFive(sum(st.rating.Homework, st.rating.Progress, st.rating.Activity, st.rating.Attendance, st.rating.Behavior) / 5)
	case len(st.lessons) > 0:
		var all float64
		for _, l := range st.lessons {
			all += sum(l.Homework, l.Progress, l.Activity, l.Attendance, l.Behavior) / 5
		}
		v = outOfFive(all / float64(len(st.lessons)))
	default:
		return nil
	}
	return &v
}

func sum(halves ...int16) float64 {
	var n float64
	for _, h := range halves {
		n += float64(h)
	}
	return n
}

// outOfFive turns halves of 0 to 10 into 0 to 5 with one decimal.
func outOfFive(halves float64) float64 { return math.Round(halves/pointHalves*10) / 10 }

// weekGroup is a group's week as it stands.
type weekGroup struct {
	ratingdb.WeekGroupsRow
	lessons  []time.Time        // the lessons of the week, in order
	added    map[time.Time]bool // those the admins added
	teachers []int32            // who a missed rating is shared by
	students []*weekStudent
}

func (g *weekGroup) last() time.Time { return g.lessons[len(g.lessons)-1] }

func (g *weekGroup) student(id int32) *weekStudent {
	for _, st := range g.students {
		if st.id == id {
			return st
		}
	}
	return nil
}

// state of the group's week: the week's, but nothing to rate before its
// first lesson, or without one; closed for good once it is settled.
func (g *weekGroup) state(sp span, today, now time.Time) string {
	st := sp.state(today, now)
	switch {
	case len(g.lessons) == 0:
		return WeekNoLessons
	case g.Settled:
		return WeekClosed
	case st == WeekOpen && today.Before(g.lessons[0]):
		return WeekNotOpen
	}
	return st
}

func (g *weekGroup) counts() (rated, due, missing int) {
	for _, st := range g.students {
		if st.rated() {
			rated++
		}
		if st.due {
			due++
			if !st.rated() {
				missing++
			}
		}
	}
	return rated, due, missing
}

// within: a date between two that may be open.
func within(d time.Time, from, to pgtype.Date) bool {
	return (!from.Valid || !from.Time.After(d)) && (!to.Valid || !to.Time.Before(d))
}

type groupDay struct {
	group int32
	day   time.Time
}

type groupStudent struct{ group, student int32 }

type dayMark struct {
	groupDay
	student int32
}

// loadWeek reads the week of some groups (those that are there) as it stands
// on today (its Sunday when the week is over):
//   - its lessons are HolliHop's lesson days (holidays and called-off lessons
//     gone), or the schedule's while the sync hasn't read that week, with the
//     admins' changes over them (29.7);
//   - its students are those enrolled now (on the Sunday, when it is over)
//     and active;
//   - a rating is due in a group switched on by its last lesson of the week,
//     from each student who joined before that lesson, has at least one
//     lesson of the week on their days, and wasn't absent from all of them;
//   - a missed one is shared by the teachers of the week's lessons who are
//     still on the schedule at the last one.
func (s *Service) loadWeek(ctx context.Context, q *ratingdb.Queries, ids []int32, week, today time.Time) ([]*weekGroup, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	w := date(week)
	rows, err := q.WeekGroups(ctx, ratingdb.WeekGroupsParams{Week: w, GroupIds: ids})
	if err != nil {
		return nil, err
	}
	out := make([]*weekGroup, len(rows))
	byID := map[int32]*weekGroup{}
	for i, r := range rows {
		out[i] = &weekGroup{WeekGroupsRow: r, added: map[time.Time]bool{}}
		byID[r.ID] = out[i]
	}
	if err := s.weekLessons(ctx, q, ids, week, byID); err != nil {
		return nil, err
	}
	asOf := today
	if sunday := week.AddDate(0, 0, 6); asOf.After(sunday) {
		asOf = sunday
	}
	if asOf.Before(week) {
		asOf = week
	}
	if err := s.weekStudents(ctx, q, ids, week, asOf, byID); err != nil {
		return nil, err
	}
	ratings, err := q.WeekRatings(ctx, ratingdb.WeekRatingsParams{GroupIds: ids, Week: w})
	if err != nil {
		return nil, err
	}
	weekly := map[groupStudent]*ratingdb.WeekRatingsRow{}
	for i, r := range ratings {
		weekly[groupStudent{r.GroupID, r.StudentClientID}] = &ratings[i]
	}
	single, err := q.WeekLessonRatings(ctx, ratingdb.WeekLessonRatingsParams{GroupIds: ids, Week: w})
	if err != nil {
		return nil, err
	}
	lessons := map[groupStudent][]ratingdb.WeekLessonRatingsRow{}
	for _, r := range single {
		k := groupStudent{r.GroupID, r.StudentClientID}
		lessons[k] = append(lessons[k], r)
	}
	for _, g := range out {
		for _, st := range g.students {
			k := groupStudent{g.ID, st.id}
			st.rating, st.lessons = weekly[k], lessons[k]
		}
	}
	return out, nil
}

// weekLessons fills in the groups' lessons of a week and the teachers who
// share a fine of it.
func (s *Service) weekLessons(ctx context.Context, q *ratingdb.Queries, ids []int32, week time.Time, groups map[int32]*weekGroup) error {
	w := date(week)
	slots, err := q.WeekSlots(ctx, ratingdb.WeekSlotsParams{GroupIds: ids, Week: w})
	if err != nil {
		return err
	}
	cals := map[int32]*calendar{}
	for id := range groups {
		cals[id] = &calendar{changes: map[string]string{}}
	}
	for _, sl := range slots {
		if c := cals[sl.GroupID]; c != nil {
			c.slots = append(c.slots, ratingdb.SlotsRow{BeginDate: sl.BeginDate, EndDate: sl.EndDate, Weekdays: sl.Weekdays, TeacherIds: sl.TeacherIds})
		}
	}
	changes, err := q.WeekExceptions(ctx, ratingdb.WeekExceptionsParams{GroupIds: ids, Week: w})
	if err != nil {
		return err
	}
	for _, e := range changes {
		if c := cals[e.GroupID]; c != nil {
			c.changes[e.Date.Time.Format(dayLayout)] = e.Action
		}
	}
	known, err := q.WeekDaysKnown(ctx, w)
	if err != nil {
		return err
	}
	days, err := q.WeekLessonDays(ctx, ratingdb.WeekLessonDaysParams{GroupIds: ids, Week: w})
	if err != nil {
		return err
	}
	held := map[groupDay]bool{}
	for _, d := range days {
		held[groupDay{d.GroupID, d.Date.Time}] = true
	}
	for id, g := range groups {
		c := cals[id]
		for d := week; d.Before(week.AddDate(0, 0, 7)); d = d.AddDate(0, 0, 1) {
			var on bool
			switch c.changes[d.Format(dayLayout)] {
			case "cancelled":
			case "added":
				on, g.added[d] = true, true
			default:
				if on = held[groupDay{id, d}]; !known {
					on = c.scheduled(d)
				}
			}
			if on {
				g.lessons = append(g.lessons, d)
			}
		}
		if len(g.lessons) == 0 {
			continue
		}
		still := map[int32]bool{} // on the schedule at the last lesson
		for _, sl := range c.slots {
			if within(g.last(), sl.BeginDate, sl.EndDate) {
				for _, t := range sl.TeacherIds {
					still[t] = true
				}
			}
		}
		for _, d := range g.lessons {
			for _, t := range c.teachers(d) {
				if still[t] && !slices.Contains(g.teachers, t) {
					g.teachers = append(g.teachers, t)
				}
			}
		}
		slices.Sort(g.teachers)
	}
	return nil
}

// weekStudents fills in who is on the groups' lists on asOf, their lessons
// of the week with what the attendance says, and who is due.
func (s *Service) weekStudents(ctx context.Context, q *ratingdb.Queries, ids []int32, week, asOf time.Time, groups map[int32]*weekGroup) error {
	w := date(week)
	enrolled, err := q.WeekEnrollments(ctx, ratingdb.WeekEnrollmentsParams{GroupIds: ids, Week: w})
	if err != nil {
		return err
	}
	marks, err := s.weekMarks(ctx, q, ids, week)
	if err != nil {
		return err
	}
	type stay struct {
		rows   []ratingdb.WeekEnrollmentsRow
		in     bool       // enrolled on asOf
		always bool       // the day they joined isn't known
		joined *time.Time // else the first
	}
	stays := map[groupStudent]*stay{}
	var order []groupStudent
	for _, e := range enrolled {
		k := groupStudent{e.GroupID, e.ClientID}
		x := stays[k]
		if x == nil {
			x = &stay{}
			stays[k] = x
			order = append(order, k) // by surname
		}
		x.rows = append(x.rows, e)
		if !within(asOf, e.BeginDate, e.EndDate) {
			continue
		}
		x.in = true
		if !e.Joined.Valid {
			x.always = true
		} else if x.joined == nil || e.Joined.Time.Before(*x.joined) {
			x.joined = &e.Joined.Time
		}
	}
	for _, k := range order {
		x, g := stays[k], groups[k.group]
		if g == nil || !x.in {
			continue
		}
		e := x.rows[0]
		st := &weekStudent{id: k.student, first: e.FirstName, last: e.LastName, photo: e.PhotoID, marks: map[time.Time]string{}}
		if !x.always {
			st.joined = x.joined
		}
		for _, d := range g.lessons {
			bit := int16(1) << ((int(d.Weekday()) + 6) % 7)
			theirs := slices.ContainsFunc(x.rows, func(r ratingdb.WeekEnrollmentsRow) bool {
				// (On a day with an added lesson everybody comes.)
				return within(d, r.BeginDate, r.EndDate) && (r.Weekdays == 0 || r.Weekdays&bit != 0 || g.added[d])
			})
			if !theirs {
				continue
			}
			st.days = append(st.days, d)
			if m := marks[dayMark{groupDay{k.group, d}, k.student}]; m != "" {
				st.marks[d] = m
			}
		}
		st.why = s.notDue(g, st)
		st.due = st.why == ""
		g.students = append(g.students, st)
	}
	return nil
}

// notDue says why a student's weekly rating isn't due; "": it is.
func (s *Service) notDue(g *weekGroup, st *weekStudent) string {
	switch {
	case len(g.lessons) == 0:
		return NotDueNoLessons
	// Switched on after the week's last lesson: from the next week on, so
	// nobody is surprised on a Sunday evening.
	case !g.Required || (g.RequiredAt.Valid && s.today(g.RequiredAt.Time).After(g.last())):
		return NotDueNotRequired
	case st.joined != nil && !st.joined.Before(g.last()):
		return NotDueJoinedLate
	case len(st.days) == 0:
		return NotDueNoLessons
	case !slices.ContainsFunc(st.days, func(d time.Time) bool { return st.marks[d] != attendance.StateAbsent }):
		return NotDueAbsent
	}
	return ""
}

// weekMarks is what is known of the students' attendance in a week: present,
// late or absent, by group, day and student; nothing where it isn't known.
//   - The app's mark. Absent counts only from an attendance that looks taken,
//     or by somebody's hand (attendance.Doubt, as for the parents' alerts,
//     43.4): one closed with nobody marked says nothing.
//   - HolliHop's (8.7): absent there is absent, whatever the app says (an
//     admin corrected it). Not absent there may mean that nobody marked the
//     lesson, so it says present only where the app has nothing and somebody
//     else of the group is marked absent that day.
func (s *Service) weekMarks(ctx context.Context, q *ratingdb.Queries, ids []int32, week time.Time) (map[dayMark]string, error) {
	w := date(week)
	app, err := q.WeekMarks(ctx, ratingdb.WeekMarksParams{GroupIds: ids, Week: w})
	if err != nil {
		return nil, err
	}
	records, err := q.WeekRecords(ctx, ratingdb.WeekRecordsParams{GroupIds: ids, Week: w})
	if err != nil {
		return nil, err
	}
	out := map[dayMark]string{}
	inApp := map[groupDay]bool{}
	doubted := map[dayMark]bool{}
	for _, m := range app {
		k := dayMark{groupDay{m.GroupID, m.Date.Time}, m.StudentClientID}
		inApp[k.groupDay] = true
		switch m.State {
		case attendance.StatePresent, attendance.StateLate:
			out[k] = m.State
		case attendance.StateAbsent:
			if m.ByHand || attendance.Doubt(int(m.There), int(m.Absent), m.ByItself) == "" {
				out[k] = m.State
			} else {
				doubted[k] = true
			}
		}
	}
	marked := map[groupDay]bool{} // somebody is absent in HolliHop: the lesson was marked there
	for _, r := range records {
		if r.Pass {
			marked[groupDay{r.GroupID, r.Date.Time}] = true
		}
	}
	for _, r := range records {
		k := dayMark{groupDay{r.GroupID, r.Date.Time}, r.StudentClientID}
		switch {
		case r.Pass && !doubted[k]:
			out[k] = attendance.StateAbsent
		case !r.Pass && !inApp[k.groupDay] && marked[k.groupDay]:
			out[k] = attendance.StatePresent
		}
	}
	return out, nil
}

// The teacher's week ------------------------------------------------------------

// WeekLimits is a week and until when it can be rated.
type WeekLimits struct {
	Week  string `json:"week"`  // its Monday
	Until string `json:"until"` // its Sunday
	// ClosesOn is the last day to rate it, until midnight: the Sunday, or
	// later with the office's extra days.
	ClosesOn string    `json:"closes_on"`
	ClosesAt time.Time `json:"closes_at"`
}

func (sp span) limits() WeekLimits {
	return WeekLimits{Week: sp.week.Format(dayLayout), Until: sp.until.Format(dayLayout), ClosesOn: sp.closesOn.Format(dayLayout), ClosesAt: sp.closesAt.UTC()}
}

// OpenWeek is a week that can be rated now.
type OpenWeek struct {
	WeekLimits
	Missing int `json:"missing"`
}

// WeekCounts of a group, or of all of a teacher's.
type WeekCounts struct {
	Students int `json:"students"`
	Rated    int `json:"rated"`   // with a rating, due or not
	Due      int `json:"due"`     // that must be rated
	Missing  int `json:"missing"` // due and not rated yet
}

func (c *WeekCounts) add(g *weekGroup) WeekCounts {
	rated, due, missing := g.counts()
	one := WeekCounts{len(g.students), rated, due, missing}
	c.Students += one.Students
	c.Rated += one.Rated
	c.Due += one.Due
	c.Missing += one.Missing
	return one
}

// TeacherWeek is GET /v1/teacher/rating/week: a week of all the teacher's groups.
type TeacherWeek struct {
	// On: this week is rated as a whole; off, by lesson, as before.
	On         bool    `json:"on"`
	WeeklyFrom *string `json:"weekly_from"`
	WeekLimits
	ThisWeek string `json:"this_week"`
	State    string `json:"state"`
	// AcceptsUntil: a rating made before ClosesAt and sent later is taken until then.
	AcceptsUntil time.Time  `json:"accepts_until"`
	OpenWeeks    []OpenWeek `json:"open_weeks"`
	WeekCounts
	Groups []TeacherWeekGroup `json:"groups"`
	Rules  Rules              `json:"rules"`
}

type TeacherWeekGroup struct {
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	Office   string   `json:"office"`
	Required bool     `json:"required"`
	State    string   `json:"state"`
	Lessons  []string `json:"lessons"`
	OpensOn  *string  `json:"opens_on"`
	WeekCounts
}

func dates(days []time.Time) []string {
	out := make([]string, len(days))
	for i, d := range days {
		out[i] = d.Format(dayLayout)
	}
	return out
}

func (g *weekGroup) opensOn() *string {
	if len(g.lessons) == 0 {
		return nil
	}
	return dayp(date(g.lessons[0]))
}

// TeacherWeek reads the week day is in of all of a teacher's groups.
func (s *Service) TeacherWeek(ctx context.Context, teacher int32, day, now time.Time) (TeacherWeek, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return TeacherWeek{}, err
	}
	q := ratingdb.New(s.pool)
	today := s.today(now)
	sp := s.spanOf(monday(day), cfg)
	out := TeacherWeek{On: cfg.weekly(sp.week), WeeklyFrom: cfg.WeeklyFrom, WeekLimits: sp.limits(), ThisWeek: monday(today).Format(dayLayout), State: sp.state(today, now),
		AcceptsUntil: sp.acceptsTill.UTC(), OpenWeeks: []OpenWeek{}, Groups: []TeacherWeekGroup{}, Rules: cfg.rules()}
	if !out.On {
		return out, nil
	}
	read := func(sp span) ([]*weekGroup, error) {
		ids, err := q.TeacherWeekGroups(ctx, ratingdb.TeacherWeekGroupsParams{TeacherID: teacher, Week: date(sp.week)})
		if err != nil {
			return nil, err
		}
		return s.loadWeek(ctx, q, ids, sp.week, today)
	}
	groups, err := read(sp)
	if err != nil {
		return TeacherWeek{}, err
	}
	for _, g := range groups {
		one := out.add(g)
		out.Groups = append(out.Groups, TeacherWeekGroup{ID: g.ID, Name: g.Name, Office: g.Office, Required: g.Required, State: g.state(sp, today, now),
			Lessons: dates(g.lessons), OpensOn: g.opensOn(), WeekCounts: one})
	}
	for _, o := range s.openWeeks(cfg, now) {
		w := OpenWeek{WeekLimits: o.limits(), Missing: out.Missing}
		if !o.week.Equal(sp.week) {
			others, err := read(o)
			if err != nil {
				return TeacherWeek{}, err
			}
			var c WeekCounts
			for _, g := range others {
				c.add(g)
			}
			w.Missing = c.Missing
		}
		out.OpenWeeks = append(out.OpenWeeks, w)
	}
	return out, nil
}

// WeekSheet is GET /v1/teacher/groups/{id}/week-ratings: a group's week.
type WeekSheet struct {
	Group struct {
		ID   int32  `json:"id"`
		Name string `json:"name"`
	} `json:"group"`
	Required bool     `json:"required"`
	Teachers []string `json:"teachers"` // who share a missed rating
	WeekLimits
	State        string    `json:"state"`
	OpensOn      *string   `json:"opens_on"`
	AcceptsUntil time.Time `json:"accepts_until"`
	Lessons      []string  `json:"lessons"`
	Rated        int       `json:"rated"`
	Due          int       `json:"due"`
	Missing      int       `json:"missing"`
	Rules        Rules     `json:"rules"`

	Students []WeekSheetStudent `json:"students"`
}

type WeekSheetStudent struct {
	ClientID  int32   `json:"client_id"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	PhotoURL  *string `json:"photo_url"`
	Due       bool    `json:"due"`
	NotDue    *string `json:"not_due"`
	// Rated: weekly, or a lesson of the week; Grade is the week's, 0 to 5.
	Rated          bool               `json:"rated"`
	Grade          *float64           `json:"grade"`
	Rating         *WeekRating        `json:"rating"`
	Attendance     []LessonAttendance `json:"attendance"`
	LessonRatings  []LessonGrade      `json:"lesson_ratings"`
	LastWeek       *LastWeek          `json:"last_week"`
	WeekSuggestion Suggestions        `json:"suggestions"`
}

// WeekRating is a weekly rating, 0 to 5 each.
type WeekRating struct {
	Scores
	Grade       float64   `json:"grade"`
	Comment     string    `json:"comment"`
	TeacherName string    `json:"teacher_name"`
	GivenAt     time.Time `json:"given_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type LessonAttendance struct {
	Date  string  `json:"date"`
	State *string `json:"state"`
}

// LessonGrade is a single lesson's rating, 0 to 5.
type LessonGrade struct {
	Date        string  `json:"date"`
	Grade       float64 `json:"grade"`
	TeacherName string  `json:"teacher_name"`
}

// LastWeek is the rating of the week before, 0 to 5 each.
type LastWeek struct {
	Week string `json:"week"`
	Scores
	Grade float64 `json:"grade"`
	Mine  bool    `json:"mine"`
}

// fives are scores in halves of 0 to 10 as 0 to 5.
func fives(homework, progress, activity, attendance, behavior float64) Scores {
	return Scores{outOfFive(homework), outOfFive(progress), outOfFive(activity), outOfFive(attendance), outOfFive(behavior)}
}

func fullName(first, last string) string { return strings.TrimSpace(first + " " + last) }

func photoURL(id pgtype.Text) *string {
	if !id.Valid {
		return nil
	}
	u := "/v1/photos/" + id.String
	return &u
}

func (st *weekStudent) view() *WeekRating {
	r := st.rating
	if r == nil {
		return nil
	}
	return &WeekRating{Scores: fives(float64(r.Homework), float64(r.Progress), float64(r.Activity), float64(r.Attendance), float64(r.Behavior)), Grade: *st.grade(),
		Comment: r.Comment, TeacherName: fullName(r.TeacherFirst, r.TeacherLast), GivenAt: r.GivenAt.Time.UTC(), UpdatedAt: r.UpdatedAt.Time.UTC()}
}

// teachesWeek checks that the group is there and the teacher's in that week
// or later.
func (s *Service) teachesWeek(ctx context.Context, q *ratingdb.Queries, teacher, group int32, week, today time.Time) (ratingdb.GetGroupRow, error) {
	since := week
	if today.Before(since) {
		since = today
	}
	return s.teaches(ctx, q, teacher, group, since)
}

// WeekSheet reads a group's week for its teacher.
func (s *Service) WeekSheet(ctx context.Context, teacher, group int32, day, now time.Time) (WeekSheet, error) {
	q := ratingdb.New(s.pool)
	today, week := s.today(now), monday(day)
	if _, err := s.teachesWeek(ctx, q, teacher, group, week, today); err != nil {
		return WeekSheet{}, err
	}
	cfg, err := s.settings(ctx)
	if err != nil {
		return WeekSheet{}, err
	}
	if !cfg.weekly(week) {
		return WeekSheet{}, ErrWeeklyOff
	}
	groups, err := s.loadWeek(ctx, q, []int32{group}, week, today)
	if err != nil {
		return WeekSheet{}, err
	}
	if len(groups) == 0 {
		return WeekSheet{}, ErrNotFound
	}
	g, sp := groups[0], s.spanOf(week, cfg)
	out := WeekSheet{Required: g.Required, Teachers: []string{}, WeekLimits: sp.limits(), State: g.state(sp, today, now), OpensOn: g.opensOn(), AcceptsUntil: sp.acceptsTill.UTC(),
		Lessons: dates(g.lessons), Rules: cfg.rules(), Students: make([]WeekSheetStudent, 0, len(g.students))}
	out.Group.ID, out.Group.Name = g.ID, g.Name
	out.Rated, out.Due, out.Missing = g.counts()
	names, err := q.TeacherNames(ctx, g.teachers)
	if err != nil {
		return WeekSheet{}, err
	}
	for _, t := range names {
		out.Teachers = append(out.Teachers, fullName(t.FirstName, t.LastName))
	}
	slices.Sort(out.Teachers)
	earlier, err := q.EarlierWeeks(ctx, ratingdb.EarlierWeeksParams{GroupID: group, Week: date(week)})
	if err != nil {
		return WeekSheet{}, err
	}
	before, mine := week.AddDate(0, 0, -7), map[int32]ratingdb.EarlierWeeksRow{}
	last := map[int32]*LastWeek{}
	for _, r := range earlier { // newest first
		if r.Week.Time.Equal(before) {
			last[r.StudentClientID] = &LastWeek{Week: before.Format(dayLayout), Scores: fives(r.Homework, r.Progress, r.Activity, r.Attendance, r.Behavior),
				Grade: outOfFive((r.Homework + r.Progress + r.Activity + r.Attendance + r.Behavior) / 5), Mine: r.TeacherID == teacher}
		}
		if _, ok := mine[r.StudentClientID]; !ok && r.TeacherID == teacher {
			mine[r.StudentClientID] = r
		}
	}
	suggest := s.suggestions(ctx, q, g, week, now, mine)
	for _, st := range g.students {
		v := WeekSheetStudent{ClientID: st.id, FirstName: st.first, LastName: st.last, PhotoURL: photoURL(st.photo), Due: st.due, Rated: st.rated(), Grade: st.grade(), Rating: st.view(),
			Attendance: []LessonAttendance{}, LessonRatings: []LessonGrade{}, LastWeek: last[st.id], WeekSuggestion: suggest[st.id]}
		if !st.due {
			v.NotDue = &st.why
		}
		for _, d := range st.days {
			a := LessonAttendance{Date: d.Format(dayLayout)}
			if m, ok := st.marks[d]; ok {
				a.State = &m
			}
			v.Attendance = append(v.Attendance, a)
		}
		for _, l := range st.lessons {
			v.LessonRatings = append(v.LessonRatings, LessonGrade{Date: l.LessonDate.Time.Format(dayLayout),
				Grade: outOfFive(sum(l.Homework, l.Progress, l.Activity, l.Attendance, l.Behavior) / 5), TeacherName: fullName(l.TeacherFirst, l.TeacherLast)})
		}
		out.Students = append(out.Students, v)
	}
	return out, nil
}

// WeekInput is one student's weekly rating from the teacher: all five
// scores, whole numbers 0 to 5.
type WeekInput struct {
	ClientID   int32    `json:"client_id"`
	Homework   *float64 `json:"homework"`
	Progress   *float64 `json:"progress"`
	Activity   *float64 `json:"activity"`
	Attendance *float64 `json:"attendance"`
	Behavior   *float64 `json:"behavior"`
	// Comment left out stays as it is.
	Comment *string `json:"comment"`
	// SavedAt is when the teacher made it, by the phone's clock.
	SavedAt *time.Time `json:"saved_at"`
}

// halves are the scores as they are stored; the message says what is wrong.
func (in WeekInput) halves() (h [5]int16, wrong string) {
	for i, v := range [5]*float64{in.Homework, in.Progress, in.Activity, in.Attendance, in.Behavior} {
		if v == nil || *v != math.Trunc(*v) || *v < 0 || *v > 5 {
			return h, criteria[i] + " is a whole number, 0 to 5"
		}
		h[i] = int16(*v) * pointHalves
	}
	if in.Comment != nil && utf8.RuneCountInString(strings.TrimSpace(*in.Comment)) > CommentMax {
		return h, fmt.Sprintf("a comment is at most %d characters", CommentMax)
	}
	return h, ""
}

// WeekResult says how one student's save went.
type WeekResult struct {
	ClientID int32       `json:"client_id"`
	Status   string      `json:"status"` // saved, older, refused
	Code     *string     `json:"code"`
	Message  *string     `json:"message"`
	Rating   *WeekRating `json:"rating"` // as it is now
}

func refused(id int32, code, message string) WeekResult {
	return WeekResult{ClientID: id, Status: SaveRefused, Code: &code, Message: &message}
}

// WeekSaved is PUT /v1/teacher/groups/{id}/week-ratings/{week}'s answer.
type WeekSaved struct {
	Week  string `json:"week"`
	State string `json:"state"`
	WeekCounts
	Results []WeekResult `json:"results"` // in the order sent
}

// SaveWeek writes a group's weekly ratings, each student on their own: one
// that can't be saved is refused and the others are saved all the same. A
// rating counts from when the teacher made it: now, less the time between
// saved_at and sent_at by the phone's clock, so a wrong clock does no harm.
// One made before the week closed is taken until the week is settled; an
// older one never takes the place of a newer one. Sending the same again
// changes nothing. A student rated for the first time that week is told.
func (s *Service) SaveWeek(ctx context.Context, teacher, group int32, day, now time.Time, sentAt *time.Time, in []WeekInput) (WeekSaved, error) {
	if len(in) == 0 || len(in) > WeekBatch {
		return WeekSaved{}, &InputError{fmt.Sprintf("send 1 to %d ratings", WeekBatch)}
	}
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return WeekSaved{}, err
	}
	today, week := s.today(now), monday(day)
	sp := s.spanOf(week, cfg)
	out := WeekSaved{Week: week.Format(dayLayout)}
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		out.Results, out.WeekCounts = nil, WeekCounts{}
		q := ratingdb.New(tx)
		gr, err := s.teachesWeek(ctx, q, teacher, group, week, today)
		if err != nil {
			return err
		}
		if !cfg.weekly(week) {
			return ErrWeeklyOff
		}
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{GroupID: group, Week: date(week)}); err != nil {
			return err
		}
		read := func() (*weekGroup, error) {
			groups, err := s.loadWeek(ctx, q, []int32{group}, week, today)
			if err != nil {
				return nil, err
			}
			if len(groups) == 0 {
				return nil, ErrNotFound
			}
			return groups[0], nil
		}
		g, err := read()
		if err != nil {
			return err
		}
		for _, r := range in {
			res, err := s.saveOne(ctx, tx, q, g, gr.Name, sp, today, now, teacher, sentAt, r)
			if err != nil {
				return err
			}
			out.Results = append(out.Results, res)
		}
		// As it is now, for the answer.
		if g, err = read(); err != nil {
			return err
		}
		for i, r := range out.Results {
			if st := g.student(r.ClientID); st != nil && r.Status != SaveRefused {
				out.Results[i].Rating = st.view()
			}
		}
		out.add(g)
		out.State = g.state(sp, today, now)
		return nil
	})
	if err != nil {
		return WeekSaved{}, err
	}
	s.forget()
	return out, nil
}

// saveOne writes one student's weekly rating, or says why not.
func (s *Service) saveOne(ctx context.Context, tx pgx.Tx, q *ratingdb.Queries, g *weekGroup, groupName string, sp span, today, now time.Time,
	teacher int32, sentAt *time.Time, in WeekInput,
) (WeekResult, error) {
	given := now
	if in.SavedAt != nil && sentAt != nil {
		if waited := sentAt.Sub(*in.SavedAt); waited > 0 {
			given = now.Add(-waited)
		}
	}
	switch state := g.state(sp, today, now); {
	case state == WeekNoLessons:
		return refused(in.ClientID, CodeNoLessons, "the group has no lesson this week"), nil
	case state == WeekNotOpen:
		return refused(in.ClientID, CodeNotOpen, "the week can be rated from its first lesson on"), nil
	case g.Settled, !given.Before(sp.closesAt), !now.Before(sp.acceptsTill):
		return refused(in.ClientID, CodeRatingClosed, "this week is closed"), nil
	}
	h, wrong := in.halves()
	if wrong != "" {
		return refused(in.ClientID, CodeInvalidRating, wrong), nil
	}
	if g.student(in.ClientID) == nil {
		return refused(in.ClientID, CodeNotInGroup, "this student is not in the group"), nil
	}
	key := ratingdb.GetWeekRatingParams{GroupID: g.ID, StudentClientID: in.ClientID, Week: date(sp.week)}
	switch old, err := q.GetWeekRating(ctx, key); {
	case err == nil && old.GivenAt.Time.After(given):
		return WeekResult{ClientID: in.ClientID, Status: SaveOlder}, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return WeekResult{}, err
	}
	p := ratingdb.UpsertWeekRatingParams{GroupID: g.ID, StudentClientID: in.ClientID, Week: date(sp.week), TeacherID: teacher,
		Homework: h[0], Progress: h[1], Activity: h[2], Attendance: h[3], Behavior: h[4], GivenAt: pgtype.Timestamptz{Time: given, Valid: true}}
	if in.Comment != nil {
		p.Comment = pgtype.Text{String: strings.TrimSpace(*in.Comment), Valid: true}
	}
	created, err := q.UpsertWeekRating(ctx, p)
	if err != nil {
		return WeekResult{}, err
	}
	if created {
		// Without the grade: the teacher may still change it.
		if _, err := push.Notify(ctx, tx, push.Notice{PersonKind: push.KindStudent, PersonID: in.ClientID, Kind: "rating", Title: "Weekly rating: " + groupName,
			Body: "Your teacher rated your week, " + weekWords(sp.week) + ".", Link: "/rating",
			Dedup: fmt.Sprintf("week-rating:%d:%d:%s", in.ClientID, g.ID, sp.week.Format(dayLayout))}); err != nil {
			return WeekResult{}, err
		}
		if err := push.TellParentsWeekRating(ctx, tx, in.ClientID, g.ID, groupName, sp.week); err != nil {
			return WeekResult{}, err
		}
	}
	return WeekResult{ClientID: in.ClientID, Status: SaveSaved}, nil
}

// weekWords is a week as people say it: "4 to 10 January", "28 December to 3 January".
func weekWords(week time.Time) string {
	until := week.AddDate(0, 0, 6)
	if week.Month() == until.Month() {
		return week.Format("2") + " to " + until.Format("2 January")
	}
	return week.Format("2 January") + " to " + until.Format("2 January")
}

// RemoveWeek takes back a student's weekly rating while the week is open.
// ErrNotFound if there was none.
func (s *Service) RemoveWeek(ctx context.Context, teacher, group int32, day, now time.Time, student int32) error {
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return err
	}
	today, week := s.today(now), monday(day)
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := ratingdb.New(tx)
		if _, err := s.teachesWeek(ctx, q, teacher, group, week, today); err != nil {
			return err
		}
		if !cfg.weekly(week) {
			return ErrWeeklyOff
		}
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{GroupID: group, Week: date(week)}); err != nil {
			return err
		}
		groups, err := q.WeekGroups(ctx, ratingdb.WeekGroupsParams{Week: date(week), GroupIds: []int32{group}})
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			return ErrNotFound
		}
		if groups[0].Settled || s.spanOf(week, cfg).state(today, now) != WeekOpen {
			return ErrClosed
		}
		n, err := q.DeleteWeekRating(ctx, ratingdb.DeleteWeekRatingParams{GroupID: group, StudentClientID: student, Week: date(week)})
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
	if err == nil {
		s.forget()
	}
	return err
}

// WeekGrade is a student's week in a group, 0 to 5: the weekly rating, or
// worked out from the week's lesson ratings (also before the switch).
type WeekGrade struct {
	Week      string  `json:"week"`
	Until     string  `json:"until"`
	GroupID   int32   `json:"group_id"`
	GroupName string  `json:"group_name"`
	Grade     float64 `json:"grade"`
	From      string  `json:"from"` // week | lessons
	Scores
	Comment     *string `json:"comment"`
	TeacherName *string `json:"teacher_name"`
}

// weekGrades are a student's weeks that end in a month, newest first.
func weekGrades(ctx context.Context, q *ratingdb.Queries, student int32, month time.Time) ([]WeekGrade, error) {
	rows, err := q.StudentWeeks(ctx, ratingdb.StudentWeeksParams{Student: student, Since: date(month), Until: date(month.AddDate(0, 1, 0))})
	if err != nil {
		return nil, err
	}
	out := make([]WeekGrade, 0, len(rows))
	for _, r := range rows {
		w := WeekGrade{Week: r.Week.Time.Format(dayLayout), Until: r.Week.Time.AddDate(0, 0, 6).Format(dayLayout), GroupID: r.GroupID, GroupName: r.GroupName, From: "lessons",
			Scores: fives(r.Homework, r.Progress, r.Activity, r.Attendance, r.Behavior), Grade: outOfFive((r.Homework + r.Progress + r.Activity + r.Attendance + r.Behavior) / 5)}
		if r.Weekly {
			name := fullName(r.TeacherFirst, r.TeacherLast)
			w.From, w.Comment, w.TeacherName = "week", &r.Comment, &name
		}
		out = append(out, w)
	}
	return out, nil
}
