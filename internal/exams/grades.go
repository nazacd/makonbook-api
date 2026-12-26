package exams

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/exams/examsdb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Course grades (spec 40, D61). A group's course runs to its next final (the
// same group goes on from level to level, so finals end courses, never the
// group's name). Each student's grade of a course is worked out on read from
// four parts (teacher assessment, monthly exams, mid-term, final) with the
// examiners' weights: a part with nothing in it yet is left out and the
// others are scaled up to 100. Nothing is stored.

const dayFormat = "2006-01-02"

// GradeSettings is how grades are made (spec 40.2), one for the school.
type GradeSettings struct {
	Weights           Weights    `json:"weights"`
	DropLowestMonthly bool       `json:"drop_lowest_monthly"`
	Scale             []Band     `json:"scale"` // from the top; the last from 0
	UpdatedBy         *string    `json:"updated_by"`
	UpdatedAt         *time.Time `json:"updated_at"`
}

// Weights are the four parts' shares of a grade; they add up to 100.
type Weights struct {
	Rating  int `json:"rating"`
	Monthly int `json:"monthly"`
	Midterm int `json:"midterm"`
	Final   int `json:"final"`
}

// Band is a letter of the scale: a grade from From percent up gets it.
type Band struct {
	From   float64 `json:"from"`
	Letter string  `json:"letter"`
	Points float64 `json:"points"`
}

// Course is a group's stretch between two finals (spec 40.1).
type Course struct {
	Number  int          `json:"number"`  // the group's first is 1
	From    *string      `json:"from"`    // its first day; null: from the start
	To      *string      `json:"to"`      // its final's day; null: no final yet
	Finals  []CourseExam `json:"finals"`  // what ends it (normally one)
	Current bool         `json:"current"` // the group's latest course
	SoFar   bool         `json:"so_far"`  // its final isn't published yet
}

// CourseExam is an exam of a group's course.
type CourseExam struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // monthly | midterm | final
	Title     string `json:"title"`
	Date      string `json:"date"`      // its main sitting's day
	Published bool   `json:"published"` // its main sitting's results are out
}

// Grade is a course's grade: a percent and its letter on the scale.
type Grade struct {
	Percent float64 `json:"percent"`
	Letter  string  `json:"letter"`
	Points  float64 `json:"points"`
	exact   float64 // the percent not rounded
}

// OutOfFive is the grade as parents read it.
func (g Grade) OutOfFive() float64 { return OutOfFive(g.exact) }

// Part is one of a grade's four parts.
type Part struct {
	Percent float64 `json:"percent"`
	Count   int     `json:"count"`  // the ratings, or the results that count
	Weight  float64 `json:"weight"` // its share of this grade, out of 100, with the missing parts left out
	exact   float64
}

// OutOfFive is the part as parents read it.
func (p Part) OutOfFive() float64 { return OutOfFive(p.exact) }

// Parts are a grade's four; null where the student has nothing yet.
type Parts struct {
	Rating  *Part `json:"rating"`
	Monthly *Part `json:"monthly"`
	Midterm *Part `json:"midterm"`
	Final   *Part `json:"final"`
}

// CourseResult is a result of a student's that counts in a course.
type CourseResult struct {
	ExamID  *string  `json:"exam_id"` // null: entered by hand
	Kind    string   `json:"kind"`    // monthly | midterm | final
	Title   string   `json:"title"`
	Date    string   `json:"date"`
	Status  string   `json:"status"` // checked | absent | late | annulled | by_hand
	Score   *float64 `json:"score"`  // null for absent, late and annulled (they count 0)
	Maximum *int     `json:"maximum"`
	Percent float64  `json:"percent"`
	Dropped bool     `json:"dropped"` // the lowest monthly exam, left out
	exact   float64
}

// OutOfFive is the result as parents read it.
func (r CourseResult) OutOfFive() float64 { return OutOfFive(r.exact) }

// StudentGrade is one student's grade of a course.
type StudentGrade struct {
	Grade   *Grade         `json:"grade"` // null while nothing counts
	Parts   Parts          `json:"parts"`
	Results []CourseResult `json:"results"`
}

// GroupGrades is a group's course for the examiners.
type GroupGrades struct {
	Group    GroupRef            `json:"group"`
	Courses  []Course            `json:"courses"` // oldest first
	Course   Course              `json:"course"`  // the one shown
	Exams    []CourseExam        `json:"exams"`   // the course's, by day
	Students []GroupGradeStudent `json:"students"`
	Settings GradeSettings       `json:"settings"`
}

