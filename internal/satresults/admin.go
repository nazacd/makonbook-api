package satresults

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/hollihop"
	"github.com/nazacd/makonbook-api/internal/places"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The admin panel's side (spec 37.8): the results, the ones to review, a
// person choosing the student or a subject's teacher, and the settings.

// Item is a result in the list.
type Item struct {
	ID             int64        `json:"id"`
	Kind           string       `json:"kind"`
	Validity       string       `json:"validity"`
	PaperName      string       `json:"paper_name"`
	StudentID      *int32       `json:"student_id"`
	StudentName    string       `json:"student_name"`
	TestDate       string       `json:"test_date"`
	Total          int          `json:"total"`
	ReadingWriting int          `json:"reading_writing"`
	Math           int          `json:"math"`
	Status         string       `json:"status"`
	Note           string       `json:"note"`
	Match          string       `json:"match"`
	MatchWhy       string       `json:"match_why"`
	Credits        []ItemCredit `json:"credits"`
	ReviewedBy     string       `json:"reviewed_by"`
	CreatedAt      time.Time    `json:"created_at"`
	HasFile        bool         `json:"has_file"`
}

// ItemCredit is a result's teacher and place in a subject (no teacher: the
// place alone; neither: nowhere), and what the score earns.
type ItemCredit struct {
	Subject     string  `json:"subject"`
	Score       int     `json:"score"`
	Points      float64 `json:"points"`
	Reaches     bool    `json:"reaches"` // earns points
	TeacherID   *int32  `json:"teacher_id"`
	TeacherName string  `json:"teacher_name"`
	GroupName   string  `json:"group_name"`
	OfficeID    *int32  `json:"office_id"`
	OfficeName  string  `json:"office_name"`
	Manual      bool    `json:"manual"`
	// Shares: the subject split between teachers by a person (spec 37.8),
	// each with its part of Points; empty when it isn't split.
	Shares []CreditShare `json:"shares"`
	// Earns: whether the credit earns points and a bonus (spec 37.4), and
	// WhyNot why not; Bonus what the score pays (spec 37.11), to the
	// teacher or, in a split, the share marked for it.
	Earns  bool   `json:"earns"`
	WhyNot string `json:"why_not"`
	Bonus  int64  `json:"bonus"`
	// ReplacedBy: a later sitting of the student's has the subject's points
	// instead (spec 37.7's latest score); the bonus stays. Nil when none.
	ReplacedBy *Replacement `json:"replaced_by"`

	studiedUntil time.Time
	taughtDays   int
}

// CreditShare is one teacher's share of a split subject.
type CreditShare struct {
	TeacherID   int32   `json:"teacher_id"`
	TeacherName string  `json:"teacher_name"`
	GroupName   string  `json:"group_name"`
	OfficeID    *int32  `json:"office_id"`
	OfficeName  string  `json:"office_name"`
	Points      float64 `json:"points"`
	// Bonus: this share gets the subject's whole bonus (spec 37.8).
	// TaughtDays and LastDay: the teacher's lessons with the student as
	// HolliHop has them (0 and null: none).
	Bonus      bool    `json:"bonus"`
	TaughtDays int     `json:"taught_days"`
	LastDay    *string `json:"last_day"`
}

// Page is a page of the results list.
type Page struct {
	Results  []Item         `json:"results"`
	Total    int            `json:"total"`
	Statuses map[string]int `json:"statuses"`
	// Views count the list's two other tabs (spec 37.8): the students with
	// more than one result, and the self-studied results. Teachers are the
	// ones credited with results, for the teacher filter. Both follow the
	// scope and the teacher, like Statuses, and not the search.
	Views    Views           `json:"views"`
	Teachers []TeacherOption `json:"teachers"`
}

// Views counts the list's tabs that aren't a status.
type Views struct {
	Improvements int `json:"improvements"`
	SelfStudy    int `json:"self_study"`
}

// TeacherOption is a teacher to filter the list by, with their results.
type TeacherOption struct {
	ID      int32  `json:"id"`
	Name    string `json:"name"`
	Results int    `json:"results"`
}

// ListFilter is what the results list keeps: a status ("" for all) or a
// view (ViewSelfStudy; improvements have their own list), a teacher (0:
// everyone) and a search in the names.
type ListFilter struct {
	Status  string
	View    string
	Teacher int32
	Query   string
}

// The list's views (spec 37.8).
const (
	ViewImprovements = "improvements"
	ViewSelfStudy    = "self_study"
)

// Detail is one result with what a person needs to settle it.
type Detail struct {
	Item
	Locator    string      `json:"locator"`
	Source     string      `json:"source"`
	Problems   []string    `json:"problems"`
	MatchScore *float64    `json:"match_score"`
	Candidates []Candidacy `json:"candidates"`
	Posts      []PostView  `json:"posts"`
	ReviewedAt *time.Time  `json:"reviewed_at"`
	// Places are where a subject can be credited by hand: the Online
	// department and the branches (spec 38.5).
	Places places.Options `json:"places"`
	// History: the student's counted results and this one, oldest first,
	// with the subjects each has the points of (spec 37.8's score
	// history); empty without a student.
	History []HistorySitting `json:"history"`
}

// Replacement is the later result that has a subject's points.
type Replacement struct {
	ResultID int64  `json:"result_id"`
	TestDate string `json:"test_date"`
}

