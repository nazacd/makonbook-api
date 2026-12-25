package rating

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// Suggestions for the weekly rating (spec 29.12): what the platform knows of
// a student's week, as a score and the reason in a few words. The teacher
// decides: nothing here is ever saved, and where nothing is known there is no
// suggestion, never a low one.

// AppHomework reads the homework done in the app's courses (internal/foundation).
type AppHomework interface {
	GroupHomework(ctx context.Context, groupID int32, from *time.Time, day time.Time, students []foundation.CheckStudent) (*foundation.CheckHomework, error)
}

// minAnswers is how many homework exercises say something of progress.
const minAnswers = 5

// lateShare is what a late lesson counts for the attendance (7 of 10, as the
// web has suggested).
const lateShare = 0.7

// Suggestion is a score of 0 to 5 with the reason: in English, and as a code
// with its numbers, for clients with words of their own.
type Suggestion struct {
	Score  int            `json:"score"`
	Code   string         `json:"code"`
	Reason string         `json:"reason"`
	Facts  map[string]int `json:"facts"`
}

// Suggestions of a student; null where nothing is known.
type Suggestions struct {
	Homework   *Suggestion `json:"homework"`
	Progress   *Suggestion `json:"progress"`
	Activity   *Suggestion `json:"activity"`
	Attendance *Suggestion `json:"attendance"`
	Behavior   *Suggestion `json:"behavior"`
}

// scoreOf turns a share (0 to 1) into 0 to 5. Only everything is a 5, and
// only nothing a 0.
func scoreOf(share float64) int {
	n := int(math.Floor(share*5 + 0.5 + 1e-9))
	switch {
	case share >= 1-1e-9:
		return 5
	case share <= 0:
		return 0
	}
	return min(4, max(1, n))
}

// attendanceSuggestion is from the week's lessons whose attendance is known.
func attendanceSuggestion(st *weekStudent) *Suggestion {
	var known, came, late int
	for _, d := range st.days {
		switch st.marks[d] {
		case attendance.StatePresent:
			known, came = known+1, came+1
		case attendance.StateLate:
			known, came, late = known+1, came+1, late+1
		case attendance.StateAbsent:
			known++
		}
	}
	if known == 0 {
		return nil
	}
	reason := fmt.Sprintf("Came to %d of %d lessons", came, known)
	switch {
	case known == 1 && came == 1:
		reason = "Came to the lesson"
	case known == 1:
		reason = "Missed the lesson"
	case came == known:
		reason = fmt.Sprintf("Came to all %d lessons", known)
	}
	switch {
	case late == 1 && known == 1:
		reason += ", late"
	case late == 1:
		reason += ", late once"
	case late > 1:
		reason += fmt.Sprintf(", late %d times", late)
	}
	share := (float64(came-late) + lateShare*float64(late)) / float64(known)
	return &Suggestion{Score: scoreOf(share), Code: "attendance", Reason: reason, Facts: map[string]int{"lessons": known, "came": came, "late": late}}
}

// homeworkDone is a student's homework in the app: whole homeworks, and how
// much of each.
type homeworkDone struct {
	homeworks, done          int
	exercises, exercisesDone int
	share                    float64 // the homeworks' shares, added up
}

func (h *homeworkDone) suggestion() *Suggestion {
	if h == nil || h.homeworks == 0 {
		return nil
	}
	reason := fmt.Sprintf("%d of %d homeworks done in the app", h.done, h.homeworks)
	if h.homeworks == 1 {
		switch {
		case h.done == 1:
			reason = "Homework done in the app"
		case h.exercises > 0:
			reason = fmt.Sprintf("%d of %d homework exercises answered in the app", h.exercisesDone, h.exercises)
		default:
			reason = "Homework in the app not done"
		}
	}
	return &Suggestion{Score: scoreOf(h.share / float64(h.homeworks)), Code: "homework_app", Reason: reason,
		Facts: map[string]int{"homeworks": h.homeworks, "done": h.done, "exercises": h.exercises, "exercises_done": h.exercisesDone}}
}

