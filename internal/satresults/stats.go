package satresults

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The statistics (spec 37.7): each teacher's students whose scores earn
// points, a student counted once per subject with their latest score (in
// the period looked at; latest.go), the teachers ranked by their points. The points table
// applies when the statistics are read, so changing it changes the past too.
// A subject credited to a place with no teacher (an Online student nobody's
// account sent, spec 37.4) counts for the place and the school, never for a
// teacher. A subject a person split between teachers (spec 37.8) is a top
// score for each of them and for each of their places, with their share of
// the points, and once for the school. Offices left out of the statistics
// (spec 38.5) count nowhere.

// Period narrows the statistics to sittings between From and To (both
// included; zero: open), and to a place (zero: the whole school, as far as
// the admin's branches go).
type Period struct {
	From, To time.Time
	Place    places.Filter
}

// Thresholds are the scores a subject needs to count: each points table's
// first.
type Thresholds struct {
	Math    int `json:"math"`
	English int `json:"english"`
}

// Overview is the statistics page.
type Overview struct {
	Thresholds Thresholds     `json:"thresholds"`
	Points     PointsTable    `json:"points_table"`
	Totals     Totals         `json:"totals"`
	Teachers   []TeacherRow   `json:"teachers"`
	Sittings   []Sitting      `json:"sittings"`
	Branches   []BranchRow    `json:"branches"`
	Scores     Scores         `json:"scores"`
	Top        []TopResult    `json:"top"`
	Place      places.Filter  `json:"place"`  // the place the figures are for
	Places     places.Options `json:"places"` // the places results came from, for the filter
	Review     int            `json:"review"` // results waiting for a person
	Statuses   map[string]int `json:"statuses"`
	// Bands: every student with a result of ours in the period, by their
	// best score (thresholds or not).
	Bands Bands `json:"bands"`
	// Compare is the same days a year earlier, when the period has both
	// ends and is at most a year long.
	Compare *Comparison `json:"compare"`
	// Years are each calendar year's figures (the place chosen, any dates).
	Years []Year `json:"years"`
}

// Bands count students by their best score in the period: the total, and
// each section their teacher was credited for. Highest first.
type Bands struct {
	Students int    `json:"students"` // students with a result of ours
	Average  int    `json:"average"`  // their best totals' average
	Total    []Band `json:"total"`
	Math     []Band `json:"math"`
	English  []Band `json:"english"`
}

type Band struct {
	From  int `json:"from"`
	To    int `json:"to"`
	Count int `json:"count"`
}

// Comparison is the period's figures a year earlier.
type Comparison struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Totals Totals `json:"totals"`
	Bands  Bands  `json:"bands"`
}

// Year is a calendar year's figures.
type Year struct {
	Year     int     `json:"year"`
	Students int     `json:"students"` // with a result of ours
	Math     int     `json:"math"`     // earning points, as Totals
	English  int     `json:"english"`
	Points   float64 `json:"points"`
	Perfect  int     `json:"perfect"`
	Top      int     `json:"top"`     // best total 1500 or more
	Average  int     `json:"average"` // best totals' average
}

type Totals struct {
	Results  int     `json:"results"`  // sittings with a subject counted
	Students int     `json:"students"` // students with a subject counted
	Math     int     `json:"math"`
	English  int     `json:"english"`
	Points   float64 `json:"points"`
	Teachers int     `json:"teachers"`
	// NoTeacher: subjects counted for a place with no teacher (spec 37.4).
	NoTeacher int `json:"no_teacher"`
	Perfect   int `json:"perfect"` // 800s, either subject
}

type TeacherRow struct {
	ID       int32   `json:"id"`
	Name     string  `json:"name"`
	PhotoURL *string `json:"photo_url"`
	Employed bool    `json:"employed"`
	// Points rank the teachers: Math's and Reading and Writing's apart,
	// for the two sub-ratings.
	Points        float64  `json:"points"`
	MathPoints    float64  `json:"math_points"`
	EnglishPoints float64  `json:"english_points"`
	Math          int      `json:"math"` // top scores (scores earning points)
	English       int      `json:"english"`
	Total         int      `json:"total"`
	Best          int      `json:"best"`
	Average       float64  `json:"average"`
	Perfect       int      `json:"perfect"`
	Offices       []string `json:"offices"`
	Last          string   `json:"last"`  // the latest sitting counted
	Trend         []int    `json:"trend"` // per sitting, as Sittings
	// Before is Total, and the points, in the comparison period (the
	// statistics page, when it compares).
	Before       *int   `json:"before"`
	BeforePoints *Split `json:"before_points"`
}