// HistorySitting is one of a student's results in their score history.
type HistorySitting struct {
	ID             int64    `json:"id"`
	TestDate       string   `json:"test_date"`
	Total          int      `json:"total"`
	ReadingWriting int      `json:"reading_writing"`
	Math           int      `json:"math"`
	Counted        bool     `json:"counted"`
	Points         []string `json:"points"` // the subjects whose points it has
}

// Candidacy is a student who may be the one, and who taught them before
// the sitting.
type Candidacy struct {
	ID      int32         `json:"id"`
	Name    string        `json:"name"`
	Score   float64       `json:"score"`
	Studied bool          `json:"studied"` // in a group before the test
	Credits []CreditGuess `json:"credits"`
}

// CreditGuess is the teacher a subject would go to.
type CreditGuess struct {
	Subject     string `json:"subject"`
	TeacherID   int32  `json:"teacher_id"`
	TeacherName string `json:"teacher_name"`
	GroupName   string `json:"group_name"`
	OfficeName  string `json:"office_name"`
}

type PostView struct {
	ID         int64     `json:"id"`
	Source     string    `json:"source"`
	Topic      string    `json:"topic"`
	SenderName string    `json:"sender_name"`
	Caption    string    `json:"caption"`
	PostedAt   time.Time `json:"posted_at"`
	Outcome    string    `json:"outcome"`
	Link       string    `json:"link"` // the message in Telegram, when it can be opened
}

const pageSize = 50

// Results lists results (spec 37.8) by the filter, 50 a page.
func (s *Service) Results(ctx context.Context, sc scope.Offices, f ListFilter, page int) (Page, error) {
	switch f.Status {
	case "", StatusCounted, StatusReview, StatusNotOurs, StatusRejected:
	default:
		return Page{}, &InputError{"unknown status"}
	}
	switch f.View {
	case "", ViewSelfStudy:
	case ViewImprovements:
		return Page{}, &InputError{"the improvements have their own list"}
	default:
		return Page{}, &InputError{"unknown view"}
	}
	if f.Teacher < 0 {
		return Page{}, &InputError{"unknown teacher"}
	}
	q := db.New(s.pool)
	set, err := q.Settings(ctx)
	if err != nil {
		return Page{}, err
	}
	self, err := s.selfStudied(ctx, q, sc, f.Teacher)
	if err != nil {
		return Page{}, err
	}
	params := db.ResultsParams{Status: f.Status, Query: strings.TrimSpace(f.Query), AllOffices: sc.All, OfficeIds: sc.List(),
		TeacherID: f.Teacher, Lim: pageSize}
	if f.View == ViewSelfStudy {
		params.Status, params.OnlyIds, params.Ids = StatusCounted, true, self
	}
	page = min(max(page, 0), 1<<20)     // far past the last page, and the offset fits
	params.Off = int32(page * pageSize) //nolint:gosec // page clamped above
	rows, err := q.Results(ctx, params)
	if err != nil {
		return Page{}, err
	}
	out := Page{Results: []Item{}, Views: Views{SelfStudy: len(self)}}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
		out.Total = int(r.FullCount)
	}
	credits, err := s.credits(ctx, q, ids)
	if err != nil {
		return Page{}, err
	}
	for _, r := range rows {
		it := Item{ID: r.ID, Kind: r.Kind, Validity: r.Validity, PaperName: r.PaperName,
			StudentID: ptr4(r.StudentID), StudentName: r.StudentName, TestDate: r.TestDate.Time.Format(time.DateOnly),
			Total: int(r.Total), ReadingWriting: int(r.ReadingWriting), Math: int(r.Math), Status: r.Status, Note: r.Note,
			Match: r.MatchOutcome, MatchWhy: r.MatchWhy, Credits: credits[r.ID], ReviewedBy: r.ReviewedBy,
			CreatedAt: r.CreatedAt.Time, HasFile: r.FileID.Valid}
		fill(&it, pointsOf(set), bonusesOf(set))
		out.Results = append(out.Results, it)
	}
	counts, err := q.StatusCounts(ctx, db.StatusCountsParams{AllOffices: sc.All, OfficeIds: sc.List(), TeacherID: f.Teacher})
	if err != nil {
		return Page{}, err
	}
	out.Statuses = map[string]int{StatusCounted: 0, StatusReview: 0, StatusNotOurs: 0, StatusRejected: 0}
	for _, c := range counts {
		out.Statuses[c.Status] = int(c.N)
	}
	better, err := s.improvements(ctx, q, sc, f.Teacher)
	if err != nil {
		return Page{}, err
	}
	out.Views.Improvements = len(better)
	if out.Teachers, err = s.creditedTeachers(ctx, q, sc); err != nil {
		return Page{}, err
	}
	return out, nil
}

// selfStudied are the counted results, in scope and the teacher's (0:
// everyone's), that a student studied for on their own in a subject: they
// had left its groups more than two months before the test, or the teacher
// taught them a month or less (spec 37.4's earns; a split keeps only the
// two months, as fill does), newest first.
func (s *Service) selfStudied(ctx context.Context, q *db.Queries, sc scope.Offices, teacher int32) ([]int64, error) {
	rows, err := q.SelfStudyFacts(ctx, db.SelfStudyFactsParams{AllOffices: sc.All, OfficeIds: sc.List(), TeacherID: teacher})
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	out := []int64{}
	for _, r := range rows {
		if seen[r.ID] || score(Subject(r.Subject), r.ReadingWriting, r.Math) <= 0 {
			continue
		}
		days := int(r.TaughtDays.Int32)
		if r.Split {
			days = 0
		}
		if ok, _ := earns(r.TestDate.Time, r.StudiedUntil.Time, days); !ok {
			seen[r.ID] = true
			out = append(out, r.ID)
		}
	}
	return out, nil
}

