package tutor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// Mako on a course's exercise (spec 43.1): one explanation of a homework
// mistake of the new courses (internal/foundation), grounded on the
// exercise, its answer and the lesson's worked exercises of its set. The
// work is over (the exercise is final), so he explains fully. It costs one
// typed message of the day's allowance (and the school's), is kept as a
// conversation (tutor_threads with course and course_item, its messages
// with the model and tokens) and given again for free.

// CourseItem is a course's exercise as Mako is told it.
type CourseItem struct {
	Course     string
	Item       string
	Subject    string // math, english
	Lesson     string // "Lesson 3: Ratios"
	Set        string // the set's instruction
	Problem    string
	Choices    map[string]string
	Answer     string // the book's answer
	Typed      []string
	Grounding  string
	Difficulty string
}

// explainAsk is what the student's side of the conversation reads.
const explainAsk = "I got this exercise wrong in my homework. Please show me where I went wrong and how to solve it, step by step."

// The course explanations' numbers.
const (
	// CourseDaily: up to this many counted messages a day a homework mistake
	// is still explained, even where the day's allowance (DailyLimit) is
	// lower: a student must not wait days to revise one homework.
	CourseDaily = 50
	// explainFor: one explanation may take the model this long; explainWait:
	// a request waits this long for it (the apps' proxy gives up at 60
	// seconds). One that comes later is kept, and given when asked again.
	explainFor  = 100 * time.Second
	explainWait = 50 * time.Second
)

// explaining is an explanation being made; its results are set before done
// is closed.
type explaining struct {
	done         chan struct{}
	thread, text string
	err          error
}

// NextDay is when the day's allowance starts again.
func (s *Service) NextDay() time.Time { return s.midnight().AddDate(0, 0, 1) }

// courseLimit is a student's messages a day before an explanation is refused.
func (s *Service) courseLimit() int { return max(s.DailyLimit, CourseDaily) }

// CourseNextAt is when a student whose day's messages are used up may ask for
// an explanation again; nil when they may now.
func (s *Service) CourseNextAt(ctx context.Context, who Who) (*time.Time, error) {
	if who.Unlimited {
		return nil, nil //nolint:nilnil // no limit reached
	}
	n, err := tutordb.New(s.pool).CountedSince(ctx, tutordb.CountedSinceParams{Student: who.Student, Since: ts(s.midnight())})
	if err != nil || int(n) < s.courseLimit() {
		return nil, err
	}
	next := s.NextDay()
	return &next, nil
}

// ExplainCourseItem explains a course's exercise to a student once: the kept
// explanation when there is one (free), else a model's (one typed message).
// Requests for the same one at the same time share one call and its result,
// and a caller who goes away doesn't stop it. The model declining (remembered:
// asked again, the same without a call; one typed message), or taking longer
// than explainWait, is ErrUnavailable.
func (s *Service) ExplainCourseItem(ctx context.Context, who Who, c CourseItem) (threadID, explanation string, err error) {
	if !who.Enrolled {
		return "", "", ErrNotEnrolled
	}
	if !s.On() {
		return "", "", ErrUnavailable
	}
	key := fmt.Sprintf("%d %s %s", who.Student, c.Course, c.Item)
	s.mu.Lock()
	e, busy := s.explaining[key]
	if !busy {
		e = &explaining{done: make(chan struct{})}
		s.explaining[key] = e
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), explainFor)
			defer cancel()
			defer func() {
				if p := recover(); p != nil {
					e.err = fmt.Errorf("tutor: explaining: %v", p)
				}
				s.mu.Lock()
				delete(s.explaining, key)
				s.mu.Unlock()
				close(e.done)
			}()
			e.thread, e.text, e.err = s.explainCourseItem(ctx, who, c)
		}()
	}
	s.mu.Unlock()
	wait := time.NewTimer(explainWait)
	defer wait.Stop()
	select {
	case <-e.done:
		return e.thread, e.text, e.err
	case <-wait.C:
		return "", "", fmt.Errorf("%w: no answer in %s", ErrUnavailable, explainWait)
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
}

