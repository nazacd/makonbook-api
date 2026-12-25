// Package tutor is Mako the tutor (spec 34): help on a question for SAT
// MAKON's enrolled students, from Claude. Mako gives hints from gentle to
// strong, solves a question together with the student one small step at a
// time, answers what they ask, and remixes a question into a new one on the
// same skill.
//
// What costs nothing to give again is made once per question and kept: the
// guide (the hints, the steps of Solve together, why each choice is right or
// wrong, a worked solution) and the remixes (each checked by a blind solve).
// The buttons are answered from those; only what a student types reaches a
// model, routed by the question's difficulty (easy to the cheaper model), and
// counted against the day's allowance.
//
// While work is being graded (homework and level checks still open, a
// question of a practice set not checked yet) Mako holds the answer back; in
// a timed set, an exam or a competition he isn't there at all; once the work
// is over, he helps fully. Teachers see only counts: hints opened and
// questions asked per question, never the words.
package tutor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/permissions"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// Errors (see the handler for their codes).
var (
	ErrNotEnrolled    = errors.New("tutor: Mako helps SAT MAKON's students")
	ErrOff            = errors.New("tutor: Mako isn't here while this is taken")
	ErrNotFound       = errors.New("tutor: not found")
	ErrLimit          = errors.New("tutor: the day's questions are used up")
	ErrBusy           = errors.New("tutor: Mako is busy today")
	ErrUnavailable    = errors.New("tutor: Mako isn't set up")
	ErrNotRemixable   = errors.New("tutor: this question can't be remixed")
	ErrRemixFailed    = errors.New("tutor: the remix didn't come out right")
	ErrInvalidMessage = errors.New("tutor: a message of 1 to 600 characters")
	ErrRemixLimit     = errors.New("tutor: the student's new remixes are used up for now")
	ErrInvalidLevel   = errors.New("tutor: a remix's difficulty is easier, same or harder")
	ErrTooManyReports = errors.New("tutor: many answers reported today")
)

// RemixLimitError says when the student may have a new remix made again.
type RemixLimitError struct{ Next time.Time }

func (e *RemixLimitError) Error() string { return ErrRemixLimit.Error() }

// Is makes errors.Is(err, ErrRemixLimit) true.
func (e *RemixLimitError) Is(target error) bool { return target == ErrRemixLimit }

// How much Mako may help with a question now.
const (
	// ModeOff: a timed set, an exam, a competition being played.
	ModeOff = "off"
	// ModeGuide: graded work still open, or a question not checked yet:
	// hints, questions answered and Solve together, but never the answer.
	ModeGuide = "guide"
	// ModeFull: the work is over; everything, the answer included.
	ModeFull = "full"
)

// Kinds of conversation.
const (
	KindAsk   = "ask"
	KindSolve = "solve"
)

// Bank is the question bank as Mako reads it (the practice service).
type Bank interface {
	BankQuestions(ctx context.Context, ids []string) (map[string]practice.PackageQuestion, error)
	// QuestionsByID: the bank's, and teachers' own (spec 46).
	QuestionsByID(ctx context.Context, ids []string) (map[string]practice.PackageQuestion, error)
	FigureLinks(ctx context.Context, keys []string) (map[string]practice.ImageLink, error)
}

// Guide is what Mako knows of a question, made once and kept.
type Guide struct {
	// Hints: three, from gentle to strong; none gives the answer away.
	Hints []string `json:"hints"`
	// Steps: Solve together's script, two to five small steps.
	Steps []Step `json:"steps"`
	// Choices: why each choice is right or wrong (multiple choice).
	Choices []ChoiceNote `json:"choices"`
	// Solution: the worked solution, in Mako's words.
	Solution string `json:"solution"`
}

// Step is one step of Solve together: what Mako asks, what the student
// should arrive at, and what Mako says to someone stuck.
type Step struct {
	Ask     string `json:"ask"`
	Expect  string `json:"expect"`
	Explain string `json:"explain"`
}

// ChoiceNote says why a choice is right or wrong.
type ChoiceNote struct {
	Choice string `json:"choice"`
	Why    string `json:"why"`
}

// Question is a question as Mako sees it: the bank's, with its figures'
// links; or a remix (RemixID set).
type Question struct {
	practice.PackageQuestion
	Subject string
	Images  []string // figure links, in order
	RemixID string
}

// Turn is one message of a conversation.
type Turn struct {
	Role string // student, mako
	Body string
}

// ReplyRequest is what a model is asked to answer.
type ReplyRequest struct {
	Question Question
	Guide    Guide
	Mode     string // guide or full
	Kind     string // ask or solve
	Step     int    // solve: the step being worked on
	Picked   *string
	History  []Turn
	Message  string
}

