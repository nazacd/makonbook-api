package rating

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/platform/postgres"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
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
//   - a week counts only when it is certain what happened in it: HolliHop's
//     lesson days read to its end, the worker there, the lessons' teachers
//     written down on their days, no mark of the office (SkipWeekOff …). In
//     doubt nobody is fined, and the summary and the panel say why;
//   - when the week is settled everything is looked at once more, and only
//     what is still due and still not rated is fined: it can become less,
//     never more. A fine is of the teacher with the most of the week's lessons
//     (whoPays), and who leaves takes their share along;
//   - what is due is kept in a week marked as off too, and the mark looked at
//     only when it is settled. Nobody is ever fined for a week they were told
//     is off: when the mark stood as the week closed, or in its last day,
//     taking it back counts the week for the figures only (toldOff);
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
	if err := s.writeTeachers(ctx, q, now); err != nil {
		return 0, err
	}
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
		known, err := s.daysRead(ctx, q, sp, false)
		if err != nil {
			return total, err
		}
		for _, id := range ids {
			n, err := s.prepareWeek(ctx, id, byID[id], sp, sp.closesAt.Sub(now) < LastNotice)
			if err != nil {
				return total, err
			}
			total += n
		}
		if err := q.MarkWeekRun(ctx, ratingdb.MarkWeekRunParams{Week: date(sp.week), LastRun: pgtype.Timestamptz{Time: now, Valid: true}, Known: known}); err != nil {
			return total, err
		}
	}
	return total, nil
}

// writeTeachers writes down who teaches today's lessons, of every group: as
// the schedule has them until the lesson has ended, and then for good. Also
// before weekly ratings begin: the parents' page tells a substitute from a
// group's own teacher by it (spec 12.7).
func (s *Service) writeTeachers(ctx context.Context, q *ratingdb.Queries, now time.Time) error {
	today := s.today(now)
	ids, err := q.GroupsOnDay(ctx, date(today))
	if err != nil {
		return err
	}
	groups := map[int32]*weekGroup{}
	for _, id := range ids {
		groups[id] = &weekGroup{added: map[time.Time]bool{}}
	}
	if err := s.weekLessons(ctx, q, ids, monday(today), groups); err != nil {
		return err
	}
	written, err := q.WeekLessonTeachers(ctx, ratingdb.WeekLessonTeachersParams{GroupIds: ids, Week: date(monday(today))})
	if err != nil {
		return err
	}
	before := map[int32][]int32{}
	for _, t := range written {
		if t.Day.Time.Equal(today) {
			before[t.GroupID] = t.TeacherIds
		}
	}
	midnight := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, s.loc)
	for _, id := range ids {
		g := groups[id]
		if !slices.Contains(g.lessons, today) {
			continue
		}
		who := g.cal.teachersNow(today)
		if old, ok := before[id]; ok && (slices.Equal(old, who) || !now.Before(midnight.Add(g.cal.ends(today)))) {
			continue
		}
		if err := q.SetLessonTeachers(ctx, ratingdb.SetLessonTeachersParams{GroupID: id, Day: date(today), TeacherIds: who, SeenAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
			return err
		}
	}
	return nil
}