// Split is points, all and by subject.
type Split struct {
	Points  float64 `json:"points"`
	Math    float64 `json:"math"`
	English float64 `json:"english"`
}

type Sitting struct {
	Date    string `json:"date"`
	Math    int    `json:"math"`
	English int    `json:"english"`
}

// BranchRow is a place's figures: an offline branch, or the Online
// department's office.
type BranchRow struct {
	ID         int32   `json:"id"`
	Name       string  `json:"name"`
	Department string  `json:"department"` // online or offline
	Region     string  `json:"region"`     // an offline branch's, "" when none yet
	Math       int     `json:"math"`
	English    int     `json:"english"`
	Points     float64 `json:"points"`
	NoTeacher  int     `json:"no_teacher"` // subjects counted with no teacher
	Before     *int    `json:"before"`     // math and English in the comparison period
	// BeforePoints are the points in the comparison period.
	BeforePoints *float64 `json:"before_points"`
}

// Scores are how many counted results each score has, from the threshold
// to 800, and what each earns.
type Scores struct {
	Math    []Bucket `json:"math"`
	English []Bucket `json:"english"`
}

type Bucket struct {
	Score  int     `json:"score"`
	Count  int     `json:"count"`
	Points float64 `json:"points"` // what the score earns
}

type TopResult struct {
	ResultID       int64    `json:"result_id"`
	Student        string   `json:"student"`
	Date           string   `json:"date"`
	Total          int      `json:"total"`
	ReadingWriting int      `json:"reading_writing"`
	Math           int      `json:"math"`
	Teachers       []string `json:"teachers"`
	// Taught: each subject counted, and its teacher with their picture.
	Taught []TopTeacher `json:"taught"`
}

// TopTeacher is the teacher of a subject of a best result (ID 0: none, the
// subject counted for Office alone).
type TopTeacher struct {
	Subject  Subject `json:"subject"`
	ID       int32   `json:"id"`
	Name     string  `json:"name"`
	PhotoURL *string `json:"photo_url"`
	Office   string  `json:"office"`
	Points   float64 `json:"points"`
}

// TeacherDetail is one teacher's page.
type TeacherDetail struct {
	Thresholds Thresholds      `json:"thresholds"`
	Points     PointsTable     `json:"points_table"`
	Teacher    TeacherRow      `json:"teacher"`
	Sittings   []Sitting       `json:"sittings"`
	Scores     Scores          `json:"scores"`
	Results    []TeacherResult `json:"results"`
	Groups     []GroupRow      `json:"groups"`
}

type TeacherResult struct {
	ResultID int64   `json:"result_id"`
	Student  string  `json:"student"`
	Subject  string  `json:"subject"`
	Score    int     `json:"score"`
	Points   float64 `json:"points"` // the teacher's: their share of a split subject
	// Of is what the score earns in all, and SharedWith the other teachers
	// of a split subject (spec 37.8).
	Of         float64  `json:"of"`
	SharedWith []string `json:"shared_with"`
	// NoPoints says why the result earns the teacher no points (spec 37.4):
	// "" when it earns.
	NoPoints string `json:"no_points"`
	Total    int    `json:"total"`
	Date     string `json:"date"`
	Group    string `json:"group"`
	Office   string `json:"office"`
	Kind     string `json:"kind"` // pdf or picture
}

type GroupRow struct {
	Name    string `json:"name"`
	Math    int    `json:"math"`
	English int    `json:"english"`
}

// part is who a counted subject counts for: its one credit (a teacher, a
// place or both), or one teacher's share of a subject a person split
// (spec 37.8).
type part struct {
	teacherID   int32 // 0: no teacher, the place alone
	teacherName string
	groupName   string
	officeID    int32 // 0: none
	officeName  string
	share       float64 // as typed; 0 and 0 for a credit that isn't split
	shares      float64
	points      float64 // in a counting: the part's points
	// noPoints says why the part earns no points and no bonus (spec 37.4):
	// the student left the subject's groups over two months before the
	// test, or the teacher taught them a month or less. "" when it earns.
	noPoints string
	// replaced: a later sitting of the student's has the subject's points
	// (latest.go); the bonus stays.
	replaced string
	bonus    bool // the part that gets the subject's bonus (spec 37.11)
}

