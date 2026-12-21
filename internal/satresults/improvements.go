package satresults

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The improvements (spec 37.8, D70): students HolliHop knows with more than
// one counted result, each with their sittings in order, how their score
// changed from the first to the latest, and the sitting that has each
// subject's points (spec 37.7's latest score). A student is listed for
// every teacher credited with any of their sittings, and for a branch admin
// when any of their sittings is credited in the admin's branches.

// Improvement is one student's sittings.
type Improvement struct {
	StudentID int32                `json:"student_id"`
	Name      string               `json:"name"`
	Sittings  []ImprovementSitting `json:"sittings"`
	// Change: the latest sitting's scores less the first's (0 for a
	// section either of them doesn't show).
	Change ScoreChange `json:"change"`

	teachers map[int32]bool
	latest   time.Time
}

// ScoreChange is how much a score moved.
type ScoreChange struct {
	Total          int `json:"total"`
	ReadingWriting int `json:"reading_writing"`
	Math           int `json:"math"`
}

// ImprovementSitting is one of a student's counted results.
type ImprovementSitting struct {
	ID             int64            `json:"id"`
	TestDate       string           `json:"test_date"`
	Total          int              `json:"total"`
	ReadingWriting int              `json:"reading_writing"`
	Math           int              `json:"math"`
	Points         []string         `json:"points"` // the subjects whose points it has
	Teachers       []SittingTeacher `json:"teachers"`

	paper string // the name on the certificate
}

// SittingTeacher is a teacher credited with a sitting's subject (each share
// of a split one).
type SittingTeacher struct {
	Subject   string `json:"subject"`
	TeacherID int32  `json:"teacher_id"`
	Name      string `json:"name"`
}

// ImprovementPage is a page of the improvements, 50 students a page.
type ImprovementPage struct {
	Students []Improvement `json:"students"`
	Total    int           `json:"total"`
}

// Improvements lists the students with more than one result: a teacher's
// (0: everyone's), a search in the names; the biggest rise first.
func (s *Service) Improvements(ctx context.Context, sc scope.Offices, teacher int32, query string, page int) (ImprovementPage, error) {
	if teacher < 0 {
		return ImprovementPage{}, &InputError{"unknown teacher"}
	}
	q := db.New(s.pool)
	all, err := s.improvements(ctx, q, sc, teacher)
	if err != nil {
		return ImprovementPage{}, err
	}
	words := strings.Fields(fold(query))
	found := all[:0]
	for _, im := range all {
		if im.named(words) {
			found = append(found, im)
		}
	}
	out := ImprovementPage{Students: []Improvement{}, Total: len(found)}
	page = min(max(page, 0), 1<<20)
	if from := page * pageSize; from < len(found) {
		out.Students = append(out.Students, found[from:min(from+pageSize, len(found))]...)
	}
	return out, nil
}

// named says whether every word searched is in the student's name, as
// HolliHop or a certificate has it.
func (im Improvement) named(words []string) bool {
	if len(words) == 0 {
		return true
	}
	names := fold(im.Name)
	for _, st := range im.Sittings {
		names += " " + fold(st.paper)
	}
	for _, w := range words {
		if !strings.Contains(names, w) {
			return false
		}
	}
	return true
}

// improvements are every student listed for the scope and the teacher, in
// order: the biggest rise in the total first, then the latest sitting.
func (s *Service) improvements(ctx context.Context, q *db.Queries, sc scope.Offices, teacher int32) ([]Improvement, error) {
	rows, err := q.ImprovementSittings(ctx, db.ImprovementSittingsParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	credited, err := q.SittingTeachers(ctx, ids)
	if err != nil {
		return nil, err
	}
	tids := []int32{}
	for _, c := range credited {
		tids = append(tids, c.TeacherID)
	}
	names, err := s.teacherNamesOf(ctx, tids)
	if err != nil {
		return nil, err
	}
	teachers := map[int64][]SittingTeacher{}
	for _, c := range credited {
		teachers[c.ResultID] = append(teachers[c.ResultID],
			SittingTeacher{Subject: c.Subject, TeacherID: c.TeacherID, Name: names.row(c.TeacherID, c.TeacherName).Name})
	}
	pl, err := s.places.Load(ctx)
	if err != nil {
		return nil, err
	}
	latest, err := s.latest(ctx, q, pl, 0)
	if err != nil {
		return nil, err
	}
	var out []Improvement
	inScope := false
	for i, r := range rows {
		if i == 0 || r.StudentID != rows[i-1].StudentID {
			out = append(out, Improvement{StudentID: r.StudentID, teachers: map[int32]bool{}})
			inScope = false
		}
		im := &out[len(out)-1]
		st := ImprovementSitting{ID: r.ID, TestDate: r.TestDate.Time.Format(time.DateOnly), Total: int(r.Total),
			ReadingWriting: int(r.ReadingWriting), Math: int(r.Math), Points: []string{}, Teachers: teachers[r.ID]}
		if st.Total == 0 {
			st.Total = st.ReadingWriting + st.Math // the report didn't show it
		}
		if st.Teachers == nil {
			st.Teachers = []SittingTeacher{}
		}
		for _, subj := range Subjects {
			if cur, ok := latest[sitKey{r.StudentID, subj}]; ok && cur.id == r.ID {
				st.Points = append(st.Points, string(subj))
			}
		}
		for _, t := range st.Teachers {
			im.teachers[t.TeacherID] = true
		}
		st.paper = r.PaperName
		im.Sittings = append(im.Sittings, st)
		im.latest = r.TestDate.Time
		if n := strings.TrimSpace(r.StudentName); n != "" {
			im.Name = n
		}
		inScope = inScope || r.InScope
		if i+1 == len(rows) || rows[i+1].StudentID != r.StudentID {
			if !inScope || (teacher != 0 && !im.teachers[teacher]) {
				out = out[:len(out)-1]
				continue
			}
			im.finish()
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Change.Total != b.Change.Total {
			return a.Change.Total > b.Change.Total
		}
		if !a.latest.Equal(b.latest) {
			return a.latest.After(b.latest)
		}
		return a.StudentID < b.StudentID
	})
	if out == nil {
		out = []Improvement{}
	}
	return out, nil
}

// finish works out the change and names a student HolliHop gave no name
// for by their latest certificate.
func (im *Improvement) finish() {
	first, last := im.Sittings[0], im.Sittings[len(im.Sittings)-1]
	im.Change = ScoreChange{Total: diff(first.Total, last.Total), ReadingWriting: diff(first.ReadingWriting, last.ReadingWriting),
		Math: diff(first.Math, last.Math)}
	if im.Name == "" {
		im.Name = strings.TrimSpace(last.paper)
	}
}

// diff is how much a section moved, 0 when either sitting doesn't show it.
func diff(from, to int) int {
	if from <= 0 || to <= 0 {
		return 0
	}
	return to - from
}
