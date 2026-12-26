package exams

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/exams/examsdb"
	"github.com/nazacd/makonbook-api/internal/push"
)

// Publishing (spec 35.4): a sitting that is over, with every paper checked
// or marked absent, late or annulled, is published by an admin or at the
// time they set; each checked paper becomes its student's term grade for the
// group, and the student is told.

// publish publishes a sitting if it is ready, in a transaction; by is the
// admin ("" for the worker).
func (s *Service) publish(ctx context.Context, id pgtype.UUID, by string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := examsdb.New(tx)
		if _, err := q.LockSession(ctx, id); err != nil {
			return err
		}
		row, err := q.GetSession(ctx, id)
		if err != nil {
			return err
		}
		seats, err := q.SessionSeats(ctx, id)
		if err != nil {
			return err
		}
		base := examsdb.ExamSession{ID: row.ID, ExamID: row.ExamID, StartsAt: row.StartsAt, Minutes: row.Minutes, PublishedAt: row.PublishedAt}
		var c Counts
		for _, st := range seats {
			c.Seats++
			if st.Status == StatusPending {
				c.Pending++
			}
		}
		if ready, why := readiness(sessionFrom(base, paperRef{}, "", c, s.now()), s.now()); !ready {
			if why == "" {
				why = "Already published."
			}
			return &StateError{CodeNotReady, why}
		}
		if err := q.MarkPublished(ctx, examsdb.MarkPublishedParams{ID: id, PublishedBy: optText(by)}); err != nil {
			return err
		}
		label := what(row.Kind, row.Subject, row.Retake)
		for _, st := range seats {
			switch st.Status {
			case StatusChecked:
				if err := s.grade(ctx, q, row, st.StudentClientID, st.GroupID, st.Correct, st.Total); err != nil {
					return err
				}
				r := resultOf(row.Subject, st.Correct, st.Total)
				if r == nil {
					continue
				}
				if err := s.notify(ctx, q, st.StudentClientID, "Results are out: "+label, resultText(*r), seatLink(st.ID)); err != nil {
					return err
				}
				// Their parents too, on the phones that hold the child's code (spec 39.6).
				if err := push.TellParentsExam(ctx, tx, st.StudentClientID, st.GroupID, uuidString(row.ExamID), label, r.Correct, r.Total, r.Percent); err != nil {
					return err
				}
			case StatusAnnulled:
				if err := s.ungrade(ctx, q, row, st.ID, st.StudentClientID, st.GroupID); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func resultText(r Result) string {
	return fmt.Sprintf("Your score: %d of %d (%d%%), about %d on the SAT scale.", r.Correct, r.Total, r.Percent, r.SAT)
}

// seatLink is a paper's page in the web app (Grades; it was /term-exams, which still redirects).
func seatLink(id int64) string { return "/grades/" + strconv.FormatInt(id, 10) }

// grade writes a checked paper as its student's term grade for the group:
// right answers out of the questions, on the sitting's day.
func (s *Service) grade(ctx context.Context, q *examsdb.Queries, row examsdb.GetSessionRow, student, group int32, correct, total pgtype.Int2) error {
	if !correct.Valid || !total.Valid || total.Int16 <= 0 {
		return nil
	}
	y, m, d := row.StartsAt.Time.In(s.location).Date()
	return q.UpsertTermGrade(ctx, examsdb.UpsertTermGradeParams{
		StudentClientID: student, GroupID: group, ExamID: row.ExamID, AcademicYear: row.AcademicYear, Term: row.Kind,
		Score: float64(correct.Int16), Maximum: total.Int16, AwardedOn: pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true},
		UpdatedBy: row.ExamTitle,
	})
}

// ungrade takes back the term grade a paper gave: the student's other
// published, checked paper of the exam's subject becomes it, if there is one.
func (s *Service) ungrade(ctx context.Context, q *examsdb.Queries, row examsdb.GetSessionRow, seat int64, student, group int32) error {
	other, err := q.OtherPublishedChecked(ctx, examsdb.OtherPublishedCheckedParams{ExamID: row.ExamID, Subject: row.Subject, Student: student, SeatID: seat})
	if err == nil {
		at := row
		at.StartsAt = other.StartsAt
		return s.grade(ctx, q, at, student, other.GroupID, other.Correct, other.Total)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return q.DeleteTermGrade(ctx, examsdb.DeleteTermGradeParams{StudentClientID: student, GroupID: group, ExamID: row.ExamID})
}

// notify tells a student about their exam (only students hear of exams: D59).
func (s *Service) notify(ctx context.Context, q *examsdb.Queries, student int32, title, body, link string) error {
	return q.Notify(ctx, examsdb.NotifyParams{PersonKind: "student", PersonID: student, Title: title, Body: body, Link: optText(link)})
}

// The worker ---------------------------------------------------------------------

// Loop publishes the sittings whose time has come and sends the reminders,
// every interval until ctx ends.
func (s *Service) Loop(ctx context.Context, interval time.Duration, log *slog.Logger) {
	for {
		if n, err := s.PublishDue(ctx); err != nil && ctx.Err() == nil {
			log.Error("exams: publish", "err", err)
		} else if n > 0 {
			log.Info("exams: published", "sessions", n)
		}
		if n, err := s.Remind(ctx); err != nil && ctx.Err() == nil {
			log.Error("exams: reminders", "err", err)
		} else if n > 0 {
			log.Info("exams: reminded", "students", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// PublishDue publishes the scheduled sittings that are due and ready; one
// that isn't ready waits for the next round. It returns how many it published.
func (s *Service) PublishDue(ctx context.Context) (int, error) {
	ids, err := examsdb.New(s.pool).DueSessions(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		var state *StateError
		switch err := s.publish(ctx, id, ""); {
		case errors.As(err, &state):
			continue
		case err != nil:
			return n, err
		}
		n++
	}
	return n, nil
}

// Remind tells each student of a sitting the day before (or the same
// morning) and again within the hour, once each. It returns how many
// reminders went out.
func (s *Service) Remind(ctx context.Context) (int, error) {
	q := examsdb.New(s.pool)
	seats, err := q.ReminderSeats(ctx)
	if err != nil {
		return 0, err
	}
	now := s.now()
	sent := 0
	for _, st := range seats {
		start := st.StartsAt.Time.In(s.location)
		var when string
		var marked int64
		if start.Sub(now) <= hourReminder {
			if st.RemindedHourAt.Valid {
				continue
			}
			when = "in an hour"
			marked, err = q.MarkRemindedHour(ctx, st.ID)
		} else {
			if st.RemindedDayAt.Valid {
				continue
			}
			when = "tomorrow"
			if y, m, d := now.In(s.location).Date(); start.Year() == y && start.Month() == m && start.Day() == d {
				when = "today"
			}
			marked, err = q.MarkRemindedDay(ctx, st.ID)
		}
		if err != nil {
			return sent, err
		}
		if marked == 0 { // another worker sent it
			continue
		}
		label := what(st.Kind, st.Subject, st.Retake)
		body := fmt.Sprintf("%s %s: %s at %s", label, when, start.Format("2 January"), start.Format("15:04"))
		if st.Room != "" {
			body += ", " + st.Room
		}
		body += fmt.Sprintf(", %d minutes.", st.Minutes)
		if err := s.notify(ctx, q, st.StudentClientID, "Exam "+when+": "+label, body, "/grades"); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}
