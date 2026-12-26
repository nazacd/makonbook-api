package support

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/support/supportdb"
)

// What happens to a booking when something changes under it (spec 36.7): the
// support teacher's hours, their work here, whom they serve, or a lesson in
// HolliHop. It is never cancelled for that. The booking and the planner show
// the problem as it is now, and the worker tells the support teacher and the
// teacher who booked, once; either can move it in one step.

// The codes of a Problem.
const (
	ProblemOff      = "support_off"    // the support teacher is off, or gone
	ProblemLesson   = "lesson"         // a student has something else then
	ProblemOwn      = "support_lesson" // the support teacher teaches then
	ProblemCheck    = "homework_check" // …or checks homework
	ProblemHours    = "hours"          // outside the weekly hours
	ProblemDetached = "detached"       // no longer this teacher's support teacher
)

// Problem is what is wrong with a planned booking now. The lesson stands
// until someone moves or cancels it.
type Problem struct {
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Students []Person `json:"students"` // code lesson: who
	Sure     bool     `json:"sure"`     // code lesson: false when they may have it (an extra lesson of their group)

	tell []telling // what is told of it, each once
}

// telling is one thing to tell of a problem: a lesson, or the problem itself.
type telling struct{ key, message string }

// lessonsToTell are the lessons among clashes, one telling each.
func lessonsToTell(clashes []Clash) []telling {
	out := []telling{}
	of := map[string][]Clash{}
	for _, c := range clashes {
		key := ProblemLesson + ":" + lessonKey(c.Busy)
		if !c.Busy.Sure {
			key += "?"
		}
		if of[key] = append(of[key], c); len(of[key]) == 1 {
			out = append(out, telling{key: key})
		}
	}
	for i := range out {
		out[i].message = clashText(of[out[i].key])
	}
	return out
}

// planned is a planned session to look at.
type planned struct {
	id         pgtype.UUID
	support    int32
	start, end time.Time
}

func plannedOf(id pgtype.UUID, support int32, start, end pgtype.Timestamptz) planned {
	return planned{id, support, start.Time.UTC(), end.Time.UTC()}
}

// problems finds what is wrong with the bookings of sessions still to come,
// by booking.
func (s *Service) problems(ctx context.Context, q *supportdb.Queries, sessions []planned) (map[pgtype.UUID]*Problem, error) {
	out := map[pgtype.UUID]*Problem{}
	at := map[pgtype.UUID]planned{}
	ids := []pgtype.UUID{}
	supports := []int32{}
	var from, to time.Time
	for _, p := range sessions {
		if !p.start.After(s.now()) {
			continue
		}
		at[p.id] = p
		if from.IsZero() || p.start.Before(from) {
			from = p.start
		}
		if p.end.After(to) {
			to = p.end
		}
		ids = append(ids, p.id)
		supports = append(supports, p.support)
	}
	if len(ids) == 0 {
		return out, nil
	}
	all, err := q.BookingsIn(ctx, ids)
	if err != nil {
		return nil, err
	}
	bookings, bookers, bookingIDs := all[:0], []int32{}, []pgtype.UUID{}
	for _, b := range all {
		if !b.CancelledAt.Valid {
			bookings, bookers, bookingIDs = append(bookings, b), append(bookers, b.TeacherID), append(bookingIDs, b.ID)
		}
	}
	if len(bookings) == 0 {
		return out, nil
	}
	rows, err := q.BookingStudents(ctx, bookingIDs)
	if err != nil {
		return nil, err
	}
	students, names := []int32{}, map[int32]string{}
	in := map[pgtype.UUID][]int32{}
	for _, r := range rows {
		if r.Status == StatusBooked {
			students, names[r.StudentClientID] = append(students, r.StudentClientID), name(r.FirstName, r.LastName)
			in[r.BookingID] = append(in[r.BookingID], r.StudentClientID)
		}
	}
	states, err := q.SupportStates(ctx, supports)
	if err != nil {
		return nil, err
	}
	working, called := map[int32]bool{}, map[int32]string{}
	for _, r := range states {
		working[r.TeacherID], called[r.TeacherID] = r.Working, name(r.FirstName, r.LastName)
	}
	attached, err := q.AttachmentsOf(ctx, bookers)
	if err != nil {
		return nil, err
	}
	servedBy := map[int32]int32{}
	for _, a := range attached {
		servedBy[a.TeacherID] = a.SupportTeacherID
	}
	c, err := s.calendar(ctx, q, supports, students, from, to)
	if err != nil {
		return nil, err
	}
	for _, b := range bookings {
		p := at[b.SessionID]
		who := called[p.support]
		clashes := lessonsOnly(c.clashes(in[b.ID], p.start, p.end, names, p.id))
		// Those the teacher saw when they chose the time are their decision.
		news := slices.DeleteFunc(c.perhaps(in[b.ID], p.start, p.end, names, p.id), func(cl Clash) bool {
			return slices.Contains(b.MaybeKnown, lessonKeys([]Clash{cl})[0])
		})
		tell := lessonsToTell(slices.Concat(clashes, news))
		if len(clashes) == 0 {
			clashes = news
		}
		has := c.supportBusy(p.support, p.start, p.end)
		pr := &Problem{Students: []Person{}, Sure: true}
		switch {
		case !working[p.support]:
			pr.Code, pr.Message = ProblemOff, who+" doesn't give support lessons any more."
		case len(clashes) > 0:
			pr.Code, pr.Message, pr.Sure = ProblemLesson, clashText(clashes), clashes[0].Busy.Sure
			for _, cl := range clashes {
				if !slices.Contains(pr.Students, cl.Student) {
					pr.Students = append(pr.Students, cl.Student)
				}
			}
		case has != nil && has.Kind == busyCheck:
			pr.Code, pr.Message = ProblemCheck, who+" checks homework in "+has.Name+" then."
		case has != nil:
			pr.Code, pr.Message = ProblemOwn, who+" teaches "+has.Name+" then."
		case !s.inHours(c.hours[p.support], p.start, p.end):
			pr.Code, pr.Message = ProblemHours, "It is outside "+who+"'s weekly hours now."
		case servedBy[b.TeacherID] != p.support:
			pr.Code, pr.Message = ProblemDetached, who+" isn't the support teacher of "+name(b.FirstName, b.LastName)+" any more."
		default:
			continue
		}
		if pr.tell = tell; pr.Code != ProblemLesson {
			pr.tell = []telling{{pr.Code, pr.Message}}
		}
		out[b.ID] = pr
	}
	return out, nil
}

