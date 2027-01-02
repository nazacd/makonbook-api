// Package rating is the teachers' rating (spec 29): after a lesson, or once a
// week from the Monday the office sets (29.12, weeks.go), a teacher rates
// each student of the group on five things, and from a month's ratings each
// student gets a number and, with enough of them, a place on the school's
// board. It reads groups, enrolments and attendance; it changes no
// score, grade or XP.
package rating

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

const (
	// CommentMax in characters.
	CommentMax = 500
	// WindowDays is how far back the teacher's sheet lists days to look at.
	WindowDays = 7

	ratedDaysBack = 35
	boardTTL      = 30 * time.Second
)

var (
	// ErrNotFound: no such group.
	ErrNotFound = errors.New("rating: not found")
	// ErrForbidden: the teacher doesn't teach the group.
	ErrForbidden = errors.New("rating: forbidden")
	// ErrClosed: the lesson is in the future, or its time to be rated is over.
	ErrClosed = errors.New("rating: closed")
	// ErrNotLesson: the group has no lesson on that day.
	ErrNotLesson = errors.New("rating: not a lesson day")
)

// InputError is a rating the teacher can fix.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

// Scores are the five things rated, 0 to 10 in halves.
type Scores struct {
	Homework   float64 `json:"homework"`
	Progress   float64 `json:"progress"`
	Activity   float64 `json:"activity"`
	Attendance float64 `json:"attendance"`
	Behavior   float64 `json:"behavior"`
}

func (s Scores) list() [5]float64 {
	return [5]float64{s.Homework, s.Progress, s.Activity, s.Attendance, s.Behavior}
}