// creditedTeachers are the teachers to filter the list by, by name.
func (s *Service) creditedTeachers(ctx context.Context, q *db.Queries, sc scope.Offices) ([]TeacherOption, error) {
	rows, err := q.CreditedTeachers(ctx, db.CreditedTeachersParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	ids := make([]int32, len(rows))
	for i, r := range rows {
		ids[i] = r.TeacherID
	}
	names, err := s.teacherNamesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]TeacherOption, 0, len(rows))
	for _, r := range rows {
		out = append(out, TeacherOption{ID: r.TeacherID, Name: names.row(r.TeacherID, r.TeacherName).Name, Results: int(r.N)})
	}
	sort.Slice(out, func(i, j int) bool {
		if a, b := fold(out[i].Name), fold(out[j].Name); a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// credits are the results' credits.
func (s *Service) credits(ctx context.Context, q *db.Queries, ids []int64) (map[int64][]ItemCredit, error) {
	rows, err := q.Credits(ctx, ids)
	if err != nil {
		return nil, err
	}
	shares, err := q.CreditShares(ctx, ids)
	if err != nil {
		return nil, err
	}
	type key struct {
		id   int64
		subj string
	}
	split := map[key][]CreditShare{}
	for _, sh := range shares {
		k := key{sh.ResultID, sh.Subject}
		cs := CreditShare{TeacherID: sh.TeacherID, TeacherName: sh.TeacherName, GroupName: sh.GroupName,
			OfficeID: ptr4(sh.OfficeID), OfficeName: sh.OfficeName, Points: sh.Points, Bonus: sh.Bonus, TaughtDays: int(sh.TaughtDays.Int32)}
		if sh.LastDay.Valid {
			d := sh.LastDay.Time.Format(time.DateOnly)
			cs.LastDay = &d
		}
		split[k] = append(split[k], cs)
	}
	out := map[int64][]ItemCredit{}
	for _, c := range rows {
		sh := split[key{c.ResultID, c.Subject}]
		if sh == nil {
			sh = []CreditShare{}
		}
		out[c.ResultID] = append(out[c.ResultID], ItemCredit{Subject: c.Subject, TeacherID: ptr4(c.TeacherID),
			TeacherName: c.TeacherName, GroupName: c.GroupName, OfficeID: ptr4(c.OfficeID), OfficeName: c.OfficeName, Manual: c.Manual,
			Shares: sh, studiedUntil: c.StudiedUntil.Time, taughtDays: int(c.TaughtDays.Int32)})
	}
	for _, id := range ids {
		if out[id] == nil {
			out[id] = []ItemCredit{}
		}
	}
	return out, nil
}

// fill sets each credit's score and points (a split subject's shares their
// part of them, spec 37.1), whether it earns them and its bonus, and lists
// the subjects without a credit.
func fill(it *Item, table PointsTable, bonuses BonusTable) {
	have := map[string]bool{}
	test, _ := time.Parse(time.DateOnly, it.TestDate)
	for i := range it.Credits {
		c := &it.Credits[i]
		have[c.Subject] = true
		c.Score = int(score(Subject(c.Subject), int16(it.ReadingWriting), int16(it.Math))) //nolint:gosec // scores of 4 digits at most
		c.Points = table.Of(Subject(c.Subject), c.Score)
		c.Reaches = c.Points > 0
		days := c.taughtDays
		if len(c.Shares) > 0 {
			days = 0 // a split: only the two months apply (spec 37.8)
		}
		c.Earns, c.WhyNot = earns(test, c.studiedUntil, days)
		c.Bonus = bonuses.Of(Subject(c.Subject), c.Score)
		sum := 0.0
		for _, sh := range c.Shares {
			sum += sh.Points
		}
		for j := range c.Shares {
			c.Shares[j].Points = roundPoints(shareOf(c.Shares[j].Points, sum, c.Points))
		}
	}
	for _, subj := range Subjects {
		if !have[string(subj)] {
			sc := int(score(subj, int16(it.ReadingWriting), int16(it.Math))) //nolint:gosec // scores of 4 digits at most
			pts := table.Of(subj, sc)
			it.Credits = append(it.Credits, ItemCredit{Subject: string(subj), Score: sc, Points: pts, Reaches: pts > 0, Shares: []CreditShare{},
				Earns: true, Bonus: bonuses.Of(subj, sc)})
		}
	}
	sort.Slice(it.Credits, func(i, j int) bool { return it.Credits[i].Subject < it.Credits[j].Subject })
}

// history is a result's student's score history, and marks the result's
// credits whose points a later sitting has (spec 37.7).
func (s *Service) history(ctx context.Context, q *db.Queries, pl *places.Places, r db.ResultRow, it *Item) ([]HistorySitting, error) {
	out := []HistorySitting{}
	if !r.StudentID.Valid {
		return out, nil
	}
	latest, err := s.latest(ctx, q, pl, r.StudentID.Int32)
	if err != nil {
		return nil, err
	}
	if r.Status == StatusCounted {
		for i := range it.Credits {
			c := &it.Credits[i]
			if by, ok := latest.replacedBy(r.StudentID.Int32, Subject(c.Subject), r.ID, r.TestDate.Time); ok {
				c.ReplacedBy = &Replacement{ResultID: by.id, TestDate: by.test.Format(time.DateOnly)}
			}
		}
	}
	rows, err := q.StudentResults(ctx, r.StudentID)
	if err != nil {
		return nil, err
	}
	seen := false
	for _, h := range rows {
		seen = seen || h.ID == r.ID
		out = append(out, HistorySitting{ID: h.ID, TestDate: h.TestDate.Time.Format(time.DateOnly), Total: int(h.Total),
			ReadingWriting: int(h.ReadingWriting), Math: int(h.Math), Counted: true, Points: []string{}})
	}
	if !seen {
		out = append(out, HistorySitting{ID: r.ID, TestDate: r.TestDate.Time.Format(time.DateOnly), Total: int(r.Total),
			ReadingWriting: int(r.ReadingWriting), Math: int(r.Math), Points: []string{}})
		sort.SliceStable(out, func(i, j int) bool { return out[i].TestDate < out[j].TestDate })
	}
	for i := range out {
		for _, subj := range Subjects {
			if at, ok := latest[sitKey{r.StudentID.Int32, subj}]; ok && at.id == out[i].ID {
				out[i].Points = append(out[i].Points, string(subj))
			}
		}
	}
	return out, nil
}

// Result is one result in full.
func (s *Service) Result(ctx context.Context, sc scope.Offices, id int64) (Detail, error) {
	q := db.New(s.pool)
	if err := s.inScope(ctx, q, sc, id); err != nil {
		return Detail{}, err
	}
	r, err := q.Result(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, ErrNotFound
	} else if err != nil {
		return Detail{}, err
	}
	set, err := q.Settings(ctx)
	if err != nil {
		return Detail{}, err
	}
	credits, err := s.credits(ctx, q, []int64{id})
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Item: Item{ID: r.ID, Kind: r.Kind, Validity: r.Validity, PaperName: r.PaperName, StudentID: ptr4(r.StudentID),
		StudentName: r.StudentName, TestDate: r.TestDate.Time.Format(time.DateOnly), Total: int(r.Total),
		ReadingWriting: int(r.ReadingWriting), Math: int(r.Math), Status: r.Status, Note: r.Note, Match: r.MatchOutcome,
		MatchWhy: r.MatchWhy, Credits: credits[id], ReviewedBy: r.ReviewedBy, CreatedAt: r.CreatedAt.Time, HasFile: r.FileID.Valid},
		Locator: r.Locator.String, Source: r.Source, Problems: nonNil(r.Problems), Candidates: []Candidacy{}, Posts: []PostView{}}
	fill(&d.Item, pointsOf(set), bonusesOf(set))
	pl, err := s.places.Load(ctx)
	if err != nil {
		return Detail{}, err
	}
	if d.History, err = s.history(ctx, q, pl, r, &d.Item); err != nil {
		return Detail{}, err
	}
	known, err := s.Offices(ctx)
	if err != nil {
		return Detail{}, err
	}
	for id := range known { // the offices credits name, and those placed
		if n := pl.Name(id); n != "" {
			known[id] = n
		}
	}
	all := pl.Options(nil)
	for _, o := range all.Online {
		known[o.ID] = o.Name
	}
	for _, r := range all.Regions {
		for _, o := range r.Branches {
			known[o.ID] = o.Name
		}
	}
	d.Places = pl.Options(known)
	if r.MatchScore.Valid {
		f := round2(float64(r.MatchScore.Float32))
		d.MatchScore = &f
	}
	if r.ReviewedAt.Valid {
		d.ReviewedAt = &r.ReviewedAt.Time
	}
	posts, err := q.Posts(ctx, pgtype.Int8{Int64: id, Valid: true})
	if err != nil {
		return Detail{}, err
	}
	for _, p := range posts {
		d.Posts = append(d.Posts, PostView{ID: p.ID, Source: p.Source, Topic: p.Topic, SenderName: p.SenderName, Caption: p.Caption,
			PostedAt: p.PostedAt.Time, Outcome: p.Outcome, Link: messageLink(p.ChatID, p.MessageID)})
	}
	var offered []struct {
		ID    int32   `json:"id"`
		Score float64 `json:"score"`
	}
	if err := json.Unmarshal(r.Candidates, &offered); err != nil {
		return Detail{}, err
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return Detail{}, fmt.Errorf("read HolliHop: %w", err)
	}
	seen := map[int32]bool{}
	if r.StudentID.Valid {
		d.Candidates = append(d.Candidates, s.candidacy(b, r.StudentID.Int32, 1, r.TestDate.Time))
		seen[r.StudentID.Int32] = true
	}
	for _, o := range offered {
		if !seen[o.ID] {
			seen[o.ID] = true
			d.Candidates = append(d.Candidates, s.candidacy(b, o.ID, o.Score, r.TestDate.Time))
		}
	}
	return d, nil
}

// messageLink opens a message of a supergroup (chat ids -100…).
func messageLink(chat, message int64) string {
	const super = -1000000000000
	if chat > super || message <= 0 {
		return ""
	}
	return fmt.Sprintf("https://t.me/c/%d/%d", -(chat - super), message)
}

func (s *Service) candidacy(b *book, id int32, score float64, test time.Time) Candidacy {
	c := Candidacy{ID: id, Score: score, Credits: []CreditGuess{}}
	if st, ok := b.students[id]; ok {
		c.Name = studentName(st)
	}
	enr := b.enrollments[id]
	c.Studied = Studied(enr, test)
	cr := b.groups.Attribute(enr, test)
	for _, subj := range Subjects {
		if g, ok := cr[subj]; ok {
			c.Credits = append(c.Credits, CreditGuess{Subject: string(subj), TeacherID: g.TeacherID, TeacherName: b.teacherName(g.TeacherID),
				GroupName: g.GroupName, OfficeName: g.OfficeName})
		}
	}
	return c
}

// inScope: a branch admin may see a result credited in their branches; one
// with no credit only those who see every branch may.
func (s *Service) inScope(ctx context.Context, q *db.Queries, sc scope.Offices, id int64) error {
	ok, err := q.InScope(ctx, db.InScopeParams{ID: id, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return err
	}
	if !ok.Bool {
		return ErrNotFound
	}
	return nil
}

// File is a result's certificate.
func (s *Service) File(ctx context.Context, sc scope.Offices, id int64) (name, mime string, data []byte, err error) {
	q := db.New(s.pool)
	if err := s.inScope(ctx, q, sc, id); err != nil {
		return "", "", nil, err
	}
	r, err := q.Result(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil, ErrNotFound
	} else if err != nil {
		return "", "", nil, err
	}
	if !r.FileID.Valid {
		return "", "", nil, ErrNotFound
	}
	f, err := q.File(ctx, r.FileID.Int64)
	if err != nil {
		return "", "", nil, err
	}
	return f.Name, f.Mime, f.Data, nil
}

// SetStudent is a person choosing the result's student: the teachers come
// from the student's groups before the sitting, read from HolliHop now, and
// the certificate's name is linked to the student for next time.
func (s *Service) SetStudent(ctx context.Context, sc scope.Offices, id int64, studentID int32, by string) (Detail, error) {
	q := db.New(s.pool)
	if err := s.inScope(ctx, q, sc, id); err != nil {
		return Detail{}, err
	}
	f, err := q.Facts(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, ErrNotFound
	} else if err != nil {
		return Detail{}, err
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return Detail{}, fmt.Errorf("read HolliHop: %w", err)
	}
	st, ok := b.students[studentID]
	if !ok {
		if b, err = s.lib.get(ctx, true); err != nil {
			return Detail{}, fmt.Errorf("read HolliHop: %w", err)
		}
		if st, ok = b.students[studentID]; !ok {
			return Detail{}, &InputError{"no such student in HolliHop"}
		}
	}
	enr, err := s.lib.hh.GetEnrollmentHistory(ctx, studentID)
	if err != nil {
		return Detail{}, fmt.Errorf("read the student's groups: %w", err)
	}
	c := Candidate{Found: Found{Person: Person{ID: studentID, Name: studentName(st)}, Likeness: Likeness{1, 1}}, Enrollments: enr}
	d := Decision{Outcome: ByPerson, Student: &c, Why: "chosen by " + by, Credits: b.groups.Attribute(enr, f.TestDate.Time)}
	status, note := statusOf(f.Source, Validity(f.Validity), f.Problems, d)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := s.write(ctx, q, id, b, d, nil, status, note, by); err != nil {
			return err
		}
		if key := NameKey(f.PaperName); key != "" {
			return q.SaveNameLink(ctx, db.SaveNameLinkParams{NameKey: key, StudentID: studentID, SetBy: by})
		}
		return nil
	})
	if err != nil {
		return Detail{}, err
	}
	return s.Result(ctx, scope.Offices{All: true}, id)
}

