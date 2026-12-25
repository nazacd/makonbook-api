package ownhomework

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/ownhomework/ownhomeworkdb"
	"github.com/nazacd/makonbook-api/internal/push"
)

// The reminder to give homework (spec 46.9): one hour after a lesson, at the
// latest at 21:00 (a lesson that ends too late for that: at 09:00 the next
// morning), and once more the next day at 12:00 when there is still none and
// the next lesson hasn't begun. Off until the office switches it on.

const (
	remindAfter = time.Hour
	remindLast  = 21 * time.Hour // of the day
	remindEarly = 9 * time.Hour  // the next morning, for a lesson that ended late
	remindAgain = 12 * time.Hour // the next day
	// A pass a little late still tells; one after an outage doesn't, for
	// each of the two times on its own.
	remindWithin = 90 * time.Minute
)

// firstAt is when a lesson's first reminder is due.
func (s *Service) firstAt(l lesson) time.Time {
	latest := s.at(l.day, remindLast)
	if l.end.After(latest) {
		return s.at(l.day.AddDate(0, 0, 1), remindEarly)
	}
	if at := l.end.Add(remindAfter); at.Before(latest) {
		return at
	}
	return latest
}

func (s *Service) secondAt(l lesson) time.Time { return s.at(l.day.AddDate(0, 0, 1), remindAgain) }

// RemindLoop runs passes until ctx ends, and clears old uploads.
func (s *Service) RemindLoop(ctx context.Context, every time.Duration) {
	cleaned := time.Time{}
	for {
		if n, err := s.Remind(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("homework: reminders", "err", err)
		} else if n > 0 {
			s.log.Info("homework: teachers reminded", "notifications", n)
		}
		if s.now().Sub(cleaned) > time.Hour {
			if _, err := s.CleanUploads(ctx); err != nil && ctx.Err() == nil {
				s.log.Error("homework: old uploads", "err", err)
			}
			cleaned = s.now()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// missing is a group with no homework from a lesson.
type missing struct {
	id    int32
	name  string
	day   time.Time
	due   bool // one of its two times is now
	again bool // the second
	next  *lesson
}

// Remind writes the reminders due now: one message to each teacher for all
// of their groups together. It says how many it wrote.
func (s *Service) Remind(ctx context.Context) (int, error) {
	q := s.q()
	set, err := q.Settings(ctx)
	if err != nil || !set.RemindersOn {
		return 0, err
	}
	now := s.now()
	if clock := now.Sub(s.at(s.dayOf(now), 0)); clock < remindEarly || clock > remindLast+remindWithin {
		return 0, nil // nothing is due at night
	}
	today := s.today()
	groups, err := q.GroupsWithLessons(ctx, ownhomeworkdb.GroupsWithLessonsParams{FromDay: date(today.AddDate(0, 0, -1)), ToDay: date(today), AllOffices: true})
	if err != nil {
		return 0, err
	}
	var ids []int32
	names := map[int32]string{}
	for _, g := range groups {
		if !g.RemindersOff && asked(g.ID, g.Name, g.LearningType) {
			ids = append(ids, g.ID)
			names[g.ID] = g.Name
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	peopled, err := q.GroupsWithStudents(ctx, ownhomeworkdb.GroupsWithStudentsParams{Groups: ids, Today: date(today)})
	if err != nil {
		return 0, err
	}
	facts, err := s.gather(ctx, ids, today.AddDate(0, 0, -daysBack))
	if err != nil {
		return 0, err
	}
	tell := map[int32][]missing{} // by teacher
	for _, id := range ids {
		f := facts[id]
		i := f.last(now)
		if i < 0 || !slices.Contains(peopled, id) {
			continue
		}
		l := f.lessons[i] // an earlier lesson isn't asked for once the next has begun
		m := missing{id: id, name: names[id], day: l.day, next: f.next(now)}
		switch {
		case set.RemindersSince.Valid && l.end.Before(set.RemindersSince.Time):
			continue // from before the reminders were on
		case now.Before(s.firstAt(l)):
			continue // its time hasn't come
		case within(now, s.secondAt(l)):
			m.due, m.again = true, true
		case now.After(s.secondAt(l)):
			continue // it has had both
		default:
			m.due = within(now, s.firstAt(l))
		}
		if s.homework(f, i, now) != hwNone {
			continue
		}
		for _, t := range l.teachers {
			tell[t] = append(tell[t], m)
		}
	}
	if len(tell) == 0 {
		return 0, nil
	}
	teachers := make([]int32, 0, len(tell))
	for t := range tell {
		teachers = append(teachers, t)
	}
	if teachers, err = q.TeachersToTell(ctx, teachers); err != nil {
		return 0, err
	}
	n := 0
	for _, t := range teachers {
		wrote, err := s.remind(ctx, t, tell[t], now)
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

// within: at has come, not long ago.
func within(now, at time.Time) bool { return !now.Before(at) && now.Sub(at) < remindWithin }

// remind tells one teacher of their groups, when the time of one of them has
// come: one message for all that have no homework yet, those told earlier
// that day too; it takes the place of the earlier one.
func (s *Service) remind(ctx context.Context, teacher int32, groups []missing, now time.Time) (bool, error) {
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].name < groups[j].name })
	wrote := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := ownhomeworkdb.New(tx)
		fresh := false
		for _, m := range groups {
			if !m.due {
				continue
			}
			told, err := q.TellOnce(ctx, ownhomeworkdb.TellOnceParams{TeacherID: teacher, GroupID: m.id, Day: date(m.day), Again: m.again})
			if err != nil {
				return err
			}
			fresh = fresh || told > 0
		}
		if !fresh {
			return nil
		}
		if err := q.DropOldReminders(ctx, teacher); err != nil {
			return err
		}
		title := "Homework for " + groups[0].name + "?"
		body := "None is given yet for the next lesson."
		if groups[0].next != nil && len(groups) == 1 {
			body = "None is given yet. The next lesson is on " + groups[0].next.begin.In(s.loc).Format("2 January at 15:04") + "."
		}
		if len(groups) > 1 {
			title = "Homework for " + strconv.Itoa(len(groups)) + " groups?"
			names := make([]string, len(groups))
			for i, m := range groups {
				names[i] = m.name
			}
			body = "None is given yet: " + clip(strings.Join(names, ", "), 200) + "."
		}
		var err error
		wrote, err = push.Notify(ctx, tx, push.Notice{PersonKind: push.KindTeacher, PersonID: teacher, Kind: "homework", Category: push.CatHomework,
			Title: title, Body: body, Link: "/homework?group=" + strconv.Itoa(int(groups[0].id)), Collapse: "give-homework",
			Dedup: fmt.Sprintf("give-homework:%d:%d", teacher, now.Unix()), Expires: now.Add(12 * time.Hour)})
		return err
	})
	return wrote, err
}