// why says why the part earns no points, "" when it does.
func (pt part) why() string {
	if pt.noPoints != "" {
		return pt.noPoints
	}
	return pt.replaced
}

// subject is a counted result's subject with its parts.
type subject struct {
	row   db.CountedRow // the result (and the first part's credit)
	parts []part
}

// counted is a subject of a counted result that earns points: the
// student's sitting with the points in the period, else their latest. parts are those in the place looked at,
// each with its points, and points their sum; every is all its parts.
type counted struct {
	row    db.CountedRow
	subj   Subject
	score  int
	full   float64 // what the score earns
	points float64
	parts  []part
	every  []part
}

// ledger is every counted credit the admin may see, read once for a page,
// with the points table and the places.
type ledger struct {
	set      db.SettingsRow
	table    PointsTable
	th       Thresholds
	subjects []subject
	pl       *places.Places
	offices  map[int32]string // the offices credits name, but those left out
}

func (s *Service) ledger(ctx context.Context, sc scope.Offices) (ledger, error) {
	q := db.New(s.pool)
	set, err := q.Settings(ctx)
	if err != nil {
		return ledger{}, err
	}
	b := ledger{set: set, table: pointsOf(set), offices: map[int32]string{}}
	b.th = b.table.Thresholds()
	if b.pl, err = s.places.Load(ctx); err != nil {
		return ledger{}, err
	}
	rows, err := q.Counted(ctx, db.CountedParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return ledger{}, err
	}
	// Every branch's sittings, so a later score elsewhere cancels the points.
	latest, err := s.latest(ctx, q, b.pl, 0)
	if err != nil {
		return ledger{}, err
	}
	type key struct {
		id   int64
		subj string
	}
	at := map[key]int{}
	for _, r := range rows {
		if b.pl.Excluded(r.OfficeID.Int32) {
			continue // left out of every figure (spec 38.5)
		}
		k := key{r.ID, r.Subject}
		i, ok := at[k]
		if !ok {
			i = len(b.subjects)
			at[k] = i
			b.subjects = append(b.subjects, subject{row: r})
		}
		pt := part{teacherID: r.TeacherID, teacherName: r.TeacherName, groupName: r.GroupName, officeID: r.OfficeID.Int32,
			officeName: r.OfficeName, share: r.Share, shares: r.Shares, bonus: r.Bonus}
		if ok, why := earns(r.TestDate.Time, r.StudiedUntil.Time, int(r.TaughtDays.Int32)); !ok {
			pt.noPoints = why
		}
		if r.StudentID.Valid {
			if by, ok := latest.replacedBy(r.StudentID.Int32, Subject(r.Subject), r.ID, r.TestDate.Time); ok {
				pt.replaced = replacedWords(by)
			}
		}
		b.subjects[i].parts = append(b.subjects[i].parts, pt)
		if r.OfficeID.Valid {
			b.offices[r.OfficeID.Int32] = r.OfficeName
		}
	}
	return b, nil
}

// when says whether a result is in the period.
func (p Period) when(r db.CountedRow) bool {
	d := r.TestDate.Time
	return (p.From.IsZero() || !d.Before(p.From)) && (p.To.IsZero() || !d.After(p.To))
}

// in is a subject's parts in the period and the place: none when it is
// outside them.
func (b ledger) in(p Period, sj subject) []part {
	if !p.when(sj.row) {
		return nil
	}
	var out []part
	for _, pt := range sj.parts {
		if b.pl.Match(p.Place, pt.officeID) {
			out = append(out, pt)
		}
	}
	return out
}

// place checks a period's place against the places, and fills it in.
func (b ledger) place(p Period) (Period, error) {
	f, err := b.pl.Normalize(p.Place)
	if err != nil {
		var bad *places.InputError
		if errors.As(err, &bad) {
			return p, &InputError{bad.Message}
		}
		return p, err
	}
	p.Place = f
	return p, nil
}

// counting reads the counted credits and keeps one sitting of each student
// per subject in the period (keep), where its score is in the points table.
func (s *Service) counting(ctx context.Context, sc scope.Offices, p Period) ([]counted, ledger, error) {
	b, err := s.ledger(ctx, sc)
	if err != nil {
		return nil, ledger{}, err
	}
	if p, err = b.place(p); err != nil {
		return nil, ledger{}, err
	}
	return b.counting(p), b, nil
}