// Mean of the five, to two places.
func (s Scores) Mean() float64 {
	l := s.list()
	return round2((l[0] + l[1] + l[2] + l[3] + l[4]) / 5)
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// halves turns a score into the stored half-points; false if it isn't 0 to 10 in halves.
func halves(x float64) (int16, bool) {
	h := x * 2
	if h < 0 || h > 20 || h != math.Trunc(h) {
		return 0, false
	}
	return int16(h), true
}

func scoresOf(homework, progress, activity, attendance, behavior int16) Scores {
	return Scores{float64(homework) / 2, float64(progress) / 2, float64(activity) / 2, float64(attendance) / 2, float64(behavior) / 2}
}

// Settings are the rules (spec 29.6), one row the rating right changes. The
// defaults are the old MakonBook's.
type Settings struct {
	// Alpha is the weight of the newest rating in a group's running month figure.
	Alpha float64 `json:"alpha"`
	// MinRatings in a group in the month for that group to count.
	MinRatings int `json:"min_ratings"`
	// MinGroups that count, to be on the board.
	MinGroups int `json:"min_groups"`
	// Top is how many places the board shows.
	Top int `json:"top"`
	// EditDays after the lesson's own day that a rating due for it is still in
	// time (no fine). It can be rated and changed until its week's Sunday all
	// the same, or this many days after it where that is later.
	EditDays int `json:"edit_days"`
	// RequiredPerWeek: a required group's first lessons of the week that must be rated.
	RequiredPerWeek int `json:"required_per_week"`
	// FineUZS for each rating that was due and not given.
	FineUZS int `json:"fine_uzs"`
	// ReminderHour of the evening reminder, school time.
	ReminderHour int `json:"reminder_hour"`
	// WeeklyFrom is the Monday from which a week is rated, not a lesson
	// (29.12); null: not set. Changed by itself (SaveWeeklyFrom).
	WeeklyFrom *string   `json:"weekly_from"`
	UpdatedBy  string    `json:"updated_by"`
	UpdatedAt  time.Time `json:"updated_at"`

	// kept are the extra days that weeks were given before the setting was
	// lowered, by their Monday (29.12): a week never closes earlier than its
	// teachers were told.
	kept map[string]int
}

// daysAfter is how many days after its Sunday a week can still be rated.
func (c Settings) daysAfter(week time.Time) int {
	return max(c.EditDays, c.kept[week.Format(dayLayout)])
}

// weekly: the week d is in is rated as a whole (29.12).
func (c Settings) weekly(d time.Time) bool {
	return c.WeeklyFrom != nil && d.Format(dayLayout) >= *c.WeeklyFrom
}

// Rules, as the API tells students and teachers, so no client hard-codes them.
type Rules struct {
	Alpha           float64 `json:"alpha"`
	MinRatings      int     `json:"min_ratings"`
	MinGroups       int     `json:"min_groups"`
	Top             int     `json:"top"`
	EditDays        int     `json:"edit_days"`
	RequiredPerWeek int     `json:"required_per_week"`
	FineUZS         int     `json:"fine_uzs"`
	// WeeklyFrom: the Monday from which a week is rated, not a lesson; null: not set.
	WeeklyFrom *string `json:"weekly_from"`
}

func (c Settings) rules() Rules {
	return Rules{Alpha: c.Alpha, MinRatings: c.MinRatings, MinGroups: c.MinGroups, Top: c.Top, EditDays: c.EditDays, RequiredPerWeek: c.RequiredPerWeek, FineUZS: c.FineUZS, WeeklyFrom: c.WeeklyFrom}
}

type Service struct {
	pool *pgxpool.Pool
	loc  *time.Location // the school's
	app  AppHomework    // nil: the courses are off
	now  func() time.Time

	mu       sync.Mutex
	boards   map[string]cached // by month, "2006-01"
	cfg      Settings
	cfgAt    time.Time
	hidden   map[int32]bool // students kept off the board
	hiddenAt time.Time
}

// settings reads the rules, kept for a moment.
func (s *Service) settings(ctx context.Context) (Settings, error) {
	s.mu.Lock()
	c, at := s.cfg, s.cfgAt
	s.mu.Unlock()
	if !at.IsZero() && time.Since(at) < boardTTL {
		return c, nil
	}
	return s.freshSettings(ctx)
}

// freshSettings reads the rules as they are now: what fines are made by.
func (s *Service) freshSettings(ctx context.Context) (Settings, error) {
	q := ratingdb.New(s.pool)
	r, err := q.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	weeks, err := q.Weeks(ctx, date(s.today(s.now()).AddDate(0, 0, -weeksBack)))
	if err != nil {
		return Settings{}, err
	}
	c := Settings{Alpha: r.Alpha, MinRatings: int(r.MinRatings), MinGroups: int(r.MinGroups), Top: int(r.Top), EditDays: int(r.EditDays),
		RequiredPerWeek: int(r.RequiredPerWeek), FineUZS: int(r.FineUzs), ReminderHour: int(r.ReminderHour), WeeklyFrom: dayp(r.WeeklyFrom), UpdatedBy: r.UpdatedBy, UpdatedAt: r.UpdatedAt.Time.UTC()}
	c.kept = map[string]int{}
	for _, w := range weeks {
		if w.EditDays.Valid {
			c.kept[w.Week.Time.Format(dayLayout)] = int(w.EditDays.Int16)
		}
	}
	s.mu.Lock()
	s.cfg, s.cfgAt = c, time.Now()
	s.mu.Unlock()
	return c, nil
}

// hiddenSet reads the students kept off the board, kept for a moment.
func (s *Service) hiddenSet(ctx context.Context) (map[int32]bool, error) {
	s.mu.Lock()
	h, at := s.hidden, s.hiddenAt
	s.mu.Unlock()
	if h != nil && time.Since(at) < boardTTL {
		return h, nil
	}
	ids, err := ratingdb.New(s.pool).HiddenIDs(ctx)
	if err != nil {
		return nil, err
	}
	h = make(map[int32]bool, len(ids))
	for _, id := range ids {
		h[id] = true
	}
	s.mu.Lock()
	s.hidden, s.hiddenAt = h, time.Now()
	s.mu.Unlock()
	return h, nil
}

type cached struct {
	at    time.Time
	board *monthBoard
}

func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, loc: time.UTC, now: time.Now, boards: map[string]cached{}}
}

// WithLocation sets the school's time zone: when a week closes.
func (s *Service) WithLocation(loc *time.Location) *Service { s.loc = loc; return s }

// WithApp lets the suggestions read the homework done in the app's courses.
func (s *Service) WithApp(a AppHomework) *Service { s.app = a; return s }

