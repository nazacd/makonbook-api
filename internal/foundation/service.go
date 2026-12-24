package foundation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/ratelimit"
)

// FreeLessons is how many lessons a registered (free) student may open; the
// rest of the map shows, locked as enrolled_only (D62).
const FreeLessons = 3

// Errors of the service; the handler maps them to codes.
var (
	ErrNotFound     = errors.New("not found")
	ErrEnrolledOnly = errors.New("this lesson is open to enrolled students only")
	ErrNoCourse     = errors.New("this course has not been imported")
)

// Service serves the live version of every course.
type Service struct {
	pool     *pgxpool.Pool
	mu       sync.Mutex
	cache    map[string]*liveCourse // each course's live version's route, kept until a new version is imported
	loc      *time.Location
	marker   *marker.Client
	xp       func(context.Context, gamification.Event) int32
	logos    []LogoSource // the stops' logos, in order (WithLogos)
	now      func() time.Time
	notifier alert.Notifier // the admins' chat: large jumps (WithNotifier); nil: nobody
	adminURL string
	// explainer is Mako on homework mistakes (WithExplainer); nil: off.
	explainer Explainer
	// limiter counts each person's checks that reach the marker
	// (MarkerCallsPerMinute), previews their previews (PreviewsPerMinute).
	limiter, previews *ratelimit.Limiter
}

// NewService returns the course service: no marker (practice answers 503
// marker_unavailable, but for the fast path), no XP, school time in
// Asia/Tashkent.
func NewService(pool *pgxpool.Pool) *Service {
	loc, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		loc = time.FixedZone("UZT", 5*60*60)
	}
	return &Service{pool: pool, loc: loc, now: time.Now, limiter: ratelimit.New(MarkerCallsPerMinute, time.Minute),
		previews: ratelimit.New(PreviewsPerMinute, time.Minute), cache: map[string]*liveCourse{}}
}

// WithMarker marks answers with the marker (FOUNDATION_MARKER_URL).
func (s *Service) WithMarker(m *marker.Client) *Service { s.marker = m; return s }

// WithXP awards XP for finished practice (spec 27): xp records an event and
// returns the XP it added (gamification's HookAwarded).
func (s *Service) WithXP(xp func(context.Context, gamification.Event) int32) *Service {
	s.xp = xp
	return s
}

// WithLocation sets the school's time zone (its dates: today, lesson days).
func (s *Service) WithLocation(loc *time.Location) *Service {
	if loc != nil {
		s.loc = loc
	}
	return s
}