// SetCredit is a person giving a subject of a result to a teacher, a place
// (the Online department or a branch), or both: a teacher alone goes to the
// place of the group they taught it in, a place alone counts there with no
// teacher, neither counts nowhere. It stays when the result is matched
// again.
func (s *Service) SetCredit(ctx context.Context, sc scope.Offices, id int64, subject Subject, teacherID, officeID int32, shares []ShareIn, bonusTeacher int32, by string) (Detail, error) {
	if subject != Math && subject != English {
		return Detail{}, &InputError{"unknown subject"}
	}
	q := db.New(s.pool)
	if err := s.inScope(ctx, q, sc, id); err != nil {
		return Detail{}, err
	}
	f, err := q.Facts(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Detail{}, ErrNotFound
	} else if err != nil {
		return Detail{}, err
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return Detail{}, fmt.Errorf("read HolliHop: %w", err)
	}
	var enrollments []hollihop.EdUnitStudent
	if f.StudentID.Valid {
		enrollments = b.enrollments[f.StudentID.Int32]
	}
	if len(shares) > 0 {
		return s.split(ctx, q, f, subject, b, enrollments, shares, bonusTeacher)
	}
	office := ""
	if officeID != 0 {
		if office, err = s.officeName(ctx, officeID); err != nil {
			return Detail{}, err
		}
	}
	p := db.SetCreditParams{ResultID: id, Subject: string(subject)}
	if teacherID != 0 {
		if _, ok := b.teachers[teacherID]; !ok {
			return Detail{}, &InputError{"no such teacher in HolliHop"}
		}
		cr := b.groups.Taught(teacherID, subject, f.TestDate.Time)
		if officeID != 0 && cr.OfficeID != officeID {
			cr = Credit{OfficeID: officeID, OfficeName: office} // the place chosen, not a group there
		}
		p.TeacherID, p.TeacherName = int4Or(teacherID), b.teacherName(teacherID)
		p.GroupID, p.GroupName, p.OfficeID, p.OfficeName = int4Or(cr.GroupID), cr.GroupName, int4Or(cr.OfficeID), cr.OfficeName
	} else if officeID != 0 {
		p.OfficeID, p.OfficeName = int4Or(officeID), office
	}
	fs := b.groups.Facts(enrollments, teacherID, subject, f.TestDate.Time)
	p.StudiedUntil, p.TaughtDays = date(fs.StudiedUntil), days4(fs.TaughtDays)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		qt := q.WithTx(tx)
		if err := qt.SetCredit(ctx, p); err != nil {
			return err
		}
		return qt.ClearShares(ctx, db.ClearSharesParams{ResultID: id, Subject: string(subject)})
	})
	if err != nil {
		return Detail{}, err
	}
	return s.Result(ctx, scope.Offices{All: true}, id)
}

