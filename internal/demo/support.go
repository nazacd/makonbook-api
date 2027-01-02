package demo

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/demo/demodb"
)

// The support teacher's evenings: after both classes, Monday to Saturday.
const (
	supportOpens  = 17*time.Hour + 30*time.Minute
	supportCloses = 20 * time.Hour
	supportStarts = 18 * time.Hour // of the lessons made here
	checkedDays   = 14             // of finished homework checks
)

// setupSupport makes the support teacher's side: who they help, the lessons
// held and planned, a request waiting, and the homework checks before today.
func (s *Service) setupSupport(ctx context.Context, q *demodb.Queries, today, start, now time.Time) error {
	if err := q.UpsertSupportTeacher(ctx, demodb.UpsertSupportTeacherParams{TeacherID: SupportID, OfficeID: officeID,
		Headline: "Math and English, one topic at a time", Languages: "Uzbek, Russian, English", Room: "108",
		Bio: "Bring the questions you got wrong. We work through them together until you can explain each one yourself."}); err != nil {
		return fmt.Errorf("support teacher: %w", err)
	}
	if err := q.DeleteSupportHours(ctx, SupportID); err != nil {
		return err
	}
	if err := q.InsertSupportHours(ctx, demodb.InsertSupportHoursParams{TeacherID: SupportID, Weekdays: []int16{1, 2, 3, 4, 5, 6},
		Starts: clock(supportOpens), Ends: clock(supportCloses)}); err != nil {
		return fmt.Errorf("support hours: %w", err)
	}
	if err := q.Attach(ctx, demodb.AttachParams{TeacherIds: []int32{TeacherID, -2}, SupportTeacherID: SupportID}); err != nil {
		return fmt.Errorf("attached teachers: %w", err)
	}
	if err := s.supportLessons(ctx, q, today, now); err != nil {
		return fmt.Errorf("support lessons: %w", err)
	}
	if err := s.homeworkChecks(ctx, q, today, start); err != nil {
		return fmt.Errorf("homework checks: %w", err)
	}
	return nil
}

func (s *Service) supportLessons(ctx context.Context, q *demodb.Queries, today, now time.Time) error {
	for _, del := range []func(context.Context) error{q.DeleteSupportRequests, q.DeleteSupportBookings, q.DeleteSupportSessions} {
		if err := del(ctx); err != nil {
			return err
		}
	}
	math, err := topics(ctx, q, "math", "Linear equations")
	if err != nil {
		return err
	}
	english, err := topics(ctx, q, "english", "Commas and semicolons")
	if err != nil {
		return err
	}
	lesson := func(day time.Time, t demodb.SupportTopicsRow, status, note string) (pgtype.UUID, error) {
		begins := s.at(day, supportStarts)
		return q.InsertSupportSession(ctx, demodb.InsertSupportSessionParams{TeacherID: SupportID, TopicID: t.ID,
			StartsAt: stamp(begins), EndsAt: stamp(begins.Add(time.Duration(t.Minutes) * time.Minute)), Capacity: 6, Room: "108", Note: note, Status: status})
	}
	type seat struct {
		student  int32
		note     string
		status   string
		rating   int16
		feedback string
	}
	sit := func(session pgtype.UUID, t demodb.SupportTopicsRow, asked time.Time, seats ...seat) error {
		for _, a := range seats {
			if err := q.InsertSupportRequest(ctx, demodb.InsertSupportRequestParams{StudentClientID: a.student, TeacherID: SupportID, TopicID: t.ID,
				Note: a.note, SessionID: session, Status: a.status, Rating: pgtype.Int2{Int16: a.rating, Valid: a.rating > 0},
				Feedback: a.feedback, CreatedAt: stamp(asked)}); err != nil {
				return err
			}
		}
		return nil
	}

	// Held on the last evening before today.
	last := workday(today.AddDate(0, 0, -1), -1)
	held, err := lesson(last, math[0], "done", "")
	if err != nil {
		return err
	}
	if err := sit(held, math[0], s.at(last.AddDate(0, 0, -1), 15*time.Hour),
		seat{StudentID, "I mix up the signs when I move a term.", "done", 5, "Now I check every step. Thank you!"},
		seat{-2, "", "done", 4, ""}, seat{-6, "", "missed", 0, ""}); err != nil {
		return err
	}

	// Planned for the next two evenings; today's only while it is well ahead.
	next := workday(today, 1)
	if s.at(next, supportStarts).Before(now.Add(time.Hour)) {
		next = workday(today.AddDate(0, 0, 1), 1)
	}
	after := workday(next.AddDate(0, 0, 1), 1)
	asked := s.at(today.AddDate(0, 0, -1), 20*time.Hour)
	planned, err := lesson(next, english[0], "scheduled", "Bring your last English test.")
	if err != nil {
		return err
	}
	if err := sit(planned, english[0], asked, seat{StudentID, "I lose points on these in every test.", "booked", 0, ""},
		seat{-7, "", "booked", 0, ""}, seat{-9, "Module 2, questions 20 to 25", "booked", 0, ""}); err != nil {
		return err
	}
	planned, err = lesson(after, math[len(math)-1], "scheduled", "")
	if err != nil {
		return err
	}
	if err := sit(planned, math[len(math)-1], asked, seat{-4, "", "booked", 0, ""}); err != nil {
		return err
	}

	// Waiting for a time.
	return sit(pgtype.UUID{}, math[0], asked, seat{-3, "Can we do the harder ones from Day 2?", "waiting", 0, ""},
		seat{-10, "", "waiting", 0, ""})
}