func lessonsOnly(in []Clash) []Clash {
	out := in[:0]
	for _, c := range in {
		if c.Busy.Kind == busyLesson {
			out = append(out, c)
		}
	}
	return out
}

// supportBusy is a lesson or a check a support teacher has then.
func (c *calendar) supportBusy(support int32, start, end time.Time) *Busy {
	for i, b := range c.support[support] {
		if b.Kind != busySupport && b.meets(start, end) {
			return &c.support[support][i]
		}
	}
	return nil
}

// TellProblems tells the support teacher and the teacher who booked of what
// changed under a booking, once for each time and kind of problem, and once for
// each lesson over it. It answers
// how many bookings were told of. The worker runs it, also after each sync.
func (s *Service) TellProblems(ctx context.Context) (int, error) {
	q := supportdb.New(s.pool)
	rows, err := q.BookedAhead(ctx, ts(s.now()))
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	sessions, ids := []planned{}, []pgtype.UUID{}
	topic := map[pgtype.UUID]string{}
	at := map[pgtype.UUID]planned{}
	for _, r := range rows {
		p := plannedOf(r.ID, r.TeacherID, r.StartsAt, r.EndsAt)
		sessions, ids, topic[r.ID], at[r.ID] = append(sessions, p), append(ids, r.ID), r.TopicName, p
	}
	problems, err := s.problems(ctx, q, sessions)
	if err != nil || len(problems) == 0 {
		return 0, err
	}
	bookings, err := q.BookingsIn(ctx, ids)
	if err != nil {
		return 0, err
	}
	told := 0
	for _, b := range bookings {
		pr := problems[b.ID]
		if pr == nil {
			continue
		}
		p := at[b.SessionID]
		head := strings.Join([]string{"support-problem", uuidString(b.ID), p.start.Format("200601021504"), ""}, ":")
		title := "Look at a booked lesson: " + topic[b.SessionID]
		wrote := false
		err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			wrote = false
			for _, one := range pr.tell {
				what := s.when(p.start) + ". " + one.message + " The lesson still stands. You can move it or cancel it."
				fresh, err := push.Notify(ctx, tx, push.Notice{PersonKind: push.KindTeacher, PersonID: b.TeacherID, Kind: "support", Title: title, Body: what,
					Link: bookingLink(b.ID), Dedup: head + one.key + ":b", Expires: p.start})
				if err != nil {
					return err
				}
				wrote = wrote || fresh
				if !fresh || pr.Code == ProblemOff {
					continue
				}
				if _, err := push.Notify(ctx, tx, push.Notice{PersonKind: push.KindTeacher, PersonID: p.support, Kind: "support", Title: title,
					Body: "Booked by " + name(b.FirstName, b.LastName) + ", " + what, Link: "/support", Dedup: head + one.key + ":s", Expires: p.start}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return told, err
		}
		if wrote {
			told++
		}
	}
	return told, nil
}

// Loop runs TellProblems until ctx is done.
func (s *Service) Loop(ctx context.Context, every time.Duration) {
	for {
		if n, err := s.TellProblems(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("support: changes under booked lessons", "err", err)
		} else if n > 0 {
			s.log.Info("support: told of changes under booked lessons", "bookings", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}
