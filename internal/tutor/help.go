package tutor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/tutor/tutordb"
)

// Opened is what the panel needs when it opens on a question.
type Opened struct {
	Mode string `json:"mode"` // guide, full (off answers 403 tutor_off)
	// Tools Mako offers here.
	Tools Tools `json:"tools"`
	// Left and Limit: typed messages left today, of how many.
	Left  int `json:"left"`
	Limit int `json:"limit"`
	// Hints already opened in this set (shown again), and how many there are.
	Hints      []string `json:"hints"`
	HintsTotal int      `json:"hints_total"`
	// Threads: the student's earlier conversations about it, newest first.
	Threads []ThreadSummary `json:"threads"`
}

// Tools Mako offers on a question.
type Tools struct {
	Hint  bool `json:"hint"`
	Ask   bool `json:"ask"`
	Solve bool `json:"solve"`
	Remix bool `json:"remix"`
}

// ThreadSummary is an earlier conversation.
type ThreadSummary struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Messages  int       `json:"messages"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Message is one message of a conversation.
type Message struct {
	ID        int64     `json:"id"`
	Role      string    `json:"role"` // student, mako
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	// Reported: Mako's answer, and the student reported it (spec 45.5).
	Reported bool `json:"reported"`
}

// Thread is a conversation, with where Solve together stands.
type Thread struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	Step     int       `json:"step"`
	Steps    int       `json:"steps"`
	Finished bool      `json:"finished"`
	Messages []Message `json:"messages"`
}

// Open says what Mako can do on a question here, with what was already said.
func (s *Service) Open(ctx context.Context, who Who, questionID, assessmentID string) (Opened, error) {
	c, err := s.contextOf(ctx, who, questionID, assessmentID)
	if err != nil {
		return Opened{}, err
	}
	if !s.On() {
		return Opened{}, ErrUnavailable
	}
	left, err := s.Left(ctx, who)
	if err != nil {
		return Opened{}, err
	}
	out := Opened{
		Mode: c.Mode, Left: left, Limit: s.DailyLimit, Hints: []string{}, Threads: []ThreadSummary{},
		Tools: Tools{Hint: true, Ask: true, Solve: true, Remix: remixable(c.Question)},
	}
	db := tutordb.New(s.pool)
	if c.Assessment.Valid {
		n, err := db.HintsOpened(ctx, tutordb.HintsOpenedParams{AssessmentID: c.Assessment, QuestionID: mustUUID(questionID)})
		if err != nil {
			return Opened{}, err
		}
		if n > 0 {
			g, err := s.guide(ctx, c.Question)
			if err != nil {
				return Opened{}, err
			}
			out.Hints = g.Hints[:min(int(n), len(g.Hints))]
		}
	}
	out.HintsTotal = 3
	rows, err := db.ThreadsFor(ctx, tutordb.ThreadsForParams{Student: who.Student, QuestionID: mustUUID(questionID)})
	if err != nil {
		return Opened{}, err
	}
	for _, r := range rows {
		out.Threads = append(out.Threads, ThreadSummary{ID: uuidString(r.ID), Kind: r.Mode, Messages: int(r.Messages), UpdatedAt: r.UpdatedAt.Time})
	}
	return out, nil
}

// Hints opens the hints up to n (1 to 3) and gives them all; opened while a
// set is open, they are kept (shown again) and, in homework or a level
// check, counted for the teacher.
func (s *Service) Hints(ctx context.Context, who Who, questionID, assessmentID string, n int) ([]string, error) {
	c, err := s.contextOf(ctx, who, questionID, assessmentID)
	if err != nil {
		return nil, err
	}
	g, err := s.guide(ctx, c.Question)
	if err != nil {
		return nil, err
	}
	n = max(1, min(n, len(g.Hints)))
	if c.Assessment.Valid && c.Mode == ModeGuide {
		db := tutordb.New(s.pool)
		had, err := db.HintsOpened(ctx, tutordb.HintsOpenedParams{AssessmentID: c.Assessment, QuestionID: mustUUID(questionID)})
		if err != nil {
			return nil, err
		}
		if more := n - int(had); more > 0 {
			if err := db.AddHelp(ctx, tutordb.AddHelpParams{AssessmentID: c.Assessment, QuestionID: mustUUID(questionID), Student: who.Student, Hints: int16(more)}); err != nil { //nolint:gosec // at most 3
				return nil, err
			}
		}
	}
	return g.Hints[:n], nil
}

// Thread gives a conversation's messages.
func (s *Service) Thread(ctx context.Context, who Who, id string) (Thread, error) {
	tid, ok := parseUUID(id)
	if !ok {
		return Thread{}, ErrNotFound
	}
	db := tutordb.New(s.pool)
	t, err := db.GetThread(ctx, tutordb.GetThreadParams{ID: tid, Student: who.Student})
	if errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, ErrNotFound
	}
	if err != nil {
		return Thread{}, err
	}
	out, err := s.threadOut(ctx, t)
	if err != nil {
		return Thread{}, err
	}
	return out, s.markReported(ctx, who, out.Messages)
}

func (s *Service) threadOut(ctx context.Context, t tutordb.TutorThread) (Thread, error) {
	rows, err := tutordb.New(s.pool).ThreadMessages(ctx, t.ID)
	if err != nil {
		return Thread{}, err
	}
	out := Thread{ID: uuidString(t.ID), Kind: t.Mode, Step: int(t.Step), Messages: make([]Message, 0, len(rows))}
	for _, r := range rows {
		out.Messages = append(out.Messages, Message{ID: r.ID, Role: r.Role, Body: r.Body, CreatedAt: r.CreatedAt.Time})
	}
	if t.Mode == KindSolve && !t.RemixID.Valid {
		if q, err := s.question(ctx, uuidString(t.QuestionID)); err == nil {
			if g, err := s.guide(ctx, q); err == nil {
				out.Steps = len(g.Steps)
				out.Finished = out.Step >= out.Steps
			}
		}
	}
	return out, nil
}

// SendInput is a message to Mako: typed (Message), or a button (Chip:
// explain, why:<letter>, start, stuck), which costs nothing.
type SendInput struct {
	QuestionID   string `json:"question_id"`
	AssessmentID string `json:"assessment_id"`
	RemixID      string `json:"remix_id"`
	ThreadID     string `json:"thread_id"`
	Kind         string `json:"kind"` // ask or solve: a new conversation's
	Message      string `json:"message"`
	Chip         string `json:"chip"`
	// Picked: what the student answered, when the work is on their device
	// (a mock test's review); told to Mako only once he may explain fully.
	Picked string `json:"picked"`
}

// Sent is Mako's answer and where things stand.
type Sent struct {
	ThreadID string  `json:"thread_id"`
	Student  Message `json:"student"`
	Mako     Message `json:"mako"`
	Left     int     `json:"left"`
	Step     int     `json:"step"`
	Steps    int     `json:"steps"`
	Finished bool    `json:"finished"`
}

// Events a send streams: the thread at once, then Mako's words as they come.
type Events struct {
	Thread func(id string)
	Text   func(delta string)
}

// Send answers a message on a question (or a remix).
func (s *Service) Send(ctx context.Context, who Who, in SendInput, ev Events) (Sent, error) {
	in.Message = strings.TrimSpace(in.Message)
	if in.Chip == "" && (in.Message == "" || utf8.RuneCountInString(in.Message) > 600) {
		return Sent{}, ErrInvalidMessage
	}
	if !s.On() {
		return Sent{}, ErrUnavailable
	}
	var c Context
	var err error
	if in.RemixID != "" {
		c, err = s.remixContext(ctx, who, in.RemixID)
	} else {
		c, err = s.contextOf(ctx, who, in.QuestionID, in.AssessmentID)
	}
	if err != nil {
		return Sent{}, err
	}
	if c.Picked == nil && c.Mode == ModeFull && strings.TrimSpace(in.Picked) != "" && len(in.Picked) <= 32 {
		p := strings.TrimSpace(in.Picked)
		c.Picked = &p
	}
	db := tutordb.New(s.pool)
	thread, err := s.threadFor(ctx, who, c, in)
	if err != nil {
		return Sent{}, err
	}
	if ev.Thread != nil {
		ev.Thread(uuidString(thread.ID))
	}
	var g Guide
	if !thread.RemixID.Valid {
		if g, err = s.guide(ctx, c.Question); err != nil {
			return Sent{}, err
		}
	}
	history, err := db.ThreadMessages(ctx, thread.ID)
	if err != nil {
		return Sent{}, err
	}
	step := int(thread.Step)

	// The student's side, as it reads in the conversation, and Mako's answer.
	said, reply, counted, err := s.answer(ctx, who, c, g, thread, step, history, in, ev)
	if err != nil {
		return Sent{}, err
	}
	if reply.StepDone {
		step++
	}
	if in.Chip == "start" && thread.Mode == KindSolve {
		step = 0
	}
	// One without limits isn't counted against anyone's allowance (the school's either).
	stu, err := db.InsertMessage(ctx, tutordb.InsertMessageParams{ThreadID: thread.ID, Role: "student", Body: said, Counted: counted && !who.Unlimited})
	if err != nil {
		return Sent{}, err
	}
	mako, err := db.InsertMessage(ctx, tutordb.InsertMessageParams{
		ThreadID: thread.ID, Role: "mako", Body: reply.Text, Model: reply.Model,
		TokensIn: int32(min(reply.In, 1<<30)), TokensOut: int32(min(reply.Out, 1<<30)), //nolint:gosec // capped
	})
	if err != nil {
		return Sent{}, err
	}
	if err := db.TouchThread(ctx, tutordb.TouchThreadParams{ID: thread.ID, Step: int16(min(step, 99))}); err != nil { //nolint:gosec // capped
		return Sent{}, err
	}
	// What the teacher sees: a question asked, Solve together used, while
	// the work was open (a review afterwards isn't the work).
	if c.Counted && c.Assessment.Valid && c.Mode == ModeGuide && (counted || in.Chip == "start") {
		p := tutordb.AddHelpParams{AssessmentID: c.Assessment, QuestionID: mustUUID(in.QuestionID), Student: who.Student}
		if counted {
			p.Asks = 1
		}
		p.Solved = thread.Mode == KindSolve
		if err := db.AddHelp(ctx, p); err != nil {
			return Sent{}, err
		}
	}
	left, err := s.Left(ctx, who)
	if err != nil {
		return Sent{}, err
	}
	out := Sent{
		ThreadID: uuidString(thread.ID), Left: left, Step: step, Steps: len(g.Steps),
		Student: Message{ID: stu.ID, Role: "student", Body: said, CreatedAt: stu.CreatedAt.Time},
		Mako:    Message{ID: mako.ID, Role: "mako", Body: reply.Text, CreatedAt: mako.CreatedAt.Time},
	}
	out.Finished = thread.Mode == KindSolve && len(g.Steps) > 0 && step >= len(g.Steps)
	return out, nil
}

// threadFor is the conversation a message belongs to: the one named, or a new one.
func (s *Service) threadFor(ctx context.Context, who Who, c Context, in SendInput) (tutordb.TutorThread, error) {
	db := tutordb.New(s.pool)
	if in.ThreadID != "" {
		tid, ok := parseUUID(in.ThreadID)
		if !ok {
			return tutordb.TutorThread{}, ErrNotFound
		}
		t, err := db.GetThread(ctx, tutordb.GetThreadParams{ID: tid, Student: who.Student})
		if errors.Is(err, pgx.ErrNoRows) {
			return t, ErrNotFound
		}
		if err != nil {
			return t, err
		}
		if uuidString(t.QuestionID) != c.Question.ID || uuidString(t.RemixID) != c.Question.RemixID {
			return t, ErrNotFound
		}
		return t, nil
	}
	kind := in.Kind
	if kind != KindSolve || c.Question.RemixID != "" {
		kind = KindAsk
	}
	p := tutordb.InsertThreadParams{Student: who.Student, QuestionID: mustUUID(c.Question.ID), Mode: kind, AssessmentID: c.Assessment}
	if c.Question.RemixID != "" {
		p.RemixID = mustUUID(c.Question.RemixID)
	}
	return db.InsertThread(ctx, p)
}

// answer works out Mako's reply: from the guide for a button, from a model
// for what was typed. counted: the message used the day's allowance.
func (s *Service) answer(ctx context.Context, who Who, c Context, g Guide, t tutordb.TutorThread, step int, history []tutordb.TutorMessage, in SendInput, ev Events) (string, Reply, bool, error) {
	free := func(said, text string) (string, Reply, bool, error) {
		return said, Reply{Text: text}, false, nil
	}
	switch chip := in.Chip; {
	case chip == "explain":
		if c.Mode != ModeFull {
			return free("Explain this question", "I'll explain it all once you've answered it. For now, here's a nudge: "+first(g.Hints))
		}
		if c.Question.RemixID != "" {
			return free("Explain this question", c.Question.Explanation)
		}
		return free("Explain this question", g.Solution)
	case strings.HasPrefix(chip, "why:"):
		letter := strings.ToUpper(strings.TrimPrefix(chip, "why:"))
		said := "Why not " + letter + "?"
		if c.Mode != ModeFull {
			return free(said, "I can't say which choices are right or wrong while this is open. Try this: "+first(g.Hints))
		}
		for _, n := range g.Choices {
			if n.Choice == letter {
				if c.Question.Key != nil && strings.EqualFold(*c.Question.Key, letter) {
					said = "Why " + letter + "?"
				}
				return free(said, n.Why)
			}
		}
		return "", Reply{}, false, ErrInvalidMessage
	case chip == "start":
		if t.Mode != KindSolve || len(g.Steps) == 0 {
			return "", Reply{}, false, ErrInvalidMessage
		}
		return free("Let's solve it together", "Let's do it step by step. "+g.Steps[0].Ask)
	case chip == "stuck":
		if t.Mode != KindSolve || step >= len(g.Steps) {
			return "", Reply{}, false, ErrInvalidMessage
		}
		st := g.Steps[step]
		return free("I'm not sure", st.Explain+" "+st.Ask)
	case chip != "":
		return "", Reply{}, false, ErrInvalidMessage
	}
	// Typed: a model answers, within the day's allowance.
	if err := s.spend(ctx, who, 1); err != nil {
		return "", Reply{}, false, err
	}
	turns := make([]Turn, 0, len(history))
	for _, m := range history {
		turns = append(turns, Turn{Role: m.Role, Body: m.Body})
	}
	req := ReplyRequest{Question: c.Question, Guide: g, Mode: c.Mode, Kind: t.Mode, Step: step, Picked: c.Picked, History: turns, Message: in.Message}
	if t.Mode == KindSolve && step >= len(g.Steps) {
		req.Kind = KindAsk // finished: what follows is ordinary questions
	}
	var onText func(string)
	if req.Kind == KindAsk && c.Mode == ModeFull {
		onText = ev.Text
	}
	// Asked again: making the guide may have taken a minute.
	if err := s.allowed(ctx, who); err != nil {
		return "", Reply{}, false, err
	}
	reply, err := s.brain.Reply(ctx, req, onText)
	if err != nil {
		return "", Reply{}, false, fmt.Errorf("%w: reply: %w", ErrUnavailable, err)
	}
	if err := s.allowed(ctx, who); err != nil { // a no while he was writing: nothing is kept
		return "", Reply{}, false, err
	}
	if c.Mode == ModeGuide && leaksAnswer(reply.Text, c.Question) {
		s.log.Info("tutor: a reply named the answer while work was open; replaced", "question", c.Question.ID)
		reply.Text = "I can't give you the answer while this is open, but here's a nudge: " + first(g.Hints)
		reply.StepDone = false
	}
	return in.Message, reply, true, nil
}

func first(hints []string) string {
	if len(hints) == 0 {
		return "read the question again and underline what it asks for."
	}
	return hints[0]
}

func mustUUID(s string) pgtype.UUID {
	u, _ := parseUUID(s)
	return u
}