// prepareWeek writes what is due in one group's open week, and takes away
// what isn't any more. g is nil when the group is gone. last: too late for
// anything new.
func (s *Service) prepareWeek(ctx context.Context, group int32, g *weekGroup, sp span, last bool) (int64, error) {
	due := []int32{}
	if g != nil && !g.Settled {
		for _, st := range g.students {
			if st.owed {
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
	if err != nil || cfg.WeeklyFrom == nil {
		return 0, err
	}
	q := ratingdb.New(s.pool)
	today := s.today(now)
	kept, err := q.Weeks(ctx, date(today.AddDate(0, 0, -weeksBack)))
	if err != nil {
		return 0, err
	}
	settled := map[time.Time]bool{}
	for _, w := range kept {
		settled[w.Week.Time] = w.SettledAt.Valid
	}
	var fines int64
	for w := monday(today.AddDate(0, 0, -weeksBack+7)); !w.After(today); w = w.AddDate(0, 0, 7) {
		sp := s.spanOf(w, cfg)
		if !cfg.weekly(w) || settled[w] || now.Before(sp.acceptsTill) {
			continue
		}
		skip, wait, err := s.decideWeek(ctx, sp, now)
		if err != nil {
			return fines, err
		}
		if wait {
			continue
		}
		if skip != "" {
			slog.WarnContext(ctx, "rating: a week isn't counted", "week", w.Format(dayLayout), "why", skip)
		}
		groups, err := q.UnsettledGroups(ctx, date(w))
		if err != nil {
			return fines, err
		}
		for _, id := range groups {
			n, err := s.settleWeek(ctx, id, sp, cfg.FineUZS)
			if err != nil {
				return fines, err
			}
			fines += n
		}
		// Not while a mark is being taken back (changeWeekOff).
		if err := postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
			q := ratingdb.New(tx)
			if err := q.LockWeek(ctx, ratingdb.LockWeekParams{Week: date(w)}); err != nil {
				return err
			}
			return q.WeekSettled(ctx, date(w))
		}); err != nil {
			return fines, err
		}
	}
	return fines, nil
}

// decideWeek begins a closed week's settling: whether it counts, and if not
// why. From then on the office can't mark it any more. wait: HolliHop's lesson
// days aren't read yet, and there is time (WaitForDays).
func (s *Service) decideWeek(ctx context.Context, sp span, now time.Time) (skip string, wait bool, err error) {
	err = postgres.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := ratingdb.New(tx)
		if err := q.LockWeek(ctx, ratingdb.LockWeekParams{Week: date(sp.week)}); err != nil {
			return err
		}
		wait = false
		why, note, late, err := s.schoolSkip(ctx, q, sp)
		if err != nil {
			return err
		}
		if w, err := q.GetWeek(ctx, date(sp.week)); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		} else if late && !w.DecidedAt.Valid && now.Before(sp.acceptsTill.Add(WaitForDays)) {
			wait = true
			return nil
		}
		if err := q.DecideWeek(ctx, ratingdb.DecideWeekParams{Week: date(sp.week), NotCounted: pgtype.Text{String: why, Valid: why != ""}, Note: note}); err != nil {
			return err
		}
		w, err := q.GetWeek(ctx, date(sp.week)) // as it was decided first
		skip = w.NotCounted.String
		return err
	})
	return skip, wait, err
}

// daysRead: the sync has read HolliHop's lesson days of the whole week; over:
// each of its days after it was over, when it is certain what was held on it.
func (s *Service) daysRead(ctx context.Context, q *ratingdb.Queries, sp span, over bool) (bool, error) {
	reads, err := q.WeekDaysRead(ctx, date(sp.week))
	if err != nil {
		return false, err
	}
	read := 0
	for _, r := range reads {
		d := r.Day.Time.AddDate(0, 0, 1)
		if !over || !r.ReadAt.Time.Before(time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, s.loc)) {
			read++
		}
	}
	return read == 7, nil
}

// officeSkip is the office's mark of a week as off for the whole school.
func officeSkip(ctx context.Context, q *ratingdb.Queries, week time.Time) (why, note string, err error) {
	offs, err := q.WeeksOff(ctx, date(week))
	if err != nil {
		return "", "", err
	}
	for _, o := range offs {
		if !o.OfficeID.Valid {
			return SkipWeekOff, o.Reason, nil
		}
	}
	return "", "", nil
}

// schoolSkip says why a closed week isn't counted for the whole school, or "":
// the office marked it; the worker wasn't there in its last hours, or
// HolliHop's lesson days weren't known in them (so nobody was told what is
// due); or they weren't read after the week was over. late: that last one,
// which may still change.
func (s *Service) schoolSkip(ctx context.Context, q *ratingdb.Queries, sp span) (why, note string, late bool, err error) {
	if why, note, err = officeSkip(ctx, q, sp.week); err != nil || why != "" {
		return why, note, false, err
	}
	why, late, err = s.factSkip(ctx, q, sp)
	return why, "", late, err
}

// factSkip is schoolSkip but for the office's marks.
func (s *Service) factSkip(ctx context.Context, q *ratingdb.Queries, sp span) (why string, late bool, err error) {
	w, err := q.GetWeek(ctx, date(sp.week))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	last := sp.closesAt.Add(-LastNotice)
	switch {
	case !w.LastRun.Valid || w.LastRun.Time.Before(last):
		return SkipWorker, false, nil
	case !w.KnownRun.Valid || w.KnownRun.Time.Before(last):
		return SkipDays, false, nil
	}
	read, err := s.daysRead(ctx, q, sp, true)
	if err != nil || read {
		return "", false, err
	}
	return SkipDays, true, nil
}

