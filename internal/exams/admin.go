package exams

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/exams/examsdb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// The office's side (spec 35.2): exams, their sittings, adding students,
// publishing. A branch admin sees an exam with a group in their branches and
// changes one whose groups are all theirs.

var yearPattern = regexp.MustCompile(`^(\d{4})/(\d{4})$`)

// Group is a group that sits an exam, in its subject.
type Group struct {
	ID         int32  `json:"id"`
	Name       string `json:"name"`
	Discipline string `json:"discipline"`
	Subject    string `json:"subject"`
}

// Exam is an exam with its groups and sittings.
type Exam struct {
	ID           string    `json:"id"`
	Kind         string    `json:"kind"`          // midterm | final
	AcademicYear string    `json:"academic_year"` // "2026/2027"
	Title        string    `json:"title"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	Groups       []Group   `json:"groups"`
	Sessions     []Session `json:"sessions"`
	Editable     bool      `json:"editable"` // every group is in the admin's branches
	visible      bool      // a group is in the admin's branches
}

// Person is a teacher by name.
type Person struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Counts is a sitting's papers by status; entered: pending ones already
// typed; appeals: the re-checks waiting for an answer.
type Counts struct {
	Seats    int `json:"seats"`
	Pending  int `json:"pending"`
	Entered  int `json:"entered"`
	Checked  int `json:"checked"`
	Absent   int `json:"absent"`
	Late     int `json:"late"`
	Annulled int `json:"annulled"`
	Appeals  int `json:"appeals"`
}

// Session is a sitting.
type Session struct {
	ID          string     `json:"id"`
	ExamID      string     `json:"exam_id"`
	Subject     string     `json:"subject"` // english | math
	Retake      bool       `json:"retake"`
	TestCode    string     `json:"test_code"`
	StartsAt    time.Time  `json:"starts_at"`
	EndsAt      time.Time  `json:"ends_at"`
	Minutes     int        `json:"minutes"`
	Room        string     `json:"room"`
	Teacher     *Person    `json:"teacher"` // keeps the room
	PublishAt   *time.Time `json:"publish_at"`
	PublishedAt *time.Time `json:"published_at"`
	PublishedBy *string    `json:"published_by"`
	Counts      Counts     `json:"counts"`
	Ready       bool       `json:"ready"`   // can be published now
	Waiting     string     `json:"waiting"` // why it can't yet; empty once ready or published
}

func sessionFrom(b examsdb.ExamSession, testCode, teacherName string, c Counts, now time.Time) Session {
	out := Session{
		ID: uuidString(b.ID), ExamID: uuidString(b.ExamID), Subject: b.Subject, Retake: b.Retake, TestCode: testCode,
		StartsAt: b.StartsAt.Time.UTC(), Minutes: int(b.Minutes), Room: b.Room,
		PublishAt: timePtr(b.PublishAt), PublishedAt: timePtr(b.PublishedAt), PublishedBy: textPtr(b.PublishedBy), Counts: c,
	}
	out.EndsAt = out.StartsAt.Add(time.Duration(out.Minutes) * time.Minute)
	if b.TeacherID.Valid {
		out.Teacher = &Person{ID: b.TeacherID.Int32, Name: teacherName}
	}
	out.Ready, out.Waiting = readiness(out, now)
	return out
}

// readiness says whether a sitting can be published, and if not, why.
func readiness(s Session, now time.Time) (bool, string) {
	switch {
	case s.PublishedAt != nil:
		return false, ""
	case now.Before(s.EndsAt):
		return false, "The exam is not over yet."
	case s.Counts.Seats == 0:
		return false, "The session has no students."
	case s.Counts.Pending > 0:
		verb := " are"
		if s.Counts.Pending == 1 {
			verb = " is"
		}
		return false, plural(s.Counts.Pending, "student", "students") + verb + " not checked yet."
	}
	return true, ""
}

func baseOf(r examsdb.ExamSessionsRow) examsdb.ExamSession {
	return examsdb.ExamSession{ID: r.ID, ExamID: r.ExamID, Subject: r.Subject, Retake: r.Retake, TestID: r.TestID, StartsAt: r.StartsAt,
		Minutes: r.Minutes, Room: r.Room, TeacherID: r.TeacherID, PublishAt: r.PublishAt, PublishedAt: r.PublishedAt, PublishedBy: r.PublishedBy}
}

func countsOf(r examsdb.ExamSessionsRow) Counts {
	return Counts{Seats: int(r.Seats), Pending: int(r.Pending), Entered: int(r.Entered), Checked: int(r.Checked),
		Absent: int(r.Absent), Late: int(r.Late), Annulled: int(r.Annulled), Appeals: int(r.Appeals)}
}

// exams builds the Exams of these rows, for an admin with sc.
func (s *Service) exams(ctx context.Context, q *examsdb.Queries, sc scope.Offices, rows []examsdb.Exam) ([]Exam, error) {
	ids := make([]pgtype.UUID, len(rows))
	byID := map[string]*Exam{}
	out := make([]Exam, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
		out[i] = Exam{ID: uuidString(r.ID), Kind: r.Kind, AcademicYear: r.AcademicYear, Title: r.Title, CreatedBy: r.CreatedBy,
			CreatedAt: r.CreatedAt.Time.UTC(), Groups: []Group{}, Sessions: []Session{}, Editable: true}
	}
	for i := range out {
		byID[out[i].ID] = &out[i]
	}
	groups, err := q.ExamGroups(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		e := byID[uuidString(g.ExamID)]
		e.Groups = append(e.Groups, Group{ID: g.GroupID, Name: g.Name, Discipline: g.Discipline, Subject: g.Subject})
		if sc.All || (g.OfficeID.Valid && sc.Has(g.OfficeID.Int32)) {
			e.visible = true
		} else {
			e.Editable = false
		}
	}
	sessions, err := q.ExamSessions(ctx, ids)
	if err != nil {
		return nil, err
	}
	now := s.now()
	for _, r := range sessions {
		e := byID[uuidString(r.ExamID)]
		e.Sessions = append(e.Sessions, sessionFrom(baseOf(r), r.TestCode, r.TeacherName, countsOf(r), now))
	}
	return out, nil
}

// Exams lists the exams the admin sees, newest first.
func (s *Service) Exams(ctx context.Context, sc scope.Offices) ([]Exam, error) {
	q := examsdb.New(s.pool)
	rows, err := q.ListExams(ctx, examsdb.ListExamsParams{AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return nil, err
	}
	return s.exams(ctx, q, sc, rows)
}

// Exam is one exam the admin sees; ErrNotFound for any other.
func (s *Service) Exam(ctx context.Context, sc scope.Offices, id string) (Exam, error) {
	return s.examFor(ctx, examsdb.New(s.pool), sc, id, false)
}

// examFor is an exam the admin sees (change: one they may change, else ErrForbidden).
func (s *Service) examFor(ctx context.Context, q *examsdb.Queries, sc scope.Offices, id string, change bool) (Exam, error) {
	u, ok := parseUUID(id)
	if !ok {
		return Exam{}, ErrNotFound
	}
	row, err := q.GetExam(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exam{}, ErrNotFound
	}
	if err != nil {
		return Exam{}, err
	}
	list, err := s.exams(ctx, q, sc, []examsdb.Exam{row})
	if err != nil {
		return Exam{}, err
	}
	e := list[0]
	if !e.visible && !sc.All {
		return Exam{}, ErrNotFound
	}
	if change && !e.Editable {
		return Exam{}, ErrForbidden
	}
	return e, nil
}

// ExamInput is an exam as the admin sets it.
type ExamInput struct {
	Kind         string `json:"kind"`
	AcademicYear string `json:"academic_year"`
	Title        string `json:"title"`
	Groups       []struct {
		GroupID int32  `json:"group_id"`
		Subject string `json:"subject"`
	} `json:"groups"`
}

// SaveExam makes an exam (id "") or changes one. Each group sits one exam a
// term; a group with papers stays in it, in its subject; the term of an exam
// with published results stays.
func (s *Service) SaveExam(ctx context.Context, sc scope.Offices, by, id string, in ExamInput) (Exam, error) {
	in.Title = strings.TrimSpace(in.Title)
	if kindWords[in.Kind] == "" {
		return Exam{}, &InputError{"the kind is midterm or final"}
	}
	if m := yearPattern.FindStringSubmatch(in.AcademicYear); m == nil || m[1] >= m[2] {
		return Exam{}, &InputError{"the academic year is like 2026/2027"}
	}
	if in.Title == "" {
		in.Title = kindWords[in.Kind] + " " + in.AcademicYear
	}
	if len([]rune(in.Title)) > 120 {
		return Exam{}, &InputError{"the title is 120 characters at most"}
	}
	if len(in.Groups) == 0 {
		return Exam{}, &InputError{"choose at least one group"}
	}
	subjects := map[int32]string{}
	ids := make([]int32, 0, len(in.Groups))
	for _, g := range in.Groups {
		if subjectWords[g.Subject] == "" {
			return Exam{}, &InputError{"a group's subject is english or math"}
		}
		if _, dup := subjects[g.GroupID]; !dup {
			ids = append(ids, g.GroupID)
		}
		subjects[g.GroupID] = g.Subject
	}
	var examID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		found, err := q.GroupsInScope(ctx, examsdb.GroupsInScopeParams{Ids: ids, AllOffices: sc.All, OfficeIds: sc.List()})
		if err != nil {
			return err
		}
		if len(found) != len(ids) {
			return &InputError{"a group isn't one of your branches' groups"}
		}
		var u pgtype.UUID
		if id != "" {
			cur, err := s.examFor(ctx, q, sc, id, true)
			if err != nil {
				return err
			}
			u, _ = parseUUID(cur.ID)
			if cur.Kind != in.Kind || cur.AcademicYear != in.AcademicYear {
				published, err := q.AnyPublished(ctx, u)
				if err != nil {
					return err
				}
				if published {
					return &StateError{CodePublished, "Results are published: the exam's term stays."}
				}
			}
			var moved []int32 // left the exam, or changed subject
			for _, g := range cur.Groups {
				if subjects[g.ID] != g.Subject {
					moved = append(moved, g.ID)
				}
			}
			if len(moved) > 0 {
				names, err := q.SeatedGroups(ctx, examsdb.SeatedGroupsParams{ExamID: u, GroupIds: moved})
				if err != nil {
					return err
				}
				if len(names) > 0 {
					return &StateError{CodeGroupSeated, strings.Join(names, ", ") + " already sit this exam: they stay, in their subject."}
				}
			}
			if err := q.UpdateExam(ctx, examsdb.UpdateExamParams{ID: u, Kind: in.Kind, AcademicYear: in.AcademicYear, Title: in.Title}); err != nil {
				return err
			}
		} else {
			row, err := q.InsertExam(ctx, examsdb.InsertExamParams{Kind: in.Kind, AcademicYear: in.AcademicYear, Title: in.Title, CreatedBy: by})
			if err != nil {
				return err
			}
			u = row.ID
		}
		others, err := q.GroupsInOtherExam(ctx, examsdb.GroupsInOtherExamParams{GroupIds: ids, AcademicYear: in.AcademicYear, Kind: in.Kind, ExamID: u})
		if err != nil {
			return err
		}
		if len(others) > 0 {
			return &InputError{fmt.Sprintf("%s already sit%s another %s of %s", strings.Join(others, ", "),
				map[bool]string{true: "s", false: ""}[len(others) == 1], strings.ToLower(kindWords[in.Kind]), in.AcademicYear)}
		}
		if err := q.DeleteExamGroupsExcept(ctx, examsdb.DeleteExamGroupsExceptParams{ExamID: u, Keep: ids}); err != nil {
			return err
		}
		for _, g := range ids {
			if err := q.InsertExamGroup(ctx, examsdb.InsertExamGroupParams{ExamID: u, GroupID: g, Subject: subjects[g]}); err != nil {
				return err
			}
		}
		examID = uuidString(u)
		return nil
	})
	if err != nil {
		return Exam{}, err
	}
	return s.Exam(ctx, sc, examID)
}

// DeleteExam deletes an exam without sittings.
func (s *Service) DeleteExam(ctx context.Context, sc scope.Offices, id string) error {
	q := examsdb.New(s.pool)
	e, err := s.examFor(ctx, q, sc, id, true)
	if err != nil {
		return err
	}
	if len(e.Sessions) > 0 {
		return &StateError{CodeHasSessions, "Delete its sessions first."}
	}
	u, _ := parseUUID(e.ID)
	return q.DeleteExam(ctx, u)
}

// Options are what an exam is made of: the admin's groups (with a guess of
// each one's subject), the teachers who may keep a room, the variants.
type Options struct {
	Groups   []GroupOption `json:"groups"`
	Teachers []Person      `json:"teachers"`
	Variants []Variant     `json:"variants"`
}

type GroupOption struct {
	ID         int32   `json:"id"`
	Name       string  `json:"name"`
	Discipline string  `json:"discipline"`
	Office     *string `json:"office"`
	Students   int     `json:"students"`
	Subject    *string `json:"subject"` // from the discipline; null when it doesn't say
}

// Variant is a test kept for exams.
type Variant struct {
	Code    string         `json:"code"`
	Title   string         `json:"title"`
	English VariantSubject `json:"english"`
	Math    VariantSubject `json:"math"`
	UsedBy  *string        `json:"used_by"` // the exam whose sitting used it
}

type VariantSubject struct {
	Questions int `json:"questions"`
	Approved  int `json:"approved"`
}

// SubjectOf guesses a group's subject from its discipline ("ADV MATH",
// "PRE SAT ENGLISH"); "" when it doesn't say.
func SubjectOf(discipline string) string {
	d := strings.ToLower(discipline)
	math := strings.Contains(d, "math")
	english := strings.Contains(d, "english") || strings.Contains(d, "verbal") || strings.Contains(d, "reading")
	switch {
	case math && !english:
		return "math"
	case english && !math:
		return "english"
	}
	return ""
}

func (s *Service) Options(ctx context.Context, sc scope.Offices) (Options, error) {
	q := examsdb.New(s.pool)
	out := Options{Groups: []GroupOption{}, Teachers: []Person{}}
	groups, err := q.GroupOptions(ctx, examsdb.GroupOptionsParams{Today: pgtype.Date{Time: s.today(), Valid: true}, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return out, err
	}
	for _, g := range groups {
		o := GroupOption{ID: g.ID, Name: g.Name, Discipline: g.Discipline, Office: textPtr(g.OfficeName), Students: int(g.Students)}
		if sub := SubjectOf(g.Discipline); sub != "" {
			o.Subject = &sub
		}
		out.Groups = append(out.Groups, o)
	}
	teachers, err := q.TeacherOptions(ctx, examsdb.TeacherOptionsParams{Today: pgtype.Date{Time: s.today(), Valid: true}, AllOffices: sc.All, OfficeIds: sc.List()})
	if err != nil {
		return out, err
	}
	for _, t := range teachers {
		out.Teachers = append(out.Teachers, Person{ID: t.ID, Name: strings.TrimSpace(t.FirstName + " " + t.LastName)})
	}
	out.Variants, err = s.Variants(ctx)
	return out, err
}

// Variants lists the tests kept for exams.
func (s *Service) Variants(ctx context.Context) ([]Variant, error) {
	rows, err := examsdb.New(s.pool).Variants(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Variant, 0, len(rows))
	for _, r := range rows {
		out = append(out, Variant{Code: r.Code, Title: r.Title, UsedBy: textPtr(r.ExamTitle),
			English: VariantSubject{int(r.English), int(r.EnglishApproved)}, Math: VariantSubject{int(r.Math), int(r.MathApproved)}})
	}
	return out, nil
}

// SetVariant keeps a test for exams, or gives it back to practice. Only a
// new test can become a variant: never published, and no question shared
// with a practice test (its questions leave the bank for good); a variant a
// sitting used stays one.
func (s *Service) SetVariant(ctx context.Context, code string, exam bool) error {
	q := examsdb.New(s.pool)
	t, err := q.TestByCode(ctx, code)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if t.Exam == exam {
		return nil
	}
	switch {
	case exam && t.Published:
		return &StateError{CodeVariantFresh, "Students have had this test already: an exam variant must be new."}
	case exam && t.Shared > 0:
		return &StateError{CodeVariantFresh, plural(int(t.Shared), "of its questions is", "of its questions are") + " also in practice tests."}
	case !exam && t.Used:
		return &StateError{CodeVariantUsed, "An exam used this variant: it stays one."}
	}
	return q.SetTestExam(ctx, examsdb.SetTestExamParams{ID: t.ID, Exam: exam})
}

// Sittings -----------------------------------------------------------------------

// Seat is a student's paper in a sitting.
type Seat struct {
	ID      int64 `json:"id"`
	Student struct {
		ClientID  int32  `json:"client_id"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	} `json:"student"`
	Group struct {
		ID   int32  `json:"id"`
		Name string `json:"name"`
	} `json:"group"`
	Answers   map[string]string `json:"answers"`
	Marks     []string          `json:"marks"` // right, wrong or skipped per question, once the sitting is over
	Status    string            `json:"status"`
	Reason    string            `json:"reason"`
	Entered   bool              `json:"entered"`
	Result    *Result           `json:"result"`
	EnteredBy *string           `json:"entered_by"`
	EnteredAt *time.Time        `json:"entered_at"`
	CheckedBy *string           `json:"checked_by"`
	CheckedAt *time.Time        `json:"checked_at"`
	Appeal    *SeatAppeal       `json:"appeal"` // the student's re-check, if they asked
}