// Reply is a model's answer.
type Reply struct {
	Text  string
	Model string
	In    int
	Out   int
	// StepDone: in Solve together, the student completed the step.
	StepDone bool
	// Refused: the model declined; Text is a stand-in, not an answer.
	Refused bool
}

// RemixContent is a remixed question with its key and explanation.
type RemixContent struct {
	Passage     *string           `json:"passage"`
	Stem        string            `json:"stem"`
	Choices     map[string]string `json:"choices"`
	Correct     string            `json:"correct"`
	Accepted    []string          `json:"accepted"`
	Explanation string            `json:"explanation"`
}

// Brain asks the models. Claude is the real one; tests use their own.
type Brain interface {
	// Guide makes a question's guide.
	Guide(ctx context.Context, q Question) (Guide, string, error)
	// Reply answers a student's message; onText gets the reply as it is
	// written when the reply streams (ask, full), else nothing until done.
	Reply(ctx context.Context, r ReplyRequest, onText func(string)) (Reply, error)
	// Remix writes a new question on the same skill.
	Remix(ctx context.Context, q Question, level string) (RemixContent, string, error)
	// Solve answers a question blind (to check a remix): a letter, or the value.
	Solve(ctx context.Context, q Question) (string, error)
}

// Who is the student asking.
type Who struct {
	Student  int32
	Enrolled bool
	// Unlimited: no allowance of any kind (the demo student, for the app
	// stores' reviewers and for showing Mako); its messages aren't counted.
	Unlimited bool
}

// Service is Mako.
type Service struct {
	pool  *pgxpool.Pool
	bank  Bank
	brain Brain // nil: Mako isn't set up (no key)
	log   *slog.Logger
	loc   *time.Location
	now   func() time.Time

	// DailyLimit: a student's typed messages a day that a model answers.
	DailyLimit int
	// SchoolLimit: everyone's together, a day (the typed messages' ceiling).
	SchoolLimit int
	// RemixLimit new remixes a student may have made in any RemixDays days
	// (the pool's are free).
	RemixLimit, RemixDays int

	mu     sync.Mutex
	making map[string]chan struct{} // guides being made, by question and version
	// explaining: course exercises being explained, by student and exercise.
	explaining map[string]*explaining
}

// New makes Mako; a nil brain leaves him unset (503 tutor_unavailable).
func New(pool *pgxpool.Pool, bank Bank, brain Brain, loc *time.Location, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if loc == nil {
		loc = time.UTC
	}
	return &Service{pool: pool, bank: bank, brain: brain, log: log, loc: loc, now: time.Now,
		DailyLimit: 50, SchoolLimit: 6000, RemixLimit: 1, RemixDays: 15, making: map[string]chan struct{}{}, explaining: map[string]*explaining{}}
}

// On says whether Mako is set up.
func (s *Service) On() bool { return s != nil && s.brain != nil }

// Policy ----------------------------------------------------------------------

// Context is how Mako may help with a question now, and where it comes from.
type Context struct {
	Mode       string
	Question   Question
	Assessment pgtype.UUID // the set it is in, if any (help counts go there)
	Counted    bool        // the set is graded work a teacher sees (homework, level check)
	Picked     *string     // what the student answered, once it can be told
}

// allowed says no (permissions.ErrAIRefused) to a student who doesn't let the
// AI read what they write (spec 45.1): Mako does nothing for them then, but
// what he told them before stays.
func (s *Service) allowed(ctx context.Context, who Who) error {
	refused, err := permissions.AIRefused(ctx, s.pool, people.KindStudent, who.Student)
	if err != nil {
		return err
	}
	if refused {
		return permissions.ErrAIRefused
	}
	return nil
}