// today is the school date, as midnight UTC (how dates are kept).
func (s *Service) today() time.Time {
	y, m, d := s.now().In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Who is the person asking.
type Who struct {
	Kind       string // people.KindStudent or people.KindTeacher
	ID         int32
	Registered bool // a student who signed up themselves (a free account)
}

// route is what foundation_versions.course holds: the course as a route.
type route struct {
	Course    CourseInfo        `json:"course"`
	Countries []Country         `json:"countries"`
	Units     []Unit            `json:"units"`
	Tests     []Test            `json:"tests"`
	Lessons   []lessonSummary   `json:"lessons"`
	Macros    map[string]string `json:"macros"`
}

// lessonSummary is a lesson as the map shows it.
type lessonSummary struct {
	ID      string `json:"id"`
	Number  int    `json:"number"`
	Unit    string `json:"unit"`
	Title   string `json:"title"`
	Minutes int    `json:"minutes"`
	Status  string `json:"status"`
}

type liveCourse struct {
	id      string // the course's API id
	version int32
	route   route
	metas   map[string]meta // every lesson's plan, by id
	lessons map[string]int  // lesson id → its index in route.Lessons
	// reserved are the exercises the course names anywhere: every lesson's
	// practice lists, worked examples and "your turn", every checkpoint and
	// month test. Retakes and extra practice never draw them.
	reserved map[string]bool
}

// reserve lists the exercises the course names (liveCourse.reserved).
func (lc *liveCourse) reserve() {
	lc.reserved = map[string]bool{}
	add := func(ids []string) {
		for _, id := range ids {
			lc.reserved[id] = true
		}
	}
	for _, m := range lc.metas {
		pr := m.Practice
		add(pr.WarmUp)
		add(pr.Classwork)
		add(pr.HomeworkCore)
		add(pr.HomeworkExtra)
		add(pr.LevelCheck.Items)
		for _, st := range m.Steps {
			add(st.Examples)
			add(st.Try)
		}
	}
	for _, u := range lc.route.Units {
		add(u.Checkpoint.Items)
	}
	for _, t := range lc.route.Tests {
		add(t.Items)
	}
}

// lesson is the plan of a lesson of the live version.
func (lc *liveCourse) lesson(id string) (lessonSummary, meta, bool) {
	i, ok := lc.lessons[id]
	if !ok {
		return lessonSummary{}, meta{}, false
	}
	return lc.route.Lessons[i], lc.metas[id], true
}

func (lc *liveCourse) unit(id string) (Unit, bool) {
	for _, u := range lc.route.Units {
		if u.ID == id {
			return u, true
		}
	}
	return Unit{}, false
}

func (lc *liveCourse) test(id string) (Test, bool) {
	for _, t := range lc.route.Tests {
		if t.ID == id {
			return t, true
		}
	}
	return Test{}, false
}

// Imported is the result of an import.
type Imported struct {
	Course                  string // the course's API id
	Version                 int32
	Changed                 bool // a new version; false: the same package as the live one
	Lessons, Items, Figures int
}

// Import stores the package as a new version of its course (course.subject
// and course.level), all or nothing, unless it is that course's live version
// already. Versions are numbered across courses. Validate's problems come
// back as *InvalidError.
func (s *Service) Import(ctx context.Context, p *Package, opts ImportOptions) (Imported, error) {
	if problems := p.Validate(opts); len(problems) > 0 {
		return Imported{}, &InvalidError{problems}
	}
	def, _ := p.Def()
	out := Imported{Course: def.ID, Lessons: len(p.Lessons), Items: len(p.Items), Figures: len(p.Figures)}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK TABLE foundation_versions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return out, err
	}
	q := foundationdb.New(tx)
	latest, err := q.LatestVersion(ctx, def.ID)
	switch {
	case err == nil && latest.PackageHash == p.Hash:
		out.Version = latest.Version
		return out, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return out, err
	}
	top, err := q.MaxVersion(ctx)
	if err != nil {
		return out, err
	}
	out.Version, out.Changed = top+1, true
	if err := insertPackage(ctx, q, def.ID, out.Version, p); err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	s.mu.Lock()
	delete(s.cache, def.ID)
	s.mu.Unlock()
	return out, nil
}