func seatFrom(r examsdb.SessionSeatsRow, subject string) Seat {
	out := Seat{ID: r.ID, Answers: answersOf(r.Answers), Marks: []string{}, Status: r.Status, Reason: r.Reason, Entered: r.EnteredAt.Valid,
		EnteredBy: textPtr(r.EnteredBy), EnteredAt: timePtr(r.EnteredAt), CheckedBy: textPtr(r.CheckedBy), CheckedAt: timePtr(r.CheckedAt)}
	out.Student.ClientID, out.Student.FirstName, out.Student.LastName = r.StudentClientID, r.FirstName, r.LastName
	out.Group.ID, out.Group.Name = r.GroupID, r.GroupName
	if scored(r.Status, r.EnteredAt.Valid) {
		out.Result = resultOf(subject, r.Correct, r.Total)
	}
	return out
}

// SessionDetail is a sitting with its papers: the answer sheet (spec 35.3).
type SessionDetail struct {
	Session
	Exam       ExamRef     `json:"exam"`
	Questions  int         `json:"questions"`
	Open       bool        `json:"open"` // the sheet takes answers: over and not published
	Key        []KeyItem   `json:"key"`  // once the sitting is over
	Seats      []Seat      `json:"seats"`
	Changes    []Change    `json:"changes"`    // the journal, newest first
	Candidates []Candidate `json:"candidates"` // a retake: who may be added, absent and late first
}