func (b ledger) counting(p Period) []counted {
	type key struct {
		student int64
		subj    Subject
	}
	best := map[key]counted{}
	for _, sj := range b.subjects {
		kept := b.in(p, sj)
		if len(kept) == 0 {
			continue
		}
		r := sj.row
		subj := Subject(r.Subject)
		c := counted{row: r, subj: subj, score: int(score(subj, r.ReadingWriting, r.Math)), every: sj.parts}
		c.full = b.table.Of(subj, c.score)
		for _, pt := range kept {
			if pt.why() == "" {
				pt.points = shareOf(pt.share, pt.shares, c.full)
			}
			c.points += pt.points
			c.parts = append(c.parts, pt)
		}
		k := key{studentKey(r), subj}
		if prev, ok := best[k]; ok && !keep(c, prev) {
			continue
		}
		best[k] = c
	}
	out := make([]counted, 0, len(best))
	for _, c := range best {
		if c.full > 0 {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].row.TestDate.Time.Equal(out[j].row.TestDate.Time) {
			return out[i].row.TestDate.Time.After(out[j].row.TestDate.Time)
		}
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].row.ID < out[j].row.ID
	})
	return out
}

// keep says whether a student's sitting in a subject stands for them in a
// period rather than another (latest.go): the one with the points, else the
// latest.
func keep(c, prev counted) bool {
	if a, b := c.every[0].why() == "", prev.every[0].why() == ""; a != b {
		return a
	}
	return attempt{c.row.ID, c.row.TestDate.Time}.after(attempt{prev.row.ID, prev.row.TestDate.Time})
}

// Stats is the statistics page.
func (s *Service) Stats(ctx context.Context, sc scope.Offices, p Period) (Overview, error) {
	b, err := s.ledger(ctx, sc)
	if err != nil {
		return Overview{}, err
	}
	if p, err = b.place(p); err != nil {
		return Overview{}, err
	}
	all, th := b.counting(p), b.th
	out := Overview{Thresholds: th, Points: b.table, Place: p.Place, Places: b.pl.Options(b.offices),
		Teachers: []TeacherRow{}, Branches: []BranchRow{}, Top: []TopResult{}}
	out.Sittings = sittings(all)
	at := map[string]int{}
	for i, st := range out.Sittings {
		at[st.Date] = i
	}
	names, err := s.teacherNames(ctx, all)
	if err != nil {
		return Overview{}, err
	}
	teachers := map[int32]*TeacherRow{}
	branches := map[int32]*BranchRow{}
	sums := map[int32]int{}
	offs := map[int32]map[string]bool{}
	for _, c := range all {
		for _, pt := range c.byPlace() {
			br := branches[pt.officeID]
			if br == nil {
				br = b.branch(pt.officeID, pt.officeName)
				branches[pt.officeID] = br
			}
			if c.subj == Math {
				br.Math++
			} else {
				br.English++
			}
			br.Points += pt.points
			if pt.teacherID == 0 {
				br.NoTeacher++
			}
		}
		for _, pt := range c.byTeacher() { // a part with no teacher counts for its place alone
			t := teachers[pt.teacherID]
			if t == nil {
				t = names.row(pt.teacherID, pt.teacherName)
				t.Trend = make([]int, len(out.Sittings))
				teachers[pt.teacherID] = t
				offs[pt.teacherID] = map[string]bool{}
			}
			add(t, c, pt.points)
			sums[pt.teacherID] += c.score
			t.Trend[at[c.row.TestDate.Time.Format(time.DateOnly)]]++
			if pt.officeName != "" {
				offs[pt.teacherID][pt.officeName] = true
			}
		}
	}
	out.Totals = totals(all)
	for id, t := range teachers {
		t.Average = float64(int(float64(sums[id])/float64(t.Total)*10+0.5)) / 10
		for o := range offs[id] {
			t.Offices = append(t.Offices, o)
		}
		sort.Strings(t.Offices)
		roundRow(t)
		out.Teachers = append(out.Teachers, *t)
	}
	rankTeachers(out.Teachers)
	for _, br := range branches {
		br.Points = roundPoints(br.Points)
		out.Branches = append(out.Branches, *br)
	}
	sort.Slice(out.Branches, func(i, j int) bool {
		a, b := out.Branches[i], out.Branches[j]
		if a.Points != b.Points {
			return a.Points > b.Points
		}
		if a.Math+a.English != b.Math+b.English {
			return a.Math+a.English > b.Math+b.English
		}
		return a.Name < b.Name
	})
	out.Scores = scores(all, b.table)
	out.Top = top(all, names, 12)
	out.Bands = b.bands(p)
	out.Years = b.years(p.Place)
	if cp, ok := p.yearEarlier(); ok {
		prev := b.counting(cp)
		out.Compare = &Comparison{From: cp.From.Format(time.DateOnly), To: cp.To.Format(time.DateOnly),
			Totals: totals(prev), Bands: b.bands(cp)}
		byTeacher, byBranch := map[int32]int{}, map[int32]int{}
		teacherPoints, branchPoints := map[int32]*Split{}, map[int32]float64{}
		for _, c := range prev {
			for _, pt := range c.byTeacher() {
				byTeacher[pt.teacherID]++
				sp := teacherPoints[pt.teacherID]
				if sp == nil {
					sp = &Split{}
					teacherPoints[pt.teacherID] = sp
				}
				sp.add(c.subj, pt.points)
			}
			for _, pt := range c.byPlace() {
				byBranch[pt.officeID]++
				branchPoints[pt.officeID] += pt.points
			}
		}
		for i := range out.Teachers {
			t := &out.Teachers[i]
			n := byTeacher[t.ID]
			sp := Split{}
			if v := teacherPoints[t.ID]; v != nil {
				sp = Split{Points: roundPoints(v.Points), Math: roundPoints(v.Math), English: roundPoints(v.English)}
			}
			t.Before, t.BeforePoints = &n, &sp
		}
		for i := range out.Branches {
			n, pts := byBranch[out.Branches[i].ID], roundPoints(branchPoints[out.Branches[i].ID])
			out.Branches[i].Before, out.Branches[i].BeforePoints = &n, &pts
		}
	}
	q := db.New(s.pool)
	counts, err := q.StatusCounts(ctx, db.StatusCountsParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return Overview{}, err
	}
	out.Statuses = map[string]int{StatusCounted: 0, StatusReview: 0, StatusNotOurs: 0, StatusRejected: 0}
	for _, c := range counts {
		out.Statuses[c.Status] = int(c.N)
	}
	out.Review = out.Statuses[StatusReview]
	return out, nil
}

