package ownhomework

import (
	"context"
	"errors"
	"testing"

	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/tutor"
)

// brain is Mako's stand-in: it counts the guides it makes.
type brain struct{ guides int }

func (b *brain) Guide(context.Context, tutor.Question) (tutor.Guide, string, error) {
	b.guides++
	return tutor.Guide{Hints: []string{"One.", "Two.", "Three."}, Solution: "So."}, "stand-in", nil
}
func (b *brain) Reply(context.Context, tutor.ReplyRequest, func(string)) (tutor.Reply, error) {
	return tutor.Reply{}, errors.New("not asked here")
}
func (b *brain) Remix(context.Context, tutor.Question, string) (tutor.RemixContent, string, error) {
	return tutor.RemixContent{Stem: "What is 3 + 3?", Choices: map[string]string{"A": "5", "B": "6", "C": "7", "D": "8"}, Correct: "B", Explanation: "Count."}, "stand-in", nil
}
func (b *brain) Solve(context.Context, tutor.Question) (string, error) { return "B", nil }

// Mako helps with a teacher's own question as in any homework, and only the
// students who have it.
func TestMako(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	set := w.ready(1)
	w.do(200, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": set, "group_ids": []int{100}})
	qs := w.questions(set)
	id, four := qs[0]["id"].(string), qs[3]["id"].(string)
	as := value[string](w, `SELECT id::text FROM assignments`)
	work := w.do(200, "POST", "/v1/me/assignments/"+as+"/start", w.s1, nil)["id"].(string)

	b := &brain{}
	mako := tutor.New(w.pool, practice.NewService(w.pool, nil).WithOwn(Bank{S: w.svc}), b, tashkent, nil)
	one, two := tutor.Who{Student: 1, Enrolled: true}, tutor.Who{Student: 2, Enrolled: true}
	if h, err := mako.Hints(ctx, one, id, work, 2); err != nil || len(h) != 2 {
		t.Fatalf("hints: %v %v", h, err)
	}
	if _, err := mako.Hints(ctx, one, id, work, 3); err != nil || b.guides != 1 {
		t.Fatalf("the guide is kept: %d %v", b.guides, err)
	}
	if o, err := mako.Open(ctx, one, id, work); err != nil || o.Mode != tutor.ModeGuide || !o.Tools.Remix {
		t.Errorf("open: %+v %v", o, err)
	}
	if o, err := mako.Open(ctx, one, four, work); err != nil || o.Tools.Remix {
		t.Errorf("no remix of an answer only the marker reads: %+v %v", o, err)
	}
	if v, err := mako.Remix(ctx, one, id, work, ""); err != nil || v.ID == "" {
		t.Errorf("a remix: %+v %v", v, err)
	}
	for name, who := range map[string]tutor.Who{"the student, before it is handed in": one, "another": two} {
		if _, err := mako.Open(ctx, who, id, ""); !errors.Is(err, tutor.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := mako.Open(ctx, two, id, work); !errors.Is(err, tutor.ErrNotFound) {
		t.Errorf("another's work: %v", err)
	}
	w.do(200, "POST", "/v1/me/assessments/"+work+"/submit", w.s1, body{"answers": body{id: "A"}})
	if o, err := mako.Open(ctx, one, id, ""); err != nil || o.Mode != tutor.ModeFull {
		t.Errorf("after: %+v %v", o, err)
	}
	// The teacher sees the hints, as in any homework.
	res := w.do(200, "GET", "/v1/teacher/assignments/"+as+"/results", w.teacher, nil)
	if q := obj(list(res["questions"])[0]); q["hints"] != 3.0 {
		t.Errorf("hints seen: %v", q)
	}
	// Changed, it is a new question to Mako.
	w.do(200, "PATCH", base+"/sets/"+set+"/questions/"+id, w.teacher, body{"stem": "What is 1 + 3?"})
	if _, err := mako.Hints(ctx, one, id, work, 1); err != nil || b.guides != 2 {
		t.Errorf("the new guide: %d %v", b.guides, err)
	}
	// What he keeps goes with the question.
	w.exec(`DELETE FROM assignments`)
	w.do(204, "DELETE", base+"/sets/"+set, w.teacher, nil)
	if n := value[int](w, `SELECT (SELECT count(*) FROM tutor_guides) + (SELECT count(*) FROM tutor_remixes)`); n != 0 {
		t.Errorf("%d kept", n)
	}
}
