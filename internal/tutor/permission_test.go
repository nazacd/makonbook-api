package tutor

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nazacd/makonbook-api/internal/permissions"
)

// pausedBrain runs guide and reply while a guide is made and a reply written.
type pausedBrain struct {
	*brain
	guide, reply func()
}

func (b pausedBrain) Guide(ctx context.Context, q Question) (Guide, string, error) {
	if b.guide != nil {
		b.guide()
	}
	return b.brain.Guide(ctx, q)
}

func (b pausedBrain) Reply(ctx context.Context, r ReplyRequest, onText func(string)) (Reply, error) {
	out, err := b.brain.Reply(ctx, r, onText)
	if b.reply != nil {
		b.reply()
	}
	return out, err
}

// A no said while a question's guide is made is in time: the words aren't
// sent. One said while Mako writes keeps his answer out of the conversation
// (spec 45.1).
func TestNoWhileMakoWorks(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	say := func(allowed bool) func() {
		return func() {
			if err := permissions.SetAI(ctx, w.pool, "student", 11, allowed); err != nil {
				t.Error(err)
			}
		}
	}
	messages := func() (n int) {
		if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM tutor_messages`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	ask := SendInput{QuestionID: w.q, Kind: KindAsk, Message: "What is x?"}

	w.s.brain = pausedBrain{brain: w.b, guide: say(false)}
	if _, err := w.s.Send(ctx, ali, ask, Events{}); !errors.Is(err, permissions.ErrAIRefused) || w.b.replies != 0 || messages() != 0 {
		t.Errorf("a no while the guide is made: %v, %d sent, %d kept", err, w.b.replies, messages())
	}
	say(true)()
	w.s.brain = pausedBrain{brain: w.b, reply: say(false)}
	if _, err := w.s.Send(ctx, ali, ask, Events{}); !errors.Is(err, permissions.ErrAIRefused) || w.b.replies != 1 || messages() != 0 {
		t.Errorf("a no while he writes: %v, %d sent, %d kept", err, w.b.replies, messages())
	}
	// The same for a homework mistake.
	item := CourseItem{Course: "c", Item: "i", Subject: "math", Problem: "1 + 1", Answer: "2"}
	say(true)()
	if _, _, err := w.s.ExplainCourseItem(ctx, ali, item); !errors.Is(err, permissions.ErrAIRefused) || messages() != 0 {
		t.Errorf("a no while he explains: %v, %d kept", err, messages())
	}
}

// The day's limit of reports holds for many sent at once.
func TestReportsAtOnce(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.pool.Exec(ctx, `INSERT INTO tutor_threads (id, student_client_id, question_id, mode) VALUES ('00000000-0000-4000-8000-0000000000c1', 11, $1::uuid, 'ask')`, w.q); err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `INSERT INTO tutor_messages (id, thread_id, role, body) SELECT n, '00000000-0000-4000-8000-0000000000c1', 'mako', 'x' FROM generate_series(1001, 1080) n`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	made := map[string]int{}
	for i := range 80 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, err := w.s.Report(ctx, 11, ReportInput{MessageID: int64(1001 + i), Reason: "wrong"})
			mu.Lock()
			defer mu.Unlock()
			made[fmt.Sprint(created, " ", err)]++
		}()
	}
	wg.Wait()
	if made["true <nil>"] != ReportsADay || made["false "+ErrTooManyReports.Error()] != 80-ReportsADay {
		t.Errorf("80 at once: %v", made)
	}
}