// modeOf decides how far Mako may go for a question of an assessment, or of
// none (a review, the saved questions, the Training Hall).
func (s *Service) contextOf(ctx context.Context, who Who, questionID, assessmentID string) (Context, error) {
	if !who.Enrolled {
		return Context{}, ErrNotEnrolled
	}
	if err := s.allowed(ctx, who); err != nil {
		return Context{}, err
	}
	q, err := s.question(ctx, questionID)
	if err != nil {
		return Context{}, err
	}
	out := Context{Mode: ModeGuide, Question: q}
	db := tutordb.New(s.pool)
	qid, _ := parseUUID(questionID)
	if assessmentID == "" {
		answered, err := db.Answered(ctx, tutordb.AnsweredParams{Student: who.Student, QuestionID: qid})
		if err != nil {
			return Context{}, err
		}
		if q.Own {
			// A teacher's own question is private to the groups that had it:
			// outside their homework only for who has finished it.
			if answered, err = db.AnsweredOwn(ctx, tutordb.AnsweredOwnParams{Student: who.Student, QuestionID: qid}); err != nil {
				return Context{}, err
			}
			if !answered {
				return Context{}, ErrNotFound
			}
		}
		if answered {
			out.Mode = ModeFull
		}
		return out, nil
	}
	aid, ok := parseUUID(assessmentID)
	if !ok {
		return Context{}, ErrNotFound
	}
	a, err := db.AssessmentFor(ctx, tutordb.AssessmentForParams{ID: aid, Student: who.Student})
	if errors.Is(err, pgx.ErrNoRows) {
		return Context{}, ErrNotFound
	}
	if err != nil {
		return Context{}, err
	}
	if !hasUUID(a.QuestionIds, qid) {
		return Context{}, ErrNotFound
	}
	out.Assessment = aid
	finished := a.FinishedAt.Valid
	switch a.Kind {
	case "competition":
		if !finished || !a.CompetitionID.Valid {
			return Context{}, ErrOff
		}
		ended, err := db.CompetitionEnded(ctx, a.CompetitionID)
		if err != nil {
			return Context{}, err
		}
		if !ended {
			return Context{}, ErrOff // the keys stay hidden until it ends
		}
		out.Mode = ModeFull
	case "practice":
		var info struct {
			Mode string `json:"mode"`
		}
		_ = json.Unmarshal(a.Practice, &info)
		switch {
		case finished:
			out.Mode = ModeFull
		case info.Mode != "own_pace":
			return Context{}, ErrOff // Question Rush: against the clock
		default:
			checked, err := db.Checked(ctx, tutordb.CheckedParams{AssessmentID: aid, QuestionID: qid})
			if err != nil {
				return Context{}, err
			}
			if checked {
				out.Mode = ModeFull
			}
		}
	default: // homework, level checks
		out.Counted = true
		if finished {
			out.Mode = ModeFull
		}
	}
	// What the student answered, once Mako may talk about it.
	if out.Mode == ModeFull {
		var answers map[string]*string
		if json.Unmarshal(a.Answers, &answers) == nil {
			if v := answers[questionID]; v != nil && *v != "" {
				out.Picked = v
			}
		}
	}
	return out, nil
}

// question loads a bank question with its figures' links.
func (s *Service) question(ctx context.Context, id string) (Question, error) {
	if _, ok := parseUUID(id); !ok {
		return Question{}, ErrNotFound
	}
	qs, err := s.bank.QuestionsByID(ctx, []string{id})
	if err != nil {
		return Question{}, err
	}
	pq, ok := qs[id]
	if !ok {
		return Question{}, ErrNotFound
	}
	if pq.NoAI {
		return Question{}, ErrOff // its teacher doesn't want what they write to go to the AI
	}
	q := Question{PackageQuestion: pq, Subject: subjectOf(pq)}
	if len(pq.Figures) > 0 {
		keys := make([]string, 0, len(pq.Figures))
		for _, f := range pq.Figures {
			keys = append(keys, f.Key)
		}
		links, err := s.bank.FigureLinks(ctx, keys)
		if err != nil {
			s.log.Warn("tutor: figure links", "err", err)
		}
		for _, k := range keys {
			if l, ok := links[k]; ok {
				q.Images = append(q.Images, l.URL)
			}
		}
	}
	return q, nil
}

// subjectOf: a teacher's own question says it; the bank's math domains, else
// English.
func subjectOf(q practice.PackageQuestion) string {
	if q.Subject != "" {
		return q.Subject
	}
	switch strings.ToLower(q.Domain) {
	case "algebra", "advanced math", "problem-solving and data analysis", "geometry and trigonometry":
		return "math"
	}
	return "english"
}

// Guides ----------------------------------------------------------------------

// guide is a question's guide, made now if it isn't kept yet (once, even if
// several ask at the same moment).
func (s *Service) guide(ctx context.Context, q Question) (Guide, error) {
	qid, _ := parseUUID(q.ID)
	db := tutordb.New(s.pool)
	key := fmt.Sprintf("%s@%d", q.ID, q.Version)
	for {
		row, err := db.GetGuide(ctx, tutordb.GetGuideParams{QuestionID: qid, Version: q.Version})
		if err == nil {
			var g Guide
			if err := json.Unmarshal(row.Guide, &g); err != nil {
				return Guide{}, fmt.Errorf("stored guide: %w", err)
			}
			return g, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return Guide{}, err
		}
		if s.brain == nil {
			return Guide{}, ErrUnavailable
		}
		s.mu.Lock()
		wait, busy := s.making[key]
		if !busy {
			wait = make(chan struct{})
			s.making[key] = wait
		}
		s.mu.Unlock()
		if busy {
			select {
			case <-wait:
				continue // read what the other one kept
			case <-ctx.Done():
				return Guide{}, ctx.Err()
			}
		}
		g, err := s.makeGuide(ctx, q)
		s.mu.Lock()
		delete(s.making, key)
		close(wait)
		s.mu.Unlock()
		return g, err
	}
}