// branch starts a place's row.
func (b ledger) branch(id int32, name string) *BranchRow {
	if name == "" {
		name = b.pl.Name(id)
	}
	br := &BranchRow{ID: id, Name: name, Department: b.pl.Dept(id)}
	if r := b.pl.Region(id); r != 0 {
		for _, o := range b.pl.Options(nil).Regions {
			if o.ID == r {
				br.Region = o.Name
			}
		}
	}
	return br
}

func (sp *Split) add(subj Subject, points float64) {
	sp.Points += points
	if subj == Math {
		sp.Math += points
	} else {
		sp.English += points
	}
}

// byTeacher is a counted subject's teachers, each once with their points
// (two records merged into one teacher join theirs); no part with no
// teacher.
func (c counted) byTeacher() []part {
	var out []part
	for _, pt := range c.parts {
		if pt.teacherID == 0 {
			continue
		}
		joined := false
		for i := range out {
			if out[i].teacherID == pt.teacherID {
				out[i].points += pt.points
				joined = true
			}
		}
		if !joined {
			out = append(out, pt)
		}
	}
	return out
}

// byPlace is a counted subject's places, each once with its points and
// with no teacher (teacherID 0) when any of its parts there has none; no
// part with no place.
func (c counted) byPlace() []part {
	var out []part
	for _, pt := range c.parts {
		if pt.officeID == 0 {
			continue
		}
		joined := false
		for i := range out {
			if out[i].officeID == pt.officeID {
				out[i].points += pt.points
				if pt.teacherID == 0 {
					out[i].teacherID = 0
				}
				joined = true
			}
		}
		if !joined {
			out = append(out, pt)
		}
	}
	return out
}

// roundRow keeps a row's points to two decimals, as the table has them.
func roundRow(t *TeacherRow) {
	t.Points, t.MathPoints, t.EnglishPoints = roundPoints(t.Points), roundPoints(t.MathPoints), roundPoints(t.EnglishPoints)
}

// rankTeachers orders teachers by points, then their top scores, their best score
// and their name.
func rankTeachers(list []TeacherRow) {
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Points != b.Points {
			return a.Points > b.Points
		}
		if a.Total != b.Total {
			return a.Total > b.Total
		}
		if a.Best != b.Best {
			return a.Best > b.Best
		}
		return a.Name < b.Name
	})
}

