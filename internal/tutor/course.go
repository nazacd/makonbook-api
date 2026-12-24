package tutor

import (
	"context"
	"errors"
	"strings"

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

// ExplainCourseItem explains a course's exercise to a student once: the kept
// explanation when there is one (free), else a model's (one typed message).
func (s *Service) ExplainCourseItem(ctx context.Context, who Who, c CourseItem) (threadID, explanation string, err error) {
	if !who.Enrolled {
		return "", "", ErrNotEnrolled
	}
	if !s.On() {
		return "", "", ErrUnavailable
	}
	db := tutordb.New(s.pool)
	kept, err := db.CourseExplanation(ctx, tutordb.CourseExplanationParams{Student: who.Student, Course: text(c.Course), CourseItem: text(c.Item)})
	if err == nil {
		return uuidString(kept.ThreadID), kept.Body, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	if err := s.spend(ctx, who, 1); err != nil {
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
	reply, err := s.brain.Reply(ctx, r, nil)
	if err != nil {
		return "", "", err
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
