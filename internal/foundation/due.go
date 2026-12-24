package foundation

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
)

// Due dates (spec 41.11): a teacher sets one for a group's core homework of
// a lesson, a unit's checkpoint or a month test. The students are told; they
// do it in their own attempt (which links the due date when it starts), and
// the teacher sees who finished by the date. It is not an assignment of
// spec 23: no fixed question list beyond the course's own, nothing graded.

// DueKinds are what a due date may be set for.
var DueKinds = []string{KindHomeworkCore, KindCheckpoint, KindMonthTest}

// DueInput is a due date to set.
type DueInput struct {
	Kind  string    `json:"kind"`
	Place string    `json:"place"` // the lesson, unit or test id
	DueAt time.Time `json:"due_at"`
}

// DueDateView is a due date and who finished by it.
type DueDateView struct {
	ID        string       `json:"id"`
	Kind      string       `json:"kind"`
	Place     string       `json:"place"`
	Title     string       `json:"title"`
	DueAt     time.Time    `json:"due_at"`
	TeacherID int32        `json:"teacher_id"`
	Done      int          `json:"done"`    // students who finished
	OnTime    int          `json:"on_time"` // of them, by the due date
	Students  []DueStudent `json:"students"`
}

// DueStudent is a student's work for a due date: when they first finished.
type DueStudent struct {
	ClientID   int32      `json:"client_id"`
	FinishedAt *time.Time `json:"finished_at"`
	OnTime     bool       `json:"on_time"`
}

// dueTitle names what is due.
func dueTitle(lc *liveCourse, kind, place string) (string, bool) {
	switch kind {
	case KindHomeworkCore:
		if l, _, ok := lc.lesson(place); ok {
			return fmt.Sprintf("Lesson %d homework: %s", l.Number, l.Title), true
		}
	case KindCheckpoint:
		if u, ok := lc.unit(place); ok {
			return fmt.Sprintf("Checkpoint: %s", u.Title), true
		}
	case KindMonthTest:
		if t, ok := lc.test(place); ok {
			return fmt.Sprintf("Month %d test", t.Month), true
		}
	}
	return "", false
}

func dueView(lc *liveCourse, d foundationdb.FoundationDueDate, roster []foundationdb.RosterRow, attempts map[int32][]attempt) DueDateView {
	title, _ := dueTitle(lc, d.Kind, d.Place)
	v := DueDateView{ID: uuidString(d.ID), Kind: d.Kind, Place: d.Place, Title: title, DueAt: d.DueAt.Time, TeacherID: d.TeacherID,
		Students: []DueStudent{}}
	for _, r := range roster {
		ds := DueStudent{ClientID: r.ClientID}
		for _, a := range attempts[r.ClientID] {
			if a.Kind == d.Kind && a.Place == d.Place && a.finished() && (ds.FinishedAt == nil || a.FinishedAt.Time.Before(*ds.FinishedAt)) {
				t := a.FinishedAt.Time
				ds.FinishedAt = &t
			}
		}
		if ds.FinishedAt != nil {
			v.Done++
			if !ds.FinishedAt.After(v.DueAt) {
				ds.OnTime = true
				v.OnTime++
			}
		}
		v.Students = append(v.Students, ds)
	}
	return v
}

// SetDue sets (or moves) a due date for a group and tells its students.
func (s *Service) SetDue(ctx context.Context, who Who, groupID int32, course string, in DueInput) (*DueDateView, error) {
	q := foundationdb.New(s.pool)
	g, err := s.teacherGroup(ctx, q, who, groupID, course)
	if err != nil {
		return nil, err
	}
	lc, err := s.live(ctx, course)
	if err != nil {
		return nil, err
	}
	bad := map[string]string{}
	title, ok := dueTitle(lc, in.Kind, in.Place)
	switch {
	case !slices.Contains(DueKinds, in.Kind):
		bad["kind"] = "homework_core, checkpoint or month_test"
	case !ok:
		bad["place"] = "not a lesson, unit or test of the course"
	}
	if !in.DueAt.After(s.now()) {
		bad["due_at"] = "a time in the future"
	}
	if len(bad) > 0 {
		return nil, &AnswerError{Fields: bad}
	}
	roster, err := q.Roster(ctx, foundationdb.RosterParams{GroupID: groupID, Today: date(s.today())})
	if err != nil {
		return nil, err
	}
	var d foundationdb.FoundationDueDate
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tq := foundationdb.New(tx)
		var err error
		d, err = tq.SetDue(ctx, foundationdb.SetDueParams{GroupID: groupID, Course: course, Kind: in.Kind, Place: in.Place,
			DueAt: pgtype.Timestamptz{Time: in.DueAt, Valid: true}, TeacherID: who.ID})
		if err != nil {
			return err
		}
		body := fmt.Sprintf("%s. Due %s", g.Name, in.DueAt.In(s.loc).Format("2 January, 15:04"))
		for _, r := range roster {
			if err := tq.Notify(ctx, foundationdb.NotifyParams{PersonID: r.ClientID, Title: "Due: " + title, Body: body,
				Link:     pgtype.Text{String: webBase(course), Valid: true},
				DedupKey: pgtype.Text{String: fmt.Sprintf("foundation-due:%s:%d:%d", uuidString(d.ID), r.ClientID, in.DueAt.Unix()), Valid: true}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	attempts, err := rosterAttempts(ctx, q, course, roster)
	if err != nil {
		return nil, err
	}
	v := dueView(lc, d, roster, attempts)
	return &v, nil
}

// DeleteDue removes a group's due date (the students' work stays).
func (s *Service) DeleteDue(ctx context.Context, who Who, groupID int32, course, dueID string) error {
	q := foundationdb.New(s.pool)
	if _, err := s.teacherGroup(ctx, q, who, groupID, course); err != nil {
		return err
	}
	id, ok := parseUUID(dueID)
	if !ok {
		return ErrNotFound
	}
	n, err := q.DeleteDue(ctx, foundationdb.DeleteDueParams{ID: id, GroupID: groupID, Course: course})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