func insertPackage(ctx context.Context, q *foundationdb.Queries, course string, v int32, p *Package) error {
	r := route{Course: p.Course, Countries: p.Countries, Units: p.Units, Tests: p.Tests, Macros: p.Macros}
	for _, l := range p.Lessons {
		r.Lessons = append(r.Lessons, lessonSummary{ID: l.ID, Number: l.Number, Unit: l.Unit, Title: l.Title, Minutes: l.Minutes, Status: l.Status})
	}
	routeJSON, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var date pgtype.Timestamptz
	if t, err := time.Parse(time.RFC3339, p.Built.CommitDate); err == nil {
		date = pgtype.Timestamptz{Time: t, Valid: true}
	}
	if err := q.InsertVersion(ctx, foundationdb.InsertVersionParams{
		Version: v, CourseID: course, PackageHash: p.Hash, GitCommit: p.Built.Commit, CommitDate: date, Dirty: p.Built.Dirty, Course: routeJSON,
	}); err != nil {
		return err
	}
	lessons := make([]foundationdb.InsertLessonsParams, 0, len(p.Lessons))
	for _, l := range p.Lessons {
		meta, err := json.Marshal(lessonMeta(l))
		if err != nil {
			return err
		}
		reveal, err := json.Marshal(l.Reveal)
		if err != nil {
			return err
		}
		lessons = append(lessons, foundationdb.InsertLessonsParams{
			Version: v, LessonID: l.ID, Number: int16(l.Number), Status: l.Status, //nolint:gosec // validated: 1…n
			Meta: meta, Content: l.Content, Reveal: reveal, Teacher: l.Teacher,
		})
	}
	if _, err := q.InsertLessons(ctx, lessons); err != nil {
		return fmt.Errorf("lessons: %w", err)
	}
	items := make([]foundationdb.InsertItemsParams, 0, len(p.Items))
	for _, id := range sortedKeys(p.Items) {
		it := p.Items[id]
		student, err := json.Marshal(it.ItemStudent)
		if err != nil {
			return err
		}
		answer, err := json.Marshal(it.answer())
		if err != nil {
			return err
		}
		row := foundationdb.InsertItemsParams{Version: v, ItemID: id, SetID: it.Set, Student: student, Reveal: answer, Sym: it.Sym,
			ChoiceKey: pgtype.Text{String: it.Key, Valid: it.Key != ""}, Accepted: it.Accepted}
		if len(it.Fast) > 0 {
			if row.Fast, err = json.Marshal(it.Fast); err != nil {
				return err
			}
		}
		if it.Lesson != "" {
			row.LessonID = pgtype.Text{String: it.Lesson, Valid: true}
			row.Step = pgtype.Int2{Int16: int16(it.Step), Valid: it.Step > 0} //nolint:gosec // a step number
		}
		if it.Note != "" {
			row.Note = pgtype.Text{String: it.Note, Valid: true}
		}
		items = append(items, row)
	}
	if _, err := q.InsertItems(ctx, items); err != nil {
		return fmt.Errorf("items: %w", err)
	}
	sets := make([]foundationdb.InsertSetsParams, 0, len(p.Sets))
	for _, id := range sortedKeys(p.Sets) {
		sets = append(sets, foundationdb.InsertSetsParams{Version: v, SetID: id, Data: p.Sets[id]})
	}
	if _, err := q.InsertSets(ctx, sets); err != nil {
		return fmt.Errorf("sets: %w", err)
	}
	figures := make([]foundationdb.InsertFiguresParams, 0, len(p.Figures))
	for _, path := range sortedKeys(p.Figures) {
		figures = append(figures, foundationdb.InsertFiguresParams{Version: v, Path: path, Body: p.Figures[path]})
	}
	if _, err := q.InsertFigures(ctx, figures); err != nil {
		return fmt.Errorf("figures: %w", err)
	}
	passages := make([]foundationdb.InsertPassagesParams, 0, len(p.Passages))
	for _, id := range sortedKeys(p.Passages) {
		passages = append(passages, foundationdb.InsertPassagesParams{Version: v, PassageID: id, Data: p.Passages[id]})
	}
	if _, err := q.InsertPassages(ctx, passages); err != nil {
		return fmt.Errorf("passages: %w", err)
	}
	return nil
}

// meta is a lesson's plan: everything of the outline but the written lesson.
type meta struct {
	ID            string   `json:"id"`
	Number        int      `json:"number"`
	Unit          string   `json:"unit"`
	Week          int      `json:"week"`
	Title         string   `json:"title"`
	Minutes       int      `json:"minutes"`
	Pace          string   `json:"pace"`
	Status        string   `json:"status"`
	SATSkills     []string `json:"sat_skills"`
	Prerequisites []string `json:"prerequisites"`
	Objectives    []string `json:"objectives"`
	Steps         []Step   `json:"steps"`
	Practice      Practice `json:"practice"`
}