// cleanText is what somebody typed, without what can't be kept or seen
// (control characters but new lines and tabs, broken UTF-8), trimmed.
func cleanText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "")))
}

func date(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func dayp(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	v := d.Time.Format(dayLayout)
	return &v
}

const (
	dayLayout   = "2006-01-02"
	monthLayout = "2006-01"
)

// MonthOf is the first day of t's month.
func MonthOf(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC) }

// The month's figures ---------------------------------------------------------

// GroupStream is a student's month in one group: the running figure
// (each new rating weighs Alpha, the ones before it the rest) and whether
// there are enough ratings for the group to count.
type GroupStream struct {
	GroupID   int32   `json:"group_id"`
	GroupName string  `json:"group_name"`
	Rating    float64 `json:"rating"`
	Ratings   int     `json:"ratings"`
	Qualifies bool    `json:"qualifies"`
}

type standing struct {
	student     int32
	first, last string
	name        string // as the board shows it
	streams     []GroupStream
	rating      float64
	ratings     int
	eligible    bool
	hidden      bool // kept off the board by an admin
	rank        int
	sums        [5]float64
}

type monthBoard struct {
	ranked []*standing          // the eligible, in order
	by     map[int32]*standing  // everyone rated in the month
	groups map[[2]int32]*stream // (student, group)
}

type stream struct {
	name           string
	value          float64
	count          int
	student, group int32
}

// compute builds a month from its ratings (one a lesson; one a week from the
// switch on, 29.12), oldest first, by the rules; the hidden have their figure
// but no place.
func compute(rows []ratingdb.SpanRatingsRow, cfg Settings, hidden map[int32]bool) *monthBoard {
	b := &monthBoard{by: map[int32]*standing{}, groups: map[[2]int32]*stream{}}
	var order [][2]int32
	for _, r := range rows {
		st := b.by[r.StudentClientID]
		if st == nil {
			st = &standing{student: r.StudentClientID, first: r.FirstName, last: r.LastName}
			b.by[r.StudentClientID] = st
		}
		sc := Scores{r.Homework / 2, r.Progress / 2, r.Activity / 2, r.Attendance / 2, r.Behavior / 2}
		for i, v := range sc.list() {
			st.sums[i] += v
		}
		st.ratings++
		mean := (sc.Homework + sc.Progress + sc.Activity + sc.Attendance + sc.Behavior) / 5
		key := [2]int32{r.StudentClientID, r.GroupID}
		g := b.groups[key]
		if g == nil {
			g = &stream{name: r.GroupName, value: mean, student: r.StudentClientID, group: r.GroupID}
			b.groups[key] = g
			order = append(order, key)
		} else {
			g.value = cfg.Alpha*mean + (1-cfg.Alpha)*g.value
		}
		g.count++
	}
	for _, key := range order {
		g := b.groups[key]
		st := b.by[g.student]
		st.streams = append(st.streams, GroupStream{GroupID: g.group, GroupName: g.name, Rating: round2(g.value), Ratings: g.count, Qualifies: g.count >= cfg.MinRatings})
	}
	for _, st := range b.by {
		sort.Slice(st.streams, func(i, j int) bool {
			return strings.ToLower(st.streams[i].GroupName) < strings.ToLower(st.streams[j].GroupName)
		})
		// The groups that count; while none does, all of them, as a first idea.
		var sum float64
		n, counting := 0, 0
		for _, g := range st.streams {
			if g.Qualifies {
				counting++
			}
		}
		for _, g := range st.streams {
			if g.Qualifies || counting == 0 {
				sum += g.Rating
				n++
			}
		}
		if n > 0 {
			st.rating = round2(sum / float64(n))
		}
		st.eligible = counting >= cfg.MinGroups
		st.hidden = hidden[st.student]
		if st.eligible && !st.hidden {
			b.ranked = append(b.ranked, st)
		}
	}
	sort.Slice(b.ranked, func(i, j int) bool {
		x, y := b.ranked[i], b.ranked[j]
		if x.rating != y.rating {
			return x.rating > y.rating
		}
		if x.ratings != y.ratings {
			return x.ratings > y.ratings
		}
		if a, c := strings.ToLower(x.first+" "+x.last), strings.ToLower(y.first+" "+y.last); a != c {
			return a < c
		}
		return x.student < y.student
	})
	// "Madina K."; two of them are "Madina K." and "Madina K. 2", by id.
	byName := map[string][]*standing{}
	for i, st := range b.ranked {
		st.rank = i + 1
		st.name = shortName(st.first, st.last)
		byName[st.name] = append(byName[st.name], st)
	}
	for name, same := range byName {
		if len(same) < 2 {
			continue
		}
		sort.Slice(same, func(i, j int) bool { return same[i].student < same[j].student })
		for i, st := range same[1:] {
			st.name = fmt.Sprintf("%s %d", name, i+2)
		}
	}
	return b
}

