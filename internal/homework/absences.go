package homework

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// Absences tells the parents of the students absent from each lesson, of every
// group, AbsenceAfter the later of its end and the moment its attendance was
// finished (never while the lesson runs, even when the teacher closed the
// attendance early; one who closes it late has as long to correct a mark), and
// at most AlertLife after its end. Each lesson is taken once: a later correction tells nothing more,
// and one before an SMS or a bot message goes stops it (Deliver). Attendance
// that closed by itself with nobody scanned or marked was never taken: its
// "absences" aren't told. An SMS or a bot message is only for lessons that
// ended after its channel was turned on. It returns how many students were
// told about.
func (s *Service) Absences(ctx context.Context) (int, error) {
	q := homeworkdb.New(s.pool)
	now := s.now()
	smsSince, err := s.channelSince(ctx, q, ChannelSMS, s.channels.AbsenceSMS, now)
	if err != nil {
		return 0, err
	}
	tgSince, err := s.channelSince(ctx, q, ChannelTelegram, s.channels.Telegram, now)
	if err != nil {
		return 0, err
	}
	lessons, err := q.AbsenceLessons(ctx, homeworkdb.AbsenceLessonsParams{Before: ts(now.Add(-AbsenceAfter)), EndedAfter: ts(now.Add(-AlertLife))})
	if err != nil {
		return 0, err
	}
	told := 0
	var errs []error
	for _, l := range lessons {
		after := func(since *time.Time) bool { return since != nil && !l.EndsAt.Time.Before(*since) }
		a := about{kind: KindAbsence, session: l.ID, channels: Channels{SMS: after(smsSince), Telegram: after(tgSince)},
			lesson: Lesson{Group: l.GroupName, Subject: satresults.GroupSubject(l.GroupName, l.Discipline), Day: l.Date.Time},
			notice: push.Notice{Kind: "attendance", Link: "/parent/attendance/" + strconv.Itoa(int(l.GroupID)), Dedup: "att:" + uuidString(l.ID)}}
		n := 0
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := homeworkdb.New(tx)
			if took, err := q.TakeAbsenceLesson(ctx, homeworkdb.TakeAbsenceLessonParams{SessionID: l.ID, Now: ts(now)}); err != nil || took == 0 {
				return err
			}
			students, err := q.AbsentStudents(ctx, l.ID)
			if err != nil {
				return err
			}
			for _, st := range students {
				if err := s.tellParents(ctx, tx, a, st); err != nil {
					return err
				}
			}
			n = len(students)
			return nil
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("the lesson of group %d: %w", l.GroupID, err))
			continue
		}
		told += n
	}
	return told, errors.Join(errs...)
}

// channelSince is since when the absence alerts have a channel, kept from the
// first time it was found on; nil when it is off (then forgotten, so that
// turning it on again starts anew).
func (s *Service) channelSince(ctx context.Context, q *homeworkdb.Queries, channel string, on bool, now time.Time) (*time.Time, error) {
	if !on {
		return nil, q.AbsenceChannelOff(ctx, channel)
	}
	t, err := q.AbsenceChannelOn(ctx, homeworkdb.AbsenceChannelOnParams{Channel: channel, Now: ts(now)})
	if err != nil {
		return nil, err
	}
	return &t.Time, nil
}