func lessonMeta(l Lesson) meta {
	return meta{ID: l.ID, Number: l.Number, Unit: l.Unit, Week: l.Week, Title: l.Title, Minutes: l.Minutes, Pace: l.Pace,
		Status: l.Status, SATSkills: l.SATSkills, Prerequisites: l.Prerequisites, Objectives: l.Objectives,
		Steps: l.Steps, Practice: l.Practice}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// live returns a course's live version's route (cached): ErrNotFound for
// an id that is no course of the registry, ErrNoCourse before its import.
func (s *Service) live(ctx context.Context, course string) (*liveCourse, error) {
	if _, ok := CourseByID(course); !ok {
		return nil, ErrNotFound
	}
	q := foundationdb.New(s.pool)
	v, err := q.LatestVersionNumber(ctx, course)
	if err != nil {
		return nil, err
	}
	if v == 0 {
		return nil, ErrNoCourse
	}
	s.mu.Lock()
	cached := s.cache[course]
	s.mu.Unlock()
	if cached != nil && cached.version == v {
		return cached, nil
	}
	row, err := q.LatestVersion(ctx, course)
	if err != nil {
		return nil, err
	}
	lc := &liveCourse{id: course, version: row.Version, metas: map[string]meta{}, lessons: map[string]int{}}
	if err := json.Unmarshal(row.Course, &lc.route); err != nil {
		return nil, fmt.Errorf("foundation version %d: %w", row.Version, err)
	}
	for i, l := range lc.route.Lessons {
		lc.lessons[l.ID] = i
	}
	metas, err := q.LessonMetas(ctx, row.Version)
	if err != nil {
		return nil, err
	}
	for _, m := range metas {
		var x meta
		if err := json.Unmarshal(m.Meta, &x); err != nil {
			return nil, fmt.Errorf("foundation version %d, lesson %s: %w", row.Version, m.LessonID, err)
		}
		lc.metas[m.LessonID] = x
	}
	lc.reserve()
	s.mu.Lock()
	s.cache[course] = lc
	s.mu.Unlock()
	return lc, nil
}

// Lesson states on the map.
const (
	StateOpen   = "open"
	StateLocked = "locked"
	// LockEnrolledOnly: a free account's limit; the lesson opens once the student enrols.
	LockEnrolledOnly = "enrolled_only"
)

// Map is the course as a route for who.
type Map struct {
	Course      CourseView `json:"course"`
	Version     int32      `json:"version"`
	FreeLessons *int       `json:"free_lessons"` // a free account's open lessons; null for everyone else
	// GroupLesson is the furthest lesson the student's group of the course
	// has started (the lesson flow, spec 42.3); null without one (and for
	// teachers).
	GroupLesson *int `json:"group_lesson"`
	// DoneLessons: how many lessons the student has done; null for teachers.
	DoneLessons *int `json:"done_lessons"`
	// Yours: the course is the student's own, as the old roadmap was (a
	// group of the course, or its subject and level chosen in onboarding;
	// spec 41.5); false for teachers. GroupName is that group's, or null.
	Yours     bool              `json:"yours"`
	GroupName *string           `json:"group_name"`
	Countries []CountryView     `json:"countries"`
	Units     []UnitView        `json:"units"`
	Tests     []TestView        `json:"tests"`
	Macros    map[string]string `json:"macros"`
}

// CourseView is the course's head.
type CourseView struct {
	ID             string   `json:"id"`
	Subject        string   `json:"subject"`
	Level          string   `json:"level"`
	Title          string   `json:"title"`
	Weeks          int      `json:"weeks"`
	LessonsPerWeek int      `json:"lessons_per_week"`
	Lessons        int      `json:"lessons"`
	Units          int      `json:"units"`
	Books          []string `json:"books"`
}

// CountryView is a country of the route, with its flag code.
type CountryView struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Code  *string  `json:"code"`
	Units []string `json:"units"`
}

// UnitView is a stop and its lessons.
type UnitView struct {
	ID         string        `json:"id"`
	Number     int           `json:"number"`
	Week       int           `json:"week"`
	Month      int           `json:"month"`
	Title      string        `json:"title"`
	Summary    string        `json:"summary"`
	Stop       StopView      `json:"stop"`
	Lessons    []LessonEntry `json:"lessons"`
	Checkpoint CheckView     `json:"checkpoint"`
}

// StopView is a unit's university with its logo: where the API serves it,
// or null when it has none (spec 41.3, logos.go).
type StopView struct {
	Stop
	LogoURL *string `json:"logo_url"`
}

// LessonEntry is a lesson on the map: done, open or locked (enrolled_only,
// previous_lesson, not_started), and the student's progress in it (null for
// teachers). GroupState is the lesson's in the student's group's flow (null
// without a group of the course); ExtraStops are the group's extra stops
// after it.
type LessonEntry struct {
	ID         string           `json:"id"`
	Number     int              `json:"number"`
	Title      string           `json:"title"`
	Minutes    int              `json:"minutes"`
	State      string           `json:"state"`
	Lock       *string          `json:"lock"`
	Progress   *LessonProgress  `json:"progress"`
	GroupState *string          `json:"group_state"`
	ExtraStops []ExtraStopEntry `json:"extra_stops"`
	// TaughtOutside: the student's group was taught it outside the app (its
	// lesson was set past it): they may read and practise it, owe nothing
	// there, and it counts as done for them (done_lessons, the course finished).
	TaughtOutside bool `json:"taught_outside"`
}