// shortName is "Madina K.": a first name and the surname's initial.
func shortName(first, last string) string {
	first = strings.TrimSpace(first)
	if r, _ := utf8.DecodeRuneInString(strings.TrimSpace(last)); r != utf8.RuneError {
		return first + " " + strings.ToUpper(string(r)) + "."
	}
	return first
}

// month reads and computes a month, kept for a moment: every student's page asks for it.
func (s *Service) month(ctx context.Context, month time.Time) (*monthBoard, error) {
	key := month.Format(monthLayout)
	s.mu.Lock()
	c, ok := s.boards[key]
	s.mu.Unlock()
	if ok && time.Since(c.at) < boardTTL {
		return c.board, nil
	}
	cfg, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	hidden, err := s.hiddenSet(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := ratingdb.New(s.pool).SpanRatings(ctx, ratingdb.SpanRatingsParams{Since: date(month), Until: date(month.AddDate(0, 1, 0))})
	if err != nil {
		return nil, err
	}
	b := compute(rows, cfg, hidden)
	s.mu.Lock()
	s.boards[key] = cached{at: time.Now(), board: b}
	s.mu.Unlock()
	return b, nil
}

// forget drops what was kept: after a rating, a rule or the hidden changed.
func (s *Service) forget() {
	s.mu.Lock()
	s.boards = map[string]cached{}
	s.cfgAt, s.hiddenAt = time.Time{}, time.Time{}
	s.mu.Unlock()
}

// What students and teachers read ---------------------------------------------

// BoardRow is a place on the board. Names are a first name and an initial.
type BoardRow struct {
	Rank    int     `json:"rank"`
	Name    string  `json:"name"`
	Rating  float64 `json:"rating"`
	Ratings int     `json:"ratings"`
	Me      bool    `json:"me"`
}

// Board is GET /v1/teacher/rating/board.
type Board struct {
	Month        string     `json:"month"`
	Rules        Rules      `json:"rules"`
	Participants int        `json:"participants"`
	Board        []BoardRow `json:"board"`
}

func boardOf(b *monthBoard, me int32, top int) []BoardRow {
	out := make([]BoardRow, 0, min(len(b.ranked), top))
	for _, st := range b.ranked {
		if st.rank > top {
			break
		}
		out = append(out, BoardRow{Rank: st.rank, Name: st.name, Rating: st.rating, Ratings: st.ratings, Me: st.student == me})
	}
	return out
}

// Board reads a month's board.
func (s *Service) Board(ctx context.Context, month time.Time) (Board, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return Board{}, err
	}
	b, err := s.month(ctx, month)
	if err != nil {
		return Board{}, err
	}
	return Board{Month: month.Format(monthLayout), Rules: cfg.rules(), Participants: len(b.ranked), Board: boardOf(b, 0, cfg.Top)}, nil
}

// Standing is a student's month.
type Standing struct {
	// Rating is null with no ratings in the month.
	Rating *float64 `json:"rating"`
	// Rank is null until enough groups count (Eligible), and for the hidden.
	Rank     *int `json:"rank"`
	Eligible bool `json:"eligible"`
	// Hidden: an admin keeps this student off the board.
	Hidden   bool          `json:"hidden"`
	Ratings  int           `json:"ratings"`
	Criteria *Scores       `json:"criteria"`
	Groups   []GroupStream `json:"groups"`
}

