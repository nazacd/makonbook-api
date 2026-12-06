package tutor

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// brain stands in for Claude, counting what it is asked.
type brain struct {
	mu                       sync.Mutex
	guides, replies, remixes int
	solves                   int
	reply                    string // what Reply says ("" : a nudge)
	stepDone                 bool
	solveWith                string // what Solve answers ("" : the remix's key)
	lastReq                  ReplyRequest
	lastLevel                string // the last remix's level
}

func (b *brain) Guide(_ context.Context, q Question) (Guide, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.guides++
	return Guide{
		Hints: []string{"What is asked?", "Use the rule.", "Set up the equation."},
		Steps: []Step{{Ask: "What is x?", Expect: "x = 2", Explain: "Subtract 3."}, {Ask: "So which choice?", Expect: "B", Explain: "Match 2."}},
		Choices: []ChoiceNote{{Choice: "A", Why: "A: forgot to subtract."}, {Choice: "B", Why: "B: right, x is 2."},
			{Choice: "C", Why: "C: added."}, {Choice: "D", Why: "D: doubled."}, {Choice: "Z", Why: "not a choice"}},
		Solution: "x + 3 = 5, so x = 2: **B**.",
	}, "test-hard", nil
}

func (b *brain) Reply(_ context.Context, r ReplyRequest, onText func(string)) (Reply, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.replies++
	b.lastReq = r
	text := b.reply
	if text == "" {
		text = "Think about what x stands for."
	}
	if onText != nil {
		for _, w := range strings.SplitAfter(text, " ") {
			onText(w)
		}
	}
	return Reply{Text: text, Model: "test-model", In: 100, Out: 20, StepDone: b.stepDone}, nil
}

func (b *brain) Remix(_ context.Context, q Question, level string) (RemixContent, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.remixes++
	b.lastLevel = level
	return RemixContent{Stem: "If y + 4 = 7, what is y?", Choices: map[string]string{"A": "1", "B": "3", "C": "11", "D": "28"}, Correct: "b", Explanation: "y = 3."}, "test-hard", nil
}

func (b *brain) Solve(_ context.Context, q Question) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.solves++
	if b.solveWith != "" {
		return b.solveWith, nil
	}
	return *q.Key, nil
}

