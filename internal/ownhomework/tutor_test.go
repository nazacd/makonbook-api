package ownhomework

import (
	"context"
	"errors"
	"testing"

	"github.com/nazacd/makonbook-api/internal/permissions"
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
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	set := w.ready()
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

// A teacher who doesn't want what they write to go to the AI: nothing is
// uploaded or sent, also of a reading under way, and Mako leaves their
// questions alone. Everything else works.
func TestNoAI(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set := w.ready()
	say := func(allowed bool) {
		t.Helper()
		if err := permissions.SetAI(t.Context(), w.pool, "teacher", 10, allowed); err != nil {
			t.Fatal(err)
		}
	}
	file := madeUp(900, 3)
	w.do(200, "POST", base+"/uploads", w.teacher, body{"key": key(7), "size": len(file), "subject": "math"})
	_, waiting := w.upload(w.teacher, 8, madeUp(800, 4))
	say(false)
	if l := obj(w.do(200, "GET", base, w.teacher, nil)["import"]); l["on"] != false || l["why_off"] != "ai_not_allowed" {
		t.Errorf("limits: %v", l)
	}
	w.refused(403, "ai_not_allowed", "POST", base+"/uploads", w.teacher, body{"key": key(9), "size": 10, "subject": "math"})
	w.refused(403, "ai_not_allowed", "PUT", base+"/uploads/"+key(7)+"/parts/0", w.teacher, file)
	w.do(200, "POST", base+"/uploads", w.other, body{"key": key(9), "size": 10, "subject": "math"}) // not asked is no no

	// What waited is not sent; allowed again, it goes on.
	reads := w.reader.reads
	w.work()
	id := waiting["id"].(string)
	x := w.do(200, "GET", base+"/sets/"+id, w.teacher, nil)
	if p := obj(x["problem"]); p["code"] != "ai_not_allowed" || p["can_retry"] != true || w.reader.reads != reads {
		t.Fatalf("a reading under way: %v, %d reads", x, w.reader.reads-reads)
	}
	w.refused(403, "ai_not_allowed", "POST", base+"/sets/"+id+"/retry", w.teacher, nil)

	// The saved set is given as ever; Mako is off for it.
	w.do(200, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": set, "group_ids": []int{100}})
	q := w.questions(set)[0]["id"].(string)
	work := w.do(200, "POST", "/v1/me/assignments/"+value[string](w, `SELECT id::text FROM assignments`)+"/start", w.s1, nil)["id"].(string)
	b := &brain{}
	mako := tutor.New(w.pool, practice.NewService(w.pool, nil).WithOwn(Bank{S: w.svc}), b, tashkent, nil)
	if _, err := mako.Hints(t.Context(), tutor.Who{Student: 1, Enrolled: true}, q, work, 1); !errors.Is(err, tutor.ErrOff) || b.guides != 0 {
		t.Errorf("Mako: %v, %d guides", err, b.guides)
	}

	say(true)
	w.do(200, "POST", base+"/sets/"+id+"/retry", w.teacher, nil)
	w.work()
	if x := w.do(200, "GET", base+"/sets/"+id, w.teacher, nil); x["state"] != "check" {
		t.Errorf("allowed again: %v", x)
	}
	if _, err := mako.Hints(t.Context(), tutor.Who{Student: 1, Enrolled: true}, q, work, 1); err != nil {
		t.Errorf("Mako again: %v", err)
	}

	// A no while the questions are solved ends it there.
	w.reader.onSolve = func() { say(false) }
	_, late := w.upload(w.teacher, 9, madeUp(700, 5))
	w.work()
	if x := w.do(200, "GET", base+"/sets/"+late["id"].(string), w.teacher, nil); obj(x["problem"])["code"] != "ai_not_allowed" {
		t.Errorf("a no in the middle: %v", x)
	}
}
