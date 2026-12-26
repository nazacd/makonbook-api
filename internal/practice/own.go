package practice

import (
	"context"
	"errors"
	"slices"
	"strings"
)

// Teachers' own questions (spec 46): read from a teacher's PDF, given as an
// ordinary homework, and never in the bank. Work that names questions by id
// (an assignment, its assessments, Mako) reads them here, from the bank or
// from the teachers' sets; everything that draws, lists, saves or counts the
// bank's questions (BankQuestions and the rest) never sees one.

// OwnFigures begins the key of a teacher's question's figure.
const OwnFigures = "homework-sets/"

// How a student answers a question (AssessmentQuestion.answer_kind).
const (
	AnswerChoice = "choice"
	AnswerNumber = "number"
)

// ErrMarkerUnavailable: a typed maths answer needs the marker, and it
// doesn't answer now.
var ErrMarkerUnavailable = errors.New("the marker is not available")

// Mark is how an answer was marked. Note is what the student is told of one
// that is equal to the right answer, but not worked out as the question asks:
// it isn't right.
type Mark struct {
	Right bool
	Note  string
}

// Own is the teachers' sets.
type Own interface {
	// Questions are those of ids that are a teacher's, whole (Own set).
	Questions(ctx context.Context, ids []string) (map[string]PackageQuestion, error)
	// Grade marks an answer to one (ErrMarkerUnavailable when that can't be
	// told now).
	Grade(ctx context.Context, q PackageQuestion, answer string) (Mark, error)
	// FigureLinks links their figures, by key (OwnFigures…).
	FigureLinks(ctx context.Context, keys []string) (map[string]ImageLink, error)
}

// WithOwn lets assignments name teachers' own questions.
func (s *Service) WithOwn(own Own) *Service {
	s.own = own
	return s
}

// QuestionsByID are the questions of work that names them by id: the bank's
// (BankQuestions), and teachers' own.
func (s *Service) QuestionsByID(ctx context.Context, ids []string) (map[string]PackageQuestion, error) {
	out, err := s.BankQuestions(ctx, ids)
	if err != nil || s.own == nil {
		return out, err
	}
	var rest []string
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			rest = append(rest, id)
		}
	}
	if len(rest) == 0 {
		return out, nil
	}
	own, err := s.own.Questions(ctx, rest)
	if err != nil {
		return nil, err
	}
	for id, q := range own {
		out[id] = q
	}
	return out, nil
}

// Grade marks an answer.
func (s *Service) Grade(ctx context.Context, q PackageQuestion, answer string) (Mark, error) {
	if q.Own && s.own != nil {
		return s.own.Grade(ctx, q, answer)
	}
	return Mark{Right: q.Correct(answer)}, nil
}

// HowAnswered is how a student answers the question: choice, number, or what
// a teacher's own question asks for (expression, list, equation, text).
func (q PackageQuestion) HowAnswered() string {
	switch {
	case q.Type == "mcq":
		return AnswerChoice
	case q.AnswerKind != "":
		return q.AnswerKind
	}
	return AnswerNumber
}

// ownKeys splits figure keys into the bank's and the teachers'.
func ownKeys(keys []string) (bank, own []string) {
	if !slices.ContainsFunc(keys, func(k string) bool { return strings.HasPrefix(k, OwnFigures) }) {
		return keys, nil
	}
	for _, k := range keys {
		if strings.HasPrefix(k, OwnFigures) {
			own = append(own, k)
		} else {
			bank = append(bank, k)
		}
	}
	return bank, own
}

// CheckText says what is wrong with a text in the content format, or "":
// figures are the keys it may name.
func CheckText(text string, figures map[string]bool) string { return checkText(text, figures) }
