package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nazacd/makonbook-api/internal/demo"
	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/tutor"
)

// courseMako is Mako explaining the courses' homework mistakes (spec 43.1):
// the tutor's limits, logging and kept conversations, with its errors told
// as the course's.
type courseMako struct{ t *tutor.Service }

func (m courseMako) On() bool { return m.t.On() }

func (m courseMako) NextAt(ctx context.Context, student int32) (*time.Time, error) {
	return m.t.CourseNextAt(ctx, tutor.Who{Student: student, Unlimited: student == demo.StudentID})
}

func (m courseMako) Explain(ctx context.Context, r foundation.ExplainRequest) (foundation.Explanation, error) {
	who := tutor.Who{Student: r.Student, Enrolled: !r.Registered, Unlimited: r.Student == demo.StudentID}
	id, text, err := m.t.ExplainCourseItem(ctx, who, tutor.CourseItem{Course: r.Course, Item: r.Item, Subject: r.Subject, Lesson: r.Lesson,
		Set: r.Set, Problem: r.Problem, Choices: r.Choices, Answer: r.Answer, Typed: r.Typed, Grounding: r.Grounding, Difficulty: r.Difficulty})
	switch {
	case err == nil:
		return foundation.Explanation{ThreadID: id, Text: text}, nil
	case errors.Is(err, tutor.ErrLimit):
		return foundation.Explanation{}, &foundation.TutorLimitError{Next: m.t.NextDay()}
	case errors.Is(err, tutor.ErrBusy):
		return foundation.Explanation{}, foundation.ErrTutorBusy
	case errors.Is(err, permissions.ErrAIRefused):
		return foundation.Explanation{}, err // an answer of theirs, not a failure: the mistake doesn't need him
	case errors.Is(err, tutor.ErrNotEnrolled):
		return foundation.Explanation{}, foundation.ErrEnrolledOnly
	case ctx.Err() != nil:
		return foundation.Explanation{}, ctx.Err() // the student left: Mako didn't fail
	}
	// The model out of reach: Mako isn't available just now.
	return foundation.Explanation{}, fmt.Errorf("%w: %w", foundation.ErrTutorUnavailable, err)
}
