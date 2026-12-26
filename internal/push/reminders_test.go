package push

import (
	"io"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Group 7 "Math A" (students 11 and 12, Mondays and Wednesdays at 16:00 in
// room 4) and group 9 "Math B" (student 13). Teacher 3 gives the work and the
// support lessons. The tests' Monday is 7 December 2026.
const reminderFixtures = `
INSERT INTO offices (id, name) VALUES (1, 'Novza');
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES
  (7, 'Math A', 'ADV MATH', '', 'GROUP', 1), (9, 'Math B', 'ADV MATH', '', 'GROUP', 1);
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES
  (13, 3, 'Dana', 'Usmonova', '', '{1}');
INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, 11, 5), (7, 12, 5), (9, 13, 5);
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
  (1, 7, '16:00', '17:30', 5, '4', '{3}'), (2, 9, '18:00', '19:00', 5, '', '{3}');
INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (7, '2026-12-07', 90, '{1}'), (9, '2026-12-07', 60, '{2}');
`

func reminders(t *testing.T) (*Reminders, *rig) {
	t.Helper()
	r := setup(t)
	if _, err := r.pool.Exec(t.Context(), reminderFixtures); err != nil {
		t.Fatal(err)
	}
	return &Reminders{Pool: r.pool, Location: tashkent, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return r.now }}, r
}

type told struct {
	Kind, Title, Body, Link, Category, Dedup string
	Person                                   string
	Inbox                                    bool
}

func written(t *testing.T, pool *pgxpool.Pool) []told {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT kind, title, body, coalesce(link, ''), coalesce(category, ''), coalesce(dedup_key, ''),
		person_kind || ':' || person_id, inbox FROM notifications ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var out []told
	for rows.Next() {
		var x told
		if err := rows.Scan(&x.Kind, &x.Title, &x.Body, &x.Link, &x.Category, &x.Dedup, &x.Person, &x.Inbox); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

func titlesFor(all []told) []string {
	out := make([]string, len(all))
	for i, x := range all {
		out[i] = x.Person + " " + x.Title
	}
	sort.Strings(out)
	return out
}

func run(t *testing.T, rem *Reminders) int {
	t.Helper()
	n, err := rem.RunOnce(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRemindersAssignments(t *testing.T) {
	rem, r := reminders(t)
	ctx := t.Context()
	at := func(h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 0, 0, tashkent) }
	// Homework given yesterday, due tomorrow at 18:00; a level check given an hour ago (just announced: no reminder yet).
	if _, err := r.pool.Exec(ctx, `
INSERT INTO assignments (id, group_id, teacher_id, kind, title, subject, question_ids, opens_at, due_at, created_at) VALUES
  ('00000000-0000-0000-0000-0000000000a1', 7, 3, 'homework', 'Homework: Ratios', 'math', '{00000000-0000-0000-0000-000000000001}', $1, $2, $1),
  ('00000000-0000-0000-0000-0000000000a2', 7, 3, 'homework', 'Fresh one', 'math', '{00000000-0000-0000-0000-000000000001}', $3, $2, $3),
  -- Scheduled yesterday to open today at 12:00.
  ('00000000-0000-0000-0000-0000000000a3', 9, 3, 'homework', 'Scheduled set', 'math', '{00000000-0000-0000-0000-000000000001}', $4, $5, $1)`,
		at(18, 0).AddDate(0, 0, -1), at(18, 0).AddDate(0, 0, 1), at(17, 30), at(12, 0), at(12, 0).AddDate(0, 0, 3)); err != nil {
		t.Fatal(err)
	}
	// Student 12 has handed the first one in.
	if _, err := r.pool.Exec(ctx, `INSERT INTO roadmap_assessments (student_client_id, kind, question_ids, assignment_id, finished_at, percent)
VALUES (12, 'homework', '{00000000-0000-0000-0000-000000000001}', '00000000-0000-0000-0000-0000000000a1', $1, 80)`, at(18, 0).AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}

	// 18:30 on Monday: the first is due in 23.5 hours; the scheduled one opened at noon.
	r.now = at(18, 30)
	if n := run(t, rem); n != 2 {
		t.Fatalf("%d written, want 2: %v", n, titlesFor(written(t, r.pool)))
	}
	all := written(t, r.pool)
	if got := titlesFor(all); !slices.Equal(got, []string{"student:11 Homework due tomorrow: Ratios", "student:13 Now open: Scheduled set"}) {
		t.Fatalf("written %v", got)
	}
	for _, x := range all {
		if x.Kind != "assignment" || x.Link != "/homework" || !x.Inbox {
			t.Errorf("%+v", x)
		}
	}
	if all[0].Body != "Math A, due 8 December at 18:00" {
		t.Errorf("body %q", all[0].Body)
	}
	// Told once, however often it is asked.
	if n := run(t, rem); n != 0 {
		t.Fatalf("a second pass wrote %d", n)
	}
	// Tuesday 16:30: an hour and a half to go. To the phone only; the fresh one too by now (due in 1.5 h).
	r.now = at(16, 30).AddDate(0, 0, 1)
	run(t, rem)
	soon := written(t, r.pool)[2:]
	if got := titlesFor(soon); !slices.Equal(got, []string{"student:11 Due at 18:00: Fresh one", "student:11 Due at 18:00: Ratios", "student:12 Due at 18:00: Fresh one"}) {
		t.Fatalf("two hours before: %v", got)
	}
	for _, x := range soon {
		if x.Inbox {
			t.Errorf("%q should be pushed only", x.Title)
		}
	}
	// A deleted assignment takes its reminders with it.
	if _, err := r.pool.Exec(ctx, `DELETE FROM assignments WHERE id = '00000000-0000-0000-0000-0000000000a1'`); err != nil {
		t.Fatal(err)
	}
	for _, x := range written(t, r.pool) {
		if x.Title == "Homework due tomorrow: Ratios" || x.Title == "Due at 18:00: Ratios" {
			t.Errorf("%q outlived its assignment", x.Title)
		}
	}
}

func TestRemindersClassesSupportStreaksCompetitions(t *testing.T) {
	rem, r := reminders(t)
	ctx := t.Context()
	at := func(h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 0, 0, tashkent) }

	// 15:00: nothing begins in half an hour.
	r.now = at(15, 0)
	if n := run(t, rem); n != 0 {
		t.Fatalf("at 15:00: %v", titlesFor(written(t, r.pool)))
	}
	// 15:32: Math A begins at 16:00.
	r.now = at(15, 32)
	run(t, rem)
	all := written(t, r.pool)
	if got := titlesFor(all); !slices.Equal(got, []string{"student:11 Math A starts at 16:00", "student:12 Math A starts at 16:00"}) {
		t.Fatalf("classes: %v", got)
	}
	if all[0].Body != "Room 4. In 30 minutes." || all[0].Category != CatClasses || all[0].Inbox || all[0].Link != "/classes" {
		t.Errorf("class reminder %+v", all[0])
	}
	// 15:37: still inside the window, told once.
	r.now = at(15, 37)
	if n := run(t, rem); n != 0 {
		t.Fatalf("told twice: %v", titlesFor(written(t, r.pool)))
	}

	// A support lesson at 17:00 with students 11 and 13 booked; one cancelled request doesn't count.
	for _, stmt := range []string{
		`INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (3, 1, 'test')`,
		`INSERT INTO support_topics (id, subject, name) VALUES (9001, 'math', 'Quadratics')`,
	} {
		if _, err := r.pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO support_sessions (id, teacher_id, topic_id, starts_at, ends_at, capacity, room) VALUES
  ('00000000-0000-0000-0000-0000000000b1', 3, 9001, $1, $2, 5, '2')`, at(17, 0), at(18, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO support_requests (student_client_id, teacher_id, topic_id, session_id, status) VALUES
  (11, 3, 9001, '00000000-0000-0000-0000-0000000000b1', 'booked'), (13, 3, 9001, '00000000-0000-0000-0000-0000000000b1', 'booked'),
  (12, 3, 9001, '00000000-0000-0000-0000-0000000000b1', 'cancelled')`); err != nil {
		t.Fatal(err)
	}
	r.now = at(16, 2)
	run(t, rem)
	var support []told
	for _, x := range written(t, r.pool) {
		if x.Kind == "support" {
			support = append(support, x)
		}
	}
	if got := titlesFor(support); !slices.Equal(got, []string{"student:11 Support lesson at 17:00: Quadratics", "student:13 Support lesson at 17:00: Quadratics", "teacher:3 Support lesson at 17:00: Quadratics"}) {
		t.Fatalf("support: %v", got)
	}
	for _, x := range support {
		want := "With Sarvar Karimov, room 2."
		if x.Person == "teacher:3" {
			want = "2 students booked, room 2."
		}
		if x.Body != want || !x.Inbox || x.Link != "/support" {
			t.Errorf("%+v", x)
		}
	}

	// Streaks: student 11 studied the last three days and not today, and has a phone; 12 studied today; 13 has no phone.
	r.person(1, "a")
	r.person(3, "c")
	if _, err := r.pool.Exec(ctx, `INSERT INTO student_days (student_client_id, day) VALUES
  (11, '2026-12-06'), (11, '2026-12-05'), (11, '2026-12-04'), (11, '2026-12-02'),
  (12, '2026-12-07'), (12, '2026-12-06'), (12, '2026-12-05'),
  (13, '2026-12-06'), (13, '2026-12-05')`); err != nil {
		t.Fatal(err)
	}
	// Not before the evening.
	r.now = at(18, 30)
	run(t, rem)
	streak := func() []told {
		var out []told
		for _, x := range written(t, r.pool) {
			if x.Kind == "reminder" && x.Category == "" {
				out = append(out, x)
			}
		}
		return out
	}
	if got := streak(); len(got) != 0 {
		t.Fatalf("before the evening: %v", titlesFor(got))
	}
	r.now = at(19, 5)
	run(t, rem)
	got := streak()
	if len(got) != 1 || got[0].Person != "student:11" || got[0].Title != "Keep your 3-day streak" || got[0].Inbox || got[0].Link != "/" {
		t.Fatalf("streaks: %+v", got)
	}
	r.now = at(20, 0)
	run(t, rem)
	if len(streak()) != 1 {
		t.Fatal("the streak was told twice in one evening")
	}

	// A competition at 20:30, for everyone with a phone.
	if _, err := r.pool.Exec(ctx, `INSERT INTO competitions (id, title, subject, source, starts_at, ends_at, minutes, created_by, published_at)
VALUES ('00000000-0000-0000-0000-0000000000c1', 'Winter Cup', 'math', 'bank', $1, $2, 25, 'test', '2026-11-01'), -- announced long ago
       ('00000000-0000-0000-0000-0000000000c2', 'A draft', 'math', 'bank', $1, $2, 25, 'test', NULL)`, at(20, 30), at(21, 30)); err != nil {
		t.Fatal(err)
	}
	r.now = at(20, 3)
	run(t, rem)
	var comps []told
	for _, x := range written(t, r.pool) {
		if x.Kind == "competition" {
			comps = append(comps, x)
		}
	}
	if got := titlesFor(comps); !slices.Equal(got, []string{"student:11 Winter Cup starts at 20:30", "student:12 Winter Cup starts at 20:30"}) {
		t.Fatalf("competitions: %v", got)
	}
	if comps[0].Link != "/competitions/00000000-0000-0000-0000-0000000000c1" || comps[0].Inbox {
		t.Errorf("%+v", comps[0])
	}
}

func TestRemindersNews(t *testing.T) {
	rem, r := reminders(t)
	ctx := t.Context()
	at := func(h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 0, 0, tashkent) }
	r.now = at(10, 0)
	// Students 11 and 12 used the platform yesterday; 13 never signed in. A fourth account was made in the app.
	for _, stmt := range []string{
		`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids, source) VALUES (-1000001, -1000001, 'Self', 'Made', '', '{}', 'self')`,
		`INSERT INTO auth_sessions (id, token_hash, person_kind, person_id, device_id, expires_at) VALUES (9, '\x09', 'student', -1000001, 'S', now() + interval '30 days')`,
		`INSERT INTO practice_tests (id, code, title, open_to_all, exam) VALUES
		   ('00000000-0000-0000-0000-0000000000e1', 'DAY11', 'DAY11', false, false), ('00000000-0000-0000-0000-0000000000e2', 'DAY2', 'DAY2', true, false),
		   ('00000000-0000-0000-0000-0000000000e3', 'MID1', 'MID1', false, true), ('00000000-0000-0000-0000-0000000000e4', 'DAY5', 'DAY5', false, false)`,
	} {
		if _, err := r.pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.pool.Exec(ctx, `UPDATE auth_sessions SET last_seen_at = $1`, at(10, 0).AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	// DAY11 and DAY2 were published this morning for the first time; the term exam's paper too (never told);
	// DAY5 got its second version this morning (an update, not news).
	if _, err := r.pool.Exec(ctx, `INSERT INTO practice_test_versions (test_id, version, bytes, published_at, package, content_hash) VALUES
  ('00000000-0000-0000-0000-0000000000e1', 1, 100, $1, '{}', 'h'), ('00000000-0000-0000-0000-0000000000e2', 1, 100, $1, '{}', 'h'),
  ('00000000-0000-0000-0000-0000000000e3', 1, 100, $1, '{}', 'h'),
  ('00000000-0000-0000-0000-0000000000e4', 1, 100, $2, '{}', 'h'), ('00000000-0000-0000-0000-0000000000e4', 2, 100, $1, '{}', 'h')`, at(8, 0), at(8, 0).AddDate(0, -1, 0)); err != nil {
		t.Fatal(err)
	}
	// A competition announced at 9:00 for Wednesday; a term exam on Thursday with a seat for 11, and one tomorrow for 12 (the exams' own reminder has that one).
	if _, err := r.pool.Exec(ctx, `INSERT INTO competitions (id, title, subject, source, starts_at, ends_at, minutes, created_by, published_at)
VALUES ('00000000-0000-0000-0000-0000000000c5', 'Winter Cup', 'math', 'bank', $1, $2, 25, 'test', $3)`, at(18, 0).AddDate(0, 0, 2), at(19, 0).AddDate(0, 0, 2), at(9, 0)); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO exams (id, kind, academic_year, title, created_by) VALUES ('00000000-0000-0000-0000-0000000000f1', 'midterm', '2026/2027', 'Winter mid-term', 'Admin')`,
		`INSERT INTO exam_tests (id, code, title, subject, source, state, created_by, approved_by, approved_at) VALUES
		   ('00000000-0000-0000-0000-0000000000d1', 'MID1-M', 'MID1, Math', 'math', 'variant', 'ready', 'Admin', 'Admin', now()),
		   ('00000000-0000-0000-0000-0000000000d2', 'MID2-RW', 'MID2, Reading and Writing', 'english', 'import', 'ready', 'Admin', 'Admin', now())`,
	} {
		if _, err := r.pool.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO exam_sessions (id, exam_id, subject, paper_id, starts_at, minutes, room, created_by) VALUES
  ('00000000-0000-0000-0000-0000000000f2', '00000000-0000-0000-0000-0000000000f1', 'math', '00000000-0000-0000-0000-0000000000d1', $1, 70, 'Room 4', 'Admin'),
  ('00000000-0000-0000-0000-0000000000f3', '00000000-0000-0000-0000-0000000000f1', 'english', '00000000-0000-0000-0000-0000000000d2', $2, 64, '', 'Admin')`,
		at(15, 0).AddDate(0, 0, 3), at(9, 0).AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO exam_seats (session_id, student_client_id, group_id) VALUES
  ('00000000-0000-0000-0000-0000000000f2', 11, 7), ('00000000-0000-0000-0000-0000000000f3', 12, 7)`); err != nil {
		t.Fatal(err)
	}

	run(t, rem)
	all := written(t, r.pool)
	want := []string{
		"student:-1000001 New competition: Winter Cup",
		"student:-1000001 New mock test: Day 2", // open to all; Day 11 is for the school's students
		"student:11 2 new mock tests",           // DAY11 and DAY2 in one notice
		"student:11 Mid-term exam, Math on 10 December",
		"student:11 New competition: Winter Cup",
		"student:12 2 new mock tests",
		"student:12 New competition: Winter Cup",
	}
	if got := titlesFor(all); !slices.Equal(got, want) {
		t.Fatalf("news:\n got %v\nwant %v", got, want)
	}
	for _, x := range all {
		if !x.Inbox {
			t.Errorf("%q should be in the list", x.Title)
		}
		switch x.Title {
		case "Mid-term exam, Math on 10 December":
			if x.Body != "10 December at 15:00, Room 4, 70 minutes." || x.Link != "/grades" || x.Kind != "exam" {
				t.Errorf("%+v", x)
			}
		case "2 new mock tests":
			if x.Link != "/practice" || x.Kind != "practice" || x.Body != "New full Digital SATs are open in Practice." {
				t.Errorf("%+v", x)
			}
		case "New competition: Winter Cup":
			if x.Body != "Starts 9 December at 18:00, 25 minutes, one try." || x.Link != "/competitions/00000000-0000-0000-0000-0000000000c5" {
				t.Errorf("%+v", x)
			}
		}
	}
	if n := run(t, rem); n != 0 {
		t.Fatal("told twice")
	}
	if testName("DAY11") != "Day 11" || testName("day 3") != "Day 3" || testName("Winter test") != "Winter test" {
		t.Error("testName")
	}
}

func TestNewTestsAreToldTogether(t *testing.T) {
	rem, r := reminders(t)
	ctx := t.Context()
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, tashkent)
	if _, err := r.pool.Exec(ctx, `UPDATE auth_sessions SET last_seen_at = $1`, start.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	publish := func(code string, at time.Time) {
		t.Helper()
		if _, err := r.pool.Exec(ctx, `WITH t AS (INSERT INTO practice_tests (id, code, title, open_to_all) VALUES (gen_random_uuid(), $1, $1, false) RETURNING id)
INSERT INTO practice_test_versions (test_id, version, bytes, published_at, package, content_hash) SELECT id, 1, 100, $2, '{}', 'h' FROM t`, code, at); err != nil {
			t.Fatal(err)
		}
	}
	// pass runs the reminders at a time and says what student 11 has been told of tests.
	pass := func(at time.Time) []string {
		t.Helper()
		r.now = at
		run(t, rem)
		var out []string
		for _, x := range written(t, r.pool) {
			if x.Person == "student:11" && x.Kind == "practice" {
				out = append(out, x.Title)
			}
		}
		return out
	}
	check := func(at time.Time, want ...string) {
		t.Helper()
		if got := pass(at); !slices.Equal(got, want) {
			t.Fatalf("at %s:\n got %v\nwant %v", at.Format("15:04"), got, want)
		}
	}
	// A batch is loaded a few minutes apart: nothing is told while it goes on.
	publish("DAY1", start)
	publish("DAY2", start.Add(10*time.Minute))
	publish("DAY3", start.Add(20*time.Minute))
	check(start.Add(21 * time.Minute))
	check(start.Add(34 * time.Minute))
	check(start.Add(35*time.Minute), "3 new mock tests")
	check(start.Add(36*time.Minute), "3 new mock tests")
	// One more, later: told by its name, without the three again.
	publish("DAY4", start.Add(time.Hour))
	check(start.Add(2*time.Hour), "3 new mock tests", "New mock test: Day 4")
	// Two more: a summary of those two only.
	publish("DAY5", start.Add(3*time.Hour))
	publish("DAY6", start.Add(3*time.Hour+time.Minute))
	check(start.Add(4*time.Hour), "3 new mock tests", "New mock test: Day 4", "2 new mock tests")
	check(start.Add(5*time.Hour), "3 new mock tests", "New mock test: Day 4", "2 new mock tests")
}

func TestParentsAreTold(t *testing.T) {
	rem, r := reminders(t)
	ctx := t.Context()
	at := func(h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 0, 0, tashkent) }
	// Children 11 and 12 are watched (the fixtures' parent sessions); 13 is nobody's.
	// Math A's lesson was closed at 17:35: 11 absent, 12 late. Math B's: 13 absent.
	if _, err := r.pool.Exec(ctx, `INSERT INTO attendance_sessions (id, group_id, date, teacher_id, secret, starts_at, ends_at, finished_at, finished_by) VALUES
  ('00000000-0000-0000-0000-0000000000d1', 7, '2026-12-07', 3, '\x00', $1, $2, $3, 'teacher'),
  ('00000000-0000-0000-0000-0000000000d2', 9, '2026-12-07', 3, '\x00', $1, $2, $3, 'teacher')`, at(16, 0), at(17, 30), at(17, 35)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.pool.Exec(ctx, `INSERT INTO attendance_marks (session_id, student_client_id, state) VALUES
  ('00000000-0000-0000-0000-0000000000d1', 11, 'absent'), ('00000000-0000-0000-0000-0000000000d1', 12, 'late'),
  ('00000000-0000-0000-0000-0000000000d2', 13, 'absent')`); err != nil {
		t.Fatal(err)
	}
	// What parents were told (the students' own reminders, a class at 18:00, are another test's).
	parents := func() []told {
		var out []told
		for _, x := range written(t, r.pool) {
			if strings.HasPrefix(x.Person, "parent:") {
				out = append(out, x)
			}
		}
		return out
	}
	// Five minutes after it closed: the teacher may still set a mark right.
	r.now = at(17, 40)
	run(t, rem)
	if got := parents(); len(got) != 0 {
		t.Fatalf("too early: %v", titlesFor(got))
	}
	// The teacher sets 11 right: late, not absent.
	if _, err := r.pool.Exec(ctx, `UPDATE attendance_marks SET state = 'late' WHERE student_client_id = 11`); err != nil {
		t.Fatal(err)
	}
	r.now = at(17, 50)
	run(t, rem)
	all := parents()
	if got := titlesFor(all); !slices.Equal(got, []string{"parent:11 Ali darsga kechikdi", "parent:12 Bek darsga kechikdi"}) {
		t.Fatalf("attendance: %v", got)
	}
	if all[0].Kind != "attendance" || all[0].Body != "Math A, 7-dekabr" || all[0].Link != "/parent/attendance/7?day=2026-12-07" || !all[0].Inbox {
		t.Errorf("%+v", all[0])
	}
	var ru string
	if err := r.pool.QueryRow(ctx, `SELECT texts->'ru'->>'title' || ' | ' || (texts->'ru'->>'body') || ' | ' || (texts->'en'->>'title') FROM notifications WHERE person_kind = 'parent' AND person_id = 11`).Scan(&ru); err != nil || ru != "Ali: опоздание на урок | Math A, 7 декабря | Ali was late for class" {
		t.Errorf("other languages: %q (%v)", ru, err)
	}
	run(t, rem)
	if len(parents()) != 2 {
		t.Fatal("told twice")
	}
	// An absence isn't told here (internal/homework tells it, spec 43.4).
	if _, err := r.pool.Exec(ctx, `UPDATE attendance_marks SET state = 'absent' WHERE student_client_id = 11`); err != nil {
		t.Fatal(err)
	}
	if run(t, rem); len(parents()) != 2 {
		t.Fatalf("an absence told by the reminders: %v", titlesFor(parents()))
	}

	// A rating, an exam result: only for children someone watches.
	for _, student := range []int32{11, 13} {
		if err := TellParentsRating(ctx, r.pool, student, 7, "Math A", at(16, 0), "8.4"); err != nil {
			t.Fatal(err)
		}
		if err := TellParentsExam(ctx, r.pool, student, 7, "e1", "Mid-term, Math", 31, 40, 78); err != nil {
			t.Fatal(err)
		}
	}
	more := parents()[2:]
	if got := titlesFor(more); !slices.Equal(got, []string{"parent:11 Imtihon natijasi: Mid-term, Math", "parent:11 Yangi baho: Math A"}) {
		t.Fatalf("rating and exam: %v", got)
	}
	for _, x := range more {
		want := map[string]string{"rating": "Ali: 7-dekabr kungi dars uchun 10 dan 8.4.", "exam": "Ali: 40 tadan 31 ta to‘g‘ri (78%)."}[x.Kind]
		link := map[string]string{"rating": "/parent/rating?day=2026-12-07&group=7", "exam": "/parent/rating?exam=e1&group=7"}[x.Kind]
		if x.Body != want || x.Link != link {
			t.Errorf("%+v", x)
		}
	}

	// The office answers a report written from phone P2: that phone alone is told, once.
	var report int64
	if err := r.pool.QueryRow(ctx, `INSERT INTO parent_reports (student_client_id, device_id, message, lang, handled_at, handled_by, reply)
VALUES (11, 'P2', 'A question', 'uz', now(), 'Admin', 'Ertaga soat 10 da kutamiz.') RETURNING id`).Scan(&report); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := TellParentReportAnswered(ctx, r.pool, report); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	var device, body string
	if err := r.pool.QueryRow(ctx, `SELECT count(*), min(device_id), min(body) FROM notifications WHERE kind = 'office'`).Scan(&n, &device, &body); err != nil {
		t.Fatal(err)
	}
	if n != 1 || device != "P2" || body != "Ertaga soat 10 da kutamiz." {
		t.Errorf("the office's answer: %d rows, device %q, %q", n, device, body)
	}
	// A report that isn't handled yet tells nobody.
	if err := r.pool.QueryRow(ctx, `INSERT INTO parent_reports (student_client_id, device_id, message, lang) VALUES (11, 'P2', 'Another', 'uz') RETURNING id`).Scan(&report); err != nil {
		t.Fatal(err)
	}
	if err := TellParentReportAnswered(ctx, r.pool, report); err != nil {
		t.Fatal(err)
	}
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'office'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("an open report told someone: %d (%v)", n, err)
	}
	if properName("ALI") != "Ali" || properName("Ali") != "Ali" || properName("  ") != "" {
		t.Error("properName")
	}
}
