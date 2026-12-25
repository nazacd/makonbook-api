package rating

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// The weekly ratings' operations (spec 29.12), run by the worker: what is due
// while a week is open, the fines once it is closed, the admins' summary on
// Monday and the teachers' reminders.
//
// The fines are real money, so:
//   - what is due is written only while the week can still be rated (a week
//     the worker didn't run leaves nothing due) and follows every change until
//     then: a student who leaves, a lesson called off, a group switched off;
//   - nothing new becomes due in the week's last hours (LastNotice), so a
//     platform that was down until then costs nobody anything; and a week the
//     worker didn't look at in those hours (it was down, or an older version
//     was put back) isn't fined at all;
//   - when the week is settled everything is looked at once more, and only
//     what is still due and still not rated is fined: it can become less,
//     never more;
//   - a group's week is settled once, LateArrivals after it closed, under the
//     same lock as a save, and the database allows one fine a student and week.

// LastNotice is how long before a week closes the last ratings can become
// due, and the worker must have looked at it to fine it.
const LastNotice = 3 * time.Hour

// PrepareWeeks brings what is due in the open weeks up to date, for the
// groups switched on. Returns how many rows changed. Safe to run again.
func (s *Service) PrepareWeeks(ctx context.Context, now time.Time) (int64, error) {
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return 0, err
	}
	q := ratingdb.New(s.pool)
	var total int64
	for _, sp := range s.openWeeks(cfg, now) {
		ids, err := q.RequiredGroups(ctx)
		if err != nil {
			return total, err
		}
		had, err := q.UnsettledGroups(ctx, date(sp.week))
		if err != nil {
			return total, err
		}
		ids = append(ids, had...)
		slices.Sort(ids)
		ids = slices.Compact(ids)
		groups, err := s.loadWeek(ctx, q, ids, sp.week, s.today(now))
		if err != nil {
			return total, err
		}
		byID := map[int32]*weekGroup{}
		for _, g := range groups {
			byID[g.ID] = g
		}
		for _, id := range ids {
			n, err := s.prepareWeek(ctx, id, byID[id], sp, sp.closesAt.Sub(now) < LastNotice)
			if err != nil {
				return total, err
			}
			total += n
		}
		if err := q.MarkWeekRun(ctx, ratingdb.MarkWeekRunParams{Week: date(sp.week), LastRun: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
			return total, err
		}
	}
	return total, nil
}

// prepareWeek writes what is due in one group's open week, and takes away
// what isn't any more. g is nil when the group is gone. last: too late for
// anything new.
func (s *Service) prepareWeek(ctx context.Context, group int32, g *weekGroup, sp span, last bool) (int64, error) {
	due := []int32{}
	if g != nil && !g.Settled {
		for _, st := range g.students {
			if st.due {
				due = append(due, st.id)
			}
		}
	}
	var changed int64
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		changed = 0
		q := ratingdb.New(tx)
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{GroupID: group, Week: date(sp.week)}); err != nil {
			return err
		}
		students := slices.Clone(due)
		if last {
			rows, err := q.OpenWeekObligations(ctx, ratingdb.OpenWeekObligationsParams{GroupID: group, Week: date(sp.week)})
			if err != nil {
				return err
			}
			students = slices.DeleteFunc(students, func(id int32) bool {
				return !slices.ContainsFunc(rows, func(o ratingdb.OpenWeekObligationsRow) bool { return o.StudentClientID == id })
			})
		}
		if len(students) > 0 {
			teachers, err := q.ActiveTeachers(ctx, g.teachers)
			if err != nil {
				return err
			}
			if len(teachers) == 0 {
				students = []int32{} // nobody who could rate them
			} else if changed, err = q.UpsertWeekObligations(ctx, ratingdb.UpsertWeekObligationsParams{GroupID: group, Week: date(sp.week), LastLesson: date(g.last()),
				TeacherIds: teachers, Students: students}); err != nil {
				return err
			}
		}
		n, err := q.DropWeekObligations(ctx, ratingdb.DropWeekObligationsParams{GroupID: group, Week: date(sp.week), Students: students})
		changed += n
		return err
	})
	return changed, err
}

// How a due rating ended.
const (
	outcomeRated   = "rated"
	outcomeMissed  = "missed"
	outcomeExcused = "excused" // no longer due when the week closed
)

// SettleWeeks settles every week that closed LateArrivals ago or more: each
// rating that was due, still is and wasn't given becomes a fine, once.
// Returns how many fines are new.
func (s *Service) SettleWeeks(ctx context.Context, now time.Time) (int64, error) {
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return 0, err
	}
	q := ratingdb.New(s.pool)
	weeks, err := q.UnsettledWeeks(ctx)
	if err != nil {
		return 0, err
	}
	var fines int64
	for _, w := range weeks {
		if !cfg.weekly(w.Time) || now.Before(s.spanOf(w.Time, cfg).acceptsTill) {
			continue
		}
		sp := s.spanOf(w.Time, cfg)
		watched, err := q.WeekRunSince(ctx, ratingdb.WeekRunSinceParams{Week: w, Since: pgtype.Timestamptz{Time: sp.closesAt.Add(-LastNotice), Valid: true}})
		if err != nil {
			return fines, err
		}
		if !watched {
			slog.WarnContext(ctx, "rating: a week isn't fined: the worker didn't run in its last hours", "week", w.Time.Format(dayLayout))
		}
		groups, err := q.UnsettledGroups(ctx, w)
		if err != nil {
			return fines, err
		}
		for _, id := range groups {
			n, err := s.settleWeek(ctx, id, w.Time, cfg.FineUZS, watched)
			if err != nil {
				return fines, err
			}
			fines += n
		}
	}
	return fines, nil
}