// topics are the office's first topics of a subject, or one in the demo's own
// words when it has none.
func topics(ctx context.Context, q *demodb.Queries, subject, otherwise string) ([]demodb.SupportTopicsRow, error) {
	rows, err := q.SupportTopics(ctx, subject)
	if err != nil || len(rows) > 0 {
		return rows, err
	}
	t, err := q.WrittenTopic(ctx, demodb.WrittenTopicParams{Subject: subject, Name: otherwise})
	return []demodb.SupportTopicsRow{{ID: t.ID, Minutes: t.Minutes}}, err
}

// homeworkChecks are the two classes' of the last two weeks, each of a
// lesson, most of them done; the demo student missed one in five.
func (s *Service) homeworkChecks(ctx context.Context, q *demodb.Queries, today, start time.Time) error {
	if err := q.DeleteOldChecks(ctx, date(today)); err != nil {
		return err
	}
	for _, c := range classes {
		if !c.student {
			continue
		}
		var before pgtype.Date
		n := 0
		for day := today.AddDate(0, 0, -checkedDays); day.Before(today); day = day.AddDate(0, 0, 1) {
			if c.weekdays&weekdayBit(day) == 0 || day.Before(start) {
				continue
			}
			begins := s.at(day, c.begin)
			id, err := q.InsertCheck(ctx, demodb.InsertCheckParams{GroupID: c.group, Day: date(day), SupportTeacherID: SupportID,
				TeacherIds: []int32{c.teacher}, StartsAt: stamp(begins), EndsAt: stamp(s.at(day, c.end)), CoversFrom: before,
				FinishedAt: stamp(begins.Add(12 * time.Minute))})
			if err != nil {
				return err
			}
			m := demodb.InsertMarksParams{CheckID: id, MarkedBy: SupportID, MarkedAt: stamp(begins.Add(8 * time.Minute))}
			for i, student := range append([]int32{StudentID}, c.classmates...) {
				m.StudentIds = append(m.StudentIds, student)
				m.Done = append(m.Done, (n+2*i)%5 != 2)
			}
			if err := q.InsertMarks(ctx, m); err != nil {
				return err
			}
			before = date(day)
			n++
		}
	}
	return nil
}

// at is a time of a school day.
func (s *Service) at(day time.Time, clock time.Duration) time.Time {
	return time.Date(day.Year(), day.Month(), day.Day(), 0, int(clock.Minutes()), 0, 0, s.location)
}

// workday is day, or the nearest one in step's direction that isn't a Sunday.
func workday(day time.Time, step int) time.Time {
	if day.Weekday() == time.Sunday {
		return day.AddDate(0, 0, step)
	}
	return day
}

func stamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