func percentReason(what string, percent int) string { return fmt.Sprintf("%s: %d%%", what, percent) }

// lastSuggestion is the teacher's own latest score of a thing for a student.
func lastSuggestion(halves float64, week, given time.Time) *Suggestion {
	score := min(5, int(math.Floor(halves/pointHalves+0.5)))
	reason := fmt.Sprintf("You gave %d last week", score)
	if !given.Equal(week.AddDate(0, 0, -7)) {
		reason = fmt.Sprintf("You gave %d in the week of %s", score, given.Format("2 January"))
	}
	return &Suggestion{Score: score, Code: "last_rating", Reason: reason, Facts: map[string]int{}}
}

// suggestions of a group's week by student. A part that can't be read is left
// out (and logged): the teacher can rate all the same.
func (s *Service) suggestions(ctx context.Context, q *ratingdb.Queries, g *weekGroup, week, now time.Time, mine map[int32]ratingdb.EarlierWeeksRow) map[int32]Suggestions {
	out := make(map[int32]Suggestions, len(g.students))
	ids := make([]int32, 0, len(g.students))
	for _, st := range g.students {
		sg := Suggestions{Attendance: attendanceSuggestion(st)}
		if r, ok := mine[st.id]; ok {
			sg.Activity, sg.Behavior = lastSuggestion(r.Activity, week, r.Week.Time), lastSuggestion(r.Behavior, week, r.Week.Time)
		}
		out[st.id] = sg
		ids = append(ids, st.id)
	}
	if len(ids) == 0 {
		return out
	}
	failed := func(what string, err error) bool {
		if err != nil {
			slog.WarnContext(ctx, "rating: suggestions", "of", what, "group", g.ID, "error", err)
		}
		return err != nil
	}
	set := func(student int32, change func(*Suggestions)) {
		if sg, ok := out[student]; ok {
			change(&sg)
			out[student] = sg
		}
	}

	// Homework: the support teacher's checks; without one, what was done in
	// the app.
	checks, err := q.WeekHomeworkMarks(ctx, ratingdb.WeekHomeworkMarksParams{GroupID: g.ID, Week: date(week)})
	if !failed("homework checks", err) {
		for _, c := range checks {
			done, n := int(c.Done), int(c.Checks)
			reason := fmt.Sprintf("%d of %d homework checks done", done, n)
			if n == 1 {
				reason = map[int]string{0: "Homework check: not done", 1: "Homework check: done"}[done]
			}
			set(c.StudentClientID, func(sg *Suggestions) {
				sg.Homework = &Suggestion{Score: scoreOf(float64(done) / float64(n)), Code: "homework_checks", Reason: reason, Facts: map[string]int{"checks": n, "done": done}}
			})
		}
	}
	since, until := time.Date(week.Year(), week.Month(), week.Day(), 0, 0, 0, 0, s.loc), now
	if end := since.AddDate(0, 0, 7); until.After(end) {
		until = end
	}
	stamp := func(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }
	app, err := s.homeworkInApp(ctx, q, g, week, now, stamp(since), stamp(until))
	if !failed("homework in the app", err) {
		for id, h := range app {
			set(id, func(sg *Suggestions) {
				if sg.Homework == nil {
					sg.Homework = h.suggestion()
				}
			})
		}
	}

	// Progress: the week's tests; without one, how the homework was answered.
	course, roadmap := "", ""
	if def, ok := foundation.GroupCourse(g.Discipline, g.Level); ok {
		course, roadmap = def.ID, def.OldID
	}
	tests, err := q.WeekTests(ctx, ratingdb.WeekTestsParams{Students: ids, Course: course, Roadmap: roadmap, GroupID: g.ID, Since: stamp(since), Until: stamp(until)})
	if !failed("level checks", err) {
		for _, t := range tests {
			what := "Level check"
			if t.Tests > 1 {
				what = fmt.Sprintf("%d level checks", t.Tests)
			}
			set(t.StudentClientID, func(sg *Suggestions) {
				sg.Progress = &Suggestion{Score: scoreOf(float64(t.Percent) / 100), Code: "level_check", Reason: percentReason(what, int(t.Percent)),
					Facts: map[string]int{"checks": int(t.Tests), "percent": int(t.Percent)}}
			})
		}
	}
	answers, err := q.WeekHomeworkAnswers(ctx, ratingdb.WeekHomeworkAnswersParams{Students: ids, Course: course, Roadmap: roadmap, GroupID: g.ID, Since: stamp(since), Until: stamp(until)})
	if !failed("homework answers", err) {
		for _, a := range answers {
			if a.Answers < minAnswers {
				continue
			}
			set(a.StudentClientID, func(sg *Suggestions) {
				if sg.Progress == nil {
					share := float64(a.Good) / float64(a.Answers)
					sg.Progress = &Suggestion{Score: scoreOf(share), Code: "homework_answers", Reason: percentReason("Homework answers right", int(math.Floor(share*100))),
						Facts: map[string]int{"answers": int(a.Answers), "right": int(a.Good)}}
				}
			})
		}
	}
	return out
}