// ExtraStopEntry is an extra stop of the student's group on the map.
type ExtraStopEntry struct {
	ID         string             `json:"id"`
	Number     int                `json:"number"` // after its lesson: 1, 2…
	Title      string             `json:"title"`
	State      string             `json:"state"` // open, locked, done
	Lock       *string            `json:"lock"`
	GroupState string             `json:"group_state"`
	Progress   *ExtraStopProgress `json:"progress"`
}

// CheckView is a checkpoint or a test without its exercises, with the
// student's progress in it (null for teachers).
type CheckView struct {
	Questions        int            `json:"questions"`
	PassPercent      int            `json:"pass_percent"`
	TimeLimitMinutes int            `json:"time_limit_minutes"`
	Progress         *CheckProgress `json:"progress"`
}

// TestView is a month test on the map.
type TestView struct {
	ID          string `json:"id"`
	Month       int    `json:"month"`
	AfterLesson string `json:"after_lesson"`
	CheckView
}

// countryCodes maps the route's country ids to ISO 3166-1 alpha-2 codes.
var countryCodes = map[string]string{
	"uzbekistan": "uz", "kazakhstan": "kz", "china": "cn", "south-korea": "kr", "japan": "jp",
	"hong-kong-china": "hk", "singapore": "sg",
}

func percent(pass float64) int { return int(pass*100 + 0.5) }

// Live says whether a version of a course is imported (and so, with
// FOUNDATION_V2 on, served in place of its old roadmap: spec 41.5).
func (s *Service) Live(ctx context.Context, course string) (bool, error) {
	v, err := foundationdb.New(s.pool).LatestVersionNumber(ctx, course)
	return v > 0, err
}

// LiveCourses are the courses with a version imported, math first, then by
// level.
func (s *Service) LiveCourses(ctx context.Context) ([]CourseDef, error) {
	rows, err := foundationdb.New(s.pool).LiveCourses(ctx)
	if err != nil {
		return nil, err
	}
	var out []CourseDef
	for _, r := range rows {
		if c, ok := CourseByID(r.CourseID); ok {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b CourseDef) int { return courseOrder(a.ID) - courseOrder(b.ID) })
	return out, nil
}

// Hidden are the old roadmaps that live courses replace (roadmap.WithHidden,
// spec 41.5).
func (s *Service) Hidden(ctx context.Context) ([]string, error) {
	live, err := s.LiveCourses(ctx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, c := range live {
		out = append(out, c.OldID)
	}
	return out, nil
}

// Map is a course for who: every unit and lesson (with the group's extra
// stops), done, open or locked, with the student's progress.
func (s *Service) Map(ctx context.Context, who Who, course string) (*Map, error) {
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, err
	}
	logos, err := s.logoIndexes(ctx)
	if err != nil {
		return nil, err
	}
	r := lc.route
	m := &Map{
		Course: CourseView{ID: lc.id, Subject: r.Course.Subject, Level: r.Course.Level, Title: r.Course.Title,
			Weeks: r.Course.Weeks, LessonsPerWeek: r.Course.LessonsPerWeek, Lessons: r.Course.Lessons, Units: r.Course.Units,
			Books: r.Course.Books},
		Version: lc.version, Macros: r.Macros, Countries: []CountryView{}, Units: []UnitView{}, Tests: []TestView{},
	}
	if who.Kind == people.KindStudent && who.Registered {
		n := FreeLessons
		m.FreeLessons = &n
	}
	if !st.teacher {
		done := st.doneCount()
		m.DoneLessons = &done
		m.Yours, m.GroupName = st.yours, st.group
		if st.gate != nil && st.gate.furthest > 0 {
			g := st.gate.furthest
			m.GroupLesson = &g
		}
	}
	for _, c := range r.Countries {
		cv := CountryView{ID: c.ID, Name: c.Name, Units: c.Units}
		if code, ok := countryCodes[c.ID]; ok {
			cv.Code = &code
		}
		m.Countries = append(m.Countries, cv)
	}
	byID := map[string]lessonSummary{}
	for _, l := range r.Lessons {
		byID[l.ID] = l
	}
	for _, u := range r.Units {
		uv := UnitView{ID: u.ID, Number: u.Number, Week: u.Week, Month: u.Month, Title: u.Title, Summary: u.Summary,
			Stop: StopView{Stop: u.Stop, LogoURL: findLogo(logos, u.Stop.University)}, Lessons: []LessonEntry{},
			Checkpoint: CheckView{Questions: len(u.Checkpoint.Items), PassPercent: percent(u.Checkpoint.Pass),
				TimeLimitMinutes: int(TimeLimit(len(u.Checkpoint.Items)).Minutes()), Progress: st.checkpoints[u.ID]}}
		for _, id := range u.Lessons {
			l := byID[id]
			e := LessonEntry{ID: l.ID, Number: l.Number, Title: l.Title, Minutes: l.Minutes, Progress: st.lessons[l.ID],
				ExtraStops: st.extraStopEntries(l.ID), TaughtOutside: st.taughtOutside(l.ID)}
			state, lock := st.state(l.ID)
			e.State = state
			if lock != "" {
				e.Lock = &lock
			}
			if st.gate != nil {
				gs := st.gate.state[l.ID]
				e.GroupState = &gs
			}
			uv.Lessons = append(uv.Lessons, e)
		}
		m.Units = append(m.Units, uv)
	}
	for _, t := range r.Tests {
		m.Tests = append(m.Tests, TestView{ID: t.ID, Month: t.Month, AfterLesson: t.AfterLesson,
			CheckView: CheckView{Questions: len(t.Items), PassPercent: percent(t.Pass),
				TimeLimitMinutes: int(TimeLimit(len(t.Items)).Minutes()), Progress: st.tests[t.ID]}})
	}
	return m, nil
}

