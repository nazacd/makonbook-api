package rating

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/alert"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// The rating's operations (spec 29.6 on): which days a group has lessons on,
// which of them must be rated and for whom, the fines for what wasn't, the
// evening reminder to teachers and the daily summary to the admins.

// monday is the Monday of d's week.
func monday(d time.Time) time.Time { return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7)) }

// calendar is a group's lesson days: its schedule's slots, with the admins'
// changes (a day cancelled, a lesson added) laid over them.
type calendar struct {
	slots   []ratingdb.SlotsRow
	changes map[string]string // "2006-01-02" -> cancelled | added
}

// calendar reads a group's slots and the changes between two dates.
func (s *Service) calendar(ctx context.Context, q *ratingdb.Queries, group int32, from, to time.Time) (calendar, error) {
	slots, err := q.Slots(ctx, group)
	if err != nil {
		return calendar{}, err
	}
	rows, err := q.Exceptions(ctx, ratingdb.ExceptionsParams{GroupID: group, Since: date(from), Until: date(to)})
	if err != nil {
		return calendar{}, err
	}
	c := calendar{slots: slots, changes: map[string]string{}}
	for _, r := range rows {
		c.changes[r.Date.Time.Format(dayLayout)] = r.Action
	}
	return c, nil
}

// scheduled: a slot of the schedule falls on d.
func (c calendar) scheduled(d time.Time) bool {
	bit := int16(1) << ((int(d.Weekday()) + 6) % 7) // Mon = 1 … Sun = 64
	for _, sl := range c.slots {
		if sl.Weekdays&bit != 0 && (!sl.BeginDate.Valid || !sl.BeginDate.Time.After(d)) && (!sl.EndDate.Valid || !sl.EndDate.Time.Before(d)) {
			return true
		}
	}
	return false
}

// lesson: the group has a lesson on d.
func (c calendar) lesson(d time.Time) bool {
	switch c.changes[d.Format(dayLayout)] {
	case "cancelled":
		return false
	case "added":
		return true
	}
	return c.scheduled(d)
}

// mandatory: d is one of the first perWeek lessons of its Monday-to-Sunday
// week. The calendar must cover that week.
func (c calendar) mandatory(d time.Time, perWeek int) bool {
	n := 0
	for x := monday(d); !x.After(d); x = x.AddDate(0, 0, 1) {
		if c.lesson(x) {
			n++
		}
	}
	return c.lesson(d) && n <= perWeek
}