// Entry is one rating, as its student reads it: of a lesson, or of a week
// (Week its Monday, Until its Sunday; Date the day it was given).
type Entry struct {
	ID          int64   `json:"id"`
	Date        string  `json:"date"`
	Week        *string `json:"week"`
	Until       *string `json:"until"`
	GroupID     int32   `json:"group_id"`
	GroupName   string  `json:"group_name"`
	TeacherName string  `json:"teacher_name"`
	Scores
	Mean    float64 `json:"mean"`
	Comment string  `json:"comment"`
}

// Mine is GET /v1/me/rating.
type Mine struct {
	Month string `json:"month"`
	// Months the student has ratings in, newest first, always with this one.
	Months       []string   `json:"months"`
	Rules        Rules      `json:"rules"`
	Mine         Standing   `json:"mine"`
	Participants int        `json:"participants"`
	Board        []BoardRow `json:"board"`
	History      []Entry    `json:"history"`
	// Weeks that end in the month, newest first: the week's grade, 0 to 5.
	Weeks []WeekGrade `json:"weeks"`
	// TermGrades: every official term result (spec 30), newest first.
	TermGrades []TermGrade `json:"term_grades"`
}

// Mine reads a student's month: their figure, their groups, their ratings
// and the board. today is the school's date.
func (s *Service) Mine(ctx context.Context, student int32, month, today time.Time) (Mine, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return Mine{}, err
	}
	b, err := s.month(ctx, month)
	if err != nil {
		return Mine{}, err
	}
	q := ratingdb.New(s.pool)
	out := Mine{Month: month.Format(monthLayout), Rules: cfg.rules(), Participants: len(b.ranked), Board: boardOf(b, student, cfg.Top), Mine: Standing{Groups: []GroupStream{}}, History: []Entry{}, Weeks: []WeekGrade{}}
	if st := b.by[student]; st != nil {
		rating := st.rating
		crit := Scores{round2(st.sums[0] / float64(st.ratings)), round2(st.sums[1] / float64(st.ratings)), round2(st.sums[2] / float64(st.ratings)), round2(st.sums[3] / float64(st.ratings)), round2(st.sums[4] / float64(st.ratings))}
		out.Mine = Standing{Rating: &rating, Eligible: st.eligible, Hidden: st.hidden, Ratings: st.ratings, Criteria: &crit, Groups: st.streams}
		if st.eligible && !st.hidden {
			rank := st.rank
			out.Mine.Rank = &rank
		}
	}
	rows, err := q.StudentHistory(ctx, ratingdb.StudentHistoryParams{Student: student, Since: date(month), Until: date(month.AddDate(0, 1, 0))})
	if err != nil {
		return Mine{}, err
	}
	for _, r := range rows {
		sc := scoresOf(r.Homework, r.Progress, r.Activity, r.Attendance, r.Behavior)
		e := Entry{ID: r.ID, Date: r.Day.Time.Format(dayLayout), GroupID: r.GroupID, GroupName: r.GroupName, TeacherName: strings.TrimSpace(r.TeacherFirst + " " + r.TeacherLast), Scores: sc, Mean: sc.Mean(), Comment: r.Comment}
		if r.Week.Valid { // r.Day is its Sunday
			until := e.Date
			e.Week, e.Until, e.Date = dayp(r.Week), &until, r.GivenAt.Time.In(s.loc).Format(dayLayout)
		}
		out.History = append(out.History, e)
	}
	if out.Weeks, err = s.weekGrades(ctx, q, student, month, month.AddDate(0, 1, 0)); err != nil {
		return Mine{}, err
	}
	months, err := q.StudentMonths(ctx, student)
	if err != nil {
		return Mine{}, err
	}
	seen := map[string]bool{}
	for _, m := range append([]pgtype.Date{date(MonthOf(today)), date(month)}, months...) {
		if k := m.Time.Format(monthLayout); !seen[k] {
			seen[k] = true
			out.Months = append(out.Months, k)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out.Months)))
	if out.TermGrades, err = s.termGrades(ctx, q, student); err != nil {
		return Mine{}, err
	}
	return out, nil
}

// The teacher's sheet ---------------------------------------------------------