// errDeclined: the model gave no explanation, now or before.
var errDeclined = fmt.Errorf("%w: the model gave no explanation", ErrUnavailable)

// keepRefusal remembers that the model declined: a thread with the student's
// request (one typed message of the day) and no answer.
func (s *Service) keepRefusal(ctx context.Context, who Who, c CourseItem) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		db := tutordb.New(tx)
		thread, err := db.InsertCourseRefusal(ctx, tutordb.InsertCourseRefusalParams{Student: who.Student, Course: text(c.Course), CourseItem: text(c.Item)})
		if err != nil {
			return err
		}
		_, err = db.InsertMessage(ctx, tutordb.InsertMessageParams{ThreadID: thread, Role: "student", Body: explainAsk, Counted: !who.Unlimited})
		return err
	})
}

func (s *Service) explainCourseItem(ctx context.Context, who Who, c CourseItem) (threadID, explanation string, err error) {
	db := tutordb.New(s.pool)
	kept, err := db.CourseExplanation(ctx, tutordb.CourseExplanationParams{Student: who.Student, Course: text(c.Course), CourseItem: text(c.Item)})
	if err == nil {
		return uuidString(kept.ThreadID), kept.Body, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	if err := s.allowed(ctx, who); err != nil {
		return "", "", err
	}
	// He declined before: the same answer, and no call for it.
	if refused, err := db.CourseRefused(ctx, tutordb.CourseRefusedParams{Student: who.Student, Course: text(c.Course), CourseItem: text(c.Item)}); err != nil {
		return "", "", err
	} else if refused {
		return "", "", errDeclined
	}
	if err := s.spendUpTo(ctx, who, 1, s.courseLimit()); err != nil {
		return "", "", err
	}
	key := c.Answer
	q := Question{PackageQuestion: practice.PackageQuestion{Type: "spr", Stem: strings.TrimSpace(c.Set + "\n" + c.Problem), Key: &key,
		Explanation: c.Grounding, Domain: c.Lesson, Skill: c.Set}, Subject: c.Subject}
	if c.Difficulty != "" {
		d := c.Difficulty
		q.Difficulty = &d
	}
	if len(c.Choices) > 0 {
		q.Type, q.Choices = "mcq", c.Choices
	}
	r := ReplyRequest{Question: q, Mode: ModeFull, Kind: KindAsk, Message: explainAsk}
	if typed := strings.TrimSpace(strings.Join(c.Typed, "; ")); typed != "" {
		r.Picked = &typed
	}
	if err := s.allowed(ctx, who); err != nil {
		return "", "", err
	}
	reply, err := s.brain.Reply(ctx, r, nil)
	if err != nil {
		return "", "", err
	}
	if err := s.allowed(ctx, who); err != nil { // a no while he was writing: nothing is kept
		return "", "", err
	}
	if reply.Refused || strings.TrimSpace(reply.Text) == "" { // not an explanation: remembered, and counted once
		if err := s.keepRefusal(ctx, who, c); err != nil {
			return "", "", err
		}
		return "", "", errDeclined
	}
	thread, err := db.InsertCourseThread(ctx, tutordb.InsertCourseThreadParams{Student: who.Student, Course: text(c.Course), CourseItem: text(c.Item)})
	if err != nil {
		return "", "", err
	}
	if _, err := db.InsertMessage(ctx, tutordb.InsertMessageParams{ThreadID: thread.ID, Role: "student", Body: explainAsk, Counted: !who.Unlimited}); err != nil {
		return "", "", err
	}
	if _, err := db.InsertMessage(ctx, tutordb.InsertMessageParams{ThreadID: thread.ID, Role: "mako", Body: reply.Text, Model: reply.Model,
		TokensIn: int32(min(reply.In, 1<<30)), TokensOut: int32(min(reply.Out, 1<<30))}); err != nil { //nolint:gosec // capped
		return "", "", err
	}
	s.log.Info("tutor: course exercise explained", "course", c.Course, "item", c.Item, "model", reply.Model, "in", reply.In, "out", reply.Out)
	return uuidString(thread.ID), reply.Text, nil
}