// GroupRef names a group.
type GroupRef struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// GroupGradeStudent is a row of the examiners' table: the group's students
// now, and anyone else with something in the course.
type GroupGradeStudent struct {
	ClientID  int32  `json:"client_id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Current   bool   `json:"current"` // in the group now
	StudentGrade
}

// MyCourse is a course of a student's, with their grade.
type MyCourse struct {
	Group  GroupRef `json:"group"`
	Course Course   `json:"course"`
	StudentGrade
}

// MyGrades is what a student reads: their courses, the current ones first.
type MyGrades struct {
	Courses []MyCourse `json:"courses"`
	Weights Weights    `json:"weights"`
}

// The settings ----------------------------------------------------------------------

// GradeSettings reads how grades are made.
func (s *Service) GradeSettings(ctx context.Context) (GradeSettings, error) {
	return loadGradeSettings(ctx, examsdb.New(s.pool))
}

func loadGradeSettings(ctx context.Context, q *examsdb.Queries) (GradeSettings, error) {
	row, err := q.GradeSettings(ctx)
	if err != nil {
		return GradeSettings{}, err
	}
	out := GradeSettings{
		Weights:           Weights{Rating: int(row.RatingWeight), Monthly: int(row.MonthlyWeight), Midterm: int(row.MidtermWeight), Final: int(row.FinalWeight)},
		DropLowestMonthly: row.DropLowestMonthly,
	}
	if err := json.Unmarshal(row.Scale, &out.Scale); err != nil {
		return GradeSettings{}, fmt.Errorf("grade scale: %w", err)
	}
	slices.SortFunc(out.Scale, func(a, b Band) int { return cmp.Compare(b.From, a.From) })
	if row.UpdatedBy.Valid {
		by, at := row.UpdatedBy.String, row.UpdatedAt.Time.UTC()
		out.UpdatedBy, out.UpdatedAt = &by, &at
	}
	return out, nil
}

// SaveGradeSettings changes how grades are made; every grade follows at once.
func (s *Service) SaveGradeSettings(ctx context.Context, by string, in GradeSettings) (GradeSettings, error) {
	scale, err := checkGradeSettings(in)
	if err != nil {
		return GradeSettings{}, err
	}
	raw, err := json.Marshal(scale)
	if err != nil {
		return GradeSettings{}, err
	}
	w := in.Weights
	q := examsdb.New(s.pool)
	if err := q.SaveGradeSettings(ctx, examsdb.SaveGradeSettingsParams{
		//nolint:gosec // checkGradeSettings keeps each weight within 0..100
		RatingWeight: int16(w.Rating), MonthlyWeight: int16(w.Monthly), MidtermWeight: int16(w.Midterm), FinalWeight: int16(w.Final),
		DropLowestMonthly: in.DropLowestMonthly, Scale: raw, UpdatedBy: optText(by),
	}); err != nil {
		return GradeSettings{}, err
	}
	return loadGradeSettings(ctx, q)
}

// checkGradeSettings checks the weights and returns the scale tidied: from
// the top, letters trimmed, percents to a tenth, points to a hundredth.
func checkGradeSettings(in GradeSettings) ([]Band, error) {
	w := in.Weights
	for _, v := range []int{w.Rating, w.Monthly, w.Midterm, w.Final} {
		if v < 0 || v > 100 {
			return nil, &InputError{"a weight is 0 to 100"}
		}
	}
	if w.Rating+w.Monthly+w.Midterm+w.Final != 100 {
		return nil, &InputError{"the weights add up to 100"}
	}
	if len(in.Scale) == 0 || len(in.Scale) > 15 {
		return nil, &InputError{"the scale has 1 to 15 letters"}
	}
	scale := make([]Band, 0, len(in.Scale))
	letters := map[string]bool{}
	for _, b := range in.Scale {
		b.Letter = strings.TrimSpace(b.Letter)
		if n := utf8.RuneCountInString(b.Letter); n < 1 || n > 4 {
			return nil, &InputError{"a letter is 1 to 4 characters"}
		}
		if letters[b.Letter] {
			return nil, &InputError{"each letter once"}
		}
		letters[b.Letter] = true
		if math.IsNaN(b.From) || b.From < 0 || b.From > 100 {
			return nil, &InputError{"a letter starts at 0 to 100 %"}
		}
		if math.IsNaN(b.Points) || b.Points < 0 || b.Points > 10 {
			return nil, &InputError{"a letter's points are 0 to 10"}
		}
		b.From, b.Points = round1(b.From), math.Round(b.Points*100)/100
		scale = append(scale, b)
	}
	slices.SortFunc(scale, func(a, b Band) int { return cmp.Compare(b.From, a.From) })
	for i := 1; i < len(scale); i++ {
		if scale[i].From == scale[i-1].From {
			return nil, &InputError{"two letters start at the same percent"}
		}
	}
	if scale[len(scale)-1].From != 0 {
		return nil, &InputError{"the lowest letter starts at 0 %"}
	}
	return scale, nil
}

// letterOf is the scale's letter for a percent.
func letterOf(scale []Band, percent float64) (string, float64) {
	for _, b := range scale { // from the top
		if percent >= b.From {
			return b.Letter, b.Points
		}
	}
	return "", 0
}

// Working grades out --------------------------------------------------------------------

func round1(x float64) float64 { return math.Round(x*10) / 10 }

// courseBook is a group's courses and where its exams fall.
type courseBook struct {
	courses []Course
	ends    []string              // the finals' days, ascending: course i ends on ends[i]
	exams   map[string]CourseExam // by id
	order   []string              // the exams' ids by day
}

// bookOf lays a group's courses out from its exams (by day).
func bookOf(exams []CourseExam) courseBook {
	b := courseBook{exams: map[string]CourseExam{}}
	for _, e := range exams {
		b.exams[e.ID] = e
		b.order = append(b.order, e.ID)
		if e.Kind == "final" && (len(b.ends) == 0 || b.ends[len(b.ends)-1] != e.Date) {
			b.ends = append(b.ends, e.Date)
		}
	}
	for i := 0; i <= len(b.ends); i++ {
		c := Course{Number: i + 1, Finals: []CourseExam{}, Current: i == len(b.ends), SoFar: true}
		if i > 0 {
			from := nextDay(b.ends[i-1])
			c.From = &from
		}
		if i < len(b.ends) {
			to := b.ends[i]
			c.To = &to
			c.SoFar = false
			for _, e := range exams {
				if e.Kind == "final" && e.Date == to {
					c.Finals = append(c.Finals, e)
					if !e.Published {
						c.SoFar = true
					}
				}
			}
		}
		b.courses = append(b.courses, c)
	}
	return b
}

func nextDay(day string) string {
	t, err := time.Parse(dayFormat, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, 1).Format(dayFormat)
}

// courseOf is the index of the course a day falls in: a final's day is its
// course's last.
func (b courseBook) courseOf(day string) int { return sort.SearchStrings(b.ends, day) }

// examsIn lists a course's exams by day.
func (b courseBook) examsIn(i int) []CourseExam {
	out := []CourseExam{}
	for _, id := range b.order {
		if e := b.exams[id]; b.courseOf(e.Date) == i {
			out = append(out, e)
		}
	}
	return out
}

// tally is what a student has in a course.
type tally struct {
	ratings []int // each a percent: the five in halves add up to it
	results []CourseResult
}

type gradeData struct {
	exams   map[int32][]CourseExam // by group, by day
	results []examsdb.GradeResultsRow
	missed  []examsdb.GradeMissedRow
	ratings []examsdb.GradeRatingsRow
}

// tallies sorts a group's results, zeros and ratings into its courses, by
// student and course.
func (b courseBook) tallies(group int32, d gradeData) map[int32]map[int]*tally {
	out := map[int32]map[int]*tally{}
	at := func(student int32, course int) *tally {
		if out[student] == nil {
			out[student] = map[int]*tally{}
		}
		if out[student][course] == nil {
			out[student][course] = &tally{}
		}
		return out[student][course]
	}
	type key struct {
		student int32
		exam    string
	}
	given := map[key]bool{}
	for _, r := range d.results {
		if r.GroupID != group || r.Maximum <= 0 {
			continue
		}
		score, maximum := r.Score, int(r.Maximum)
		res := CourseResult{Kind: r.Term, Title: kindWords[r.Term], Date: r.AwardedOn.Time.Format(dayFormat), Status: "by_hand",
			Score: &score, Maximum: &maximum, Percent: score * 100 / float64(maximum)}
		if r.ExamID.Valid {
			id := uuidString(r.ExamID)
			given[key{r.StudentClientID, id}] = true
			res.ExamID, res.Status = &id, StatusChecked
			if e, ok := b.exams[id]; ok { // an exam belongs to the course of its main sitting, retakes and all
				res.Title, res.Date = e.Title, e.Date
			}
		}
		t := at(r.StudentClientID, b.courseOf(res.Date))
		t.results = append(t.results, res)
	}
	zeros := map[key]string{} // the latest status
	var keys []key
	for _, m := range d.missed {
		k := key{m.StudentClientID, uuidString(m.ExamID)}
		if m.GroupID != group || given[k] {
			continue
		}
		if _, seen := zeros[k]; !seen {
			keys = append(keys, k)
		}
		zeros[k] = m.Status
	}
	for _, k := range keys {
		e, ok := b.exams[k.exam]
		if !ok {
			continue
		}
		id := k.exam
		t := at(k.student, b.courseOf(e.Date))
		t.results = append(t.results, CourseResult{ExamID: &id, Kind: e.Kind, Title: e.Title, Date: e.Date, Status: zeros[k]})
	}
	for _, r := range d.ratings {
		if r.GroupID != group {
			continue
		}
		t := at(r.StudentClientID, b.courseOf(r.LessonDate.Time.Format(dayFormat)))
		t.ratings = append(t.ratings, int(r.Points))
	}
	return out
}

// gradeOf works a student's grade of a course out of what they have in it.
func gradeOf(t *tally, set GradeSettings) StudentGrade {
	out := StudentGrade{Results: []CourseResult{}}
	if t == nil {
		return out
	}
	out.Results = append(out.Results, t.results...)
	slices.SortStableFunc(out.Results, func(a, b CourseResult) int {
		return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(a.Title, b.Title))
	})
	if set.DropLowestMonthly {
		low, n := -1, 0
		for i, r := range out.Results {
			if r.Kind == "monthly" {
				n++
				if low < 0 || r.Percent < out.Results[low].Percent {
					low = i
				}
			}
		}
		if n >= 3 {
			out.Results[low].Dropped = true
		}
	}
	type part struct {
		weight int
		sum    float64
		n      int
		to     **Part
	}
	parts := []*part{
		{weight: set.Weights.Rating, to: &out.Parts.Rating},
		{weight: set.Weights.Monthly, to: &out.Parts.Monthly},
		{weight: set.Weights.Midterm, to: &out.Parts.Midterm},
		{weight: set.Weights.Final, to: &out.Parts.Final},
	}
	for _, p := range t.ratings {
		parts[0].sum += float64(p)
		parts[0].n++
	}
	for _, r := range out.Results {
		if r.Dropped {
			continue
		}
		i := map[string]int{"monthly": 1, "midterm": 2, "final": 3}[r.Kind]
		if i == 0 {
			continue
		}
		parts[i].sum += r.Percent
		parts[i].n++
	}
	total := 0
	for _, p := range parts {
		if p.n > 0 {
			total += p.weight
		}
	}
	var sum float64
	for _, p := range parts {
		if p.n == 0 {
			continue
		}
		mean := p.sum / float64(p.n)
		part := &Part{Percent: round1(mean), Count: p.n, exact: mean}
		if total > 0 {
			part.Weight = round1(float64(p.weight) * 100 / float64(total))
			sum += float64(p.weight) * mean
		}
		*p.to = part
	}
	for i := range out.Results {
		out.Results[i].exact = out.Results[i].Percent
		out.Results[i].Percent = round1(out.Results[i].Percent)
	}
	if total > 0 {
		percent := round1(sum / float64(total))
		letter, points := letterOf(set.Scale, percent)
		out.Grade = &Grade{Percent: percent, Letter: letter, Points: points, exact: sum / float64(total)}
	}
	return out
}

// Reading --------------------------------------------------------------------------------

// gradeData reads what grades are made of in these groups, of one student or
// (0) everyone.
func (s *Service) gradeData(ctx context.Context, q *examsdb.Queries, groups []int32, student int32) (gradeData, error) {
	d := gradeData{exams: map[int32][]CourseExam{}}
	exams, err := q.GradeExams(ctx, groups)
	if err != nil {
		return d, err
	}
	for _, e := range exams {
		d.exams[e.GroupID] = append(d.exams[e.GroupID], CourseExam{ID: uuidString(e.ID), Kind: e.Kind, Title: e.Title,
			Date: s.day(e.StartsAt), Published: e.Published})
	}
	for _, list := range d.exams {
		slices.SortStableFunc(list, func(a, b CourseExam) int { return cmp.Compare(a.Date, b.Date) })
	}
	if d.results, err = q.GradeResults(ctx, examsdb.GradeResultsParams{GroupIds: groups, Student: student}); err != nil {
		return d, err
	}
	if d.missed, err = q.GradeMissed(ctx, examsdb.GradeMissedParams{GroupIds: groups, Student: student}); err != nil {
		return d, err
	}
	if d.ratings, err = q.GradeRatings(ctx, examsdb.GradeRatingsParams{GroupIds: groups, Student: student}); err != nil {
		return d, err
	}
	return d, nil
}

// day is a moment's school date.
func (s *Service) day(t pgtype.Timestamptz) string { return t.Time.In(s.location).Format(dayFormat) }

// GroupGrades is a group's course (number, or 0 for the current one) with each
// student's grade, for the examiners.
func (s *Service) GroupGrades(ctx context.Context, sc scope.Offices, group int32, number int) (GroupGrades, error) {
	q := examsdb.New(s.pool)
	found, err := q.GroupsInScope(ctx, examsdb.GroupsInScopeParams{Ids: []int32{group}, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return GroupGrades{}, err
	}
	if len(found) == 0 {
		return GroupGrades{}, ErrNotFound
	}
	set, err := loadGradeSettings(ctx, q)
	if err != nil {
		return GroupGrades{}, err
	}
	d, err := s.gradeData(ctx, q, []int32{group}, 0)
	if err != nil {
		return GroupGrades{}, err
	}
	b := bookOf(d.exams[group])
	if number == 0 {
		number = len(b.courses)
	}
	if number < 1 || number > len(b.courses) {
		return GroupGrades{}, ErrNotFound
	}
	i := number - 1
	tallies := b.tallies(group, d)
	var others []int32
	for student, by := range tallies {
		if by[i] != nil {
			others = append(others, student)
		}
	}
	rows, err := q.GradeStudents(ctx, examsdb.GradeStudentsParams{GroupID: group, Today: pgtype.Date{Time: s.today(), Valid: true}, Others: others})
	if err != nil {
		return GroupGrades{}, err
	}
	out := GroupGrades{Group: GroupRef{ID: found[0].ID, Name: found[0].Name}, Courses: b.courses, Course: b.courses[i],
		Exams: b.examsIn(i), Students: make([]GroupGradeStudent, 0, len(rows)), Settings: set}
	for _, r := range rows {
		t := tallies[r.ClientID][i]
		if t == nil && !r.Current {
			continue
		}
		out.Students = append(out.Students, GroupGradeStudent{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName,
			Current: r.Current, StudentGrade: gradeOf(t, set)})
	}
	return out, nil
}

// StudentGrades is a student's courses with their grades (spec 40.3): the
// ones they have something in, the current ones first.
func (s *Service) StudentGrades(ctx context.Context, student int32) (MyGrades, error) {
	q := examsdb.New(s.pool)
	set, err := loadGradeSettings(ctx, q)
	if err != nil {
		return MyGrades{}, err
	}
	out := MyGrades{Courses: []MyCourse{}, Weights: set.Weights}
	groups, err := q.StudentGradeGroups(ctx, examsdb.StudentGradeGroupsParams{Student: student, Today: pgtype.Date{Time: s.today(), Valid: true}})
	if err != nil || len(groups) == 0 {
		return out, err
	}
	ids := make([]int32, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	d, err := s.gradeData(ctx, q, ids, student)
	if err != nil {
		return MyGrades{}, err
	}
	for _, g := range groups {
		b := bookOf(d.exams[g.ID])
		mine := b.tallies(g.ID, d)[student]
		for i, c := range b.courses {
			if t := mine[i]; t != nil {
				out.Courses = append(out.Courses, MyCourse{Group: GroupRef{ID: g.ID, Name: g.Name}, Course: c, StudentGrade: gradeOf(t, set)})
			}
		}
	}
	slices.SortStableFunc(out.Courses, func(a, b MyCourse) int {
		if a.Course.Current != b.Course.Current {
			if a.Course.Current {
				return -1
			}
			return 1
		}
		return -cmp.Compare(deref(a.Course.To), deref(b.Course.To))
	})
	return out, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// OutOfFive is a percent as the 0 to 5 parents read, with one decimal (spec
// 12.6): the course grade, its parts and each exam's result. From the percent
// as it is worked out, not as it is shown: a figure is rounded once.
func OutOfFive(percent float64) float64 { return round1(percent / 20) }

// ResultDays is the school's date each of a student's exams' results came out
// (last), by the exam's id.
func (s *Service) ResultDays(ctx context.Context, student int32) (map[string]string, error) {
	rows, err := examsdb.New(s.pool).ResultDays(ctx, student)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[uuidString(r.ExamID)] = s.day(r.PublishedAt)
	}
	return out, nil
}