type world struct {
	pool  *pgxpool.Pool
	s     *Service
	b     *brain
	q     string // an easy question, no figure
	other string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool := testdb.New(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO offices (id, name) VALUES (1, 'Main');
		INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
		VALUES (11, 1, 'Ali', 'Valiyev', '', '{1}'), (12, 2, 'Bek', 'Aliyev', '', '{1}');`); err != nil {
		t.Fatal(err)
	}
	w := &world{pool: pool, b: &brain{}}
	for i, diff := range []string{"easy", "hard"} {
		var id string
		if err := pool.QueryRow(ctx, `
			INSERT INTO questions (subject, type, content_hash, stem, choices, correct, explanation, domain, skill, difficulty, status, approved_at)
			VALUES ('math', 'mcq', gen_random_uuid()::text, 'If x + 3 = 5, what is x?', '{"A": "1", "B": "2", "C": "8", "D": "15"}', 'B',
			        'Subtract 3 from both sides.', 'Algebra', 'Linear equations', $1, 'approved', now()) RETURNING id::text`, diff).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			w.q = id
		} else {
			w.other = id
		}
	}
	w.s = New(pool, practice.NewService(pool, nil), w.b, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return w
}

// set starts an assessment of the two questions: kind, finished, practice mode.
func (w *world) set(t *testing.T, student int32, kind string, finished bool, mode string) string {
	t.Helper()
	var id string
	var practiceJSON *string
	lesson := "gen_random_uuid()::text"
	var hw any
	if kind == "practice" {
		p := `{"mode": "` + mode + `", "title": "Set"}`
		practiceJSON = &p
		lesson = "NULL"
	}
	if kind == "homework" {
		hw = 0
	}
	if kind == "practice" && !finished { // one open practice set at a time
		if _, err := w.pool.Exec(context.Background(), `UPDATE roadmap_assessments SET finished_at = now(), correct = 0, total = 2, percent = 0
			WHERE student_client_id = $1 AND kind = 'practice' AND finished_at IS NULL`, student); err != nil {
			t.Fatal(err)
		}
	}
	sql := `INSERT INTO roadmap_assessments (student_client_id, roadmap_id, lesson_id, kind, homework_index, question_ids, practice, finished_at, correct, total, percent)
		VALUES ($1, 'r1', ` + lesson + `, $2, $3, ARRAY[$4::uuid, $5::uuid], $6::jsonb,
		        CASE WHEN $7 THEN now() END, CASE WHEN $7 THEN 1 END, CASE WHEN $7 THEN 2 END, CASE WHEN $7 THEN 50 END)
		RETURNING id::text`
	if err := w.pool.QueryRow(context.Background(), sql, student, kind, hw, w.q, w.other, practiceJSON, finished).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

var ali = Who{Student: 11, Enrolled: true}

// How far Mako may go, by where the question is.
func TestPolicy(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.s.Open(ctx, Who{Student: 11}, w.q, ""); !errors.Is(err, ErrNotEnrolled) {
		t.Errorf("a free account: %v", err)
	}
	cases := []struct {
		name     string
		kind     string
		finished bool
		mode     string
		want     string
	}{
		{"open homework", "homework", false, "", ModeGuide},
		{"finished homework", "homework", true, "", ModeFull},
		{"open level check", "level_check", false, "", ModeGuide},
		{"a rush", "practice", false, "rush", ModeOff},
		{"own pace, unchecked", "practice", false, "own_pace", ModeGuide},
		{"a finished rush", "practice", true, "rush", ModeFull},
	}
	for _, c := range cases {
		id := w.set(t, 11, c.kind, c.finished, c.mode)
		o, err := w.s.Open(ctx, ali, w.q, id)
		got := o.Mode
		if errors.Is(err, ErrOff) {
			got = ModeOff
		} else if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
		if got != ModeOff && !o.Tools.Remix {
			t.Errorf("%s: no remix offered", c.name)
		}
	}
	// Someone else's set isn't theirs to ask about.
	bek := w.set(t, 12, "homework", true, "")
	if _, err := w.s.Open(ctx, ali, w.q, bek); !errors.Is(err, ErrNotFound) {
		t.Errorf("another's set: %v", err)
	}
	// Checked at one's own pace: full for that question only.
	pace := w.set(t, 11, "practice", false, "own_pace")
	if _, err := w.pool.Exec(ctx, `INSERT INTO question_answers (student_client_id, question_id, assessment_id, answer, correct) VALUES (11, $1, $2, 'B', true)`, w.q, pace); err != nil {
		t.Fatal(err)
	}
	if o, _ := w.s.Open(ctx, ali, w.q, pace); o.Mode != ModeFull || !o.Tools.Remix {
		t.Errorf("checked: %+v", o)
	}
	if o, _ := w.s.Open(ctx, ali, w.other, pace); o.Mode != ModeGuide {
		t.Errorf("the unchecked one beside it: %s", o.Mode)
	}
	// Outside a set: full once answered (above), else guide.
	if o, _ := w.s.Open(ctx, ali, w.q, ""); o.Mode != ModeFull {
		t.Errorf("a question answered before: %s", o.Mode)
	}
	if o, _ := w.s.Open(ctx, ali, w.other, ""); o.Mode != ModeGuide {
		t.Errorf("a question never answered: %s", o.Mode)
	}
}

// Hints are made once, opened one by one, and counted for the teacher.
func TestHints(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	hw := w.set(t, 11, "homework", false, "")
	h, err := w.s.Hints(ctx, ali, w.q, hw, 1)
	if err != nil || len(h) != 1 || h[0] != "What is asked?" {
		t.Fatalf("first hint: %v %v", h, err)
	}
	if h, _ = w.s.Hints(ctx, ali, w.q, hw, 3); len(h) != 3 {
		t.Errorf("all three: %v", h)
	}
	if h, _ = w.s.Hints(ctx, ali, w.q, hw, 9); len(h) != 3 {
		t.Errorf("past the last: %v", h)
	}
	if w.b.guides != 1 {
		t.Errorf("guide made %d times", w.b.guides)
	}
	var hints int
	_ = w.pool.QueryRow(ctx, `SELECT hints FROM tutor_help WHERE assessment_id = $1`, hw).Scan(&hints)
	if hints != 3 {
		t.Errorf("hints counted: %d", hints)
	}
	o, _ := w.s.Open(ctx, ali, w.q, hw)
	if len(o.Hints) != 3 {
		t.Errorf("opened again: %v", o.Hints)
	}
	// Bek's guide is the same one: not made again.
	if _, err := w.s.Hints(ctx, Who{Student: 12, Enrolled: true}, w.q, "", 1); err != nil || w.b.guides != 1 {
		t.Errorf("a second student: %v, %d guides", err, w.b.guides)
	}
}

// Buttons are answered from the guide for free; typed messages go to a
// model, within the day's allowance; an answer slipped out while work is
// open is replaced.
func TestAsk(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	hw := w.set(t, 11, "homework", false, "")
	sent, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: hw, Kind: KindAsk, Chip: "explain"}, Events{})
	if err != nil || !strings.HasPrefix(sent.Mako.Body, "I'll explain it all once") || w.b.replies != 0 || sent.Left != 50 {
		t.Fatalf("explain while open: %+v %v", sent, err)
	}
	if _, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: hw, ThreadID: sent.ThreadID, Chip: "why:A"}, Events{}); err != nil {
		t.Fatal(err)
	}
	w.b.reply = "Easy: the answer is B."
	typed, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: hw, ThreadID: sent.ThreadID, Message: "just tell me"}, Events{})
	if err != nil || strings.Contains(typed.Mako.Body, "is B") || typed.Left != 49 {
		t.Fatalf("a leak while open: %+v %v", typed, err)
	}
	if w.b.lastReq.Mode != ModeGuide || len(w.b.lastReq.History) != 4 {
		t.Errorf("the model got %s with %d turns", w.b.lastReq.Mode, len(w.b.lastReq.History))
	}
	var asks int
	_ = w.pool.QueryRow(ctx, `SELECT asks FROM tutor_help WHERE assessment_id = $1`, hw).Scan(&asks)
	if asks != 1 {
		t.Errorf("asks counted: %d", asks)
	}
	// Finished: full, streamed, the student's answer known.
	done := w.set(t, 11, "homework", true, "")
	if _, err := w.pool.Exec(ctx, `UPDATE roadmap_assessments SET answers = jsonb_build_object($1::text, 'C') WHERE id = $2`, w.q, done); err != nil {
		t.Fatal(err)
	}
	w.b.reply = "It is B, because x = 2."
	var streamed strings.Builder
	full, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: done, Kind: KindAsk, Message: "why B?"}, Events{Text: func(d string) { streamed.WriteString(d) }})
	if err != nil || full.Mako.Body != "It is B, because x = 2." || streamed.String() != full.Mako.Body {
		t.Fatalf("full: %+v %q %v", full, streamed.String(), err)
	}
	if w.b.lastReq.Picked == nil || *w.b.lastReq.Picked != "C" {
		t.Errorf("the student's answer wasn't told: %v", w.b.lastReq.Picked)
	}
	ex, _ := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: done, ThreadID: full.ThreadID, Chip: "explain"}, Events{})
	if ex.Mako.Body != "x + 3 = 5, so x = 2: **B**." {
		t.Errorf("explain when done: %q", ex.Mako.Body)
	}
	// The allowance.
	w.s.DailyLimit = 2
	if _, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: done, ThreadID: full.ThreadID, Message: "more?"}, Events{}); !errors.Is(err, ErrLimit) {
		t.Errorf("past the day's allowance: %v", err)
	}
	if _, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: done, ThreadID: full.ThreadID, Chip: "why:C"}, Events{}); err != nil {
		t.Errorf("a button past the allowance: %v", err)
	}
	th, err := w.s.Thread(ctx, ali, full.ThreadID)
	if err != nil || len(th.Messages) != 6 {
		t.Errorf("thread: %d messages %v", len(th.Messages), err)
	}
	if _, err := w.s.Thread(ctx, Who{Student: 12, Enrolled: true}, full.ThreadID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another's thread: %v", err)
	}
}

// Solve together walks the guide's steps: start and "not sure" are free,
// a typed step is judged by the model.
func TestSolveTogether(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	lc := w.set(t, 11, "level_check", false, "")
	s, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: lc, Kind: KindSolve, Chip: "start"}, Events{})
	if err != nil || !strings.Contains(s.Mako.Body, "What is x?") || s.Step != 0 || s.Steps != 2 {
		t.Fatalf("start: %+v %v", s, err)
	}
	stuck, _ := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: lc, ThreadID: s.ThreadID, Chip: "stuck"}, Events{})
	if stuck.Mako.Body != "Subtract 3. What is x?" || w.b.replies != 0 {
		t.Errorf("not sure: %q", stuck.Mako.Body)
	}
	w.b.stepDone, w.b.reply = true, "Right! So which choice?"
	one, _ := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: lc, ThreadID: s.ThreadID, Message: "x = 2"}, Events{})
	if one.Step != 1 || one.Finished || w.b.lastReq.Kind != KindSolve || w.b.lastReq.Step != 0 {
		t.Errorf("step one: %+v", one)
	}
	w.b.reply = "Well done, now choose your answer."
	two, _ := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: lc, ThreadID: s.ThreadID, Message: "the one with 2"}, Events{})
	if two.Step != 2 || !two.Finished {
		t.Errorf("finished: %+v", two)
	}
	var solved bool
	_ = w.pool.QueryRow(ctx, `SELECT solved_together FROM tutor_help WHERE assessment_id = $1`, lc).Scan(&solved)
	if !solved {
		t.Error("Solve together wasn't counted")
	}
	// A rush: nothing.
	rush := w.set(t, 11, "practice", false, "rush")
	if _, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: rush, Kind: KindSolve, Chip: "start"}, Events{}); !errors.Is(err, ErrOff) {
		t.Errorf("in a rush: %v", err)
	}
}

// Remixes: made once and checked blind, kept for everyone, graded.
func TestRemix(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	rush := w.set(t, 11, "practice", false, "rush")
	if _, err := w.s.Remix(ctx, ali, w.q, rush, ""); !errors.Is(err, ErrOff) {
		t.Errorf("a remix in a rush: %v", err)
	}
	// While the homework is open too: it is a new question, not this one's answer.
	open := w.set(t, 11, "homework", false, "")
	r, err := w.s.Remix(ctx, ali, w.q, open, "")
	if err != nil || r.Stem == "" || len(r.Choices) != 4 || r.Answered != nil || w.b.remixes != 1 || w.b.solves != 1 {
		t.Fatalf("remix: %+v %v", r, err)
	}
	// Bek gets the same one from the pool: nothing made.
	bekDone := w.set(t, 12, "homework", true, "")
	r2, err := w.s.Remix(ctx, Who{Student: 12, Enrolled: true}, w.q, bekDone, "")
	if err != nil || r2.ID != r.ID || w.b.remixes != 1 {
		t.Errorf("from the pool: %+v %v (%d made)", r2, err, w.b.remixes)
	}
	// Ali has seen it, and has had his one new remix for 15 days.
	done := w.set(t, 11, "homework", true, "")
	_, err = w.s.Remix(ctx, ali, w.q, done, "")
	var limit *RemixLimitError
	if !errors.As(err, &limit) || !errors.Is(err, ErrRemixLimit) || w.b.remixes != 1 {
		t.Fatalf("a second new remix within 15 days: %v (%d made)", err, w.b.remixes)
	}
	if wait := time.Until(limit.Next); wait < 15*24*time.Hour-time.Minute || wait > 15*24*time.Hour+time.Minute {
		t.Errorf("the next new remix in %s", wait)
	}
	// Fifteen days on: a new one.
	later := time.Now().Add(15*24*time.Hour + time.Hour)
	w.s.now = func() time.Time { return later }
	r3, _ := w.s.Remix(ctx, ali, w.q, done, "")
	if r3.ID == r.ID || w.b.remixes != 2 {
		t.Errorf("a new one for Ali: %s, %d made", r3.ID, w.b.remixes)
	}
	w.s.RemixLimit = 0 // no cap, for the failed tries below
	// Ask Mako about a remix: guide until answered, full after.
	w.b.reply = "The answer is B."
	before, _ := w.s.Send(ctx, ali, SendInput{RemixID: r.ID, Kind: KindAsk, Message: "answer?"}, Events{})
	if strings.Contains(before.Mako.Body, "is B") {
		t.Errorf("a remix's answer before it was answered: %q", before.Mako.Body)
	}
	c, err := w.s.CheckRemix(ctx, ali, r.ID, "b")
	if err != nil || c.Answered == nil || !c.Answered.Correct || c.Answered.Key != "B" || c.Answered.Explanation != "y = 3." {
		t.Fatalf("check: %+v %v", c, err)
	}
	again, _ := w.s.CheckRemix(ctx, ali, r.ID, "A")
	if again.Answered.Answer != "b" {
		t.Errorf("checked twice: %+v", again.Answered)
	}
	after, _ := w.s.Send(ctx, ali, SendInput{RemixID: r.ID, Kind: KindAsk, Chip: "explain"}, Events{})
	if after.Mako.Body != "y = 3." {
		t.Errorf("explain a remix: %q", after.Mako.Body)
	}
	if _, err := w.s.CheckRemix(ctx, Who{Student: 12, Enrolled: true}, r3.ID, "B"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a remix not given to them: %v", err)
	}
	// A blind solve that disagrees: two tries, then it fails; three failed
	// tries a day, then no more until tomorrow.
	w.b.solveWith = "D"
	for i := range RemixFailsADay {
		if _, err := w.s.Remix(ctx, ali, w.q, done, ""); !errors.Is(err, ErrRemixFailed) {
			t.Errorf("a disagreeing solve %d: %v", i, err)
		}
	}
	if _, err := w.s.Remix(ctx, ali, w.q, done, ""); !errors.As(err, &limit) || !limit.Next.Equal(w.s.midnight().Add(24*time.Hour)) {
		t.Errorf("after %d failed tries: %v", RemixFailsADay, err)
	}
	if w.b.remixes != 2+2*RemixFailsADay {
		t.Errorf("remixes written: %d", w.b.remixes)
	}
	var kept, tries int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM tutor_remixes`).Scan(&kept)
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM tutor_remix_tries`).Scan(&tries)
	if kept != 2 || tries != 2+RemixFailsADay {
		t.Errorf("remixes kept: %d, tries: %d", kept, tries)
	}
}

// A remix's level: each kept apart in the pool; the demo student has no
// allowance of any kind and isn't counted.
func TestRemixLevelsAndDemo(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	done := w.set(t, 11, "homework", true, "")
	if _, err := w.s.Remix(ctx, ali, w.q, done, "hardest"); !errors.Is(err, ErrInvalidLevel) {
		t.Errorf("an unknown level: %v", err)
	}
	harder, err := w.s.Remix(ctx, ali, w.q, done, LevelHarder)
	if err != nil || harder.Level != LevelHarder || w.b.lastLevel != LevelHarder || w.b.remixes != 1 {
		t.Fatalf("a harder remix: %+v %v (%q, %d made)", harder, err, w.b.lastLevel, w.b.remixes)
	}
	bek := Who{Student: 12, Enrolled: true}
	bekDone := w.set(t, 12, "homework", true, "")
	if r, err := w.s.Remix(ctx, bek, w.q, bekDone, LevelHarder); err != nil || r.ID != harder.ID || w.b.remixes != 1 {
		t.Errorf("the harder one from the pool: %+v %v", r, err)
	}
	if r, err := w.s.Remix(ctx, bek, w.q, bekDone, LevelEasier); err != nil || r.ID == harder.ID || r.Level != LevelEasier || w.b.remixes != 2 {
		t.Errorf("an easier one is its own: %+v %v", r, err)
	}

	// The demo student.
	if _, err := w.pool.Exec(ctx, `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
		VALUES (-1, 99, 'Demo', 'Student', '', '{1}')`); err != nil {
		t.Fatal(err)
	}
	demo := Who{Student: -1, Enrolled: true, Unlimited: true}
	demoDone := w.set(t, -1, "homework", true, "")
	w.s.DailyLimit, w.s.SchoolLimit = 1, 1
	for i := range 3 {
		if _, err := w.s.Send(ctx, demo, SendInput{QuestionID: w.q, AssessmentID: demoDone, Kind: KindAsk, Message: "and why?"}, Events{}); err != nil {
			t.Fatalf("the demo's typed message %d: %v", i, err)
		}
	}
	if left, _ := w.s.Left(ctx, demo); left != 1 {
		t.Errorf("the demo's allowance: %d", left)
	}
	var counted int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM tutor_messages m JOIN tutor_threads t ON t.id = m.thread_id WHERE t.student_client_id = -1 AND m.counted`).Scan(&counted)
	if counted != 0 {
		t.Errorf("the demo's messages counted: %d", counted)
	}
	for _, level := range []string{LevelSame, LevelSame, LevelSame} {
		if _, err := w.s.Remix(ctx, demo, w.q, demoDone, level); err != nil {
			t.Fatalf("the demo's remixes: %v", err)
		}
	}
	// Everyone else still has the school's cap (the demo didn't use it).
	if _, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: done, Kind: KindAsk, Message: "and why?"}, Events{}); err != nil {
		t.Errorf("Ali after the demo: %v", err)
	}
	if _, err := w.s.Send(ctx, ali, SendInput{QuestionID: w.q, AssessmentID: done, Kind: KindAsk, Message: "once more?"}, Events{}); !errors.Is(err, ErrLimit) {
		t.Errorf("Ali's second, past his allowance: %v", err)
	}
}

func TestLeaks(t *testing.T) {
	key := "B"
	mcq := Question{}
	mcq.Type, mcq.Key, mcq.Choices = "mcq", &key, map[string]string{"A": "1", "B": "15 experiments", "C": "8", "D": "9"}
	for text, want := range map[string]bool{
		"The answer is B.":                     true,
		"So the correct choice is (B).":        true,
		"B is correct here.":                   true,
		"Pick B and move on":                   true,
		"The answer is 15 experiments.":        true,
		"What does B stand for in the graph?":  false,
		"Think about what 3.5 means per step.": false,
	} {
		if got := leaksAnswer(text, mcq); got != want {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	val := "15"
	grid := Question{}
	grid.Type, grid.Key, grid.Accepted = "grid_in", &val, []string{"15"}
	if !leaksAnswer("The answer is 15.", grid) || leaksAnswer("Divide 52.5 by 3.5 to finish.", grid) {
		t.Error("typed answers")
	}
}
