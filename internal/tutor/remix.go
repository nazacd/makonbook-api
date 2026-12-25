package tutor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// Remixes (34.4): a new question on the same skill, for practice once the
// original is done. Each is made once, checked by a blind solve that must
// agree with its key, and kept: the next student gets it from the pool, and
// only a student who has seen them all has a new one made, within their
// allowance (Service.RemixLimit in any Service.RemixDays days).

// RemixFailsADay is how many tries a student may have fail in a day (the
// blind solve disagreed twice): those don't use the allowance, but they cost.
const RemixFailsADay = 3

// RemixView is a remix as the student takes it: without its key.
type RemixView struct {
	ID       string            `json:"id"`
	From     string            `json:"question_id"`
	Type     string            `json:"type"`
	Passage  *string           `json:"passage"`
	Stem     string            `json:"stem"`
	Choices  map[string]string `json:"choices"`
	Domain   string            `json:"domain"`
	Skill    string            `json:"skill"`
	Level    string            `json:"difficulty"` // easier, same or harder than the question it came from
	Answered *RemixChecked     `json:"answered"`   // once answered
}

// RemixChecked is a remix's answer checked.
type RemixChecked struct {
	Answer      string   `json:"answer"`
	Correct     bool     `json:"correct"`
	Key         string   `json:"correct_answer"`
	Accepted    []string `json:"accepted"`
	Explanation string   `json:"explanation"`
}

// remixable: a question without figures (a new one would need a new figure),
// answered with a letter or a number (a remix is marked here, never by the
// marker, which a teacher's own question may need: spec 46).
func remixable(q Question) bool {
	how := q.HowAnswered()
	return len(q.Figures) == 0 && q.RemixID == "" && (how == practice.AnswerChoice || how == practice.AnswerNumber)
}

// Remix levels: how hard the new question is against the one it came from.
const (
	LevelEasier = "easier"
	LevelSame   = "same"
	LevelHarder = "harder"
)

// Remix gives a remix of a question: wherever Mako helps (not in a rush or
// a competition being played), before the question is answered too, since
// it is a new question and says nothing of this one's answer. level is
// easier, same (the default, "") or harder; the pool keeps each apart.
func (s *Service) Remix(ctx context.Context, who Who, questionID, assessmentID, level string) (RemixView, error) {
	switch level {
	case "":
		level = LevelSame
	case LevelEasier, LevelSame, LevelHarder:
	default:
		return RemixView{}, ErrInvalidLevel
	}
	c, err := s.contextOf(ctx, who, questionID, assessmentID)
	if err != nil {
		return RemixView{}, err
	}
	if c.Mode == ModeOff {
		return RemixView{}, ErrOff
	}
	if !remixable(c.Question) {
		return RemixView{}, ErrNotRemixable
	}
	if !s.On() {
		return RemixView{}, ErrUnavailable
	}
	db := tutordb.New(s.pool)
	qid := mustUUID(questionID)
	row, err := db.UnseenRemix(ctx, tutordb.UnseenRemixParams{QuestionID: qid, Version: c.Question.Version, Level: level, Student: who.Student})
	if errors.Is(err, pgx.ErrNoRows) {
		if !who.Unlimited {
			if err := s.remixAllowed(ctx, who.Student); err != nil {
				return RemixView{}, err
			}
		}
		if err := s.spend(ctx, who, 0); err != nil { // the school's cap
			return RemixView{}, err
		}
		row, err = s.makeRemix(ctx, who, c.Question, level)
		if err == nil || errors.Is(err, ErrRemixFailed) {
			if terr := db.InsertRemixTry(ctx, tutordb.InsertRemixTryParams{Student: who.Student, QuestionID: qid, Ok: err == nil, CreatedAt: ts(s.now())}); terr != nil {
				s.log.Error("tutor: a remix try wasn't written", "err", terr)
			}
		}
		if err != nil {
			return RemixView{}, err
		}
	} else if err != nil {
		return RemixView{}, err
	}
	if err := db.SeeRemix(ctx, tutordb.SeeRemixParams{Student: who.Student, RemixID: row.ID}); err != nil {
		return RemixView{}, err
	}
	return remixView(row, c.Question, nil)
}