// settleWeek settles one group's week, as it stood on the Sunday with what is
// known now.
func (s *Service) settleWeek(ctx context.Context, group int32, sp span, fine int) (int64, error) {
	var fines int64
	week := sp.week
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
		groups, err := s.loadWeek(ctx, q, []int32{group}, week, week.AddDate(0, 0, 6))
		if err != nil {
			return err
		}
		settle := func(outcome, skip string, teachers []int32, ids ...int64) error {
			_, err := q.SettleWeekObligations(ctx, ratingdb.SettleWeekObligationsParams{Outcome: pgtype.Text{String: outcome, Valid: true},
				NotCounted: pgtype.Text{String: skip, Valid: skip != ""}, TeacherIds: teachers, Ids: ids})
			return err
		}
		all := make([]int64, len(rows))
		for i, r := range rows {
			all[i] = r.ID
		}
		if len(groups) == 0 {
			return settle(outcomeExcused, "", nil, all...)
		}
		g := groups[0]
		if err := toldOff(ctx, q, sp, groups); err != nil {
			return err
		}
		pay := whoPays(g.taught)
		// Whose a missing rating's fine is; nobody's when it isn't missing. The
		// share of one who has gone (they weren't among r's teachers when the
		// week closed) is nobody's.
		owes := func(r ratingdb.OpenWeekObligationsRow) []int32 {
			st := g.student(r.StudentClientID)
			if st == nil || !st.owed || st.rated() {
				return []int32{}
			}
			return slices.DeleteFunc(slices.Clone(pay), func(t int32) bool { return !slices.Contains(r.TeacherIds, t) })
		}
		if g.off {
			// Who would have owed is kept, to tell the managers what the mark
			// cost (WeekUnfined); nobody, in a week that wouldn't count anyway.
			why, late, err := s.factSkip(ctx, q, sp)
			if err != nil {
				return err
			}
			for _, r := range rows {
				owe := owes(r)
				if g.unwritten || (why != "" && !late) {
					owe = []int32{}
				}
				if err := settle(outcomeExcused, SkipWeekOff, owe, r.ID); err != nil {
					return err
				}
			}
			return nil
		}
		if g.skip != "" {
			return settle(outcomeExcused, g.skip, nil, all...)
		}
		missed := func(r ratingdb.OpenWeekObligationsRow) bool {
			st := g.student(r.StudentClientID)
			return st != nil && st.due && !st.rated()
		}
		if (g.unwritten || len(g.taught) == 0) && slices.ContainsFunc(rows, missed) {
			return settle(outcomeExcused, SkipTeachers, nil, all...)
		}
		for _, r := range rows {
			if !missed(r) {
				outcome := outcomeExcused
				if st := g.student(r.StudentClientID); st != nil && st.rated() {
					outcome = outcomeRated
				}
				if err := settle(outcome, "", pay, r.ID); err != nil {
					return err
				}
				continue
			}
			owe := owes(r)
			if len(owe) == 0 {
				if err := settle(outcomeExcused, "", nil, r.ID); err != nil {
					return err
				}
				continue
			}
			amount := fine
			if len(owe) < len(pay) {
				amount = fine / len(pay) * len(owe)
			}
			if err := settle(outcomeMissed, "", owe, r.ID); err != nil {
				return err
			}
			if g.noFines {
				continue
			}
			n, err := q.InsertWeekPenalties(ctx, ratingdb.InsertWeekPenaltiesParams{Ids: []int64{r.ID}, AmountUzs: int32(amount)}) //nolint:gosec // at most 10,000,000 (checked when saved)
			if err != nil {
				return err
			}
			fines += n
		}
		return nil
	})
	return fines, err
}

// groupsNamed is how many groups not counted the summary names.
const groupsNamed = 10

// skipWords are the reasons as the admins' summary says them.
var skipWords = map[string]string{
	SkipDays:   "HolliHop's lesson days of the week couldn't be read, so it isn't known which lessons were held",
	SkipWorker: "the platform was down in the week's last hours",
}