// Sheet is a group's lesson to rate: GET /v1/teacher/groups/{id}/ratings.
type Sheet struct {
	Group struct {
		ID   int32  `json:"id"`
		Name string `json:"name"`
	} `json:"group"`
	Date string `json:"date"`
	// Lesson: the group has a lesson on that day (its schedule, with the admins' changes).
	Lesson bool `json:"lesson"`
	// Editable: a lesson day, not in the future, and not yet closed.
	Editable bool `json:"editable"`
	// ClosesOn is the last day the lesson can be rated or changed: until its midnight, school time.
	ClosesOn string `json:"closes_on"`
	// Required: this lesson must be rated (a required group, one of its first lessons of the week).
	Required bool  `json:"required"`
	Rules    Rules `json:"rules"`
	Window   struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"window"`
	// The days in the window the group has a lesson on.
	LessonDays []string       `json:"lesson_days"`
	RatedDays  []RatedDay     `json:"rated_days"`
	Students   []SheetStudent `json:"students"`
}

type RatedDay struct {
	Date     string `json:"date"`
	Students int    `json:"students"`
}

type SheetStudent struct {
	ClientID  int32  `json:"client_id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	// What the app's attendance says of that lesson (present, late, absent), if it was taken.
	Attendance *string      `json:"attendance"`
	Rating     *SheetRating `json:"rating"`
	// Due: this student's rating is one of those that must be given (29.7).
	Due bool `json:"due"`
	// The student's month in this group, with this lesson's rating in it.
	Month SheetMonth `json:"month"`
}

