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
	KindStopReview: "extra stop review", KindStopFresh: "extra stop practice", KindStopLevelCheck: "extra stop level check",
}

// xpKey is an XP event's key: "foundation:…" for the Foundation course (as
// since its start), "<course>:…" for every other.
func xpKey(course, rest string) string {
	if course == CourseID {
		return "foundation:" + rest
	}
	return course + ":" + rest
}

// award gives the XP of a finished attempt and returns how much it added
// (the attempt's response shows it as xp_awarded). It never fails the
// request: a failure is logged.
func (s *Service) award(ctx context.Context, who Who, a attempt) int {
	if s.xp == nil || !a.finished() || a.Kind == KindHomeworkSimilar { // similar problems earn none (spec 43.1)
		return 0
	}
	lc, err := s.live(ctx, a.Course)
	if err != nil {
		slog.ErrorContext(ctx, "foundation: xp", "err", err)
		return 0
	}
	var earned int32
	correct, total, pct := int(a.Correct.Int16), int(a.Total.Int16), int(a.Percent.Int16)
	at := a.FinishedAt.Time
	amount, title := gamification.AssessmentXP+correct, ""
	name := "Foundation"
	if a.Course != CourseID {
		name = lc.route.Course.Title
	}
	switch a.Kind {
	case KindCheckpoint:
		title = name + ": checkpoint"
		if u, ok := lc.unit(a.Place); ok {
			title = fmt.Sprintf("%s: checkpoint, %s", name, u.Title)
		}
	case KindMonthTest:
		amount = gamification.AttemptXP + correct
		title = name + ": month test"
		if t, ok := lc.test(a.Place); ok {
			title = fmt.Sprintf("%s: month %d test", name, t.Month)
		}
	default:
		title = name + ": " + kindTitles[a.Kind]
		if l, _, ok := lc.lesson(a.Place); ok {
			title = fmt.Sprintf("%s: lesson %d %s", name, l.Number, kindTitles[a.Kind])
		}
	}
	earned += s.xp(ctx, gamification.Event{Student: a.StudentClientID, Key: xpKey(a.Course, a.Kind+":"+a.Place), Kind: "foundation",
		Title: title, Amount: int32(amount), HappenedAt: at, Right: int32(correct), Finished: true, Percent: &pct, Questions: total}) //nolint:gosec // small counts
	if (a.Kind == KindLevelCheck || a.Kind == KindStopLevelCheck) && a.Passed.Valid && a.Passed.Bool {
		earned += s.xp(ctx, gamification.Event{Student: a.StudentClientID, Key: xpKey(a.Course, "level_check_passed:"+a.Place), Kind: "foundation",
			Title: title + " passed", Amount: gamification.LevelCheckPass, HappenedAt: at})
	}
	if a.DueID.Valid {
		if d, err := foundationdb.New(s.pool).GetDue(ctx, a.DueID); err == nil && !at.After(d.DueAt.Time) {
			earned += s.xp(ctx, gamification.Event{Student: a.StudentClientID, Key: xpKey(a.Course, "on_time:"+uuidString(d.ID)), Kind: "foundation",
				Title: title + " on time", Amount: gamification.OnTimeXP, HappenedAt: at})
		}
	}
	if a.Kind != KindLevelCheck && a.Kind != KindHomeworkCore && a.Kind != KindStopLevelCheck {
		return int(earned)
	}
	st, err := s.standing(ctx, who, lc)
	if err != nil {
		slog.ErrorContext(ctx, "foundation: xp", "err", err)
		return int(earned)
	}
	if n := len(lc.route.Lessons); n > 0 && st.doneCount() == n {
		earned += s.xp(ctx, gamification.GraduationEvent(a.StudentClientID, a.Course, lc.route.Course.Title, at))
	}
	return int(earned)
}