// extraStopEntries are the extra stops of the student's groups after a lesson.
func (st *standing) extraStopEntries(lessonID string) []ExtraStopEntry {
	out := []ExtraStopEntry{}
	if st.gate == nil {
		return out
	}
	for _, p := range st.gate.stops {
		if p.LessonID != lessonID {
			continue
		}
		e := ExtraStopEntry{ID: p.ID, Number: *p.ExtraStop, Title: p.Title, GroupState: st.gate.state[p.ID], Progress: st.stopProgress[p.ID]}
		state, lock := st.stopState(p.ID)
		e.State = state
		if lock != "" {
			e.Lock = &lock
		}
		out = append(out, e)
	}
	return out
}

// LessonDetail is a lesson with everything a reader needs: the plan, the
// written lesson, the exercises it names (as printed), their sets'
// instructions and the figures. For teachers it also holds the teacher's
// notes, the hints and solutions, and every answer.
type LessonDetail struct {
	Version  int32                      `json:"version"`
	Lesson   json.RawMessage            `json:"lesson"` // the plan: steps, practice lists
	Unit     UnitHead                   `json:"unit"`
	Previous *string                    `json:"previous"`
	Next     *string                    `json:"next"`
	Content  json.RawMessage            `json:"content"`
	Items    map[string]ItemView        `json:"items"`
	Sets     map[string]json.RawMessage `json:"sets"`
	Figures  map[string]string          `json:"figures"`
	Passages map[string]json.RawMessage `json:"passages"`
	Macros   map[string]string          `json:"macros"`
	Teacher  json.RawMessage            `json:"teacher,omitempty"`
	Reveal   json.RawMessage            `json:"reveal,omitempty"`
	// For students: the lesson's state (open or done), their progress in
	// it and their attempts at its practice, oldest first.
	State    string          `json:"state"`
	Progress *LessonProgress `json:"progress,omitempty"`
	Attempts []AttemptBrief  `json:"attempts,omitempty"`
}

// UnitHead names a lesson's unit and stop.
type UnitHead struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	Stop   Stop   `json:"stop"`
}

// ItemView is an exercise in a lesson: as printed, with its answer when the
// reader may see it (worked examples for everyone; everything for teachers).
type ItemView struct {
	ItemStudent
	*ItemAnswer
	Note string `json:"note,omitempty"`
}

