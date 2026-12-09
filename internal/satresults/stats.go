package satresults

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The statistics (spec 37.7): each teacher's students at or above the
// thresholds, a student counted once per subject with their best score (in
// the period looked at). The thresholds apply when the statistics are read,
// so changing them changes the past too.

// Period narrows the statistics to sittings between From and To (both
// included; zero: open), and to one branch (0: all the admin's).
type Period struct {
	From, To time.Time
	Office   int32
}

// Thresholds are the scores a subject needs to count.
type Thresholds struct {
	Math    int `json:"math"`
	English int `json:"english"`
}

// Overview is the statistics page.
type Overview struct {
	Thresholds Thresholds     `json:"thresholds"`
	Totals     Totals         `json:"totals"`
	Teachers   []TeacherRow   `json:"teachers"`
	Sittings   []Sitting      `json:"sittings"`
	Branches   []BranchRow    `json:"branches"`
	Scores     Scores         `json:"scores"`
	Top        []TopResult    `json:"top"`
	Offices    []Office       `json:"offices"` // the branches results came from, for the filter
	Review     int            `json:"review"`  // results waiting for a person
	Statuses   map[string]int `json:"statuses"`
	// Bands: every student with a result of ours in the period, by their
	// best score (thresholds or not).
	Bands Bands `json:"bands"`
	// Compare is the same days a year earlier, when the period has both
	// ends and is at most a year long.
	Compare *Comparison `json:"compare"`
	// Years are each calendar year's figures (the branch chosen, any dates).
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
	Year     int `json:"year"`
	Students int `json:"students"` // with a result of ours
	Math     int `json:"math"`     // at or above the thresholds, as Totals
	English  int `json:"english"`
	Perfect  int `json:"perfect"`
	Top      int `json:"top"`     // best total 1500 or more
	Average  int `json:"average"` // best totals' average
}

type Totals struct {
	Results  int `json:"results"`  // sittings with a subject counted
	Students int `json:"students"` // students with a subject counted
	Math     int `json:"math"`
	English  int `json:"english"`
	Teachers int `json:"teachers"`
	Perfect  int `json:"perfect"` // 800s, either subject
}

type TeacherRow struct {
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	PhotoURL *string  `json:"photo_url"`
	Employed bool     `json:"employed"`
	Math     int      `json:"math"`
	English  int      `json:"english"`
	Total    int      `json:"total"`
	Best     int      `json:"best"`
	Average  float64  `json:"average"`
	Perfect  int      `json:"perfect"`
	Offices  []string `json:"offices"`
	Last     string   `json:"last"`  // the latest sitting counted
	Trend    []int    `json:"trend"` // per sitting, as Sittings
	// Before is Total in the comparison period (the statistics page, when
	// it compares).
	Before *int `json:"before"`
}

type Sitting struct {
	Date    string `json:"date"`
	Math    int    `json:"math"`
	English int    `json:"english"`
}

type BranchRow struct {
	ID      int32  `json:"id"`
	Name    string `json:"name"`
	Math    int    `json:"math"`
	English int    `json:"english"`
	Before  *int   `json:"before"` // math and English in the comparison period
}

type Office struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Scores are how many counted results each score has, from the threshold
// to 800.
type Scores struct {
	Math    []Bucket `json:"math"`
	English []Bucket `json:"english"`
}

