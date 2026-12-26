package ownhomework

import (
	"slices"
	"testing"
	"time"
)

func at(day, hour, minute int) time.Time {
	return time.Date(2027, 1, day, hour, minute, 0, 0, tashkent)
}

// remind runs a pass at a time and gives what teacher 10 has in their list.
func (w *world) remind(now time.Time) []string {
	w.t.Helper()
	w.now = now
	if _, err := w.svc.Remind(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
	rows, err := w.pool.Query(w.t.Context(), `SELECT title || ' ' || body FROM notifications WHERE person_kind = 'teacher' AND person_id = 10 AND collapse_key = 'give-homework' ORDER BY id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func (w *world) remindersOn() {
	w.exec(`UPDATE homework_settings SET reminders_on = true, reminders_since = '2027-01-01'`)
}

// assign gives a group a homework at a time.
func (w *world) assign(group int, given, due time.Time) {
	w.exec(`INSERT INTO assignments (group_id, teacher_id, kind, title, subject, opens_at, due_at, created_at, question_ids)
		VALUES ($1, 10, 'homework', 'x', 'math', $2, $3, $2, ARRAY[gen_random_uuid()])`, group, given, due)
}

func TestReminder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	none := func(what string, now time.Time) {
		t.Helper()
		if got := w.remind(now); len(got) != 0 {
			t.Fatalf("%s: %v", what, got)
		}
	}
	both := []string{"Homework for 2 groups? None is given yet: Math A, Math B."}

	// Monday 11 January, lessons 14:00 to 15:30. Off at first.
	none("switched off", at(11, 16, 45))
	w.remindersOn()
	none("before an hour has gone", at(11, 16, 29))
	if got := w.remind(at(11, 16, 31)); !slices.Equal(got, both) {
		t.Fatalf("an hour after: %v", got)
	}
	if got := value[string](w, `SELECT link || ' ' || category || ' ' || kind FROM notifications WHERE collapse_key = 'give-homework' AND person_id = 10`); got != "/homework?group=100 homework homework" {
		t.Errorf("it is %s", got)
	}
	// The other teacher of group A, and of C, has their own.
	if n := value[string](w, `SELECT body FROM notifications WHERE person_id = 11`); n != "None is given yet: Math A, Math C." {
		t.Errorf("the other teacher: %s", n)
	}
	w.exec(`DELETE FROM notifications`)
	none("told once", at(11, 16, 32))
	none("nor later that day", at(11, 20, 0))
	// The next day at noon, once more, without what has been given.
	w.assign(100, at(11, 21, 0), at(13, 14, 0))
	none("before noon", at(12, 11, 59))
	if got := w.remind(at(12, 12, 0)); !slices.Equal(got, []string{"Homework for Math B? None is given yet. The next lesson is on 13 January at 14:00."}) {
		t.Fatalf("once more: %v", got)
	}
	w.exec(`DELETE FROM notifications`)
	none("and no more", at(12, 12, 30))
	none("nor in the evening", at(12, 20, 0))
	// Wednesday: A's homework was for today, so today's lesson has none; B
	// has work that is due after the next lesson.
	w.assign(101, at(11, 10, 0), at(18, 9, 0))
	if got := w.remind(at(13, 16, 40)); !slices.Equal(got, []string{"Homework for Math A? None is given yet. The next lesson is on 18 January at 14:00."}) {
		t.Fatalf("Wednesday: %v", got)
	}
}

func TestReminderTimes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.remindersOn()
	w.exec(`DELETE FROM lesson_days WHERE group_id <> 101`)
	told := func(now time.Time) bool {
		t.Helper()
		got := w.remind(now)
		w.exec(`DELETE FROM notifications`)
		w.exec(`DELETE FROM homework_told`)
		return len(got) > 0
	}
	times := func(begin, end string, want map[time.Time]bool) {
		t.Helper()
		w.exec(`UPDATE schedule_items SET begin_time = $1::time, end_time = $2::time`, begin, end)
		for now, yes := range want {
			if told(now) != yes {
				t.Errorf("a lesson until %s, at %s: told %v", end, now.Format("2 15:04"), !yes)
			}
		}
	}
	times("19:00", "20:30", map[time.Time]bool{at(11, 20, 59): false, at(11, 21, 0): true, at(12, 9, 0): false, at(12, 12, 0): true})
	times("20:00", "21:30", map[time.Time]bool{at(11, 21, 30): false, at(11, 22, 30): false, at(12, 8, 59): false, at(12, 9, 0): true, at(12, 12, 0): true, at(12, 15, 0): false})
	// The next lesson has begun before noon: nothing more is said of the last.
	w.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (101, '2027-01-12', 90, '{2}')`)
	times("11:00", "12:30", map[time.Time]bool{at(12, 12, 0): false, at(12, 13, 29): false, at(12, 13, 30): true})
	// Reminders switched on after the lesson don't ask for it.
	w.exec(`UPDATE homework_settings SET reminders_since = $1`, at(12, 13, 0))
	times("11:00", "12:30", map[time.Time]bool{at(12, 13, 30): false, at(13, 13, 30): true})
}

func TestNoReminder(t *testing.T) {
	t.Parallel()
	due, monday := at(11, 16, 45), "2027-01-11"
	for name, prepare := range map[string]func(w *world){
		"on paper": func(w *world) {
			if g := w.do(200, "PUT", base+"/lessons/101/"+monday, w.teacher, body{"answer": "paper"}); obj(g["lesson"])["homework"] != "paper" || g["needs"] != false {
				w.t.Errorf("answered: %v", g)
			}
		},
		"none this time":            func(w *world) { w.do(200, "PUT", base+"/lessons/101/"+monday, w.teacher, body{"answer": "skipped"}) },
		"given after it began":      func(w *world) { w.assign(101, at(11, 14, 5), at(11, 23, 0)) },
		"given for the next lesson": func(w *world) { w.assign(101, at(8, 10, 0), at(13, 9, 0)) },
		"cancelled": func(w *world) {
			w.exec(`INSERT INTO rating_exceptions (group_id, date, action, created_by) VALUES (101, '2027-01-11', 'cancelled', 'x')`)
		},
		"a week off for the branch": func(w *world) {
			w.exec(`INSERT INTO rating_weeks_off (week, office_id, created_by) VALUES ('2027-01-11', 3, 'x')`)
		},
		"switched off for the group": func(w *world) { w.exec(`INSERT INTO homework_reminders_off (group_id, by) VALUES (101, 'x')`) },
		"a trial group":              func(w *world) { w.exec(`UPDATE groups SET name = 'Trial, Monday' WHERE id = 101`) },
		"one to one":                 func(w *world) { w.exec(`UPDATE groups SET learning_type = 'IV ONLINE' WHERE id = 101`) },
		"nobody in it":               func(w *world) { w.exec(`DELETE FROM enrollments WHERE group_id = 101`) },
		"a teacher who left":         func(w *world) { w.exec(`UPDATE teachers SET fired = true WHERE id = 10`) },
		"the course's lesson started today": func(w *world) {
			w.course()
			w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, created_at) VALUES (101, 'math-pre-sat-v2', 'start', 'l-1', 10, $1)`, at(11, 14, 10))
		},
		"started on Saturday for Monday": func(w *world) {
			w.course()
			w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, created_at) VALUES (101, 'math-pre-sat-v2', 'start', 'l-1', 10, $1)`, at(9, 10, 0))
		},
		"the course's due date": func(w *world) {
			w.course()
			w.exec(`INSERT INTO foundation_due_dates (group_id, course, kind, place, due_at, teacher_id, created_at) VALUES (101, 'math-pre-sat-v2', 'homework_core', 'l-1', $1, 10, $2)`, at(13, 14, 0), at(6, 10, 0))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.remindersOn()
			w.exec(`DELETE FROM lesson_days WHERE group_id <> 101`)
			prepare(w)
			if got := w.remind(due); len(got) != 0 {
				t.Errorf("told: %v", got)
			}
		})
	}
	// What isn't homework, or not from this lesson.
	for name, prepare := range map[string]func(w *world){
		"due before the next lesson": func(w *world) { w.assign(101, at(8, 10, 0), at(12, 23, 0)) },
		"closed": func(w *world) {
			w.assign(101, at(8, 10, 0), at(13, 9, 0))
			w.exec(`UPDATE assignments SET closed_at = $1`, at(9, 10, 0))
		},
		"an exam": func(w *world) {
			w.assign(101, at(11, 14, 5), at(13, 9, 0))
			w.exec(`UPDATE assignments SET kind = 'level_check', course = 'c', lesson_id = 'l'`)
		},
		"paper for the lesson before": func(w *world) {
			w.exec(`INSERT INTO homework_lesson_answers (group_id, day, answer, teacher_id) VALUES (101, '2027-01-06', 'paper', 10)`)
		},
		"taken back": func(w *world) {
			w.do(200, "PUT", base+"/lessons/101/"+monday, w.teacher, body{"answer": "paper"})
			w.do(200, "PUT", base+"/lessons/101/"+monday, w.teacher, body{"answer": nil})
		},
		"started for the lesson before": func(w *world) {
			w.course()
			w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, created_at) VALUES (101, 'math-pre-sat-v2', 'start', 'l-1', 10, $1)`, at(6, 14, 10))
		},
		"a start undone": func(w *world) {
			w.course()
			w.exec(`INSERT INTO foundation_flow_actions (id, group_id, course, action, place, teacher_id, created_at) VALUES (900, 101, 'math-pre-sat-v2', 'start', 'l-1', 10, $1)`, at(11, 14, 10))
			w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, undoes, teacher_id, created_at) VALUES (101, 'math-pre-sat-v2', 'undo', 'l-1', 900, 10, $1)`, at(11, 14, 11))
		},
		"a lesson with no homework": func(w *world) {
			w.course()
			w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, created_at) VALUES (101, 'math-pre-sat-v2', 'start', 'l-2', 10, $1)`, at(11, 14, 10))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			w.now = due
			w.remindersOn()
			w.exec(`DELETE FROM lesson_days WHERE group_id <> 101`)
			prepare(w)
			if got := w.remind(due); len(got) != 1 {
				t.Errorf("told: %v", got)
			}
		})
	}
}

// course is a made-up course: lesson l-1 has homework, l-2 has none.
func (w *world) course() {
	w.exec(`INSERT INTO foundation_versions (version, package_hash, git_commit, commit_date, dirty, course, course_id) VALUES (1, 'h', 'c', now(), false, '{}', 'math-pre-sat-v2')`)
	w.exec(`INSERT INTO foundation_lessons (version, lesson_id, number, status, meta, content, reveal, teacher) VALUES
		(1, 'l-1', 1, 'final', '{"practice": {"homework_core": ["x"]}}', '{}', '{}', '{}'), (1, 'l-2', 2, 'final', '{"practice": {"homework_core": null}}', '{}', '{}', '{}')`)
	w.exec(`INSERT INTO foundation_group_flows (group_id, course) VALUES (101, 'math-pre-sat-v2')`)
}

func TestLessonAnswers(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.refused(409, CodeNoLesson, "PUT", base+"/lessons/101/2027-01-12", w.teacher, body{"answer": "paper"})
	w.refused(409, CodeNoLesson, "PUT", base+"/lessons/101/2027-01-13", w.teacher, body{"answer": "paper"}) // still to come
	w.refused(422, CodeInvalid, "PUT", base+"/lessons/101/2027-01-11", w.teacher, body{"answer": "never"})
	w.refused(422, CodeInvalid, "PUT", base+"/lessons/101/monday", w.teacher, body{"answer": "paper"})
	w.refused(403, "forbidden", "PUT", base+"/lessons/101/2027-01-11", w.other, body{"answer": "paper"})
}
