package homework

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
)

// presence is what is held of a student at the lesson their homework was
// checked at.
type presence int

const (
	notKnown  presence = iota // not yet: it may still turn out either way
	wasThere                  // present or late
	noWord                    // the attendance never said: their homework counts
	wasAbsent                 // told as an absence, not as homework
)

// presence decides, for the homework alerts and the parents' lists alike,
// whether a student was at a group's lesson (spec 43.4). Present and late count at once.
// Absent counts when the absence itself is told: the attendance is finished
// and nothing changed for AbsenceAfter, and either somebody marked it or the
// attendance looks taken (attendance.Doubt). Otherwise the attendance
// says nothing of them, which counts AttendanceNever after the lesson's end.
func (s *Service) presence(ctx context.Context, q *homeworkdb.Queries, group int32, day pgtype.Date, ends time.Time, student int32) (presence, error) {
	a, err := q.Sight(ctx, homeworkdb.SightParams{StudentClientID: student, GroupID: group, Day: day})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return notKnown, err
	}
	return decide(s.now(), ends, sight{State: a.State, ByHand: a.ByHand, Finished: a.Finished, ByItself: a.ByItself, Since: a.Since.Time,
		There: int(a.There), Absent: int(a.Absent)}), nil
}

// sight is what a lesson's attendance says of a student (Sight in
// queries.sql); the zero one: nothing.
type sight struct {
	State                      string
	ByHand, Finished, ByItself bool
	Since                      time.Time // the marks are as they are since then
	There, Absent              int
}

// decide is presence's rule, at now, for a lesson that ends at ends.
func decide(now, ends time.Time, a sight) presence {
	switch a.State {
	case attendance.StatePresent, attendance.StateLate:
		return wasThere
	case StateAbsent:
		if !a.Finished || now.Before(a.Since.Add(AbsenceAfter)) {
			return notKnown // may be set right
		}
		if a.ByHand || attendance.Doubt(a.There, a.Absent, a.ByItself) == "" {
			return wasAbsent
		}
	}
	if now.Before(ends.Add(AttendanceNever)) {
		return notKnown
	}
	return noWord
}
