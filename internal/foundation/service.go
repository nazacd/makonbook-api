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
	"github.com/nazacd/makonbook-api/internal/people"
)

// FreeLessons is how many lessons a registered (free) student may open; the
// rest of the map shows, locked as enrolled_only (D62).
const FreeLessons = 3

// Errors of the service; the handler maps them to codes.
var (
	ErrNotFound     = errors.New("not found")
	ErrEnrolledOnly = errors.New("this lesson is open to enrolled students only")
	ErrNoCourse     = errors.New("the Foundation course has not been imported")
)

// Service serves the live version of the course.
type Service struct {
	pool  *pgxpool.Pool
	mu    sync.Mutex
	cache *liveCourse // the live version's route, kept until a new version is imported
}

// NewService returns the course service.
func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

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
	version int32
	route   route
}

// Imported is the result of an import.
type Imported struct {
	Version                 int32
	Changed                 bool // a new version; false: the same package as the live one
	Lessons, Items, Figures int
}

// Import stores the package as a new version, all or nothing, unless it is
// the live version already. Validate's problems come back as *InvalidError.
func (s *Service) Import(ctx context.Context, p *Package, opts ImportOptions) (Imported, error) {
	if problems := p.Validate(opts); len(problems) > 0 {
		return Imported{}, &InvalidError{problems}
	}
	out := Imported{Lessons: len(p.Lessons), Items: len(p.Items), Figures: len(p.Figures)}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK TABLE foundation_versions IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return out, err
	}
	q := foundationdb.New(tx)
	latest, err := q.LatestVersion(ctx)
	switch {
	case err == nil && latest.PackageHash == p.Hash:
		out.Version = latest.Version
		return out, nil
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return out, err
	}
	out.Version, out.Changed = latest.Version+1, true
	if err := insertPackage(ctx, q, out.Version, p); err != nil {
		return out, err
	}
	if err := tx.Commit(ctx); err != nil {
		return out, err
	}
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
	return out, nil
}

