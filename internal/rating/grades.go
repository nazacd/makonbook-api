package rating

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// Term grades (spec 30): the official results of a group's exams, written
// when a sitting is published, or entered by an examiner for an exam sat
// outside the platform (mid-term and final only; those are the sheet here).
// They are a record, never worked out from practice scores; students and
// parents read them.

var yearPattern = regexp.MustCompile(`^(\d{4})/(\d{4})$`)

// TermGrade is one result, as its student reads it.
type TermGrade struct {
	GroupID      int32   `json:"group_id"`
	GroupName    string  `json:"group_name"`
	AcademicYear string  `json:"academic_year"` // "2026/2027"
	Term         string  `json:"term"`          // monthly | midterm | final
	Title        *string `json:"title"`         // the exam's; null when entered by hand
	Score        float64 `json:"score"`
	Maximum      int     `json:"maximum"`
	Percent      int     `json:"percent"`
	AwardedOn    string  `json:"awarded_on"`
}

func (s *Service) termGrades(ctx context.Context, q *ratingdb.Queries, student int32) ([]TermGrade, error) {
	rows, err := q.StudentTermGrades(ctx, student)
	if err != nil {
		return nil, err
	}
	out := make([]TermGrade, 0, len(rows))
	for _, r := range rows {
		var title *string
		if r.ExamTitle.Valid {
			title = &r.ExamTitle.String
		}
		out = append(out, TermGrade{GroupID: r.GroupID, GroupName: r.GroupName, AcademicYear: r.AcademicYear, Term: r.Term, Title: title, Score: r.Score, Maximum: int(r.Maximum),
			Percent: int(math.Round(r.Score * 100 / float64(r.Maximum))), AwardedOn: r.AwardedOn.Time.Format(dayLayout)})
	}
	return out, nil
}

// GradeSheet is a group's students with one term's grades, for the admins.
type GradeSheet struct {
	Group struct {
		ID   int32  `json:"id"`
		Name string `json:"name"`
	} `json:"group"`
	AcademicYear string         `json:"academic_year"`
	Term         string         `json:"term"`
	Students     []GradeStudent `json:"students"`
}

type GradeStudent struct {
	ClientID  int32      `json:"client_id"`
	FirstName string     `json:"first_name"`
	LastName  string     `json:"last_name"`
	Score     *float64   `json:"score"`
	Maximum   *int       `json:"maximum"`
	AwardedOn *string    `json:"awarded_on"`
	UpdatedBy *string    `json:"updated_by"`
	UpdatedAt *time.Time `json:"updated_at"`
}

func checkTerm(year, term string) error {
	m := yearPattern.FindStringSubmatch(year)
	if m == nil || m[1] >= m[2] {
		return &InputError{"the academic year is like 2026/2027"}
	}
	if term != "midterm" && term != "final" {
		return &InputError{"the term is midterm or final"}
	}
	return nil
}

func (s *Service) groupInScope(ctx context.Context, q *ratingdb.Queries, sc scope.Offices, group int32) (ratingdb.GetGroupRow, error) {
	ok, err := q.GroupInScope(ctx, ratingdb.GroupInScopeParams{ID: group, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return ratingdb.GetGroupRow{}, err
	}
	if !ok {
		return ratingdb.GetGroupRow{}, ErrNotFound
	}
	g, err := q.GetGroup(ctx, group)
	if errors.Is(err, pgx.ErrNoRows) {
		return g, ErrNotFound
	}
	return g, err
}

// GradeSheet reads a group's students with their grades of one year and term.
func (s *Service) GradeSheet(ctx context.Context, sc scope.Offices, group int32, year, term string, today time.Time) (GradeSheet, error) {
	if err := checkTerm(year, term); err != nil {
		return GradeSheet{}, err
	}
	q := ratingdb.New(s.pool)
	g, err := s.groupInScope(ctx, q, sc, group)
	if err != nil {
		return GradeSheet{}, err
	}
	rows, err := q.GroupTermGrades(ctx, ratingdb.GroupTermGradesParams{GroupID: group, Today: date(today), AcademicYear: year, Term: term})
	if err != nil {
		return GradeSheet{}, err
	}
	out := GradeSheet{AcademicYear: year, Term: term, Students: make([]GradeStudent, 0, len(rows))}
	out.Group.ID, out.Group.Name = g.ID, g.Name
	for _, r := range rows {
		st := GradeStudent{ClientID: r.ClientID, FirstName: r.FirstName, LastName: r.LastName}
		if r.Score.Valid {
			score, maximum, on, by, at := r.Score.Float64, int(r.Maximum.Int16), r.AwardedOn.Time.Format(dayLayout), r.UpdatedBy.String, r.UpdatedAt.Time.UTC()
			st.Score, st.Maximum, st.AwardedOn, st.UpdatedBy, st.UpdatedAt = &score, &maximum, &on, &by, &at
		}
		out.Students = append(out.Students, st)
	}
	return out, nil
}

// GradeInput is one student's result; a null score removes it.
type GradeInput struct {
	ClientID int32    `json:"client_id"`
	Score    *float64 `json:"score"`
}

// SaveGrades writes a term's grades of a group (a null score takes one
// away), all out of the same maximum and awarded on the same day, and
// returns the sheet.
func (s *Service) SaveGrades(ctx context.Context, sc scope.Offices, by string, group int32, year, term string, maximum int, awardedOn, today time.Time, in []GradeInput) (GradeSheet, error) {
	if err := checkTerm(year, term); err != nil {
		return GradeSheet{}, err
	}
	if maximum < 1 || maximum > 1600 {
		return GradeSheet{}, &InputError{"the maximum is 1 to 1600"}
	}
	if awardedOn.After(today) {
		return GradeSheet{}, &InputError{"the date is today or earlier"}
	}
	q := ratingdb.New(s.pool)
	if _, err := s.groupInScope(ctx, q, sc, group); err != nil {
		return GradeSheet{}, err
	}
	roster, err := q.Roster(ctx, ratingdb.RosterParams{GroupID: group, Today: date(today)})
	if err != nil {
		return GradeSheet{}, err
	}
	inGroup := map[int32]bool{}
	for _, st := range roster {
		inGroup[st.ClientID] = true
	}
	for _, g := range in {
		if !inGroup[g.ClientID] {
			return GradeSheet{}, &InputError{fmt.Sprintf("student %d is not in this group", g.ClientID)}
		}
		if g.Score != nil && (*g.Score < 0 || *g.Score > float64(maximum) || math.IsNaN(*g.Score)) {
			return GradeSheet{}, &InputError{fmt.Sprintf("a score is 0 to %d", maximum)}
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return GradeSheet{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op once committed
	qtx := q.WithTx(tx)
	for _, g := range in {
		if g.Score == nil {
			err = qtx.DeleteTermGrade(ctx, ratingdb.DeleteTermGradeParams{StudentClientID: g.ClientID, GroupID: group, AcademicYear: year, Term: term})
		} else {
			err = qtx.UpsertTermGrade(ctx, ratingdb.UpsertTermGradeParams{StudentClientID: g.ClientID, GroupID: group, AcademicYear: year, Term: term,
				Score: math.Round(*g.Score*100) / 100, Maximum: int16(maximum), AwardedOn: date(awardedOn), UpdatedBy: by})
		}
		if err != nil {
			return GradeSheet{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return GradeSheet{}, err
	}
	return s.GradeSheet(ctx, sc, group, year, term, today)
}