// remixAllowed says whether a new remix may be made for the student now: the
// allowance in the last RemixDays days (none with a RemixLimit of 0), and
// the day's failed tries.
func (s *Service) remixAllowed(ctx context.Context, student int32) error {
	window := time.Duration(max(s.RemixDays, 1)) * 24 * time.Hour
	tries, err := tutordb.New(s.pool).RemixTriesSince(ctx, tutordb.RemixTriesSinceParams{Student: student, Since: ts(s.now().Add(-window))})
	if err != nil {
		return err
	}
	var kept []time.Time
	failed, midnight := 0, s.midnight()
	for _, t := range tries {
		switch {
		case t.Ok:
			kept = append(kept, t.CreatedAt.Time)
		case !t.CreatedAt.Time.Before(midnight):
			failed++
		}
	}
	if s.RemixLimit > 0 && len(kept) >= s.RemixLimit {
		// Free again once enough of them are older than the window.
		return &RemixLimitError{Next: kept[len(kept)-s.RemixLimit].Add(window)}
	}
	if failed >= RemixFailsADay {
		return &RemixLimitError{Next: midnight.Add(24 * time.Hour)}
	}
	return nil
}

// makeRemix writes a remix and keeps it once a blind solve agrees (two tries).
func (s *Service) makeRemix(ctx context.Context, who Who, q Question, level string) (tutordb.TutorRemix, error) {
	for try := 0; try < 2; try++ {
		content, model, err := s.brain.Remix(ctx, q, level)
		if err != nil {
			return tutordb.TutorRemix{}, fmt.Errorf("%w: remix: %w", ErrUnavailable, err)
		}
		content = tidyRemix(content, q)
		if !validRemix(content, q) {
			s.log.Warn("tutor: a remix came out malformed", "question", q.ID)
			continue
		}
		rq := remixQuestion(content, q, "")
		got, err := s.brain.Solve(ctx, rq)
		if err != nil {
			return tutordb.TutorRemix{}, fmt.Errorf("%w: solve: %w", ErrUnavailable, err)
		}
		if !rq.Correct(got) {
			s.log.Warn("tutor: a remix's blind solve disagreed with its key", "question", q.ID, "key", content.Correct, "solved", got)
			continue
		}
		b, err := json.Marshal(content)
		if err != nil {
			return tutordb.TutorRemix{}, err
		}
		return tutordb.New(s.pool).InsertRemix(ctx, tutordb.InsertRemixParams{
			QuestionID: mustUUID(q.ID), Version: q.Version, Content: b, Model: model, MadeFor: int4(who.Student), Level: level,
		})
	}
	return tutordb.TutorRemix{}, ErrRemixFailed
}

func tidyRemix(c RemixContent, q Question) RemixContent {
	c.Correct = strings.TrimSpace(c.Correct)
	if q.Type == "mcq" {
		c.Correct = strings.ToUpper(c.Correct)
		c.Accepted = nil
	} else {
		c.Choices = nil
		if !containsFold(c.Accepted, c.Correct) {
			c.Accepted = append([]string{c.Correct}, c.Accepted...)
		}
	}
	if c.Passage != nil && strings.TrimSpace(*c.Passage) == "" {
		c.Passage = nil
	}
	return c
}

func validRemix(c RemixContent, q Question) bool {
	if strings.TrimSpace(c.Stem) == "" || c.Correct == "" {
		return false
	}
	if q.Type == "mcq" {
		if len(c.Choices) != 4 {
			return false
		}
		if _, ok := c.Choices[c.Correct]; !ok {
			return false
		}
		seen := map[string]bool{}
		for _, v := range c.Choices {
			v = strings.TrimSpace(strings.ToLower(v))
			if v == "" || seen[v] {
				return false // two choices the same
			}
			seen[v] = true
		}
	}
	return true
}

// remixQuestion is a remix as a question (for a model, and for grading).
func remixQuestion(c RemixContent, from Question, id string) Question {
	key := c.Correct
	pq := practice.PackageQuestion{
		ID: from.ID, Version: from.Version, Type: from.Type, Passage: c.Passage, Stem: c.Stem, Choices: c.Choices,
		Key: &key, Accepted: c.Accepted, Explanation: c.Explanation, Domain: from.Domain, Skill: from.Skill,
		Difficulty: from.Difficulty,
	}
	return Question{PackageQuestion: pq, Subject: from.Subject, RemixID: id}
}