// ExamRef names a sitting's exam.
type ExamRef struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	AcademicYear string `json:"academic_year"`
	Title        string `json:"title"`
}

// Candidate is a student of the exam who may join a retake.
type Candidate struct {
	ClientID  int32   `json:"client_id"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	GroupName string  `json:"group_name"`
	Status    *string `json:"status"` // in the latest other sitting of the subject
}

// sessionFor is a sitting of an exam the admin sees (change: may change).
func (s *Service) sessionFor(ctx context.Context, q *examsdb.Queries, sc scope.Offices, id string, change bool) (examsdb.GetSessionRow, error) {
	u, ok := parseUUID(id)
	if !ok {
		return examsdb.GetSessionRow{}, ErrNotFound
	}
	row, err := q.GetSession(ctx, u)
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, err
	}
	_, err = s.examFor(ctx, q, sc, uuidString(row.ExamID), change)
	return row, err
}

// SessionDetail is a sitting with its papers.
func (s *Service) SessionDetail(ctx context.Context, sc scope.Offices, id string) (SessionDetail, error) {
	q := examsdb.New(s.pool)
	row, err := s.sessionFor(ctx, q, sc, id, false)
	if err != nil {
		return SessionDetail{}, err
	}
	return s.detail(ctx, q, row)
}

func (s *Service) detail(ctx context.Context, q *examsdb.Queries, row examsdb.GetSessionRow) (SessionDetail, error) {
	list, err := q.ExamSessions(ctx, []pgtype.UUID{row.ExamID})
	if err != nil {
		return SessionDetail{}, err
	}
	out := SessionDetail{Exam: ExamRef{ID: uuidString(row.ExamID), Kind: row.Kind, AcademicYear: row.AcademicYear, Title: row.ExamTitle},
		Key: []KeyItem{}, Seats: []Seat{}, Changes: []Change{}, Candidates: []Candidate{}}
	now := s.now()
	for _, r := range list {
		if r.ID == row.ID {
			out.Session = sessionFrom(baseOf(r), r.TestCode, r.TeacherName, countsOf(r), now)
		}
	}
	over := !now.Before(out.EndsAt)
	out.Open = over && out.PublishedAt == nil
	// The key shows once the sitting is over.
	var p paper
	if over {
		if p, _, err = s.paperOf(ctx, q, row.TestID, row.Subject); err != nil {
			return out, err
		}
		out.Key, out.Questions = p.key(), len(p)
	} else {
		qs, err := q.SubjectQuestions(ctx, examsdb.SubjectQuestionsParams{TestID: row.TestID, Subject: row.Subject})
		if err != nil {
			return out, err
		}
		out.Questions = len(qs)
	}
	seats, err := q.SessionSeats(ctx, row.ID)
	if err != nil {
		return out, err
	}
	appeals, err := q.SessionAppeals(ctx, row.ID)
	if err != nil {
		return out, err
	}
	bySeat := map[int64]*SeatAppeal{}
	for _, a := range appeals {
		bySeat[a.SeatID] = &SeatAppeal{ID: a.ID, Reason: a.Reason, Status: a.Status, Response: a.Response, ResolvedBy: textPtr(a.ResolvedBy),
			CreatedAt: a.CreatedAt.Time.UTC(), ResolvedAt: timePtr(a.ResolvedAt)}
	}
	seated := map[int32]bool{}
	for _, r := range seats {
		st := seatFrom(r, row.Subject)
		if p != nil {
			st.Marks, _ = p.marks(st.Answers)
		}
		st.Appeal = bySeat[r.ID]
		out.Seats = append(out.Seats, st)
		seated[r.StudentClientID] = true
	}
	changes, err := q.SessionChanges(ctx, row.ID)
	if err != nil {
		return out, err
	}
	for _, c := range changes {
		out.Changes = append(out.Changes, Change{SeatID: c.SeatID, Field: c.Field, Old: c.OldValue, New: c.NewValue, Reason: c.Reason,
			By: c.ChangedBy, At: c.ChangedAt.Time.UTC()})
	}
	if !row.Retake || row.PublishedAt.Valid {
		return out, nil
	}
	students, err := q.SubjectStudents(ctx, examsdb.SubjectStudentsParams{ExamID: row.ExamID, Subject: row.Subject, Today: pgtype.Date{Time: s.today(), Valid: true}})
	if err != nil {
		return out, err
	}
	others, err := q.OtherSeats(ctx, examsdb.OtherSeatsParams{ExamID: row.ExamID, Subject: row.Subject, SessionID: row.ID})
	if err != nil {
		return out, err
	}
	latest := map[int32]string{}
	for _, o := range others { // oldest first: the latest wins
		latest[o.StudentClientID] = o.Status
	}
	for _, st := range students {
		if seated[st.ClientID] {
			continue
		}
		c := Candidate{ClientID: st.ClientID, FirstName: st.FirstName, LastName: st.LastName, GroupName: st.GroupName}
		if v, ok := latest[st.ClientID]; ok {
			c.Status = &v
		}
		out.Candidates = append(out.Candidates, c)
	}
	first := func(c Candidate) int {
		if c.Status != nil && (*c.Status == StatusAbsent || *c.Status == StatusLate) {
			return 0
		}
		return 1
	}
	sort.SliceStable(out.Candidates, func(i, j int) bool {
		a, b := out.Candidates[i], out.Candidates[j]
		if first(a) != first(b) {
			return first(a) < first(b)
		}
		if a.GroupName != b.GroupName {
			return a.GroupName < b.GroupName
		}
		return a.LastName+" "+a.FirstName < b.LastName+" "+b.FirstName
	})
	return out, nil
}

// SessionInput is a sitting as the admin sets it.
type SessionInput struct {
	Subject   string    `json:"subject"`
	Retake    bool      `json:"retake"`
	TestCode  string    `json:"test_code"`
	StartsAt  time.Time `json:"starts_at"`
	Minutes   int       `json:"minutes"`
	Room      string    `json:"room"`
	TeacherID *int32    `json:"teacher_id"`
}

func (s *Service) checkTiming(ctx context.Context, q *examsdb.Queries, in *SessionInput) error {
	in.Room = strings.TrimSpace(in.Room)
	if in.StartsAt.IsZero() {
		return &InputError{"choose when it starts"}
	}
	if in.Minutes == 0 {
		in.Minutes = defaultMinute
	}
	if in.Minutes < 10 || in.Minutes > 300 {
		return &InputError{"an exam lasts 10 to 300 minutes"}
	}
	if len([]rune(in.Room)) > 80 {
		return &InputError{"the room is 80 characters at most"}
	}
	if in.TeacherID != nil {
		ok, err := q.TeacherActive(ctx, *in.TeacherID)
		if err != nil {
			return err
		}
		if !ok {
			return &InputError{"no such teacher"}
		}
	}
	return nil
}

func teacherArg(id *int32) pgtype.Int4 {
	if id == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *id, Valid: true}
}

// AddSession adds a sitting: the subject's main one (every student of the
// exam's groups in that subject gets a seat), or a retake once the main one
// is there (students are added to it by hand). Its variant is kept for
// exams, unused, with the subject's questions all approved.
func (s *Service) AddSession(ctx context.Context, sc scope.Offices, by, examID string, in SessionInput) (SessionDetail, error) {
	if subjectWords[in.Subject] == "" {
		return SessionDetail{}, &InputError{"the subject is english or math"}
	}
	var sessionID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		e, err := s.examFor(ctx, q, sc, examID, true)
		if err != nil {
			return err
		}
		eu, _ := parseUUID(e.ID)
		sits := false
		for _, g := range e.Groups {
			sits = sits || g.Subject == in.Subject
		}
		if !sits {
			return &InputError{"no group sits " + subjectWords[in.Subject] + " in this exam"}
		}
		if err := s.checkTiming(ctx, q, &in); err != nil {
			return err
		}
		t, err := q.TestByCode(ctx, strings.TrimSpace(in.TestCode))
		if errors.Is(err, pgx.ErrNoRows) {
			return &InputError{"no test " + in.TestCode}
		}
		if err != nil {
			return err
		}
		if !t.Exam {
			return &StateError{CodeVariantNoExam, t.Code + " isn't an exam variant: mark it as one on its test page first."}
		}
		if t.Used {
			return &StateError{CodeVariantUsed, t.Code + " was used by another sitting: choose a new variant."}
		}
		p, ready, err := s.paperOf(ctx, q, t.ID, in.Subject)
		if err != nil {
			return err
		}
		if len(p) == 0 {
			return &InputError{t.Code + " has no " + subjectWords[in.Subject] + " questions"}
		}
		if !ready {
			return &InputError{t.Code + "'s " + subjectWords[in.Subject] + " questions aren't all approved yet"}
		}
		_, err = q.MainSession(ctx, examsdb.MainSessionParams{ExamID: eu, Subject: in.Subject})
		hasMain := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if !in.Retake && hasMain {
			return &InputError{"this exam has its main " + subjectWords[in.Subject] + " sitting: add a retake"}
		}
		if in.Retake && !hasMain {
			return &InputError{"add the main " + subjectWords[in.Subject] + " sitting first"}
		}
		id, err := q.InsertSession(ctx, examsdb.InsertSessionParams{ExamID: eu, Subject: in.Subject, Retake: in.Retake, TestID: t.ID,
			StartsAt: ts(in.StartsAt), Minutes: int32(in.Minutes), Room: in.Room, TeacherID: teacherArg(in.TeacherID), CreatedBy: by}) //nolint:gosec // checked: 10 to 300
		if err != nil {
			return err
		}
		sessionID = uuidString(id)
		if !in.Retake {
			err = s.fill(ctx, q, eu, id, in.Subject, nil)
		}
		return err
	})
	if err != nil {
		return SessionDetail{}, err
	}
	return s.SessionDetail(ctx, sc, sessionID)
}

// fill gives seats in the sitting to the exam's students of the subject:
// every one (only nil) or only these.
func (s *Service) fill(ctx context.Context, q *examsdb.Queries, exam, session pgtype.UUID, subject string, only []int32) error {
	students, err := q.SubjectStudents(ctx, examsdb.SubjectStudentsParams{ExamID: exam, Subject: subject, Today: pgtype.Date{Time: s.today(), Valid: true}})
	if err != nil {
		return err
	}
	want := map[int32]bool{}
	for _, id := range only {
		want[id] = true
	}
	for _, st := range students {
		if only != nil && !want[st.ClientID] {
			continue
		}
		if err := q.InsertSeat(ctx, examsdb.InsertSeatParams{SessionID: session, StudentClientID: st.ClientID, GroupID: st.GroupID}); err != nil {
			return err
		}
	}
	return nil
}

// AddSeats gives seats to students: in a main sitting, everyone of the
// exam's groups who has none yet (students who joined later); in a retake,
// these students of the exam.
func (s *Service) AddSeats(ctx context.Context, sc scope.Offices, id string, students []int32) (SessionDetail, error) {
	q := examsdb.New(s.pool)
	row, err := s.sessionFor(ctx, q, sc, id, true)
	if err != nil {
		return SessionDetail{}, err
	}
	if row.PublishedAt.Valid {
		return SessionDetail{}, &StateError{CodePublished, "The results are published."}
	}
	if row.Retake {
		if len(students) == 0 {
			return SessionDetail{}, &InputError{"choose the students for the retake"}
		}
		err = s.fill(ctx, q, row.ExamID, row.ID, row.Subject, students)
	} else {
		err = s.fill(ctx, q, row.ExamID, row.ID, row.Subject, nil)
	}
	if err != nil {
		return SessionDetail{}, err
	}
	return s.detail(ctx, q, row)
}

// UpdateSession changes a sitting's time, room or teacher, until it is published.
func (s *Service) UpdateSession(ctx context.Context, sc scope.Offices, id string, in SessionInput) (SessionDetail, error) {
	q := examsdb.New(s.pool)
	row, err := s.sessionFor(ctx, q, sc, id, true)
	if err != nil {
		return SessionDetail{}, err
	}
	if row.PublishedAt.Valid {
		return SessionDetail{}, &StateError{CodePublished, "The results are published."}
	}
	if err := s.checkTiming(ctx, q, &in); err != nil {
		return SessionDetail{}, err
	}
	err = q.UpdateSession(ctx, examsdb.UpdateSessionParams{ID: row.ID, StartsAt: ts(in.StartsAt), Minutes: int32(in.Minutes), //nolint:gosec // checked: 10 to 300
		Room: in.Room, TeacherID: teacherArg(in.TeacherID)})
	if err != nil {
		return SessionDetail{}, err
	}
	row, err = q.GetSession(ctx, row.ID)
	if err != nil {
		return SessionDetail{}, err
	}
	return s.detail(ctx, q, row)
}

// DeleteSession deletes a sitting nobody has typed anything into.
func (s *Service) DeleteSession(ctx context.Context, sc scope.Offices, id string) error {
	q := examsdb.New(s.pool)
	row, err := s.sessionFor(ctx, q, sc, id, true)
	if err != nil {
		return err
	}
	touched, err := q.SessionTouched(ctx, row.ID)
	if err != nil {
		return err
	}
	if touched || row.PublishedAt.Valid {
		return &StateError{CodeTouched, "Answers are entered for this sitting: it can't be deleted."}
	}
	return q.DeleteSession(ctx, row.ID)
}

// Publish publishes a sitting now (at nil) or schedules it: then the worker
// publishes it at that time, once it is ready.
func (s *Service) Publish(ctx context.Context, sc scope.Offices, by, id string, at *time.Time) (SessionDetail, error) {
	q := examsdb.New(s.pool)
	row, err := s.sessionFor(ctx, q, sc, id, true)
	if err != nil {
		return SessionDetail{}, err
	}
	if row.PublishedAt.Valid {
		return SessionDetail{}, &StateError{CodePublished, "Already published."}
	}
	if at != nil {
		if !at.After(s.now()) {
			return SessionDetail{}, &InputError{"choose a time to come, or publish now"}
		}
		if err := q.SetPublishAt(ctx, examsdb.SetPublishAtParams{ID: row.ID, PublishAt: ts(*at)}); err != nil {
			return SessionDetail{}, err
		}
	} else if err := s.publish(ctx, row.ID, by); err != nil {
		return SessionDetail{}, err
	}
	row, err = q.GetSession(ctx, row.ID)
	if err != nil {
		return SessionDetail{}, err
	}
	return s.detail(ctx, q, row)
}

// CancelPublish takes back a scheduled publication.
func (s *Service) CancelPublish(ctx context.Context, sc scope.Offices, id string) (SessionDetail, error) {
	q := examsdb.New(s.pool)
	row, err := s.sessionFor(ctx, q, sc, id, true)
	if err != nil {
		return SessionDetail{}, err
	}
	if row.PublishedAt.Valid {
		return SessionDetail{}, &StateError{CodePublished, "Already published."}
	}
	if err := q.SetPublishAt(ctx, examsdb.SetPublishAtParams{ID: row.ID}); err != nil {
		return SessionDetail{}, err
	}
	row.PublishAt = pgtype.Timestamptz{}
	return s.detail(ctx, q, row)
}