type SheetRating struct {
	Scores
	Comment     string    `json:"comment"`
	TeacherName string    `json:"teacher_name"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type SheetMonth struct {
	Rating  *float64 `json:"rating"`
	Ratings int      `json:"ratings"`
}

// teaches checks the group exists and is the teacher's.
func (s *Service) teaches(ctx context.Context, q *ratingdb.Queries, teacher, group int32, today time.Time) (ratingdb.GetGroupRow, error) {
	g, err := q.GetGroup(ctx, group)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	if err != nil {
		return g, err
	}
	ok, err := q.TeachesGroup(ctx, ratingdb.TeachesGroupParams{GroupID: group, TeacherID: teacher, Today: date(today)})
	if err != nil {
		return g, err
	}
	if !ok {
		return g, ErrForbidden
	}
	return g, nil
}

// closes is the last day a lesson can be rated or changed: the Sunday of its
// week, or editDays after the lesson where that is later.
func closes(day time.Time, editDays int) time.Time {
	sunday, later := monday(day).AddDate(0, 0, 6), day.AddDate(0, 0, editDays)
	if later.After(sunday) {
		return later
	}
	return sunday
}

// open: a lesson can be rated from its day until the day it closes, never before.
func open(day, today time.Time, editDays int) bool {
	return !day.After(today) && !today.After(closes(day, editDays))
}

// Sheet reads a group's lesson for its teacher. day and today are dates (midnight UTC).
func (s *Service) Sheet(ctx context.Context, teacher, group int32, day, today time.Time) (Sheet, error) {
	q := ratingdb.New(s.pool)
	g, err := s.teaches(ctx, q, teacher, group, today)
	if err != nil {
		return Sheet{}, err
	}
	cfg, err := s.settings(ctx)
	if err != nil {
		return Sheet{}, err
	}
	from := today.AddDate(0, 0, -WindowDays)
	// The calendar from the Monday before the earliest day asked about, to today.
	first := from
	if day.Before(first) {
		first = day
	}
	cal, err := s.calendar(ctx, q, group, monday(first), today.AddDate(0, 0, 7))
	if err != nil {
		return Sheet{}, err
	}
	var out Sheet
	out.Group.ID, out.Group.Name = g.ID, g.Name
	out.Date = day.Format(dayLayout)
	out.Lesson = cal.lesson(day)
	out.Editable = out.Lesson && open(day, today, cfg.EditDays)
	out.ClosesOn = closes(day, cfg.EditDays).Format(dayLayout)
	out.Rules = cfg.rules()
	out.Window.From, out.Window.To = from.Format(dayLayout), today.Format(dayLayout)
	out.LessonDays = []string{}
	for d := from; !d.After(today); d = d.AddDate(0, 0, 1) {
		if cal.lesson(d) {
			out.LessonDays = append(out.LessonDays, d.Format(dayLayout))
		}
	}
	// What is due for today's lesson exists from the moment its teacher looks.
	required, err := q.IsRequired(ctx, group)
	if err != nil {
		return Sheet{}, err
	}
	// (In a week that is rated as a whole no lesson is due by itself, 29.12.)
	out.Required = required && out.Lesson && !cfg.weekly(day) && cal.mandatory(day, cfg.RequiredPerWeek)
	if out.Required && day.Equal(today) {
		if _, err := s.prepareGroup(ctx, q, group, cal, today, cfg); err != nil {
			return Sheet{}, err
		}
	}
	dueIDs, err := q.DayObligations(ctx, ratingdb.DayObligationsParams{GroupID: group, LessonDate: date(day)})
	if err != nil {
		return Sheet{}, err
	}
	due := map[int32]bool{}
	for _, id := range dueIDs {
		due[id] = true
	}
	rated, err := q.RatedDays(ctx, ratingdb.RatedDaysParams{GroupID: group, Since: date(today.AddDate(0, 0, -ratedDaysBack)), Until: date(today.AddDate(0, 0, 1))})
	if err != nil {
		return Sheet{}, err
	}
	out.RatedDays = make([]RatedDay, 0, len(rated))
	for _, r := range rated {
		out.RatedDays = append(out.RatedDays, RatedDay{Date: r.LessonDate.Time.Format(dayLayout), Students: int(r.Students)})
	}

	roster, err := q.Roster(ctx, ratingdb.RosterParams{GroupID: group, Today: date(today)})
	if err != nil {
		return Sheet{}, err
	}
	ratings, err := q.DayRatings(ctx, ratingdb.DayRatingsParams{GroupID: group, LessonDate: date(day)})
	if err != nil {
		return Sheet{}, err
	}
	byStudent := map[int32]ratingdb.DayRatingsRow{}
	for _, r := range ratings {
		byStudent[r.StudentClientID] = r
	}
	marks, err := q.DayAttendance(ctx, ratingdb.DayAttendanceParams{GroupID: group, LessonDate: date(day)})
	if err != nil {
		return Sheet{}, err
	}
	state := map[int32]string{}
	for _, m := range marks {
		if m.State != "pending" {
			state[m.StudentClientID] = m.State
		}
	}
	// The month's figures, fresh: the teacher has just saved.
	month := MonthOf(day)
	rows, err := q.SpanRatings(ctx, ratingdb.SpanRatingsParams{Since: date(month), Until: date(month.AddDate(0, 1, 0))})
	if err != nil {
		return Sheet{}, err
	}
	b := compute(rows, cfg, nil)
	out.Students = make([]SheetStudent, 0, len(roster))
	for _, st := range roster {
		sv := SheetStudent{ClientID: st.ClientID, FirstName: st.FirstName, LastName: st.LastName, Due: due[st.ClientID]}
		if a, ok := state[st.ClientID]; ok {
			sv.Attendance = &a
		}
		if r, ok := byStudent[st.ClientID]; ok {
			sv.Rating = &SheetRating{Scores: scoresOf(r.Homework, r.Progress, r.Activity, r.Attendance, r.Behavior), Comment: r.Comment, TeacherName: strings.TrimSpace(r.TeacherFirst + " " + r.TeacherLast), UpdatedAt: r.UpdatedAt.Time.UTC()}
		}
		if gs := b.groups[[2]int32{st.ClientID, group}]; gs != nil {
			v := round2(gs.value)
			sv.Month = SheetMonth{Rating: &v, Ratings: gs.count}
		}
		out.Students = append(out.Students, sv)
	}
	return out, nil
}

// ratable: the day is a lesson of the group's and still open. ErrClosed or ErrNotLesson otherwise.
func (s *Service) ratable(ctx context.Context, q *ratingdb.Queries, group int32, day, today time.Time) error {
	cfg, err := s.settings(ctx)
	if err != nil {
		return err
	}
	if !open(day, today, cfg.EditDays) {
		return ErrClosed
	}
	cal, err := s.calendar(ctx, q, group, day, day)
	if err != nil {
		return err
	}
	if !cal.lesson(day) {
		return ErrNotLesson
	}
	return nil
}

// Input is one student's rating from the teacher.
type Input struct {
	ClientID int32 `json:"client_id"`
	Scores
	Comment string `json:"comment"`
}

var criteria = [5]string{"homework", "progress", "activity", "attendance", "behavior"}

// Save writes a lesson's ratings (new ones and changed ones) and returns the
// sheet. A student rated for the first time for that lesson is told.
func (s *Service) Save(ctx context.Context, teacher, group int32, day, today time.Time, in []Input) (Sheet, error) {
	q := ratingdb.New(s.pool)
	g, err := s.teaches(ctx, q, teacher, group, today)
	if err != nil {
		return Sheet{}, err
	}
	if err := s.ratable(ctx, q, group, day, today); err != nil {
		return Sheet{}, err
	}
	if len(in) == 0 {
		return Sheet{}, &InputError{"no ratings to save"}
	}
	roster, err := q.Roster(ctx, ratingdb.RosterParams{GroupID: group, Today: date(today)})
	if err != nil {
		return Sheet{}, err
	}
	inGroup := map[int32]bool{}
	for _, st := range roster {
		inGroup[st.ClientID] = true
	}
	params := make([]ratingdb.UpsertRatingParams, 0, len(in))
	means := make([]float64, 0, len(in))
	seen := map[int32]bool{}
	for _, r := range in {
		if !inGroup[r.ClientID] {
			return Sheet{}, &InputError{fmt.Sprintf("student %d is not in this group", r.ClientID)}
		}
		if seen[r.ClientID] {
			return Sheet{}, &InputError{fmt.Sprintf("student %d is rated twice", r.ClientID)}
		}
		seen[r.ClientID] = true
		var h [5]int16
		for i, v := range r.list() {
			x, ok := halves(v)
			if !ok {
				return Sheet{}, &InputError{fmt.Sprintf("%s is 0 to 10, in halves", criteria[i])}
			}
			h[i] = x
		}
		comment := cleanText(r.Comment)
		if utf8.RuneCountInString(comment) > CommentMax {
			return Sheet{}, &InputError{fmt.Sprintf("a comment is at most %d characters", CommentMax)}
		}
		params = append(params, ratingdb.UpsertRatingParams{GroupID: group, StudentClientID: r.ClientID, LessonDate: date(day), TeacherID: teacher, Homework: h[0], Progress: h[1], Activity: h[2], Attendance: h[3], Behavior: h[4], Comment: comment})
		means = append(means, r.Mean())
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Sheet{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op once committed
	qtx := q.WithTx(tx)
	for i, p := range params {
		created, err := qtx.UpsertRating(ctx, p)
		if err != nil {
			return Sheet{}, err
		}
		if !created {
			continue
		}
		if err := qtx.InsertNotification(ctx, ratingdb.InsertNotificationParams{
			PersonID: p.StudentClientID, Title: "New rating: " + g.Name,
			Body: fmt.Sprintf("Your teacher rated the lesson of %s: %s of 10.", day.Format("2 Jan"), trim(means[i])),
		}); err != nil {
			return Sheet{}, err
		}
		// Their parents too, on the phones that hold the child's code (spec 39.6).
		if err := push.TellParentsRating(ctx, tx, p.StudentClientID, group, g.Name, day, trim(means[i])); err != nil {
			return Sheet{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Sheet{}, err
	}
	s.forget()
	return s.Sheet(ctx, teacher, group, day, today)
}

// trim is 8.4 or 9: a mean without trailing zeros.
func trim(x float64) string {
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", x), "0"), ".")
}

// Remove takes back one student's rating for a lesson, while it can still be
// changed. ErrNotFound if there was none.
func (s *Service) Remove(ctx context.Context, teacher, group int32, day, today time.Time, student int32) error {
	q := ratingdb.New(s.pool)
	if _, err := s.teaches(ctx, q, teacher, group, today); err != nil {
		return err
	}
	if err := s.ratable(ctx, q, group, day, today); err != nil {
		return err
	}
	n, err := q.DeleteRating(ctx, ratingdb.DeleteRatingParams{GroupID: group, StudentClientID: student, LessonDate: date(day)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	s.forget()
	return nil
}