func remixView(row tutordb.TutorRemix, from Question, seen *tutordb.TutorRemixSeen) (RemixView, error) {
	var c RemixContent
	if err := json.Unmarshal(row.Content, &c); err != nil {
		return RemixView{}, err
	}
	v := RemixView{
		ID: uuidString(row.ID), From: uuidString(row.QuestionID), Type: from.Type, Passage: c.Passage, Stem: c.Stem,
		Choices: c.Choices, Domain: from.Domain, Skill: from.Skill, Level: row.Level,
	}
	if v.Choices == nil {
		v.Choices = map[string]string{}
	}
	if seen != nil && seen.Answer.Valid {
		v.Answered = &RemixChecked{Answer: seen.Answer.String, Correct: seen.Correct.Bool, Key: c.Correct, Accepted: nonNil(c.Accepted), Explanation: c.Explanation}
	}
	return v, nil
}

// loadRemix is a remix the student was given, with the question it came from.
func (s *Service) loadRemix(ctx context.Context, who Who, id string) (tutordb.TutorRemix, Question, *tutordb.TutorRemixSeen, error) {
	rid, ok := parseUUID(id)
	if !ok {
		return tutordb.TutorRemix{}, Question{}, nil, ErrNotFound
	}
	if !who.Enrolled {
		return tutordb.TutorRemix{}, Question{}, nil, ErrNotEnrolled
	}
	db := tutordb.New(s.pool)
	seen, err := db.GetSeen(ctx, tutordb.GetSeenParams{Student: who.Student, RemixID: rid})
	if errors.Is(err, pgx.ErrNoRows) {
		return tutordb.TutorRemix{}, Question{}, nil, ErrNotFound // not one they were given
	}
	if err != nil {
		return tutordb.TutorRemix{}, Question{}, nil, err
	}
	row, err := db.GetRemix(ctx, rid)
	if err != nil {
		return tutordb.TutorRemix{}, Question{}, nil, err
	}
	from, err := s.question(ctx, uuidString(row.QuestionID))
	if err != nil {
		return tutordb.TutorRemix{}, Question{}, nil, err
	}
	return row, from, &seen, nil
}

// GetRemix shows a remix the student was given (answered or not).
func (s *Service) GetRemix(ctx context.Context, who Who, id string) (RemixView, error) {
	row, from, seen, err := s.loadRemix(ctx, who, id)
	if err != nil {
		return RemixView{}, err
	}
	return remixView(row, from, seen)
}

// CheckRemix grades a remix's answer (once) and gives its key and explanation.
func (s *Service) CheckRemix(ctx context.Context, who Who, id, answer string) (RemixView, error) {
	answer = strings.TrimSpace(answer)
	if answer == "" || len(answer) > 32 {
		return RemixView{}, ErrInvalidMessage
	}
	row, from, seen, err := s.loadRemix(ctx, who, id)
	if err != nil {
		return RemixView{}, err
	}
	if !seen.Answer.Valid {
		var c RemixContent
		if err := json.Unmarshal(row.Content, &c); err != nil {
			return RemixView{}, err
		}
		correct := remixQuestion(c, from, id).Correct(answer)
		if err := tutordb.New(s.pool).AnswerRemix(ctx, tutordb.AnswerRemixParams{Student: who.Student, RemixID: row.ID, Answer: text(answer), Correct: boolean(correct)}); err != nil {
			return RemixView{}, err
		}
		seen.Answer, seen.Correct = text(answer), boolean(correct)
	}
	return remixView(row, from, seen)
}

// remixContext is Mako's context for a remix: full once it is answered.
func (s *Service) remixContext(ctx context.Context, who Who, id string) (Context, error) {
	if err := s.allowed(ctx, who); err != nil {
		return Context{}, err
	}
	row, from, seen, err := s.loadRemix(ctx, who, id)
	if err != nil {
		return Context{}, err
	}
	var c RemixContent
	if err := json.Unmarshal(row.Content, &c); err != nil {
		return Context{}, err
	}
	out := Context{Mode: ModeGuide, Question: remixQuestion(c, from, id)}
	if seen.Answer.Valid {
		out.Mode = ModeFull
		a := seen.Answer.String
		out.Picked = &a
	}
	return out, nil
}

func containsFold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(strings.TrimSpace(x), s) {
			return true
		}
	}
	return false
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
