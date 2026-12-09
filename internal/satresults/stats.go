package satresults

import (
	"context"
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

// counting reads the counted credits and keeps each student's best per
// subject in the period, at or above the thresholds.
func (s *Service) counting(ctx context.Context, sc scope.Offices, p Period) ([]counted, Thresholds, []Office, error) {
	q := db.New(s.pool)
	set, err := q.Settings(ctx)
	if err != nil {
		return nil, Thresholds{}, nil, err
	}
	th := Thresholds{Math: int(set.MathMin), English: int(set.EnglishMin)}
	rows, err := q.Counted(ctx, db.CountedParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, th, nil, err
	}
	offices := map[int32]string{}
	type key struct {
		student int64
		subj    Subject
	}
	best := map[key]counted{}
	for _, r := range rows {
		if r.OfficeID.Valid {
			offices[r.OfficeID.Int32] = r.OfficeName
		}
		d := r.TestDate.Time
		if (!p.From.IsZero() && d.Before(p.From)) || (!p.To.IsZero() && d.After(p.To)) {
			continue
		}
		if p.Office != 0 && (!r.OfficeID.Valid || r.OfficeID.Int32 != p.Office) {
			continue
		}
		subj := Subject(r.Subject)
		c := counted{row: r, subj: subj, score: int(score(subj, r.ReadingWriting, r.Math))}
		k := key{-r.ID, subj}
		if r.StudentID.Valid {
			k.student = int64(r.StudentID.Int32)
		}
		if b, ok := best[k]; ok && (b.score > c.score || (b.score == c.score && !b.row.TestDate.Time.After(d))) {
			continue
		}
		best[k] = c
	}
	out := make([]counted, 0, len(best))
	for _, c := range best {
		if c.score >= int(threshold(c.subj, set)) {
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
	list := make([]Office, 0, len(offices))
	for id, name := range offices {
		list = append(list, Office{id, name})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return out, th, list, nil
}

// Stats is the statistics page.
func (s *Service) Stats(ctx context.Context, sc scope.Offices, p Period) (Overview, error) {
	all, th, offices, err := s.counting(ctx, sc, p)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Thresholds: th, Offices: offices, Teachers: []TeacherRow{}, Branches: []BranchRow{}, Top: []TopResult{}}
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
	results := map[int64]bool{}
	students := map[int64]bool{}
	sums := map[int32]int{}
	offs := map[int32]map[string]bool{}
	for _, c := range all {
		results[c.row.ID] = true
		students[studentKey(c.row)] = true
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
		if c.subj == Math {
			out.Totals.Math++
		} else {
			out.Totals.English++
		}
		if c.score == 800 {
			out.Totals.Perfect++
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
	out.Totals.Results, out.Totals.Students, out.Totals.Teachers = len(results), len(students), len(teachers)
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
				Total: int(c.row.Total), ReadingWriting: int(c.row.ReadingWriting), Math: int(c.row.Math), Teachers: []string{}}
			by[c.row.ID] = t
			order = append(order, t)
		}
		name := names.row(c.row.TeacherID, c.row.TeacherName).Name
		if name != "" && !contains(t.Teachers, name) {
			t.Teachers = append(t.Teachers, name)
		}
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

// row starts a teacher's row: their name now, else as the credit has it.
func (n teacherNames) row(id int32, fallback string) *TeacherRow {
	t := &TeacherRow{ID: id, Name: fallback, Offices: []string{}}
	if r, ok := n.rows[id]; ok {
		t.Name = strings.TrimSpace(strings.TrimSpace(r.FirstName) + " " + strings.TrimSpace(r.LastName))
		t.PhotoURL = photoURL(r.PhotoID)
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