// ShareIn is one teacher's share of a subject split by hand (spec 37.8):
// the teacher, the place (0: their group's branch) and the points.
type ShareIn struct {
	TeacherID int32   `json:"teacher_id"`
	OfficeID  int32   `json:"office_id"`
	Points    float64 `json:"points"`
}

// maxShares is how many teachers one subject can be split between.
const maxShares = 5

// split is a subject's points split between teachers by a person: two to
// five teachers HolliHop has, each once, whose points (above 0, two
// decimals at most) add up to what the score earns. Each share counts for
// its teacher's place: the one chosen, else their group's branch. The
// credit itself takes the biggest share's teacher and place. The bonus is
// never split (spec 37.8): it goes to bonusTeacher when that is one of the
// shares, else to the share teacher who taught the student last among those
// who taught them more than a month, else to the biggest share.
func (s *Service) split(ctx context.Context, q *db.Queries, f db.FactsRow, subject Subject, b *book, enrollments []hollihop.EdUnitStudent, in []ShareIn, bonusTeacher int32) (Detail, error) {
	if len(in) < 2 || len(in) > maxShares {
		return Detail{}, &InputError{fmt.Sprintf("a subject is split between 2 to %d teachers", maxShares)}
	}
	set, err := q.Settings(ctx)
	if err != nil {
		return Detail{}, err
	}
	full := pointsOf(set).Of(subject, int(score(subject, f.ReadingWriting, f.Math)))
	if full <= 0 {
		return Detail{}, &InputError{"this score earns no points, so there is nothing to split"}
	}
	// A teacher who has the credit or a share already keeps its group: the
	// student's own group, which the teacher's other groups may not be.
	had := map[int32]Credit{}
	credits, err := q.Credits(ctx, []int64{f.ID})
	if err != nil {
		return Detail{}, err
	}
	for _, c := range credits {
		if c.Subject == string(subject) && c.TeacherID.Valid {
			had[c.TeacherID.Int32] = Credit{GroupID: c.GroupID.Int32, GroupName: c.GroupName, OfficeID: c.OfficeID.Int32, OfficeName: c.OfficeName}
		}
	}
	before, err := q.CreditShares(ctx, []int64{f.ID})
	if err != nil {
		return Detail{}, err
	}
	for _, c := range before {
		if c.Subject == string(subject) {
			had[c.TeacherID] = Credit{GroupID: c.GroupID.Int32, GroupName: c.GroupName, OfficeID: c.OfficeID.Int32, OfficeName: c.OfficeName}
		}
	}
	seen := map[int32]bool{}
	sum, biggest := 0.0, 0
	add := make([]db.AddShareParams, 0, len(in))
	for i, sh := range in {
		if _, ok := b.teachers[sh.TeacherID]; !ok || sh.TeacherID <= 0 {
			return Detail{}, &InputError{"no such teacher in HolliHop"}
		}
		if seen[sh.TeacherID] {
			return Detail{}, &InputError{b.teacherName(sh.TeacherID) + " has two shares: give each teacher one"}
		}
		seen[sh.TeacherID] = true
		if !(sh.Points > 0) || sh.Points > 1000 || math.Abs(sh.Points*100-math.Round(sh.Points*100)) > 1e-9 {
			return Detail{}, &InputError{"each share's points are above 0, with two decimals at most"}
		}
		sum += sh.Points
		if sh.Points > in[biggest].Points {
			biggest = i
		}
		cr, ok := had[sh.TeacherID]
		if !ok || cr.GroupID == 0 || (sh.OfficeID != 0 && cr.OfficeID != sh.OfficeID) {
			cr = b.groups.Taught(sh.TeacherID, subject, f.TestDate.Time)
		}
		if sh.OfficeID != 0 && cr.OfficeID != sh.OfficeID {
			name, err := s.officeName(ctx, sh.OfficeID)
			if err != nil {
				return Detail{}, err
			}
			cr = Credit{OfficeID: sh.OfficeID, OfficeName: name} // the place chosen, not a group there
		} else if cr.OfficeID != 0 {
			if _, err := s.officeName(ctx, cr.OfficeID); err != nil {
				return Detail{}, &InputError{b.teacherName(sh.TeacherID) + "'s group is in an office left out of the statistics: choose a place"}
			}
		}
		fs := b.groups.Facts(enrollments, sh.TeacherID, subject, f.TestDate.Time)
		add = append(add, db.AddShareParams{ResultID: f.ID, Subject: string(subject), TeacherID: sh.TeacherID,
			TeacherName: b.teacherName(sh.TeacherID), GroupID: int4Or(cr.GroupID), GroupName: cr.GroupName,
			OfficeID: int4Or(cr.OfficeID), OfficeName: cr.OfficeName, Points: roundPoints(sh.Points), Position: int16(i), //nolint:gosec // 5 at most
			TaughtDays: days4(fs.TaughtDays), LastDay: date(fs.LastDay)})
	}
	if math.Abs(sum-full) > 0.005 {
		return Detail{}, &InputError{fmt.Sprintf("the shares add up to %s, but the score earns %s points", fmtPoints(sum), fmtPoints(full))}
	}
	if bonusTeacher != 0 && !seen[bonusTeacher] {
		return Detail{}, &InputError{"the bonus goes to one of the shares' teachers"}
	}
	add[bonusShare(add, biggest, bonusTeacher)].Bonus = true
	big := add[biggest]
	credit := db.SetCreditParams{ResultID: f.ID, Subject: string(subject), TeacherID: int4Or(big.TeacherID), TeacherName: big.TeacherName,
		GroupID: big.GroupID, GroupName: big.GroupName, OfficeID: big.OfficeID, OfficeName: big.OfficeName,
		StudiedUntil: date(b.groups.Facts(enrollments, 0, subject, f.TestDate.Time).StudiedUntil)}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		qt := q.WithTx(tx)
		if err := qt.SetCredit(ctx, credit); err != nil {
			return err
		}
		if err := qt.ClearShares(ctx, db.ClearSharesParams{ResultID: f.ID, Subject: string(subject)}); err != nil {
			return err
		}
		for _, a := range add {
			if err := qt.AddShare(ctx, a); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Detail{}, err
	}
	return s.Result(ctx, scope.Offices{All: true}, f.ID)
}