// ReportWeeks sends the admins one summary for each settled week that has
// none yet (looking back 90 days, so an outage is caught up): the figures, or
// that the week wasn't counted and why.
func (s *Service) ReportWeeks(ctx context.Context, today time.Time, notifier alert.Notifier, adminURL string) (int, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return 0, err
	}
	q := ratingdb.New(s.pool)
	weeks, err := q.UnreportedWeeks(ctx, date(today.AddDate(0, 0, -weeksBack)))
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, w := range weeks {
		msg, err := weekSummary(ctx, q, w, s.spanOf(w.Week.Time, cfg))
		if err != nil {
			return sent, err
		}
		n, err := q.InsertWeekReport(ctx, ratingdb.InsertWeekReportParams{Week: w.Week, Expected: w.Expected, Completed: w.Completed, Missed: w.Missed})
		if err != nil {
			return sent, err
		}
		if n == 0 || msg == "" {
			continue // another worker sent it, or there is nothing to say
		}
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

// weekSummary is a settled week in words; "" when no group had to be rated.
// (The reasons people typed aren't in it: they are in the panel, and may name
// somebody.)
func weekSummary(ctx context.Context, q *ratingdb.Queries, w ratingdb.UnreportedWeeksRow, sp span) (string, error) {
	if !w.Asked {
		return "", nil
	}
	head := fmt.Sprintf("Weekly ratings, %s %d: ", weekWords(w.Week.Time), w.Week.Time.AddDate(0, 0, 6).Year())
	if w.Recounted {
		head += "counted after all, the mark as a week off was taken back. "
	}
	log, err := q.WeekOffLog(ctx, w.Week)
	if err != nil {
		return "", err
	}
	marks, err := offMarks(ctx, q, log, sp, scope.Offices{All: true})
	if err != nil {
		return "", err
	}
	school := skipWords[w.NotCounted.String] + "."
	var more []string
	for _, m := range marks {
		no := ""
		switch n := len(m.students); {
		case n == 1:
			no = " No fine for 1 student who wasn't rated."
		case n > 1:
			no = fmt.Sprintf(" No fine for %d students who weren't rated.", n)
		}
		switch {
		case m.back != "" && len(m.students) > 0:
			more = append(more, fmt.Sprintf("No fine for %s in %s: their teachers had been told that it was a week off. Marked by %s, taken back by %s.",
				plural(len(m.students), "student"), m.whose(), m.by, m.back))
		case m.back != "":
		case m.office.Valid:
			more = append(more, "Not counted: "+m.whose()+", marked as a week off by "+m.by+"."+no)
		default:
			school = "the whole school was marked as a week off by " + m.by + "." + no
		}
	}
	if w.NotCounted.Valid {
		return strings.Join(append([]string{head + "this week was not counted, and nobody is fined: " + school}, more...), "\n"), nil
	}
	groups, err := q.WeekGroupsNoTeacher(ctx, w.Week)
	if err != nil {
		return "", err
	}
	if len(groups) > 0 {
		var names []string
		for _, g := range groups[:min(len(groups), groupsNamed)] {
			names = append(names, g.Name)
		}
		what := "Not counted, because it isn't known who taught one of the lessons: " + strings.Join(names, ", ")
		if n := len(groups) - len(names); n > 0 {
			what += fmt.Sprintf(" and %d more", n)
		}
		more = append(more, what+".")
	}
	if w.Expected == 0 {
		if len(more) == 0 {
			return "", nil
		}
		return head + "nothing was due.\n" + strings.Join(more, "\n"), nil
	}
	msg := head + fmt.Sprintf("%d due, %d given, %d missed", w.Expected, w.Completed, w.Missed)
	if w.OpenUzs > 0 {
		msg += fmt.Sprintf(" (%s UZS in fines to review)", thousands(w.OpenUzs))
	}
	return strings.Join(append([]string{msg + "."}, more...), "\n"), nil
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
	var closing, weeks []pgtype.Date
	var closesAt time.Time
	for _, sp := range s.openWeeks(cfg, now) {
		weeks = append(weeks, date(sp.week))
		if sp.closesOn.Equal(today) {
			closing, closesAt = append(closing, date(sp.week)), sp.closesAt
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
			if slices.Contains(closing, r.FirstWeek) && slices.Contains(closing, r.LastWeek) {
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
