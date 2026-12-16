package foundation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/gamification"
)

// XP for the course (spec 41.9, D63), through gamification's hook, once per
// thing done (the key makes a second award a no-op):
//
//   - an own-pace set finished the first time (warm-up, class work, core or
//     extra homework, extra practice of a lesson): AssessmentXP + 1 per right
//     answer, once per lesson and kind;
//   - a lesson's level check finished the first time: the same; passed the
//     first time: LevelCheckPass more;
//   - a unit's checkpoint finished the first time: AssessmentXP + right
//     answers; a month test: AttemptXP + right answers;
//   - work with a due date finished by it: OnTimeXP, once per due date;
//   - every lesson of the course done: GraduationXP, once.

var kindTitles = map[string]string{
	KindWarmUp: "warm-up", KindClasswork: "class work", KindHomeworkCore: "homework",
	KindHomeworkExtra: "extra homework", KindLevelCheck: "level check", KindExtraPractice: "extra practice",
}

// award gives the XP of a finished attempt. It never fails the request: a
// failure is logged.
func (s *Service) award(ctx context.Context, who Who, a attempt) {
	if s.xp == nil || !a.finished() {
		return
	}
	lc, err := s.live(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "foundation: xp", "err", err)
		return
	}
	correct, total, pct := int(a.Correct.Int16), int(a.Total.Int16), int(a.Percent.Int16)
	at := a.FinishedAt.Time
	amount, title := gamification.AssessmentXP+correct, ""
	switch a.Kind {
	case KindCheckpoint:
		title = "Foundation: checkpoint"
		if u, ok := lc.unit(a.Place); ok {
			title = fmt.Sprintf("Foundation: checkpoint, %s", u.Title)
		}
	case KindMonthTest:
		amount = gamification.AttemptXP + correct
		title = "Foundation: month test"
		if t, ok := lc.test(a.Place); ok {
			title = fmt.Sprintf("Foundation: month %d test", t.Month)
		}
	default:
		title = "Foundation: " + kindTitles[a.Kind]
		if l, _, ok := lc.lesson(a.Place); ok {
			title = fmt.Sprintf("Foundation: lesson %d %s", l.Number, kindTitles[a.Kind])
		}
	}
	s.xp(ctx, gamification.Event{Student: a.StudentClientID, Key: fmt.Sprintf("foundation:%s:%s", a.Kind, a.Place), Kind: "foundation",
		Title: title, Amount: int32(amount), HappenedAt: at, Right: int32(correct), Finished: true, Percent: &pct, Questions: total}) //nolint:gosec // small counts
	if a.Kind == KindLevelCheck && a.Passed.Valid && a.Passed.Bool {
		s.xp(ctx, gamification.Event{Student: a.StudentClientID, Key: "foundation:level_check_passed:" + a.Place, Kind: "foundation",
			Title: title + " passed", Amount: gamification.LevelCheckPass, HappenedAt: at})
	}
	if a.DueID.Valid {
		if d, err := foundationdb.New(s.pool).GetDue(ctx, a.DueID); err == nil && !at.After(d.DueAt.Time) {
			s.xp(ctx, gamification.Event{Student: a.StudentClientID, Key: "foundation:on_time:" + uuidString(d.ID), Kind: "foundation",
				Title: title + " on time", Amount: gamification.OnTimeXP, HappenedAt: at})
		}
	}
	if a.Kind != KindLevelCheck && a.Kind != KindHomeworkCore {
		return
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		slog.ErrorContext(ctx, "foundation: xp", "err", err)
		return
	}
	if n := len(lc.route.Lessons); n > 0 && st.doneCount() == n {
		s.xp(ctx, gamification.GraduationEvent(a.StudentClientID, CourseID, lc.route.Course.Title, at))
	}
}