// yearEarlier is the same days a year before, for a period with both ends
// at most a year apart.
func (p Period) yearEarlier() (Period, bool) {
	if p.From.IsZero() || p.To.IsZero() || p.To.Before(p.From) || p.To.Sub(p.From) > 366*24*time.Hour {
		return Period{}, false
	}
	return Period{From: p.From.AddDate(-1, 0, 0), To: p.To.AddDate(-1, 0, 0), Place: p.Place}, true
}

func totals(all []counted) Totals {
	var t Totals
	results, students, teachers := map[int64]bool{}, map[int64]bool{}, map[int32]bool{}
	for _, c := range all {
		results[c.row.ID] = true
		students[studentKey(c.row)] = true
		none := false
		for _, pt := range c.parts {
			if pt.teacherID != 0 {
				teachers[pt.teacherID] = true
			} else {
				none = true
			}
		}
		if none {
			t.NoTeacher++
		}
		if c.subj == Math {
			t.Math++
		} else {
			t.English++
		}
		t.Points += c.points
		if c.score == 800 {
			t.Perfect++
		}
	}
	t.Results, t.Students, t.Teachers, t.Points = len(results), len(students), len(teachers), roundPoints(t.Points)
	return t
}

// The bands, highest first: totals by hundreds from 1500, sections by fifty
// from 800 (alone) down to 600.
var (
	totalBands   = [][2]int{{1500, 1600}, {1400, 1490}, {1300, 1390}, {1200, 1290}, {1100, 1190}, {1000, 1090}, {400, 990}}
	sectionBands = [][2]int{{800, 800}, {750, 790}, {700, 740}, {650, 690}, {600, 640}, {200, 590}}
)

// bands counts the students with a result of ours in the period by their
// best total, and by their best score in each section credited.
func (b ledger) bands(p Period) Bands {
	total := map[int64]int{}
	section := map[Subject]map[int64]int{Math: {}, English: {}}
	for _, sj := range b.subjects {
		if len(b.in(p, sj)) == 0 {
			continue
		}
		r := sj.row
		k := studentKey(r)
		if r.Total >= 400 {
			total[k] = max(total[k], int(r.Total))
		}
		subj := Subject(r.Subject)
		if m, sc := section[subj], int(score(subj, r.ReadingWriting, r.Math)); m != nil && sc >= 200 {
			m[k] = max(m[k], sc)
		}
	}
	count := func(of map[int64]int, edges [][2]int) []Band {
		out := make([]Band, len(edges))
		for i, e := range edges {
			out[i] = Band{From: e[0], To: e[1]}
		}
		for _, v := range of {
			for i, e := range edges {
				if v >= e[0] && v <= e[1] {
					out[i].Count++
					break
				}
			}
		}
		return out
	}
	out := Bands{Students: len(total), Total: count(total, totalBands),
		Math: count(section[Math], sectionBands), English: count(section[English], sectionBands)}
	if len(total) > 0 {
		sum := 0
		for _, v := range total {
			sum += v
		}
		out.Average = int(math.Round(float64(sum) / float64(len(total))))
	}
	return out
}

// years are each calendar year's figures in a place, oldest first.
func (b ledger) years(place places.Filter) []Year {
	seen := map[int]bool{}
	for _, sj := range b.subjects {
		if sj.row.TestDate.Valid {
			seen[sj.row.TestDate.Time.Year()] = true
		}
	}
	list := make([]int, 0, len(seen))
	for y := range seen {
		list = append(list, y)
	}
	sort.Ints(list)
	out := []Year{}
	for _, y := range list {
		p := Period{From: time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC), Place: place}
		t, bd := totals(b.counting(p)), b.bands(p)
		if bd.Students == 0 && t.Math+t.English == 0 {
			continue // nothing in this place that year
		}
		out = append(out, Year{Year: y, Students: bd.Students, Math: t.Math, English: t.English, Points: t.Points,
			Perfect: t.Perfect, Top: bd.Total[0].Count, Average: bd.Average})
	}
	return out
}

