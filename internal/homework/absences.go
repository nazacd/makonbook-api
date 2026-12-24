package homework

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/attendance"
	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/push"
)

// Absences tells the parents of the students absent from each lesson, of every
// group, AbsenceAfter the latest of its end, the moment its attendance was
// finished and the last change of any of its marks (so never while the lesson
// runs, nor while a teacher is filling in what they forgot), and at most
// AlertLife after its end. When the attendance doesn't look taken
// (attendance.Doubt), only those a teacher or an admin marked absent are told:
// the panel's log says why of the others, and the next change of a mark has
// them looked at again as the lesson is then. A lesson that was told is
// done with: a later correction tells nothing more, but one before an SMS or a
// bot message goes stops it (Deliver). An SMS or a bot message is only for
// lessons that ended after its channel was turned on. It returns how many
// students were told about.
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
		doubt := ""
		if l.Unmarked > 0 {
			doubt = attendance.Doubt(int(l.There), int(l.Absent), l.ByItself)
		}
		n := 0
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := homeworkdb.New(tx)
			subject, err := s.subject(ctx, q, l.GroupID, l.GroupName)
			if err != nil {
				return err
			}
			a := about{kind: KindAbsence, session: l.ID, channels: Channels{SMS: after(smsSince), Telegram: after(tgSince)},
				lesson: Lesson{Group: l.GroupName, Subject: subject, Day: l.Date.Time},
				notice: push.Notice{Kind: "attendance", Link: "/parent/attendance/" + strconv.Itoa(int(l.GroupID)), Dedup: "att:" + uuidString(l.ID)}}
			if doubt == "" {
				if took, err := q.TakeAbsenceLesson(ctx, homeworkdb.TakeAbsenceLessonParams{SessionID: l.ID, Now: ts(now)}); err != nil {
					return err
				} else if took == 0 {
					return nil // another worker told it
				}
			}
			if err := q.ClearHeld(ctx, l.ID); err != nil {
				return err
			}
			if doubt != "" {
				if err := q.HoldAbsences(ctx, homeworkdb.HoldAbsencesParams{SessionID: l.ID, MarksAt: l.MarksAt, Why: doubt}); err != nil {
					return err
				}
			}
			students, err := q.AbsentStudents(ctx, homeworkdb.AbsentStudentsParams{SessionID: l.ID, Today: date(s.today())})
			if err != nil {
				return err
			}
			for _, st := range students {
				if doubt != "" && !st.ByHand {
					err = s.addAlert(ctx, q, a, st.StudentClientID, ChannelApp, "app", AlertSkipped, doubt)
				} else {
					err = s.tellParents(ctx, tx, a, st.StudentClientID)
					n++
				}
				if err != nil {
					return err
				}
			}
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