// bonusShare is which share of a split gets the bonus: the teacher chosen,
// else the one who taught the student last among those over a month (D67),
// else the biggest share.
func bonusShare(add []db.AddShareParams, biggest int, chosen int32) int {
	best := -1
	for i, a := range add {
		if chosen != 0 {
			if a.TeacherID == chosen {
				return i
			}
			continue
		}
		if !a.TaughtDays.Valid || a.TaughtDays.Int32 <= monthDays || !a.LastDay.Valid {
			continue
		}
		if best < 0 || a.LastDay.Time.After(add[best].LastDay.Time) {
			best = i
		}
	}
	if best < 0 {
		return biggest
	}
	return best
}

// officeName is an office a credit can go to: known, and not left out of
// the statistics.
func (s *Service) officeName(ctx context.Context, id int32) (string, error) {
	pl, err := s.places.Load(ctx)
	if err != nil {
		return "", err
	}
	if pl.Excluded(id) {
		return "", &InputError{"that office is left out of the statistics: choose another"}
	}
	if n := pl.Name(id); n != "" {
		return n, nil
	}
	seen, err := s.Offices(ctx)
	if err != nil {
		return "", err
	}
	if n, ok := seen[id]; ok {
		return n, nil
	}
	return "", &InputError{"no such office"}
}