// homeworkInApp is each student's homework that was due this week in the app:
// of the lessons the group was taught since its last lesson of the week
// before, until the day before its latest one (43.3 decides which), and what
// the teachers gave with a deadline (23). A lesson's homework nobody of the
// group has begun is left out: that group does it on paper.
func (s *Service) homeworkInApp(ctx context.Context, q *ratingdb.Queries, g *weekGroup, week, now time.Time, since, until pgtype.Timestamptz) (map[int32]*homeworkDone, error) {
	out := map[int32]*homeworkDone{}
	of := func(id int32) *homeworkDone {
		if out[id] == nil {
			out[id] = &homeworkDone{}
		}
		return out[id]
	}
	given, err := q.WeekAssigned(ctx, ratingdb.WeekAssignedParams{GroupID: g.ID, Since: since, Until: until})
	if err != nil {
		return nil, err
	}
	for _, a := range given {
		done := map[int32]bool{}
		for _, id := range a.DoneBy {
			done[id] = true
		}
		due := s.today(a.DueAt.Time)
		for _, st := range g.students {
			// Not of one who came after it was due.
			if st.joined != nil && st.joined.After(due) {
				continue
			}
			h := of(st.id)
			h.homeworks++
			if done[st.id] {
				h.done++
				h.share++
			}
		}
	}
	if s.app == nil || len(g.lessons) == 0 {
		return out, nil
	}
	var latest time.Time // the group's latest lesson of the week so far
	for _, d := range g.lessons {
		if !d.After(s.today(now)) {
			latest = d
		}
	}
	if latest.IsZero() {
		return out, nil
	}
	from := week.AddDate(0, 0, -7)
	before, err := q.LessonBefore(ctx, ratingdb.LessonBeforeParams{GroupID: g.ID, Week: date(week)})
	if err != nil {
		return nil, err
	}
	if before.Valid {
		from = before.Time
	}
	students := make([]foundation.CheckStudent, len(g.students))
	for i, st := range g.students {
		students[i] = foundation.CheckStudent{ID: st.id, Joined: st.joined}
	}
	hw, err := s.app.GroupHomework(ctx, g.ID, &from, latest, students)
	if err != nil || hw == nil {
		return out, err
	}
	begun := map[string]bool{}
	for _, list := range hw.Students {
		for _, h := range list {
			if h.Homework.Final > 0 {
				begun[h.Lesson] = true
			}
		}
	}
	for id, list := range hw.Students {
		for _, l := range list {
			if l.TaughtOutside || l.Homework.Total == 0 || !begun[l.Lesson] {
				continue
			}
			h := of(id)
			h.homeworks++
			h.exercises += l.Homework.Total
			h.exercisesDone += l.Homework.Final
			if l.Homework.DoneInApp {
				h.done++
				h.share++
			} else { // answered, but the mistakes aren't gone over yet: not everything
				h.share += 0.8 * float64(l.Homework.Final) / float64(l.Homework.Total)
			}
		}
	}
	return out, nil
}
