package tutor

import (
	"context"
	"errors"
	"testing"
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
	// Out of the day's messages: tutor_limit, nothing asked.
	w.s.DailyLimit = 1
	item.Item = "B1-01-0005"
	if _, _, err := w.s.ExplainCourseItem(ctx, who, item); !errors.Is(err, ErrLimit) || w.b.replies != 1 {
		t.Errorf("past the limit: %v (%d replies)", err, w.b.replies)
	}
	var threads int
	if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM tutor_threads WHERE course_item IS NOT NULL AND question_id IS NULL`).Scan(&threads); err != nil || threads != 1 {
		t.Errorf("threads: %d %v", threads, err)
	}
}