// SetStatus is a person deciding whether a result counts.
func (s *Service) SetStatus(ctx context.Context, sc scope.Offices, id int64, status, note, by string) (Detail, error) {
	switch status {
	case StatusCounted, StatusReview, StatusNotOurs, StatusRejected:
	default:
		return Detail{}, &InputError{"unknown status"}
	}
	q := db.New(s.pool)
	if err := s.inScope(ctx, q, sc, id); err != nil {
		return Detail{}, err
	}
	note = strings.TrimSpace(note)
	if len(note) > 500 {
		return Detail{}, &InputError{"the note is too long"}
	}
	if err := q.SetStatus(ctx, db.SetStatusParams{ID: id, Status: status, Note: note, ReviewedBy: by}); err != nil {
		return Detail{}, err
	}
	return s.Result(ctx, scope.Offices{All: true}, id)
}

// StudentHit is a HolliHop student found by name.
type StudentHit = Candidacy

// FindStudents searches HolliHop's students by name, with who taught them
// before the day given.
func (s *Service) FindStudents(ctx context.Context, query string, test time.Time) ([]StudentHit, error) {
	query = strings.TrimSpace(query)
	if len([]rune(query)) < 2 {
		return []StudentHit{}, nil
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return nil, err
	}
	out := []StudentHit{}
	for _, f := range b.dir.Find(query, 12, 0.6) {
		out = append(out, s.candidacy(b, f.ID, round2(f.Score), test))
	}
	return out, nil
}

// TeacherHit is a HolliHop teacher found by name.
type TeacherHit struct {
	ID       int32  `json:"id"`
	Name     string `json:"name"`
	Employed bool   `json:"employed"`
	Subject  string `json:"subject"` // their usual subject, "" when unclear
}

// FindTeachers searches HolliHop's teachers by name.
func (s *Service) FindTeachers(ctx context.Context, query string) ([]TeacherHit, error) {
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return nil, err
	}
	words := strings.Fields(fold(query))
	out := []TeacherHit{}
	for id, t := range b.teachers {
		name := b.teacherName(id)
		folded := fold(name)
		ok := true
		for _, w := range words {
			if !strings.Contains(folded, w) {
				ok = false
				break
			}
		}
		if ok && name != "" {
			out = append(out, TeacherHit{ID: id, Name: name, Employed: !t.Fired, Subject: string(b.groups.Usual(id))})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Employed != out[j].Employed {
			return out[i].Employed
		}
		return out[i].Name < out[j].Name
	})
	return out[:min(len(out), 30)], nil
}

