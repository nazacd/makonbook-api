package homework

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
)

// A lesson's state for the parents (spec 12.6), at each moment and for what
// each of the two attendances says.
func TestLessonState(t *testing.T) {
	starts := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	ends := starts.Add(90 * time.Minute)
	took := func(state string, byHand bool) sight { // 8 there, 2 absent, finished at the end
		return sight{State: state, ByHand: byHand, Finished: true, Since: ends, There: 8, Absent: 2}
	}
	doubt := sight{State: "absent", Finished: true, ByItself: true, Since: ends, There: 1, Absent: 9}
	byHand := doubt
	byHand.ByHand = true
	open := sight{State: "absent", Since: starts, There: 1, Absent: 1}
	yes := pgtype.Bool{Valid: true, Bool: true}
	none, there, away := elsewhere{}, elsewhere{pass: pgtype.Bool{Valid: true}}, elsewhere{pass: yes}
	taken := elsewhere{pass: pgtype.Bool{Valid: true}, taken: true}
	for name, c := range map[string]struct {
		after time.Duration // from the start
		a     sight
		h     elsewhere
		want  string
	}{
		"before":                                   {-time.Hour, sight{}, none, LessonPlanned},
		"scanned before the start":                 {-5 * time.Minute, sight{State: "present"}, none, LessonPresent},
		"begun, nothing said":                      {time.Minute, sight{}, none, LessonWaiting},
		"there, still open":                        {time.Minute, sight{State: "present"}, none, LessonPresent},
		"late":                                     {time.Hour, sight{State: "late"}, none, LessonLate},
		"absent, still open":                       {time.Hour, open, none, LessonWaiting},
		"absent, just finished":                    {95 * time.Minute, took("absent", true), none, LessonWaiting},
		"absent, 10 minutes on":                    {100 * time.Minute, took("absent", false), none, LessonAbsent},
		"nothing said, over a moment ago":          {100 * time.Minute, sight{}, none, LessonWaiting},
		"nothing said, over":                       {2 * time.Hour, sight{}, none, LessonNotRecorded},
		"nobody took it":                           {2 * time.Hour, doubt, none, LessonNotRecorded},
		"nobody took it, but this one by hand":     {2 * time.Hour, byHand, none, LessonAbsent},
		"HolliHop repeats what nobody took":        {30 * time.Hour, doubt, away, LessonNotRecorded},
		"HolliHop alone: absent":                   {30 * time.Hour, sight{}, away, LessonAbsent},
		"HolliHop alone: not absent":               {30 * time.Hour, sight{}, there, LessonNotRecorded},
		"HolliHop alone, surely taken":             {30 * time.Hour, sight{}, taken, LessonPresent},
		"late in the app":                          {30 * time.Hour, took("late", false), there, LessonLate},
		"absent in the app, not in HolliHop":       {30 * time.Hour, took("absent", true), there, LessonAbsent},
		"there in the app, absent in HolliHop":     {30 * time.Hour, took("present", false), away, LessonPresent},
		"absent in both":                           {30 * time.Hour, took("absent", false), away, LessonAbsent},
		"nobody took it, not absent in HolliHop":   {30 * time.Hour, doubt, there, LessonNotRecorded},
		"nobody took it, a person did in HolliHop": {30 * time.Hour, doubt, elsewhere{pass: yes, written: "set_manually"}, LessonAbsent},
		"the app's own write":                      {30 * time.Hour, doubt, elsewhere{pass: yes, written: "sent"}, LessonNotRecorded},
		"pending in the app, absent in HolliHop":   {30 * time.Hour, sight{State: "pending"}, away, LessonAbsent},
		"pending in the app, nothing in HolliHop":  {30 * time.Hour, sight{State: "pending"}, none, LessonNotRecorded},
		"nobody took it, and it is just being set": {95 * time.Minute, doubt, none, LessonWaiting},
	} {
		if got := lessonState(starts.Add(c.after), starts, ends, c.a, c.h); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

// The diary and the alerts say the same of a lesson: whoever is told of an
// absence reads absent, and whoever is told of homework not done reads that.
func TestDiaryAgreesWithTheAlerts(t *testing.T) {
	w, id := attached(t)
	ctx := t.Context()
	day := w.svc.today()
	lesson := func(student int32) ChildLesson {
		t.Helper()
		list, err := w.svc.ChildLessons(ctx, student, day, day)
		if err != nil || len(list) != 1 {
			t.Fatalf("lessons: %+v %v", list, err)
		}
		return list[0]
	}
	if l := lesson(1); l.State != LessonWaiting || l.Homework != nil || *l.Begin != "14:00" || *l.End != "15:30" || l.Room != "4" || l.Subject == nil || *l.Subject != "math" {
		t.Errorf("as the lesson begins: %+v", l)
	}
	w.mark(20, id, 1, false)
	w.mark(20, id, 2, false)
	if l := lesson(1); l.Homework != nil {
		t.Errorf("a check not finished is told: %+v", l)
	}
	if _, err := w.svc.Finish(ctx, 20, id, true); err != nil {
		t.Fatal(err)
	}
	if l := lesson(1); l.Homework != nil {
		t.Errorf("before the attendance says anything: %+v", l)
	}
	// 1 came, 2 was marked absent; both waited until the attendance settled.
	w.exec(`INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at, opened_at, finished_at, finished_by)
		SELECT group_id, day, 10, '\x00', starts_at, ends_at, starts_at, ends_at, 'teacher' FROM homework_checks`)
	w.exec(`INSERT INTO attendance_marks (session_id, student_client_id, state, source, updated_at)
		SELECT s.id, x.st, x.state, x.source, s.ends_at FROM attendance_sessions s, (VALUES (1, 'present', 'scan'), (2, 'absent', 'auto')) x(st, state, source)`)
	w.now = w.now.Add(3 * time.Hour)
	one, two := lesson(1), lesson(2)
	if one.State != LessonPresent || one.Homework == nil || *one.Homework != HomeworkNotDone {
		t.Errorf("the one who came: %+v", one)
	}
	if two.State != LessonAbsent || two.Homework != nil {
		t.Errorf("the absent one: %+v", two)
	}
	for student, want := range map[int32]presence{1: wasThere, 2: wasAbsent} {
		q := `SELECT ends_at FROM homework_checks`
		var ends time.Time
		if err := w.pool.QueryRow(ctx, q).Scan(&ends); err != nil {
			t.Fatal(err)
		}
		if got, err := w.svc.presence(ctx, queries(w), 100, date(day), ends, student); err != nil || got != want {
			t.Errorf("the alerts' rule for %d: %v %v", student, got, err)
		}
	}
	// The month of it, and nothing of another student's group.
	if months, err := w.svc.ChildMonths(ctx, 1, day.AddDate(0, -2, 0)); err != nil || len(months) == 0 || months[0].Day() != 1 {
		t.Errorf("months: %v %v", months, err)
	}
	for _, l := range mustLessons(t, w, 1, day.AddDate(0, 0, -7), day.AddDate(0, 0, 14)) {
		if l.Group.ID != 100 {
			t.Errorf("another group's lesson: %+v", l)
		}
	}
}

func queries(w *world) *homeworkdb.Queries { return homeworkdb.New(w.pool) }

func mustLessons(t *testing.T, w *world, student int32, from, to time.Time) []ChildLesson {
	t.Helper()
	list, err := w.svc.ChildLessons(t.Context(), student, from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 { // yesterday, today, tomorrow
		t.Errorf("%d lessons", len(list))
	}
	return list
}