type Bucket struct {
	Score int `json:"score"`
	Count int `json:"count"`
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

// TopTeacher is the teacher of a subject of a best result.
type TopTeacher struct {
	Subject  Subject `json:"subject"`
	ID       int32   `json:"id"`
	Name     string  `json:"name"`
	PhotoURL *string `json:"photo_url"`
}

// TeacherDetail is one teacher's page.
type TeacherDetail struct {
	Thresholds Thresholds      `json:"thresholds"`
	Teacher    TeacherRow      `json:"teacher"`
	Sittings   []Sitting       `json:"sittings"`
	Scores     Scores          `json:"scores"`
	Results    []TeacherResult `json:"results"`
	Groups     []GroupRow      `json:"groups"`
}

type TeacherResult struct {
	ResultID int64  `json:"result_id"`
	Student  string `json:"student"`
	Subject  string `json:"subject"`
	Score    int    `json:"score"`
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

// counted is a subject of a counted result that reaches its threshold: the
// student's best in the period.
type counted struct {
	row   db.CountedRow
	subj  Subject
	score int
}

// ledger is every counted credit the admin may see, read once for a page.
type ledger struct {
	set     db.SettingsRow
	th      Thresholds
	rows    []db.CountedRow
	offices []Office
}

func (s *Service) ledger(ctx context.Context, sc scope.Offices) (ledger, error) {
	q := db.New(s.pool)
	set, err := q.Settings(ctx)
	if err != nil {
		return ledger{}, err
	}
	b := ledger{set: set, th: Thresholds{Math: int(set.MathMin), English: int(set.EnglishMin)}}
	if b.rows, err = q.Counted(ctx, db.CountedParams{AllOffices: sc.All, OfficeIds: sc.List()}); err != nil {
		return ledger{}, err
	}
	offices := map[int32]string{}
	for _, r := range b.rows {
		if r.OfficeID.Valid {
			offices[r.OfficeID.Int32] = r.OfficeName
		}
	}
	b.offices = make([]Office, 0, len(offices))
	for id, name := range offices {
		b.offices = append(b.offices, Office{id, name})
	}
	sort.Slice(b.offices, func(i, j int) bool { return b.offices[i].Name < b.offices[j].Name })
	return b, nil
}

// in says whether a credit is in the period.
func (p Period) in(r db.CountedRow) bool {
	d := r.TestDate.Time
	if (!p.From.IsZero() && d.Before(p.From)) || (!p.To.IsZero() && d.After(p.To)) {
		return false
	}
	return p.Office == 0 || (r.OfficeID.Valid && r.OfficeID.Int32 == p.Office)
}

// counting reads the counted credits and keeps each student's best per
// subject in the period, at or above the thresholds.
func (s *Service) counting(ctx context.Context, sc scope.Offices, p Period) ([]counted, Thresholds, []Office, error) {
	b, err := s.ledger(ctx, sc)
	if err != nil {
		return nil, Thresholds{}, nil, err
	}
	return b.counting(p), b.th, b.offices, nil
}

func (b ledger) counting(p Period) []counted {
	type key struct {
		student int64
		subj    Subject
	}
	best := map[key]counted{}
	for _, r := range b.rows {
		if !p.in(r) {
			continue
		}
		subj := Subject(r.Subject)
		c := counted{row: r, subj: subj, score: int(score(subj, r.ReadingWriting, r.Math))}
		k := key{studentKey(r), subj}
		if prev, ok := best[k]; ok && (prev.score > c.score || (prev.score == c.score && !prev.row.TestDate.Time.After(r.TestDate.Time))) {
			continue
		}
		best[k] = c
	}
	out := make([]counted, 0, len(best))
	for _, c := range best {
		if c.score >= int(threshold(c.subj, b.set)) {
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

// Stats is the statistics page.
func (s *Service) Stats(ctx context.Context, sc scope.Offices, p Period) (Overview, error) {
	b, err := s.ledger(ctx, sc)
	if err != nil {
		return Overview{}, err
	}
	all, th := b.counting(p), b.th
	out := Overview{Thresholds: th, Offices: b.offices, Teachers: []TeacherRow{}, Branches: []BranchRow{}, Top: []TopResult{}}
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
		t := teachers[c.row.TeacherID]
		if t == nil {
			t = names.row(c.row.TeacherID, c.row.TeacherName)
			t.Trend = make([]int, len(out.Sittings))
			teachers[c.row.TeacherID] = t
			offs[c.row.TeacherID] = map[string]bool{}
		}
		add(t, c)
		sums[c.row.TeacherID] += c.score
		t.Trend[at[c.row.TestDate.Time.Format(time.DateOnly)]]++
		if c.row.OfficeName != "" {
			offs[c.row.TeacherID][c.row.OfficeName] = true
		}
		if c.row.OfficeID.Valid {
			b := branches[c.row.OfficeID.Int32]
			if b == nil {
				b = &BranchRow{ID: c.row.OfficeID.Int32, Name: c.row.OfficeName}
				branches[c.row.OfficeID.Int32] = b
			}
			if c.subj == Math {
				b.Math++
			} else {
				b.English++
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
		out.Teachers = append(out.Teachers, *t)
	}
	sort.Slice(out.Teachers, func(i, j int) bool {
		a, b := out.Teachers[i], out.Teachers[j]
		if a.Total != b.Total {
			return a.Total > b.Total
		}
		if a.Best != b.Best {
			return a.Best > b.Best
		}
		return a.Name < b.Name
	})
	for _, b := range branches {
		out.Branches = append(out.Branches, *b)
	}
	sort.Slice(out.Branches, func(i, j int) bool {
		a, b := out.Branches[i], out.Branches[j]
		if a.Math+a.English != b.Math+b.English {
			return a.Math+a.English > b.Math+b.English
		}
		return a.Name < b.Name
	})
	out.Scores = scores(all, th)
	out.Top = top(all, names, 12)
	out.Bands = b.bands(p)
	out.Years = b.years(p.Office)
	if cp, ok := p.yearEarlier(); ok {
		prev := b.counting(cp)
		out.Compare = &Comparison{From: cp.From.Format(time.DateOnly), To: cp.To.Format(time.DateOnly),
			Totals: totals(prev), Bands: b.bands(cp)}
		byTeacher, byBranch := map[int32]int{}, map[int32]int{}
		for _, c := range prev {
			byTeacher[c.row.TeacherID]++
			if c.row.OfficeID.Valid {
				byBranch[c.row.OfficeID.Int32]++
			}
		}
		for i := range out.Teachers {
			n := byTeacher[out.Teachers[i].ID]
			out.Teachers[i].Before = &n
		}
		for i := range out.Branches {
			n := byBranch[out.Branches[i].ID]
			out.Branches[i].Before = &n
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

// yearEarlier is the same days a year before, for a period with both ends
// at most a year apart.
func (p Period) yearEarlier() (Period, bool) {
	if p.From.IsZero() || p.To.IsZero() || p.To.Before(p.From) || p.To.Sub(p.From) > 366*24*time.Hour {
		return Period{}, false
	}
	return Period{From: p.From.AddDate(-1, 0, 0), To: p.To.AddDate(-1, 0, 0), Office: p.Office}, true
}

func totals(all []counted) Totals {
	var t Totals
	results, students, teachers := map[int64]bool{}, map[int64]bool{}, map[int32]bool{}
	for _, c := range all {
		results[c.row.ID] = true
		students[studentKey(c.row)] = true
		teachers[c.row.TeacherID] = true
		if c.subj == Math {
			t.Math++
		} else {
			t.English++
		}
		if c.score == 800 {
			t.Perfect++
		}
	}
	t.Results, t.Students, t.Teachers = len(results), len(students), len(teachers)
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
	for _, r := range b.rows {
		if !p.in(r) {
			continue
		}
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

// years are each calendar year's figures in a branch (0: all), oldest first.
func (b ledger) years(office int32) []Year {
	seen := map[int]bool{}
	for _, r := range b.rows {
		if r.TestDate.Valid {
			seen[r.TestDate.Time.Year()] = true
		}
	}
	list := make([]int, 0, len(seen))
	for y := range seen {
		list = append(list, y)
	}
	sort.Ints(list)
	out := []Year{}
	for _, y := range list {
		p := Period{From: time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC), To: time.Date(y, 12, 31, 0, 0, 0, 0, time.UTC), Office: office}
		t, bd := totals(b.counting(p)), b.bands(p)
		if bd.Students == 0 && t.Math+t.English == 0 {
			continue // nothing in this branch that year
		}
		out = append(out, Year{Year: y, Students: bd.Students, Math: t.Math, English: t.English, Perfect: t.Perfect,
			Top: bd.Total[0].Count, Average: bd.Average})
	}
	return out
}

// Teacher is one teacher's page.
func (s *Service) Teacher(ctx context.Context, sc scope.Offices, id int32, p Period) (TeacherDetail, error) {
	all, th, _, err := s.counting(ctx, sc, p)
	if err != nil {
		return TeacherDetail{}, err
	}
	var mine []counted
	for _, c := range all {
		if c.row.TeacherID == id {
			mine = append(mine, c)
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
	out := TeacherDetail{Thresholds: th, Results: []TeacherResult{}, Groups: []GroupRow{}}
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
		if t.Name == "" {
			t.Name = c.row.TeacherName
		}
		add(t, c)
		sum += c.score
		t.Trend[at[c.row.TestDate.Time.Format(time.DateOnly)]]++
		if c.row.OfficeName != "" {
			offices[c.row.OfficeName] = true
		}
		g := groups[c.row.GroupName]
		if g == nil {
			g = &GroupRow{Name: c.row.GroupName}
			groups[c.row.GroupName] = g
		}
		if c.subj == Math {
			g.Math++
		} else {
			g.English++
		}
		out.Results = append(out.Results, TeacherResult{ResultID: c.row.ID, Student: student(c.row), Subject: string(c.subj),
			Score: c.score, Total: int(c.row.Total), Date: c.row.TestDate.Time.Format(time.DateOnly), Group: c.row.GroupName,
			Office: c.row.OfficeName, Kind: c.row.Kind})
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
	out.Scores = scores(mine, th)
	return out, nil
}

func add(t *TeacherRow, c counted) {
	if c.subj == Math {
		t.Math++
	} else {
		t.English++
	}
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

func scores(all []counted, th Thresholds) Scores {
	buckets := func(from int, subj Subject) []Bucket {
		from = from / 10 * 10
		out := []Bucket{}
		for sc := from; sc <= 800; sc += 10 {
			out = append(out, Bucket{Score: sc})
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
		who := names.row(c.row.TeacherID, c.row.TeacherName)
		if who.Name != "" && !contains(t.Teachers, who.Name) {
			t.Teachers = append(t.Teachers, who.Name)
		}
		t.Taught = append(t.Taught, TopTeacher{Subject: c.subj, ID: who.ID, Name: who.Name, PhotoURL: who.PhotoURL})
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
		if !seen[c.row.TeacherID] {
			seen[c.row.TeacherID] = true
			ids = append(ids, c.row.TeacherID)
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