// Teacher is one teacher's page.
func (s *Service) Teacher(ctx context.Context, sc scope.Offices, id int32, p Period) (TeacherDetail, error) {
	all, b, err := s.counting(ctx, sc, p)
	if err != nil {
		return TeacherDetail{}, err
	}
	th := b.th
	// The teacher's subjects, each with their own part alone (their share
	// of a split one).
	var mine []counted
	for _, c := range all {
		for _, pt := range c.byTeacher() {
			if pt.teacherID == id {
				c.points, c.parts = pt.points, []part{pt}
				mine = append(mine, c)
			}
		}
	}
	names, err := s.teacherNames(ctx, mine)
	if err != nil {
		return TeacherDetail{}, err
	}
	if len(mine) == 0 {
		if _, ok := names.rows[id]; !ok {
			more, err := s.teacherNamesOf(ctx, []int32{id})
			if err != nil {
				return TeacherDetail{}, err
			}
			names = more
		}
	}
	out := TeacherDetail{Thresholds: th, Points: b.table, Results: []TeacherResult{}, Groups: []GroupRow{}}
	out.Sittings = sittings(mine)
	at := map[string]int{}
	for i, st := range out.Sittings {
		at[st.Date] = i
	}
	t := names.row(id, "")
	t.Trend = make([]int, len(out.Sittings))
	groups := map[string]*GroupRow{}
	offices := map[string]bool{}
	sum := 0
	for _, c := range mine {
		pt := c.parts[0]
		if t.Name == "" {
			t.Name = pt.teacherName
		}
		add(t, c, pt.points)
		sum += c.score
		t.Trend[at[c.row.TestDate.Time.Format(time.DateOnly)]]++
		if pt.officeName != "" {
			offices[pt.officeName] = true
		}
		g := groups[pt.groupName]
		if g == nil {
			g = &GroupRow{Name: pt.groupName}
			groups[pt.groupName] = g
		}
		if c.subj == Math {
			g.Math++
		} else {
			g.English++
		}
		shared := []string{}
		for _, o := range c.every {
			if o.teacherID != 0 && o.teacherID != id {
				if n := names.row(o.teacherID, o.teacherName).Name; n != "" && !contains(shared, n) {
					shared = append(shared, n)
				}
			}
		}
		out.Results = append(out.Results, TeacherResult{ResultID: c.row.ID, Student: student(c.row), Subject: string(c.subj),
			Score: c.score, Points: roundPoints(pt.points), Of: c.full, SharedWith: shared, NoPoints: pt.why(), Total: int(c.row.Total),
			Date: c.row.TestDate.Time.Format(time.DateOnly), Group: pt.groupName, Office: pt.officeName, Kind: c.row.Kind})
	}
	if t.Total > 0 {
		t.Average = float64(int(float64(sum)/float64(t.Total)*10+0.5)) / 10
	}
	for o := range offices {
		t.Offices = append(t.Offices, o)
	}
	sort.Strings(t.Offices)
	if t.Offices == nil {
		t.Offices = []string{}
	}
	roundRow(t)
	out.Teacher = *t
	for _, g := range groups {
		out.Groups = append(out.Groups, *g)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		a, b := out.Groups[i], out.Groups[j]
		if a.Math+a.English != b.Math+b.English {
			return a.Math+a.English > b.Math+b.English
		}
		return a.Name < b.Name
	})
	out.Scores = scores(mine, b.table)
	return out, nil
}

// add counts a subject for a teacher, with their points: a top score each
// teacher of a split subject has, the points shared (spec 37.8).
func add(t *TeacherRow, c counted, points float64) {
	if c.subj == Math {
		t.Math++
		t.MathPoints += points
	} else {
		t.English++
		t.EnglishPoints += points
	}
	t.Points += points
	t.Total++
	t.Best = max(t.Best, c.score)
	if c.score == 800 {
		t.Perfect++
	}
	if d := c.row.TestDate.Time.Format(time.DateOnly); d > t.Last {
		t.Last = d
	}
}

func studentKey(r db.CountedRow) int64 {
	if r.StudentID.Valid {
		return int64(r.StudentID.Int32)
	}
	return -r.ID
}

// student is a result's student as HolliHop names them, else as the
// certificate does.
func student(r db.CountedRow) string {
	if r.StudentName != "" {
		return r.StudentName
	}
	if r.PaperName != "" {
		return r.PaperName
	}
	return "Name not shown"
}

