package practice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/practice/practicedb"
)

// Issue reports (spec 9.6): "Report an issue" on a question of the test
// screen, or of a set of bank questions (a practice set, homework, a level
// check, a competition), for the admins. The device makes the id, so sending
// it again is harmless.

// ErrReportTaken means another student already sent a report with this id.
var ErrReportTaken = errors.New("a report with this id belongs to someone else")

// MaxReportText bounds what a student writes in a report.
const MaxReportText = 2000

var reportReasons = map[string]bool{
	"answer_key_wrong": true, "typo": true, "unclear": true, "image_broken": true, "formatting": true, "other": true,
}

// ReportError is a report that can't be stored as it is.
type ReportError struct{ Reason string }

func (e *ReportError) Error() string { return e.Reason }

// ReportInput is a report as the device sends it.
type ReportInput struct {
	ID string `json:"id"` // the device's UUID
	QuestionRef
	Kind   string  `json:"kind"`   // question | technical
	Reason *string `json:"reason"` // optional
	Text   string  `json:"text"`
}

// SendReport stores a student's report about a question. created is false
// when this report was stored before (a repeat); ErrReportTaken if the id is
// another student's; *ReportError if a value is wrong.
func (s *Service) SendReport(ctx context.Context, student int32, in ReportInput) (id string, created bool, err error) {
	uid, ok := parseUUID(in.ID)
	if !ok {
		return "", false, &ReportError{"id must be a UUID"}
	}
	q := practicedb.New(s.pool)
	if owner, err := q.ReportOwner(ctx, uid); err == nil {
		if owner != student {
			return "", false, ErrReportTaken
		}
		return uuidString(uid), false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	text, why, err := reportWords(in.Kind, in.Reason, in.Text)
	if err != nil {
		return "", false, err
	}
	question, reason, err := in.check(ctx, q)
	if err != nil {
		return "", false, err
	}
	if reason != "" {
		return "", false, &ReportError{reason}
	}
	n, err := q.InsertReport(ctx, practicedb.InsertReportParams{
		ID: uid, StudentClientID: student, Test: pgtype.Text{String: in.Test, Valid: true}, Version: pgtype.Int4{Int32: in.Version, Valid: true},
		Subject: in.Subject, Module: pgtype.Int2{Int16: in.Module, Valid: true}, Position: pgtype.Int2{Int16: in.Position, Valid: true},
		QuestionID: question, Kind: in.Kind, Reason: why, Text: text,
	})
	if err != nil {
		return "", false, err
	}
	return stored(ctx, q, uid, student, n)
}

// reportWords checks what a report says and returns its text, trimmed, and
// its reason as stored.
func reportWords(kind string, reason *string, text string) (string, pgtype.Text, error) {
	text = strings.TrimSpace(text)
	switch {
	case kind != "question" && kind != "technical":
		return "", pgtype.Text{}, &ReportError{"kind must be question or technical"}
	case reason != nil && !reportReasons[*reason]:
		return "", pgtype.Text{}, &ReportError{"reason must be null, answer_key_wrong, typo, unclear, image_broken, formatting or other"}
	case utf8.RuneCountInString(text) > MaxReportText || strings.ContainsRune(text, 0):
		return "", pgtype.Text{}, &ReportError{fmt.Sprintf("the text must be at most %d characters", MaxReportText)}
	case reason == nil && text == "":
		return "", pgtype.Text{}, &ReportError{"say what is wrong: a reason or a text"}
	}
	var why pgtype.Text
	if reason != nil {
		why = pgtype.Text{String: *reason, Valid: true}
	}
	return text, why, nil
}

// stored answers an insert of n rows: when another request stored the report
// first (n is 0), it must have been this student's.
func stored(ctx context.Context, q *practicedb.Queries, uid pgtype.UUID, student int32, n int64) (string, bool, error) {
	if n == 0 {
		owner, err := q.ReportOwner(ctx, uid)
		if err != nil {
			return "", false, err
		}
		if owner != student {
			return "", false, ErrReportTaken
		}
	}
	return uuidString(uid), n == 1, nil
}

// SetReportInput is a report on a question of a set, as the device sends it.
type SetReportInput struct {
	ID         string  `json:"id"` // the device's UUID
	QuestionID string  `json:"question_id"`
	Kind       string  `json:"kind"`   // question | technical
	Reason     *string `json:"reason"` // optional
	Text       string  `json:"text"`
}

// SendSetReport stores a student's report about a question of one of their
// sets of bank questions (the assessment with that id). created is false for
// a repeat; ErrNotFound if the set isn't theirs; ErrReportTaken if the id is
// another student's; *ReportError if a value is wrong or the question isn't
// in the set.
func (s *Service) SendSetReport(ctx context.Context, student int32, assessment string, in SetReportInput) (id string, created bool, err error) {
	set, ok := parseUUID(assessment)
	if !ok {
		return "", false, ErrNotFound
	}
	uid, ok := parseUUID(in.ID)
	if !ok {
		return "", false, &ReportError{"id must be a UUID"}
	}
	q := practicedb.New(s.pool)
	if owner, err := q.ReportOwner(ctx, uid); err == nil {
		if owner != student {
			return "", false, ErrReportTaken
		}
		return uuidString(uid), false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	if owned, err := q.SetOwned(ctx, practicedb.SetOwnedParams{AssessmentID: set, StudentClientID: student}); err != nil {
		return "", false, err
	} else if !owned {
		return "", false, ErrNotFound
	}
	text, why, err := reportWords(in.Kind, in.Reason, in.Text)
	if err != nil {
		return "", false, err
	}
	question, ok := parseUUID(in.QuestionID)
	if !ok {
		return "", false, &ReportError{"question_id must be a UUID"}
	}
	at, err := q.SetQuestion(ctx, practicedb.SetQuestionParams{QuestionID: question, AssessmentID: set, StudentClientID: student})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, &ReportError{"the question isn't one of this set's"}
	}
	if err != nil {
		return "", false, err
	}
	n, err := q.InsertSetReport(ctx, practicedb.InsertSetReportParams{
		ID: uid, StudentClientID: student, Subject: at.Subject, QuestionID: question,
		SetKind: pgtype.Text{String: at.Kind, Valid: true}, AssessmentID: set, Kind: in.Kind, Reason: why, Text: text,
	})
	if err != nil {
		return "", false, err
	}
	return stored(ctx, q, uid, student, n)
}

// AdminReport is a report as the admin panel shows it: from a test (its
// code, version and place) or from a set of bank questions (SetKind; no test).
type AdminReport struct {
	ID         string     `json:"id"`
	TestTitle  string     `json:"test_title"` // empty if the test is gone, or there is none
	Test       *string    `json:"test"`       // the code
	Version    *int32     `json:"version"`
	Subject    string     `json:"subject"`
	Module     *int16     `json:"module"`
	Position   *int16     `json:"position"`
	QuestionID string     `json:"question_id"`
	SetKind    *string    `json:"set_kind"` // level_check | homework | practice | competition
	Kind       string     `json:"kind"`
	Reason     *string    `json:"reason"`
	Text       string     `json:"text"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
	ResolvedBy *string    `json:"resolved_by"` // the admin's name
	Student    Student    `json:"student"`
}

func adminReportOf(r practicedb.AdminReportRow) AdminReport {
	a := AdminReport{
		ID: uuidString(r.ID), TestTitle: r.TestTitle, Test: textPtr(r.Test), Subject: r.Subject,
		QuestionID: uuidString(r.QuestionID), SetKind: textPtr(r.SetKind),
		Kind: r.Kind, Reason: textPtr(r.Reason), Text: r.Text, Status: r.Status, CreatedAt: r.CreatedAt.Time.UTC(),
		ResolvedBy: textPtr(r.ResolvedBy),
		Student:    Student{ID: r.StudentClientID, FirstName: r.FirstName, LastName: r.LastName},
	}
	if r.Version.Valid {
		a.Version = &r.Version.Int32
	}
	if r.Module.Valid {
		a.Module = &r.Module.Int16
	}
	if r.Position.Valid {
		a.Position = &r.Position.Int16
	}
	if r.ResolvedAt.Valid {
		t := r.ResolvedAt.Time.UTC()
		a.ResolvedAt = &t
	}
	return a
}

// Reports lists the open or resolved reports, newest first, at most 200.
func (s *Service) Reports(ctx context.Context, status string) ([]AdminReport, error) {
	rows, err := practicedb.New(s.pool).AdminReports(ctx, status)
	if err != nil {
		return nil, err
	}
	out := make([]AdminReport, 0, len(rows))
	for _, r := range rows {
		out = append(out, adminReportOf(practicedb.AdminReportRow(r)))
	}
	return out, nil
}

// SetReportStatus opens or resolves a report (by: the admin's name) and
// returns it. Resolving keeps who resolved it first. ErrNotFound if there is
// no such report.
func (s *Service) SetReportStatus(ctx context.Context, id, status, by string) (AdminReport, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return AdminReport{}, ErrNotFound
	}
	if status != "open" && status != "resolved" {
		return AdminReport{}, &ReportError{"status must be open or resolved"}
	}
	q := practicedb.New(s.pool)
	n, err := q.SetReportStatus(ctx, practicedb.SetReportStatusParams{ID: uid, Status: status, ResolvedBy: by})
	if err != nil {
		return AdminReport{}, err
	}
	if n == 0 {
		return AdminReport{}, ErrNotFound
	}
	r, err := q.AdminReport(ctx, uid)
	if err != nil {
		return AdminReport{}, err
	}
	return adminReportOf(r), nil
}