// Settings is the points table (and the thresholds it makes), the merged
// teacher records, the accounts that send results and the results bot's
// health.
type Settings struct {
	Thresholds Thresholds   `json:"thresholds"`
	Points     PointsTable  `json:"points_table"`
	Bonuses    BonusTable   `json:"bonuses_table"`
	UpdatedBy  string       `json:"updated_by"`
	Merges     []MergeView  `json:"merges"`
	Senders    []SenderView `json:"senders"`
	Bot        BotView      `json:"bot"`
}

type MergeView struct {
	TeacherID   int32  `json:"teacher_id"`
	TeacherName string `json:"teacher_name"`
	IntoID      int32  `json:"into_id"`
	IntoName    string `json:"into_name"`
	SetBy       string `json:"set_by"`
}

type SenderView struct {
	TelegramID  int64  `json:"telegram_id"`
	Name        string `json:"name"`
	TeacherID   *int32 `json:"teacher_id"`
	TeacherName string `json:"teacher_name"`
	Learned     bool   `json:"learned"`
	Posts       int    `json:"posts"`
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	q := db.New(s.pool)
	set, err := q.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	table := pointsOf(set)
	out := Settings{Thresholds: table.Thresholds(), Points: table, Bonuses: bonusesOf(set), UpdatedBy: set.UpdatedBy,
		Merges: []MergeView{}, Senders: []SenderView{}}
	if out.Bot, err = s.botView(ctx, q); err != nil {
		return Settings{}, err
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return Settings{}, fmt.Errorf("read HolliHop: %w", err)
	}
	merges, err := q.Merges(ctx)
	if err != nil {
		return Settings{}, err
	}
	for _, m := range merges {
		out.Merges = append(out.Merges, MergeView{TeacherID: m.TeacherID, TeacherName: b.teacherName(m.TeacherID), IntoID: m.IntoID,
			IntoName: b.teacherName(m.IntoID), SetBy: m.SetBy})
	}
	senders, err := q.Senders(ctx)
	if err != nil {
		return Settings{}, err
	}
	for _, sd := range senders {
		v := SenderView{TelegramID: sd.TelegramID, Name: sd.Name, TeacherID: ptr4(sd.TeacherID), Learned: sd.Learned, Posts: int(sd.Posts)}
		if sd.TeacherID.Valid {
			v.TeacherName = b.teacherName(sd.TeacherID.Int32)
		}
		out.Senders = append(out.Senders, v)
	}
	return out, nil
}

// Merge counts teacher's results for into (two HolliHop records of one
// person), and hands over the record's portrait when into has none; into 0
// undoes it (the portrait stays).
func (s *Service) Merge(ctx context.Context, teacher, into int32, by string) (Settings, error) {
	q := db.New(s.pool)
	if into == 0 {
		if err := q.DeleteMerge(ctx, teacher); err != nil {
			return Settings{}, err
		}
		return s.Settings(ctx)
	}
	if teacher == into {
		return Settings{}, &InputError{"a teacher can't be merged into themselves"}
	}
	b, err := s.lib.get(ctx, false)
	if err != nil {
		return Settings{}, err
	}
	if _, ok := b.teachers[teacher]; !ok {
		return Settings{}, &InputError{"no such teacher in HolliHop"}
	}
	if _, ok := b.teachers[into]; !ok {
		return Settings{}, &InputError{"no such teacher in HolliHop"}
	}
	merges, err := q.Merges(ctx)
	if err != nil {
		return Settings{}, err
	}
	for _, m := range merges {
		if m.TeacherID == into {
			return Settings{}, &InputError{"that teacher is merged into another one: choose that one"}
		}
		if m.IntoID == teacher {
			return Settings{}, &InputError{"another teacher is merged into this one: undo that first"}
		}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.SaveMerge(ctx, db.SaveMergeParams{TeacherID: teacher, IntoID: into, SetBy: by}); err != nil {
			return err
		}
		// The record's portrait goes with it, unless the teacher has their own.
		return q.MovePortrait(ctx, db.MovePortraitParams{FromID: teacher, IntoID: into})
	})
	if err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

// SenderChange is the settings after an account's teacher changed, with how
// many of the account's pictures with no name (and other accounts', when
// their teachers were worked out again) changed with it.
type SenderChange struct {
	Settings
	Changed int `json:"changed"`
}

// SetSender sets the teacher an account posts results for (0: nobody), or,
// with learn, has it worked out from the account's results again. The
// account's pictures with no name follow at once.
func (s *Service) SetSender(ctx context.Context, telegramID int64, teacher int32, learn bool) (SenderChange, error) {
	q := db.New(s.pool)
	if learn {
		teacher = 0
	} else if teacher != 0 {
		b, err := s.lib.get(ctx, false)
		if err != nil {
			return SenderChange{}, err
		}
		if _, ok := b.teachers[teacher]; !ok {
			return SenderChange{}, &InputError{"no such teacher in HolliHop"}
		}
	}
	if err := q.SetSender(ctx, db.SetSenderParams{TelegramID: telegramID, TeacherID: int4Or(teacher), Learned: learn}); err != nil {
		return SenderChange{}, err
	}
	changed := []int64{telegramID}
	if learn {
		more, err := s.LearnSenders(ctx)
		if err != nil {
			return SenderChange{}, err
		}
		changed = append(changed, more...)
	}
	n, err := s.followSenders(ctx, changed)
	if err != nil {
		return SenderChange{}, err
	}
	set, err := s.Settings(ctx)
	return SenderChange{Settings: set, Changed: n}, err
}

func ptr4(v pgtype.Int4) *int32 {
	if !v.Valid {
		return nil
	}
	x := v.Int32
	return &x
}
