package tutor

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// A course's exercise (spec 43.1): explained once with the key, the
// lesson's grounding and what the student typed; asked again, the kept
// explanation (free); counted against the day's allowance; never for a
// student who isn't enrolled.
func TestExplainCourseItem(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.b.reply = "You added the numbers twice. 4 + 4 = 8."
	who := Who{Student: 11, Enrolled: true}
	item := CourseItem{Course: "math-foundation-v2", Item: "B1-01-0004", Subject: "math", Lesson: "Lesson 1: Adding",
		Set: "Add.", Problem: `\(4 + 4\)`, Answer: `\(8\)`, Typed: []string{"9"}, Grounding: "Worked example: 1 + 1\nAnswer: 2",
		Difficulty: "easy"}
	if _, _, err := w.s.ExplainCourseItem(ctx, Who{Student: 11}, item); !errors.Is(err, ErrNotEnrolled) {
		t.Fatalf("a free account: %v", err)
	}
	id, text, err := w.s.ExplainCourseItem(ctx, who, item)
	if err != nil || id == "" || text != w.b.reply {
		t.Fatalf("explain: %q %q %v", id, text, err)
	}
	req := w.b.lastReq
	if req.Mode != ModeFull || req.Kind != KindAsk || req.Question.Key == nil || *req.Question.Key != `\(8\)` ||
		req.Question.Explanation != item.Grounding || req.Picked == nil || *req.Picked != "9" || req.Question.Type != "spr" {
		t.Errorf("what Mako was told: %+v", req)
	}
	left, _ := w.s.Left(ctx, who)
	if left != w.s.DailyLimit-1 {
		t.Errorf("the allowance: %d left", left)
	}
	id2, text2, err := w.s.ExplainCourseItem(ctx, who, item)
	if err != nil || id2 != id || text2 != text || w.b.replies != 1 {
		t.Errorf("asked again: %q %q %v (%d replies)", id2, text2, err, w.b.replies)
	}
	if left2, _ := w.s.Left(ctx, who); left2 != left {
		t.Errorf("the kept explanation was counted: %d", left2)
	}
	// A low day's allowance doesn't stretch one homework over days: up to
	// CourseDaily messages, a mistake is still explained (review M5).
	w.s.DailyLimit = 1
	item.Item = "B1-01-0006"
	if _, _, err := w.s.ExplainCourseItem(ctx, who, item); err != nil {
		t.Errorf("a low allowance: %v", err)
	}
	w.b.replies = 1
	if _, err := w.pool.Exec(ctx, `INSERT INTO tutor_messages (thread_id, role, body, counted) SELECT $1::uuid, 'student', 'x', true FROM generate_series(1, $2::int)`, id, CourseDaily); err != nil {
		t.Fatal(err)
	}
	if next := w.s.NextDay(); !next.After(time.Now()) || time.Until(next) > 24*time.Hour {
		t.Errorf("the next day: %s", next)
	}
	// Out of the day's messages: tutor_limit, nothing asked.
	item.Item = "B1-01-0005"
	if _, _, err := w.s.ExplainCourseItem(ctx, who, item); !errors.Is(err, ErrLimit) || w.b.replies != 1 {
		t.Errorf("past the limit: %v (%d replies)", err, w.b.replies)
	}
	var threads int
	if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM tutor_threads WHERE course_item IS NOT NULL AND question_id IS NULL`).Scan(&threads); err != nil || threads != 2 {
		t.Errorf("threads: %d %v", threads, err)
	}
}

// slowBrain answers a course exercise when let go; refuse: he declines.
type slowBrain struct {
	*brain
	gate   chan struct{}
	refuse bool
}

func (b *slowBrain) Reply(ctx context.Context, r ReplyRequest, onText func(string)) (Reply, error) {
	select {
	case <-b.gate:
	case <-ctx.Done():
		return Reply{}, ctx.Err()
	}
	out, err := b.brain.Reply(ctx, r, onText)
	if b.refuse {
		out.Text, out.Refused = refusedText, true
	}
	return out, err
}

// Two taps at once share one call and count once, and the student going away
// doesn't stop it; a refusal isn't kept as an explanation (review L6).
func TestExplainOnce(t *testing.T) {
	w := newWorld(t)
	b := &slowBrain{brain: w.b, gate: make(chan struct{})}
	w.s.brain = b
	who := Who{Student: 11, Enrolled: true}
	item := CourseItem{Course: "math-foundation-v2", Item: "B1-01-0004", Subject: "math", Problem: "4 + 4", Answer: "8"}

	gone, leave := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, _, err := w.s.ExplainCourseItem(gone, who, item); !errors.Is(err, context.Canceled) {
			t.Errorf("the student who left: %v", err)
		}
	}()
	for {
		w.s.mu.Lock()
		n := len(w.s.explaining)
		w.s.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	leave()
	wg.Wait()
	ids := make([]string, 3)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if ids[i], _, err = w.s.ExplainCourseItem(t.Context(), who, item); err != nil {
				t.Errorf("tap %d: %v", i, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(b.gate)
	wg.Wait()
	if ids[0] == "" || ids[0] != ids[1] || ids[1] != ids[2] || w.b.replies != 1 {
		t.Errorf("threads %v after %d calls", ids, w.b.replies)
	}
	if left, _ := w.s.Left(t.Context(), who); left != w.s.DailyLimit-1 {
		t.Errorf("%d left of %d", left, w.s.DailyLimit)
	}

	b.refuse = true
	item.Item = "B1-01-0005"
	if _, _, err := w.s.ExplainCourseItem(t.Context(), who, item); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a refusal: %v", err)
	}
	b.refuse = false
	if _, text, err := w.s.ExplainCourseItem(t.Context(), who, item); err != nil || text == refusedText {
		t.Errorf("after a refusal: %q %v", text, err)
	}
}