// teachers of d's lesson: those of the slots that fall on d; for an added
// lesson on a day without a slot, everyone on the group's current schedule.
func (c calendar) teachers(d time.Time) []int32 {
	bit := int16(1) << ((int(d.Weekday()) + 6) % 7)
	seen := map[int32]bool{}
	add := func(match func(ratingdb.SlotsRow) bool) {
		for _, sl := range c.slots {
			if (sl.BeginDate.Valid && sl.BeginDate.Time.After(d)) || (sl.EndDate.Valid && sl.EndDate.Time.Before(d)) || !match(sl) {
				continue
			}
			for _, id := range sl.TeacherIds {
				seen[id] = true
			}
		}
	}
	add(func(sl ratingdb.SlotsRow) bool { return sl.Weekdays&bit != 0 })
	if len(seen) == 0 {
		add(func(ratingdb.SlotsRow) bool { return true })
	}
	out := make([]int32, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// prepareGroup writes what is due for today's lesson of one required group:
// a rating for every student enrolled before today. Nothing if today isn't
// one of the week's mandatory lessons. Returns how many were written.
func (s *Service) prepareGroup(ctx context.Context, q *ratingdb.Queries, group int32, cal calendar, today time.Time, cfg Settings) (int64, error) {
	if cfg.weekly(today) {
		return 0, nil // the week is due, not its lessons (29.12)
	}
	if !cal.mandatory(today, cfg.RequiredPerWeek) {
		return 0, nil
	}
	teachers, err := q.ActiveTeachers(ctx, cal.teachers(today))
	if err != nil || len(teachers) == 0 {
		return 0, err
	}
	students, err := q.DueStudents(ctx, ratingdb.DueStudentsParams{GroupID: group, Day: date(today)})
	if err != nil || len(students) == 0 {
		return 0, err
	}
	return q.InsertObligations(ctx, ratingdb.InsertObligationsParams{GroupID: group, LessonDate: date(today), TeacherIds: teachers, Students: students})
}

// Prepare writes what is due today, for every required group with a
// mandatory lesson today. Only ever for today: a day the worker didn't run
// leaves nothing due, so nothing is fined for it. Safe to run again.
func (s *Service) Prepare(ctx context.Context, today time.Time) (int64, error) {
	cfg, err := s.freshSettings(ctx)
	if err != nil || cfg.weekly(today) {
		return 0, err
	}
	q := ratingdb.New(s.pool)
	groups, err := q.RequiredGroups(ctx)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, g := range groups {
		cal, err := s.calendar(ctx, q, g, monday(today), today)
		if err != nil {
			return total, err
		}
		n, err := s.prepareGroup(ctx, q, g, cal, today, cfg)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// Settle turns every due rating that wasn't given in time into a fine, once:
// in time is the lesson's own day and the settings' days after it, although
// the lesson can still be rated until its week's Sunday. Returns how many
// fines are new. (Weeks: SettleWeeks.)
func (s *Service) Settle(ctx context.Context, today time.Time) (int64, error) {
	cfg, err := s.freshSettings(ctx)
	if err != nil {
		return 0, err
	}
	return ratingdb.New(s.pool).SettleMissed(ctx, ratingdb.SettleMissedParams{AmountUzs: int32(cfg.FineUZS), ClosedBefore: date(today.AddDate(0, 0, -cfg.EditDays))}) //nolint:gosec // at most 10,000,000 (checked when saved)
}

// Report sends the admins one summary for each closed lesson date that has
// none yet (looking back 90 days, so an outage is caught up), and returns
// how many went. A date whose fines aren't settled yet waits.
func (s *Service) Report(ctx context.Context, today time.Time, notifier alert.Notifier, adminURL string) (int, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return 0, err
	}
	q := ratingdb.New(s.pool)
	days, err := q.UnreportedDays(ctx, ratingdb.UnreportedDaysParams{ClosedBefore: date(today.AddDate(0, 0, -cfg.EditDays)), Since: date(today.AddDate(0, 0, -90))})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, d := range days {
		if d.Completed+d.Missed != d.Expected {
			continue
		}
		n, err := q.InsertDailyReport(ctx, ratingdb.InsertDailyReportParams{Date: d.LessonDate, Expected: d.Expected, Completed: d.Completed, Missed: d.Missed})
		if err != nil {
			return sent, err
		}
		if n == 0 {
			continue // another worker sent it
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Lesson ratings, %s: %d due, %d given, %d missed", d.LessonDate.Time.Format("2 Jan 2006"), d.Expected, d.Completed, d.Missed)
		if d.Missed > 0 {
			fmt.Fprintf(&b, " (%s UZS in fines to review)", thousands(int64(d.Missed)*int64(cfg.FineUZS)))
		}
		b.WriteString(".")
		if adminURL != "" {
			fmt.Fprintf(&b, "\n%s/rating/missed?month=%s", adminURL, d.LessonDate.Time.Format(monthLayout))
		}
		if notifier != nil {
			_ = notifier.Notify(ctx, b.String())
		}
		sent++
	}
	return sent, nil
}

func thousands(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Remind tells each teacher who still has ratings due today, once, from the
// reminder hour on. now is the school's wall clock. Returns how many were told.
func (s *Service) Remind(ctx context.Context, now time.Time) (int, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return 0, err
	}
	if now.Hour() < cfg.ReminderHour {
		return 0, nil
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	q := ratingdb.New(s.pool)
	rows, err := q.PendingToday(ctx, date(today))
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return sent, err
		}
		qtx := q.WithTx(tx)
		n, err := qtx.InsertReminder(ctx, ratingdb.InsertReminderParams{TeacherID: r.TeacherID, Date: date(today), Pending: r.Pending})
		if err == nil && n > 0 {
			what := "ratings are"
			if r.Pending == 1 {
				what = "rating is"
			}
			err = qtx.NotifyTeacher(ctx, ratingdb.NotifyTeacherParams{PersonID: r.TeacherID, Title: "Ratings due today",
				Body: fmt.Sprintf("%d %s still missing for today's lessons. Give them before midnight.", r.Pending, what)})
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return sent, err
		}
		if err := tx.Commit(ctx); err != nil {
			return sent, err
		}
		if n > 0 {
			sent++
		}
	}
	return sent, nil
}

// OpsLoop runs the day's work until ctx ends: what is due today, the fines
// for what closed, the admins' summaries and the teachers' reminder; for
// lessons, and for weeks from the switch on (29.12).
func (s *Service) OpsLoop(ctx context.Context, every time.Duration, loc *time.Location, notifier alert.Notifier, adminURL string, log *slog.Logger) {
	for {
		now := time.Now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if due, err := s.Prepare(ctx, today); err != nil && ctx.Err() == nil {
			log.Error("rating: prepare", "err", err)
		} else if due > 0 {
			log.Info("rating: ratings due today", "ratings", due)
		}
		if fines, err := s.Settle(ctx, today); err != nil && ctx.Err() == nil {
			log.Error("rating: settle", "err", err)
		} else if fines > 0 {
			log.Info("rating: fines for missed ratings", "fines", fines)
		}
		if _, err := s.Report(ctx, today, notifier, adminURL); err != nil && ctx.Err() == nil {
			log.Error("rating: daily report", "err", err)
		}
		if changed, err := s.PrepareWeeks(ctx, now); err != nil && ctx.Err() == nil {
			log.Error("rating: weekly ratings due", "err", err)
		} else if changed > 0 {
			log.Info("rating: weekly ratings due", "changed", changed)
		}
		if fines, err := s.SettleWeeks(ctx, now); err != nil && ctx.Err() == nil {
			log.Error("rating: settle weeks", "err", err)
		} else if fines > 0 {
			log.Info("rating: fines for missed weeks", "fines", fines)
		}
		if _, err := s.ReportWeeks(ctx, today, notifier, adminURL); err != nil && ctx.Err() == nil {
			log.Error("rating: weekly report", "err", err)
		}
		if told, err := s.Remind(ctx, now); err != nil && ctx.Err() == nil {
			log.Error("rating: reminders", "err", err)
		} else if told > 0 {
			log.Info("rating: teachers reminded", "teachers", told)
		}
		if told, err := s.RemindWeeks(ctx, now); err != nil && ctx.Err() == nil {
			log.Error("rating: weekly reminders", "err", err)
		} else if told > 0 {
			log.Info("rating: teachers reminded of the week", "teachers", told)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// Missed is a teacher's fines for a month: GET /v1/teacher/rating/missed.
type Missed struct {
	Month string       `json:"month"`
	Rules Rules        `json:"rules"`
	Items []MissedItem `json:"items"`
	// OpenUZS is this teacher's share of the fines not waived.
	OpenUZS int64 `json:"open_uzs"`
}

type MissedItem struct {
	ID   int64  `json:"id"`
	Date string `json:"date"`
	// Week (its Monday) and Until: a weekly rating's fine, Date is Until
	// then. Null: a lesson's.
	Week        *string `json:"week"`
	Until       *string `json:"until"`
	GroupID     int32   `json:"group_id"`
	GroupName   string  `json:"group_name"`
	StudentName string  `json:"student_name"`
	Status      string  `json:"status"` // open | waived
	// ShareUZS: the fine, split between the lesson's teachers.
	ShareUZS int64 `json:"share_uzs"`
}

// Missed reads a teacher's fines for a month.
func (s *Service) Missed(ctx context.Context, teacher int32, month time.Time) (Missed, error) {
	cfg, err := s.settings(ctx)
	if err != nil {
		return Missed{}, err
	}
	rows, err := ratingdb.New(s.pool).TeacherPenalties(ctx, ratingdb.TeacherPenaltiesParams{TeacherID: teacher, Since: date(month), Until: date(month.AddDate(0, 1, 0))})
	if err != nil {
		return Missed{}, err
	}
	out := Missed{Month: month.Format(monthLayout), Rules: cfg.rules(), Items: make([]MissedItem, 0, len(rows))}
	for _, r := range rows {
		share := int64(r.AmountUzs) / int64(max(1, r.Sharers))
		week, until := weekOf(r.Week)
		out.Items = append(out.Items, MissedItem{ID: r.ID, Date: r.Day.Time.Format(dayLayout), Week: week, Until: until, GroupID: r.GroupID, GroupName: r.GroupName,
			StudentName: strings.TrimSpace(r.LastName + " " + r.FirstName), Status: r.Status, ShareUZS: share})
		if r.Status == "open" {
			out.OpenUZS += share
		}
	}
	return out, nil
}
