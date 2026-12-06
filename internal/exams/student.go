package exams

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/exams/examsdb"
)

// The students' side (spec 35.5): their sittings, coming and past; a
// published result as right, wrong and skipped by question number (never
// the questions or their answers); one re-check request within three days.

// StudentExam is a sitting as its student sees it.
type StudentExam struct {
	SeatID    int64     `json:"seat_id"`
	Exam      ExamRef   `json:"exam"`
	Subject   string    `json:"subject"`
	Retake    bool      `json:"retake"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	Minutes   int       `json:"minutes"`
	Room      string    `json:"room"`
	GroupName string    `json:"group_name"`
	// upcoming, in_progress, waiting (being checked), absent and late (a
	// retake is for them), annulled (with the reason) or published.
	State       string         `json:"state"`
	Reason      string         `json:"reason"`
	Result      *Result        `json:"result"`
	Marks       []string       `json:"marks"` // by question number; only on one result
	Appeal      *StudentAppeal `json:"appeal"`
	CanAppeal   bool           `json:"can_appeal"`
	AppealUntil *time.Time     `json:"appeal_until"`
}

// StudentAppeal is the student's re-check request.
type StudentAppeal struct {
	Reason     string     `json:"reason"`
	Status     string     `json:"status"` // open | accepted | rejected
	Response   string     `json:"response"`
	CreatedAt  time.Time  `json:"created_at"`
	ResolvedAt *time.Time `json:"resolved_at"`
}

func studentExamOf(r examsdb.StudentSeatsRow, now time.Time) StudentExam {
	out := StudentExam{SeatID: r.ID, Exam: ExamRef{ID: uuidString(r.ExamID), Kind: r.Kind, AcademicYear: r.AcademicYear, Title: r.ExamTitle},
		Subject: r.Subject, Retake: r.Retake, StartsAt: r.StartsAt.Time.UTC(), Minutes: int(r.Minutes), Room: r.Room, GroupName: r.GroupName,
		Marks: []string{}}
	out.EndsAt = out.StartsAt.Add(time.Duration(out.Minutes) * time.Minute)
	published := r.PublishedAt.Valid
	switch {
	case published && r.Status == StatusChecked:
		out.State = "published"
		out.Result = resultOf(r.Subject, r.Correct, r.Total)
		until := r.PublishedAt.Time.UTC().Add(AppealDays * 24 * time.Hour)
		out.AppealUntil = &until
		out.CanAppeal = !r.AppealID.Valid && now.Before(until)
	case published && r.Status == StatusAnnulled:
		out.State, out.Reason = "annulled", r.Reason
	case now.Before(out.StartsAt):
		out.State = "upcoming"
	case now.Before(out.EndsAt):
		out.State = "in_progress"
	case r.Status == StatusAbsent || r.Status == StatusLate:
		out.State = r.Status
	default:
		out.State = "waiting"
	}
	if r.AppealID.Valid {
		out.Appeal = &StudentAppeal{Reason: r.AppealReason.String, Status: r.AppealStatus.String, Response: r.AppealResponse.String,
			CreatedAt: r.AppealCreatedAt.Time.UTC(), ResolvedAt: timePtr(r.AppealResolvedAt)}
	}
	return out
}

// StudentExams lists the student's sittings, newest first.
func (s *Service) StudentExams(ctx context.Context, student int32) ([]StudentExam, error) {
	rows, err := examsdb.New(s.pool).StudentSeats(ctx, student)
	if err != nil {
		return nil, err
	}
	now := s.now()
	out := make([]StudentExam, 0, len(rows))
	for _, r := range rows {
		out = append(out, studentExamOf(r, now))
	}
	return out, nil
}

// StudentExam is one of the student's sittings, with each question's mark
// once the result is published.
func (s *Service) StudentExam(ctx context.Context, student int32, seatID int64) (StudentExam, error) {
	q := examsdb.New(s.pool)
	rows, err := q.StudentSeats(ctx, student)
	if err != nil {
		return StudentExam{}, err
	}
	for _, r := range rows {
		if r.ID != seatID {
			continue
		}
		out := studentExamOf(r, s.now())
		if out.State == "published" {
			p, _, err := s.paperOf(ctx, q, r.TestID, r.Subject)
			if err != nil {
				return out, err
			}
			out.Marks, _ = p.marks(answersOf(r.Answers))
		}
		return out, nil
	}
	return StudentExam{}, ErrNotFound
}

// Appeal asks for a published result to be checked again: once, within
// AppealDays of publication. The paper's teachers are told.
func (s *Service) Appeal(ctx context.Context, student int32, seatID int64, reason string) (StudentExam, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return StudentExam{}, &InputError{"write what you think was checked wrong"}
	}
	if len([]rune(reason)) > appealMax {
		return StudentExam{}, &InputError{"the request is 1000 characters at most"}
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		seat, err := q.SeatWithSession(ctx, seatID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && seat.StudentClientID != student) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if _, err := q.LockSeat(ctx, seatID); err != nil {
			return err
		}
		rows, err := q.StudentSeats(ctx, seat.StudentClientID)
		if err != nil {
			return err
		}
		var cur StudentExam
		for _, r := range rows {
			if r.ID == seatID {
				cur = studentExamOf(r, s.now())
			}
		}
		if !cur.CanAppeal {
			return &StateError{CodeAppealClosed, "A re-check is asked for once, within 3 days of the results."}
		}
		if _, err := q.InsertAppeal(ctx, examsdb.InsertAppealParams{SeatID: seatID, Reason: reason}); err != nil {
			return err
		}
		names, err := q.StudentName(ctx, seat.StudentClientID)
		if err != nil {
			return err
		}
		teachers, err := q.SeatTeachers(ctx, examsdb.SeatTeachersParams{GroupID: seat.GroupID, Today: pgtype.Date{Time: s.today(), Valid: true},
			RoomTeacher: seat.TeacherID.Int32})
		if err != nil {
			return err
		}
		short := reason
		if r := []rune(short); len(r) > 200 {
			short = string(r[:200]) + "…"
		}
		for _, t := range teachers {
			if err := s.notify(ctx, q, "teacher", t, "Re-check requested: "+strings.TrimSpace(names.FirstName+" "+names.LastName),
				what(seat.Kind, seat.Subject, seat.Retake)+": "+short, "/term-exams/rechecks"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return StudentExam{}, err
	}
	return s.StudentExam(ctx, student, seatID)
}