// Lesson is a lesson of a course for who; teacher adds the teacher's part
// (teachers only).
func (s *Service) Lesson(ctx context.Context, who Who, course, lessonID string, teacher bool) (*LessonDetail, error) {
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(lc.route.Lessons, func(l lessonSummary) bool { return l.ID == lessonID })
	if idx < 0 {
		return nil, ErrNotFound
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, err
	}
	state, _ := st.state(lessonID)
	if state == StateLocked && !teacher {
		return nil, lockError(st, lessonID)
	}
	q := foundationdb.New(s.pool)
	row, err := q.Lesson(ctx, foundationdb.LessonParams{Version: lc.version, LessonID: lessonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var m meta
	if err := json.Unmarshal(row.Meta, &m); err != nil {
		return nil, fmt.Errorf("lesson %s: %w", lessonID, err)
	}
	d := &LessonDetail{Version: lc.version, Lesson: row.Meta, Content: row.Content, Macros: lc.route.Macros,
		Items: map[string]ItemView{}, Sets: map[string]json.RawMessage{}, Figures: map[string]string{}, Passages: map[string]json.RawMessage{}}
	if teacher {
		d.Teacher, d.Reveal = row.Teacher, row.Reveal
	}
	d.State = state
	if !st.teacher {
		d.Progress = st.lessons[lessonID]
		d.Attempts = []AttemptBrief{}
		for _, a := range st.attempts {
			if a.Place == lessonID && slices.Contains(LessonKinds, a.Kind) {
				d.Attempts = append(d.Attempts, brief(a))
			}
		}
	}
	if idx > 0 {
		d.Previous = &lc.route.Lessons[idx-1].ID
	}
	if idx+1 < len(lc.route.Lessons) {
		d.Next = &lc.route.Lessons[idx+1].ID
	}
	for _, u := range lc.route.Units {
		if u.ID == m.Unit {
			d.Unit = UnitHead{ID: u.ID, Number: u.Number, Title: u.Title, Stop: u.Stop}
		}
	}
	examples := map[string]bool{}
	var ids []string
	for _, st := range m.Steps {
		for _, id := range st.Examples {
			examples[id] = true
		}
		ids = append(ids, st.Examples...)
		ids = append(ids, st.Try...)
	}
	pr := m.Practice
	for _, list := range [][]string{pr.WarmUp, pr.Classwork, pr.HomeworkCore, pr.HomeworkExtra, pr.LevelCheck.Items} {
		ids = append(ids, list...)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	rows, err := q.Items(ctx, foundationdb.ItemsParams{Version: lc.version, Ids: ids})
	if err != nil {
		return nil, err
	}
	figures := figureRefs(row.Content)
	setIDs := []string{}
	var passages []string
	for _, r := range rows {
		var v ItemView
		if err := json.Unmarshal(r.Student, &v.ItemStudent); err != nil {
			return nil, fmt.Errorf("item %s: %w", r.ItemID, err)
		}
		if teacher || examples[r.ItemID] {
			var a ItemAnswer
			if err := json.Unmarshal(r.Reveal, &a); err != nil {
				return nil, fmt.Errorf("item %s: %w", r.ItemID, err)
			}
			v.ItemAnswer = &a
		}
		if teacher && r.Note.Valid {
			v.Note = r.Note.String
		}
		figures = append(figures, itemFigures(v.ItemStudent, v.ItemAnswer)...)
		if v.Passage != "" {
			passages = append(passages, v.Passage)
		}
		setIDs = append(setIDs, v.Set)
		d.Items[r.ItemID] = v
	}
	slices.Sort(setIDs)
	sets, err := q.Sets(ctx, foundationdb.SetsParams{Version: lc.version, Ids: slices.Compact(setIDs)})
	if err != nil {
		return nil, err
	}
	for _, r := range sets {
		d.Sets[r.SetID] = r.Data
	}
	slices.Sort(figures)
	figs, err := q.Figures(ctx, foundationdb.FiguresParams{Version: lc.version, Paths: slices.Compact(figures)})
	if err != nil {
		return nil, err
	}
	for _, r := range figs {
		d.Figures[r.Path] = r.Body
	}
	if err := fillPassages(ctx, q, lc.version, passages, d.Passages); err != nil {
		return nil, err
	}
	return d, nil
}

// Reveal is a "your turn" exercise's hint, solution and answer.
type Reveal struct {
	Item     string          `json:"item"`
	Hint     *string         `json:"hint"`
	Solution json.RawMessage `json:"solution"`
	ItemAnswer
	AnswerFigureSVG *string `json:"answer_figure_svg"`
}

// Reveal gives a "your turn" exercise of a lesson its hint, solution and
// answer: a student asks for them in the reader.
func (s *Service) Reveal(ctx context.Context, who Who, course, lessonID, itemID string) (*Reveal, error) {
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(lc.route.Lessons, func(l lessonSummary) bool { return l.ID == lessonID })
	if idx < 0 {
		return nil, ErrNotFound
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		return nil, err
	}
	if !st.open(lessonID) {
		return nil, lockError(st, lessonID)
	}
	q := foundationdb.New(s.pool)
	row, err := q.Lesson(ctx, foundationdb.LessonParams{Version: lc.version, LessonID: lessonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var all map[string]struct {
		Hint     *string         `json:"hint"`
		Solution json.RawMessage `json:"solution"`
	}
	if err := json.Unmarshal(row.Reveal, &all); err != nil {
		return nil, fmt.Errorf("lesson %s: %w", lessonID, err)
	}
	x, ok := all[itemID]
	if !ok {
		return nil, ErrNotFound
	}
	items, err := q.Items(ctx, foundationdb.ItemsParams{Version: lc.version, Ids: []string{itemID}})
	if err != nil {
		return nil, err
	}
	if len(items) != 1 {
		return nil, ErrNotFound
	}
	out := &Reveal{Item: itemID, Hint: x.Hint, Solution: x.Solution}
	if err := json.Unmarshal(items[0].Reveal, &out.ItemAnswer); err != nil {
		return nil, fmt.Errorf("item %s: %w", itemID, err)
	}
	if out.AnswerFigure != "" {
		figs, err := q.Figures(ctx, foundationdb.FiguresParams{Version: lc.version, Paths: []string{out.AnswerFigure}})
		if err != nil {
			return nil, err
		}
		if len(figs) == 1 {
			out.AnswerFigureSVG = &figs[0].Body
		}
	}
	return out, nil
}

// Versions lists the imported versions, the live one first.
func (s *Service) Versions(ctx context.Context) ([]foundationdb.VersionsRow, error) {
	return foundationdb.New(s.pool).Versions(ctx)
}

// CourseSummary is a live course on a person's list (GET /v1/me/courses).
type CourseSummary struct {
	ID          string  `json:"id"`
	Subject     string  `json:"subject"`
	Level       string  `json:"level"`
	Title       string  `json:"title"`
	Version     int32   `json:"version"`
	Lessons     int     `json:"lessons"`
	Units       int     `json:"units"`
	WebPath     string  `json:"web_path"` // where the web shows it
	Yours       bool    `json:"yours"`
	GroupName   *string `json:"group_name"`
	GroupLesson *int    `json:"group_lesson"`
	DoneLessons *int    `json:"done_lessons"`
	FreeLessons *int    `json:"free_lessons"`
}

// Courses lists the live courses for who, math first, then by level, with
// whose each is and how far the student is.
func (s *Service) Courses(ctx context.Context, who Who) ([]CourseSummary, error) {
	live, err := s.LiveCourses(ctx)
	if err != nil {
		return nil, err
	}
	out := []CourseSummary{}
	for _, c := range live {
		lc, err := s.live(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		st, err := s.standing(ctx, who, lc)
		if err != nil {
			return nil, err
		}
		r := lc.route
		cs := CourseSummary{ID: c.ID, Subject: c.Subject, Level: c.Level, Title: r.Course.Title, Version: lc.version,
			Lessons: len(r.Lessons), Units: len(r.Units), WebPath: webBase(c.ID)}
		if who.Kind == people.KindStudent && who.Registered {
			n := FreeLessons
			cs.FreeLessons = &n
		}
		if !st.teacher {
			done := st.doneCount()
			cs.DoneLessons, cs.Yours, cs.GroupName = &done, st.yours, st.group
			if st.gate != nil && st.gate.furthest > 0 {
				g := st.gate.furthest
				cs.GroupLesson = &g
			}
		}
		out = append(out, cs)
	}
	return out, nil
}
