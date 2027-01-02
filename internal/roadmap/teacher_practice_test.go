package roadmap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// A teacher practises from the bank as a student does (spec 9.7), and none
// of it is a student's: not the one's with the same number, nor in the
// averages, and it earns nothing.
func TestTeacherPractice(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (11, 'Sarvar', 'Karimov', '', false);
		INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (11, 1, 'Ali', 'Valiyev', '', '{}');`); err != nil {
		t.Fatal(err)
	}
	earned := 0
	svc := NewService(pool, practice.NewService(pool, nil), people.NewDirectory(pool))
	svc.xp = func(context.Context, gamification.Event) { earned++ }
	easy := addQuestions(t, pool, "math", "Linear functions", "easy", 6)
	teacher, student := Who{Kind: people.KindTeacher, ID: 11}, Who{Kind: people.KindStudent, ID: 11}
	b := "B" // right (addQuestions)

	set, err := svc.StartPractice(ctx, teacher, PracticeRequest{Subject: "math", QuestionIDs: easy[:2], Mode: ModeOwnPace})
	if err != nil {
		t.Fatal(err)
	}
	if again, err := svc.StartPractice(ctx, teacher, PracticeRequest{Subject: "math", Count: 1}); !errors.Is(err, ErrPracticeOpen) || again.ID != set.ID {
		t.Errorf("one at a time: %v %v", again.ID, err)
	}
	// The student with the same number has none of it, and starts their own.
	if _, err := svc.Assessment(ctx, student, set.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the student opens it: %v", err)
	}
	if err := svc.SaveAnswers(ctx, student, set.ID, Answers{Answers: map[string]*string{easy[0]: &b}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("the student answers it: %v", err)
	}
	if err := svc.DiscardPractice(ctx, student, set.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the student discards it: %v", err)
	}
	theirs, err := svc.StartPractice(ctx, student, PracticeRequest{Subject: "math", QuestionIDs: easy[4:5]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Submit(ctx, teacher, theirs.ID, Answers{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("the teacher hands in the student's: %v", err)
	}

	if c, err := svc.Check(ctx, teacher, set.ID, easy[0], "A", 30); err != nil || c.Correct {
		t.Fatalf("check: %+v %v", c, err)
	}
	done, err := svc.Submit(ctx, teacher, set.ID, Answers{Answers: map[string]*string{easy[1]: &b}})
	if err != nil || done.Result == nil || done.Result.Correct != 1 || done.Result.Total != 2 {
		t.Fatalf("submit: %+v %v", done.Result, err)
	}
	if earned != 0 {
		t.Errorf("a teacher earned %d times", earned)
	}
	for _, id := range easy[2:4] {
		if err := svc.SaveQuestion(ctx, teacher, id, true); err != nil {
			t.Fatal(err)
		}
		if err := svc.SaveQuestion(ctx, teacher, id, true); err != nil { // again: once
			t.Fatal(err)
		}
	}
	if err := svc.SaveQuestion(ctx, teacher, easy[3], false); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		who                          Who
		sets, finished, saved, total int
	}{{teacher, 1, 2, 1, 2}, {student, 1, 0, 0, 0}} {
		sets, err := svc.PracticeSets(ctx, c.who, 10)
		if err != nil || len(sets) != c.sets {
			t.Errorf("%s's sets: %d %v", c.who.Kind, len(sets), err)
		}
		if f, err := svc.FinishedQuestions(ctx, c.who); err != nil || len(f) != c.finished {
			t.Errorf("%s's finished: %d %v", c.who.Kind, len(f), err)
		}
		if s, err := svc.SavedQuestions(ctx, c.who); err != nil || len(s) != c.saved {
			t.Errorf("%s's saved: %d %v", c.who.Kind, len(s), err)
		}
		st, err := svc.Stats(ctx, c.who, time.Now(), time.UTC)
		if err != nil || st.Answers != c.total || st.Saved != c.saved {
			t.Errorf("%s's figures: %d answers, %d saved, %v", c.who.Kind, st.Answers, st.Saved, err)
		}
		// Everyone's averages are the students' alone.
		for _, d := range st.Subjects["math"].Difficulty {
			if d.SiteAccuracy != nil {
				t.Errorf("a teacher's answers are in everyone's average: %+v", d)
			}
		}
	}
	// Handed in by the student, theirs counts for them.
	if _, err := svc.Submit(ctx, student, theirs.ID, Answers{Answers: map[string]*string{easy[4]: &b}}); err != nil || earned != 1 {
		t.Errorf("the student's own: earned %d, %v", earned, err)
	}
	if n, err := svc.BackfillAnswers(ctx); err != nil || n != 0 {
		t.Errorf("filling the answers again: %d %v", n, err)
	}
}