// settleWeek settles one group's week. watched: the worker followed it to its
// end; else nothing is fined.
func (s *Service) settleWeek(ctx context.Context, group int32, week time.Time, fine int, watched bool) (int64, error) {
	var fines int64
	err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		fines = 0
		q := ratingdb.New(tx)
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{GroupID: group, Week: date(week)}); err != nil {
			return err
		}
		rows, err := q.OpenWeekObligations(ctx, ratingdb.OpenWeekObligationsParams{GroupID: group, Week: date(week)})
		if err != nil || len(rows) == 0 {
			return err // another worker settled it
		}
		// As it stood on the Sunday, with what is known now.
		groups, err := s.loadWeek(ctx, q, []int32{group}, week, week.AddDate(0, 0, 6))
		if err != nil {
			return err
		}
		ended := map[string][]int64{}
		for _, r := range rows {
			outcome := outcomeExcused
			if len(groups) > 0 {
				if st := groups[0].student(r.StudentClientID); st != nil {
					switch {
					case st.rated():
						outcome = outcomeRated
					case st.due && watched:
						outcome = outcomeMissed
					}
				}
			}
			ended[outcome] = append(ended[outcome], r.ID)
		}
		for outcome, ids := range ended {
			if _, err := q.SettleWeekObligations(ctx, ratingdb.SettleWeekObligationsParams{Outcome: pgtype.Text{String: outcome, Valid: true}, Ids: ids}); err != nil {
				return err
			}
		}
		fines, err = q.InsertWeekPenalties(ctx, ratingdb.InsertWeekPenaltiesParams{Ids: ended[outcomeMissed], AmountUzs: int32(fine)}) //nolint:gosec // at most 10,000,000 (checked when saved)
		return err
	})
	return fines, err
}

// ReportWeeks sends the admins one summary for each settled week that has
// none yet (looking back 90 days, so an outage is caught up).
func (s *Service) ReportWeeks(ctx context.Context, today time.Time, notifier alert.Notifier, adminURL string) (int, error) {
	q := ratingdb.New(s.pool)
	weeks, err := q.UnreportedWeeks(ctx, date(today.AddDate(0, 0, -90)))
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, w := range weeks {
		n, err := q.InsertWeekReport(ctx, ratingdb.InsertWeekReportParams{Week: w.Week, Expected: w.Expected, Completed: w.Completed, Missed: w.Missed})
		if err != nil {
			return sent, err
		}
		if n == 0 {
			continue // another worker sent it
		}
		msg := fmt.Sprintf("Weekly ratings, %s %d: %d due, %d given, %d missed", weekWords(w.Week.Time), w.Week.Time.AddDate(0, 0, 6).Year(), w.Expected, w.Completed, w.Missed)
		if w.OpenUzs > 0 {
			msg += fmt.Sprintf(" (%s UZS in fines to review)", thousands(w.OpenUzs))
		}
		msg += "."
		if adminURL != "" {
			msg += fmt.Sprintf("\n%s/rating/weeks?week=%s", adminURL, w.Week.Time.Format(dayLayout))
		}
		if notifier != nil {
			_ = notifier.Notify(ctx, msg)
		}
		sent++
	}
	return sent, nil
}

// RemindWeeks tells each teacher whose weekly ratings are still missing, from
// the reminder hour on: in the evening of a group's last lesson of the week,
// and in the week's last evening (Sunday, or the last of the extra days) of
// all their groups. One message a teacher and evening. Returns how many were
// told.
func (s *Service) RemindWeeks(ctx context.Context, now time.Time) (int, error) {
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return 0, err
	}
	if now.In(s.loc).Hour() < cfg.ReminderHour {
		return 0, nil
	}
	today := s.today(now)
	var closing pgtype.Date
	var closesAt time.Time
	var weeks []pgtype.Date
	for _, sp := range s.openWeeks(cfg, now) {
		weeks = append(weeks, date(sp.week))
		if sp.closesOn.Equal(today) {
			closing, closesAt = date(sp.week), sp.closesAt
		}
	}
	if len(weeks) == 0 {
		return 0, nil
	}
	rows, err := ratingdb.New(s.pool).PendingWeek(ctx, ratingdb.PendingWeekParams{Weeks: weeks, Today: date(today), Closing: closing})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		told := false
		err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			n, err := ratingdb.New(tx).InsertReminder(ctx, ratingdb.InsertReminderParams{TeacherID: r.TeacherID, Date: date(today), Pending: r.Students})
			told = err == nil && n > 0
			if !told {
				return err
			}
			notice := push.Notice{PersonKind: push.KindTeacher, PersonID: r.TeacherID, Kind: "rating", Link: "/rating", Title: "Weekly ratings"}
			until := s.spanOf(r.LastWeek.Time, cfg).closesOn
			which := "the week of " + weekWords(r.FirstWeek.Time)
			if !r.FirstWeek.Time.Equal(r.LastWeek.Time) {
				which = "the last weeks"
			}
			who := fmt.Sprintf("%d students in %s have", r.Students, plural(int(r.Groups), "group"))
			if r.Students == 1 {
				who = "1 student has"
			}
			notice.Body = fmt.Sprintf("%s no rating for %s yet. You can rate until %s, 23:59.", who, which, until.Format("Monday"))
			if closing.Valid && r.FirstWeek.Time.Equal(closing.Time) {
				notice.Title = "Weekly ratings close tonight"
				notice.Body = fmt.Sprintf("%s no rating for %s yet. Please rate before midnight.", who, which)
				notice.Expires = closesAt // of no use the next morning
			}
			_, err = push.Notify(ctx, tx, notice)
			return err
		})
		if err != nil {
			return sent, err
		}
		if told {
			sent++
		}
	}
	return sent, nil
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