func (s *Service) makeGuide(ctx context.Context, q Question) (Guide, error) {
	g, model, err := s.brain.Guide(ctx, q)
	if err != nil {
		return Guide{}, err
	}
	g = tidyGuide(g, q)
	b, err := json.Marshal(g)
	if err != nil {
		return Guide{}, err
	}
	qid, _ := parseUUID(q.ID)
	if err := tutordb.New(s.pool).PutGuide(ctx, tutordb.PutGuideParams{QuestionID: qid, Version: q.Version, Guide: b, Model: model}); err != nil {
		return Guide{}, err
	}
	return g, nil
}

// tidyGuide keeps a guide in bounds: three hints at most, five steps, one
// note per choice the question has.
func tidyGuide(g Guide, q Question) Guide {
	if len(g.Hints) > 3 {
		g.Hints = g.Hints[:3]
	}
	if len(g.Steps) > 6 {
		g.Steps = g.Steps[:6]
	}
	notes := make([]ChoiceNote, 0, len(g.Choices))
	for _, c := range g.Choices {
		c.Choice = strings.ToUpper(strings.TrimSpace(c.Choice))
		if _, ok := q.Choices[c.Choice]; ok {
			notes = append(notes, c)
		}
	}
	g.Choices = notes
	return g
}

// Prepare makes the guides of the given questions that aren't kept yet, a
// few at a time (warming a set as it starts, so the first hint is quick).
func (s *Service) Prepare(ctx context.Context, ids []string) {
	if !s.On() || len(ids) == 0 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		sem := make(chan struct{}, 3)
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			sem <- struct{}{}
			go func(id string) {
				defer wg.Done()
				defer func() { <-sem }()
				q, err := s.question(ctx, id)
				if err != nil {
					return
				}
				if _, err := s.guide(ctx, q); err != nil && ctx.Err() == nil {
					s.log.Warn("tutor: prepare a guide", "question", id, "err", err)
				}
			}(id)
		}
		wg.Wait()
	}()
}

// The allowance ---------------------------------------------------------------

// midnight is the start of today in school time.
func (s *Service) midnight() time.Time {
	y, m, d := s.now().In(s.loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, s.loc)
}

// Left is how many typed messages a student has left today (all of them,
// always, for one without limits).
func (s *Service) Left(ctx context.Context, who Who) (int, error) {
	if who.Unlimited {
		return s.DailyLimit, nil
	}
	n, err := tutordb.New(s.pool).CountedSince(ctx, tutordb.CountedSinceParams{Student: who.Student, Since: ts(s.midnight())})
	if err != nil {
		return 0, err
	}
	return max(s.DailyLimit-int(n), 0), nil
}

// spend checks a student may send a typed message now.
func (s *Service) spend(ctx context.Context, who Who, cost int) error {
	return s.spendUpTo(ctx, who, cost, s.DailyLimit)
}

// spendUpTo is spend with the day's allowance given.
func (s *Service) spendUpTo(ctx context.Context, who Who, cost, limit int) error {
	if who.Unlimited {
		return nil
	}
	n, err := tutordb.New(s.pool).CountedSince(ctx, tutordb.CountedSinceParams{Student: who.Student, Since: ts(s.midnight())})
	if err != nil {
		return err
	}
	if limit-int(n) < cost {
		return ErrLimit
	}
	all, err := tutordb.New(s.pool).AllCountedSince(ctx, ts(s.midnight()))
	if err != nil {
		return err
	}
	if s.SchoolLimit > 0 && int(all) >= s.SchoolLimit {
		return ErrBusy
	}
	return nil
}

// helpers ---------------------------------------------------------------------

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func parseUUID(s string) (pgtype.UUID, bool) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return pgtype.UUID{}, false
	}
	return u, true
}

func uuidString(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func hasUUID(list []pgtype.UUID, u pgtype.UUID) bool {
	for _, x := range list {
		if x.Bytes == u.Bytes {
			return true
		}
	}
	return false
}

func int4(n int32) pgtype.Int4 { return pgtype.Int4{Int32: n, Valid: true} }

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }

func boolean(b bool) pgtype.Bool { return pgtype.Bool{Bool: b, Valid: true} }