// sittings are the SAT dates in the counted results, oldest first.
func sittings(all []counted) []Sitting {
	by := map[string]*Sitting{}
	for _, c := range all {
		d := c.row.TestDate.Time.Format(time.DateOnly)
		st := by[d]
		if st == nil {
			st = &Sitting{Date: d}
			by[d] = st
		}
		if c.subj == Math {
			st.Math++
		} else {
			st.English++
		}
	}
	out := make([]Sitting, 0, len(by))
	for _, st := range by {
		out = append(out, *st)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out
}

func scores(all []counted, table PointsTable) Scores {
	th := table.Thresholds()
	buckets := func(from int, subj Subject) []Bucket {
		from = from / 10 * 10
		out := []Bucket{}
		for sc := from; sc <= 800; sc += 10 {
			out = append(out, Bucket{Score: sc, Points: table.Of(subj, sc)})
		}
		for _, c := range all {
			if c.subj == subj && c.score >= from {
				out[(c.score-from)/10].Count++
			}
		}
		return out
	}
	return Scores{Math: buckets(th.Math, Math), English: buckets(th.English, English)}
}

// top is the best sittings by total among those counted.
func top(all []counted, names teacherNames, n int) []TopResult {
	by := map[int64]*TopResult{}
	var order []*TopResult
	for _, c := range all {
		t := by[c.row.ID]
		if t == nil {
			t = &TopResult{ResultID: c.row.ID, Student: student(c.row), Date: c.row.TestDate.Time.Format(time.DateOnly),
				Total: int(c.row.Total), ReadingWriting: int(c.row.ReadingWriting), Math: int(c.row.Math), Teachers: []string{}, Taught: []TopTeacher{}}
			by[c.row.ID] = t
			order = append(order, t)
		}
		for _, pt := range c.parts { // a split subject's teachers each, with their points
			tt := TopTeacher{Subject: c.subj, Office: pt.officeName, Points: roundPoints(pt.points)}
			if pt.teacherID != 0 {
				who := names.row(pt.teacherID, pt.teacherName)
				if who.Name != "" && !contains(t.Teachers, who.Name) {
					t.Teachers = append(t.Teachers, who.Name)
				}
				tt.ID, tt.Name, tt.PhotoURL = who.ID, who.Name, who.PhotoURL
			}
			t.Taught = append(t.Taught, tt)
		}
	}
	for _, t := range order { // Reading and Writing first, as reports have it
		sort.SliceStable(t.Taught, func(i, j int) bool { return t.Taught[i].Subject == English && t.Taught[j].Subject != English })
	}
	sort.SliceStable(order, func(i, j int) bool {
		if order[i].Total != order[j].Total {
			return order[i].Total > order[j].Total
		}
		return order[i].Date > order[j].Date
	})
	out := []TopResult{}
	for _, t := range order[:min(n, len(order))] {
		out = append(out, *t)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// teacherNames are teachers as MakonBook has them now (a custom name, the
// photo), for the statistics.
type teacherNames struct {
	rows map[int32]db.TeachersRow
}

func (s *Service) teacherNames(ctx context.Context, all []counted) (teacherNames, error) {
	ids := []int32{}
	seen := map[int32]bool{}
	for _, c := range all {
		for _, pt := range c.every { // a split subject's other teachers too, for their names
			if pt.teacherID != 0 && !seen[pt.teacherID] {
				seen[pt.teacherID] = true
				ids = append(ids, pt.teacherID)
			}
		}
	}
	return s.teacherNamesOf(ctx, ids)
}

func (s *Service) teacherNamesOf(ctx context.Context, ids []int32) (teacherNames, error) {
	rows, err := db.New(s.pool).Teachers(ctx, ids)
	if err != nil {
		return teacherNames{}, err
	}
	out := teacherNames{rows: map[int32]db.TeachersRow{}}
	for _, r := range rows {
		out.rows[r.ID] = r
	}
	return out, nil
}

// row starts a teacher's row: their name now, else as the credit has it (a
// teacher who left before MakonBook kept teachers).
func (n teacherNames) row(id int32, fallback string) *TeacherRow {
	t := &TeacherRow{ID: id, Name: fallback, Offices: []string{}}
	if r, ok := n.rows[id]; ok {
		if r.Known {
			t.Name = strings.TrimSpace(strings.TrimSpace(r.FirstName) + " " + strings.TrimSpace(r.LastName))
		}
		// The office's portrait first, else the teacher's own photo.
		t.PhotoURL = photoURL(r.PortraitID)
		if t.PhotoURL == nil {
			t.PhotoURL = photoURL(r.PhotoID)
		}
		t.Employed = !r.Fired
	}
	return t
}

func photoURL(id pgtype.Text) *string {
	if !id.Valid || id.String == "" {
		return nil
	}
	u := "/v1/admin/sat/photos/" + id.String
	return &u
}
