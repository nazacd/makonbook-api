package tutor

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// Remixes (34.4): a new question on the same skill, for practice once the
// original is done. Each is made once, checked by a blind solve that must
// agree with its key, and kept: the next student gets it from the pool, and
// only a student who has seen them all has a new one made (a few a day).

// RemixDailyLimit is how many new remixes a student may have made a day
// (the pool's are free).
const RemixDailyLimit = 10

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
	Answered *RemixChecked     `json:"answered"` // once answered
}

// RemixChecked is a remix's answer checked.
type RemixChecked struct {
	Answer      string   `json:"answer"`
	Correct     bool     `json:"correct"`
	Key         string   `json:"correct_answer"`
	Accepted    []string `json:"accepted"`
	Explanation string   `json:"explanation"`
}

// remixable: a question without figures (a new one would need a new figure).
func remixable(q Question) bool { return len(q.Figures) == 0 && q.RemixID == "" }

// Remix gives a remix of a question the student is done with.
func (s *Service) Remix(ctx context.Context, who Who, questionID, assessmentID string) (RemixView, error) {
	c, err := s.contextOf(ctx, who, questionID, assessmentID)
	if err != nil {
		return RemixView{}, err
	}
	if c.Mode != ModeFull {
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
	row, err := db.UnseenRemix(ctx, tutordb.UnseenRemixParams{QuestionID: qid, Version: c.Question.Version, Student: who.Student})
	if errors.Is(err, pgx.ErrNoRows) {
		made, err := db.RemixesMadeSince(ctx, tutordb.RemixesMadeSinceParams{Student: int4(who.Student), Since: ts(s.midnight())})
		if err != nil {
			return RemixView{}, err
		}
		if made >= RemixDailyLimit {
			return RemixView{}, ErrLimit
		}
		if err := s.spend(ctx, who.Student, 0); err != nil { // the school's cap
			return RemixView{}, err
		}
		row, err = s.makeRemix(ctx, who, c.Question)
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

// makeRemix writes a remix and keeps it once a blind solve agrees (two tries).
func (s *Service) makeRemix(ctx context.Context, who Who, q Question) (tutordb.TutorRemix, error) {
	for try := 0; try < 2; try++ {
		content, model, err := s.brain.Remix(ctx, q)
		if err != nil {
			return tutordb.TutorRemix{}, err
		}
		content = tidyRemix(content, q)
		if !validRemix(content, q) {
			s.log.Warn("tutor: a remix came out malformed", "question", q.ID)
			continue
		}
		rq := remixQuestion(content, q, "")
		got, err := s.brain.Solve(ctx, rq)
		if err != nil {
			return tutordb.TutorRemix{}, err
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
			QuestionID: mustUUID(q.ID), Version: q.Version, Content: b, Model: model, MadeFor: int4(who.Student),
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
		Choices: c.Choices, Domain: from.Domain, Skill: from.Skill,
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