func insertPackage(ctx context.Context, q *foundationdb.Queries, v int32, p *Package) error {
	r := route{Course: p.Course, Countries: p.Countries, Units: p.Units, Tests: p.Tests, Macros: p.Macros}
	for _, l := range p.Lessons {
		r.Lessons = append(r.Lessons, lessonSummary{ID: l.ID, Number: l.Number, Unit: l.Unit, Title: l.Title, Minutes: l.Minutes, Status: l.Status})
	}
	course, err := json.Marshal(r)
	if err != nil {
		return err
	}
	var date pgtype.Timestamptz
	if t, err := time.Parse(time.RFC3339, p.Built.CommitDate); err == nil {
		date = pgtype.Timestamptz{Time: t, Valid: true}
	}
	if err := q.InsertVersion(ctx, foundationdb.InsertVersionParams{
		Version: v, PackageHash: p.Hash, GitCommit: p.Built.Commit, CommitDate: date, Dirty: p.Built.Dirty, Course: course,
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
		row := foundationdb.InsertItemsParams{Version: v, ItemID: id, SetID: it.Set, Student: student, Reveal: answer, Sym: it.Sym}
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

// live returns the live version's route (cached).
func (s *Service) live(ctx context.Context) (*liveCourse, error) {
	q := foundationdb.New(s.pool)
	v, err := q.LatestVersionNumber(ctx)
	if err != nil {
		return nil, err
	}
	if v == 0 {
		return nil, ErrNoCourse
	}
	s.mu.Lock()
	cached := s.cache
	s.mu.Unlock()
	if cached != nil && cached.version == v {
		return cached, nil
	}
	row, err := q.LatestVersion(ctx)
	if err != nil {
		return nil, err
	}
	lc := &liveCourse{version: row.Version}
	if err := json.Unmarshal(row.Course, &lc.route); err != nil {
		return nil, fmt.Errorf("foundation version %d: %w", row.Version, err)
	}
	s.mu.Lock()
	s.cache = lc
	s.mu.Unlock()
	return lc, nil
}

// open says whether who may open lesson number n, and why not.
func open(who Who, n int) (bool, string) {
	if who.Kind == people.KindStudent && who.Registered && n > FreeLessons {
		return false, LockEnrolledOnly
	}
	return true, ""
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
	Course      CourseView        `json:"course"`
	Version     int32             `json:"version"`
	FreeLessons *int              `json:"free_lessons"` // a free account's open lessons; null for everyone else
	Countries   []CountryView     `json:"countries"`
	Units       []UnitView        `json:"units"`
	Tests       []TestView        `json:"tests"`
	Macros      map[string]string `json:"macros"`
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
	Stop       Stop          `json:"stop"`
	Lessons    []LessonEntry `json:"lessons"`
	Checkpoint CheckView     `json:"checkpoint"`
}

// LessonEntry is a lesson on the map.
type LessonEntry struct {
	ID      string  `json:"id"`
	Number  int     `json:"number"`
	Title   string  `json:"title"`
	Minutes int     `json:"minutes"`
	State   string  `json:"state"`
	Lock    *string `json:"lock"`
}

// CheckView is a checkpoint or a test without its exercises.
type CheckView struct {
	Questions   int `json:"questions"`
	PassPercent int `json:"pass_percent"`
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

// Map is the course for who: every unit and lesson, open or locked.
func (s *Service) Map(ctx context.Context, who Who) (*Map, error) {
	lc, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	r := lc.route
	m := &Map{
		Course: CourseView{ID: CourseID, Subject: r.Course.Subject, Level: r.Course.Level, Title: r.Course.Title,
			Weeks: r.Course.Weeks, LessonsPerWeek: r.Course.LessonsPerWeek, Lessons: r.Course.Lessons, Units: r.Course.Units,
			Books: r.Course.Books},
		Version: lc.version, Macros: r.Macros, Countries: []CountryView{}, Units: []UnitView{}, Tests: []TestView{},
	}
	if who.Kind == people.KindStudent && who.Registered {
		n := FreeLessons
		m.FreeLessons = &n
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
			Stop: u.Stop, Lessons: []LessonEntry{},
			Checkpoint: CheckView{Questions: len(u.Checkpoint.Items), PassPercent: percent(u.Checkpoint.Pass)}}
		for _, id := range u.Lessons {
			l := byID[id]
			e := LessonEntry{ID: l.ID, Number: l.Number, Title: l.Title, Minutes: l.Minutes, State: StateOpen}
			if ok, why := open(who, l.Number); !ok {
				e.State, e.Lock = StateLocked, &why
			}
			uv.Lessons = append(uv.Lessons, e)
		}
		m.Units = append(m.Units, uv)
	}
	for _, t := range r.Tests {
		m.Tests = append(m.Tests, TestView{ID: t.ID, Month: t.Month, AfterLesson: t.AfterLesson,
			CheckView: CheckView{Questions: len(t.Items), PassPercent: percent(t.Pass)}})
	}
	return m, nil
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
	Macros   map[string]string          `json:"macros"`
	Teacher  json.RawMessage            `json:"teacher,omitempty"`
	Reveal   json.RawMessage            `json:"reveal,omitempty"`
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

// Lesson is a lesson for who; teacher adds the teacher's part (teachers only).
func (s *Service) Lesson(ctx context.Context, who Who, lessonID string, teacher bool) (*LessonDetail, error) {
	lc, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(lc.route.Lessons, func(l lessonSummary) bool { return l.ID == lessonID })
	if idx < 0 {
		return nil, ErrNotFound
	}
	sum := lc.route.Lessons[idx]
	if ok, _ := open(who, sum.Number); !ok {
		return nil, ErrEnrolledOnly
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
		Items: map[string]ItemView{}, Sets: map[string]json.RawMessage{}, Figures: map[string]string{}}
	if teacher {
		d.Teacher, d.Reveal = row.Teacher, row.Reveal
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
			if a.AnswerFigure != "" {
				figures = append(figures, a.AnswerFigure)
			}
		}
		if teacher && r.Note.Valid {
			v.Note = r.Note.String
		}
		if v.Figure != "" {
			figures = append(figures, v.Figure)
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
func (s *Service) Reveal(ctx context.Context, who Who, lessonID, itemID string) (*Reveal, error) {
	lc, err := s.live(ctx)
	if err != nil {
		return nil, err
	}
	idx := slices.IndexFunc(lc.route.Lessons, func(l lessonSummary) bool { return l.ID == lessonID })
	if idx < 0 {
		return nil, ErrNotFound
	}
	if ok, _ := open(who, lc.route.Lessons[idx].Number); !ok {
		return nil, ErrEnrolledOnly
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
