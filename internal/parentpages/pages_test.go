package parentpages

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/exams"
	"github.com/nazacd/makonbook-api/internal/homework"
	"github.com/nazacd/makonbook-api/internal/parentpages/parentpagesdb"
	"github.com/nazacd/makonbook-api/internal/parents"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/push"
	"github.com/nazacd/makonbook-api/internal/rating"
)

// The people and numbers here are invented. Thursday, 24 December 2026,
// 13:00 in Tashkent: Ali (11) has English at 10:00 and Math at 14:00.
const world = `
INSERT INTO offices (id, name) VALUES (1, 'Novza');
INSERT INTO groups (id, name, discipline, level, learning_type, office_id, removed_at) VALUES
  (7, 'Math A', 'ADV MATH', '', 'GROUP', 1, NULL), (8, 'English B', 'ADV ENG', '', 'GROUP', 1, NULL),
  (9, 'Old Math', 'ADV MATH', '', 'GROUP', 1, now()), (10, 'Math of others', 'ADV MATH', '', 'GROUP', 1, NULL);
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired, telegram_username) VALUES
  (3, 'Sarvar', 'Karimov', '90 000 00 03', '+998900000003', false, 'sarvar_math'),
  (4, 'Dilnoza', 'Aliyeva', '', NULL, false, NULL),
  (5, 'Once', 'Substitute', '90 000 00 05', '+998900000005', false, NULL),
  (6, 'Gone', 'Teacher', '90 000 00 06', NULL, true, NULL),
  (20, 'Aziz', 'Support', '90 000 00 20', '+998900000020', false, 'private_support'),
  (21, 'Other', 'Support', '90 000 00 21', '+998900000021', false, NULL);
INSERT INTO schedule_items (id, group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
  (1, 7, NULL, NULL, '14:00', '15:30', 127, '7', '{3,6}'), (2, 8, NULL, NULL, '10:00', '11:30', 127, '', '{4}'),
  (3, 7, '2026-12-23', '2026-12-25', '14:00', '15:30', 127, '7', '{5}'), (4, 10, NULL, NULL, '14:00', '15:30', 127, '', '{5}');
INSERT INTO photos (id, content_type, data) VALUES ('portrait3', 'image/jpeg', '\x00'), ('own4', 'image/jpeg', '\x00');
INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES (3, 'portrait3');
INSERT INTO credentials (person_kind, person_id, photo_id) VALUES ('teacher', 4, 'own4');
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (11, 1, 'Ali', 'Valiyev', '', '{1}'), (12, 2, 'Bek', 'Other', '', '{1}'),
  (13, 3, 'New', 'Child', '', '{1}');
INSERT INTO enrollments (group_id, student_client_id, weekdays, begin_date) VALUES (7, 11, 127, '2026-10-01'), (8, 11, 127, '2026-10-01'), (10, 12, 127, NULL), (7, 12, 127, NULL);
INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (20, 1, 't'), (21, 1, 't');
INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by) VALUES (3, 20, 't'), (5, 21, 't');
INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids)
  SELECT g, d::date, 90, CASE g WHEN 7 THEN '{1}'::int[] WHEN 8 THEN '{2}' ELSE '{4}' END
  FROM unnest(ARRAY[7, 8, 10]) g, unnest(ARRAY['2026-12-22', '2026-12-24', '2026-12-26', '2027-01-02']) d;
-- Before: HolliHop's own marks, a group left behind.
INSERT INTO attendance_records (group_id, student_client_id, date, pass) VALUES (7, 11, '2026-12-22', false), (8, 11, '2026-12-22', true), (9, 11, '2026-09-10', false),
  (7, 12, '2026-12-22', true);
-- Homework of 22 December, not done; Bek's done.
INSERT INTO homework_checks (id, group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at, status, finished_at) VALUES
  ('00000000-0000-4000-8000-000000000001', 7, '2026-12-22', 20, '{3}', '2026-12-22T14:00+05', '2026-12-22T15:30+05', 'finished', '2026-12-22T14:20+05');
INSERT INTO homework_marks (check_id, student_client_id, done, marked_by) VALUES ('00000000-0000-4000-8000-000000000001', 11, false, 20), ('00000000-0000-4000-8000-000000000001', 12, true, 20);
-- Weekly grades: 14 to 20 December (4.4), 7 to 13 (2.0), one of another child; a lesson's grade of the group before.
INSERT INTO week_ratings (group_id, student_client_id, week, teacher_id, homework, progress, activity, attendance, behavior, comment, given_at) VALUES
  (7, 11, '2026-12-14', 3, 20, 16, 16, 20, 16, 'Good week', '2026-12-19T23:30+05'), (7, 11, '2026-12-07', 3, 8, 8, 8, 8, 8, '', '2026-12-13T10:00+05'),
  (7, 12, '2026-12-14', 3, 0, 0, 0, 0, 0, 'Secret of Bek', '2026-12-19T10:00+05');
INSERT INTO lesson_ratings (group_id, student_client_id, lesson_date, teacher_id, homework, progress, activity, attendance, behavior, comment) VALUES
  (9, 11, '2026-09-08', 3, 20, 20, 20, 20, 20, 'x');
-- A monthly exam of 12 December: 31 of 40, out on the 14th; the one of 1 December missed, long out.
INSERT INTO exams (id, kind, academic_year, title, created_by) VALUES ('00000000-0000-4000-8000-0000000000e1', 'monthly', '2026/2027', 'December test', 't'),
  ('00000000-0000-4000-8000-0000000000e2', 'monthly', '2026/2027', 'November test', 't');
INSERT INTO exam_groups (exam_id, group_id, subject) SELECT id, 7, 'math' FROM exams;
INSERT INTO exam_tests (id, code, title, subject, source, state, created_by) SELECT ('00000000-0000-4000-8000-0000000000f' || n)::uuid, 'P' || n, 'Paper', 'math', 'import', 'review', 't' FROM generate_series(1, 2) n;
INSERT INTO exam_sessions (id, exam_id, paper_id, subject, starts_at, minutes, published_at, created_by) VALUES
  ('00000000-0000-4000-8000-0000000000a1', '00000000-0000-4000-8000-0000000000e1', '00000000-0000-4000-8000-0000000000f1', 'math', '2026-12-12T10:00+05', 70, '2026-12-14T10:00+05', 't'),
  ('00000000-0000-4000-8000-0000000000a2', '00000000-0000-4000-8000-0000000000e2', '00000000-0000-4000-8000-0000000000f2', 'math', '2026-12-01T10:00+05', 70, '2026-12-02T10:00+05', 't');
INSERT INTO exam_seats (session_id, student_client_id, group_id, status, correct, total) VALUES
  ('00000000-0000-4000-8000-0000000000a1', 11, 7, 'checked', 31, 40), ('00000000-0000-4000-8000-0000000000a2', 11, 7, 'absent', NULL, NULL);
INSERT INTO term_grades (student_client_id, group_id, academic_year, term, exam_id, score, maximum, awarded_on, updated_by) VALUES
  (11, 7, '2026/2027', 'monthly', '00000000-0000-4000-8000-0000000000e1', 31, 40, '2026-12-12', 'December test');
INSERT INTO notifications (person_kind, person_id, kind, title, body) VALUES ('parent', 11, 'rating', 'x', 'x'), ('parent', 11, 'attendance', 'y', 'y'), ('parent', 12, 'rating', 'z', 'z');
UPDATE parent_settings SET school_phone = '+998712000000';`

type fixture struct {
	*Service
	pool *pgxpool.Pool
	now  time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), world); err != nil {
		t.Fatal(err)
	}
	tz, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	f := &fixture{pool: pool, now: time.Date(2026, 12, 24, 13, 0, 0, 0, tz)}
	clock := func() time.Time { return f.now }
	dir := people.NewDirectory(pool)
	hw := homework.NewService(pool, tz, log)
	hw.SetClock(clock)
	ex := exams.NewService(pool, tz, log)
	ex.SetClock(clock)
	ra := rating.NewService(pool)
	rating.NewHandler(ra, tz, nil, nil).SetClock(clock)
	f.Service = NewService(pool, Sources{Parents: parents.NewService(pool, dir, nil, nil, ""), Homework: hw, Rating: ra, Exams: ex, People: dir, Push: push.NewService(pool)})
	f.SetClock(clock)
	return f
}

var ali = parents.Session{ID: 1, Student: 11, DeviceID: "p"}

func text(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestHome(t *testing.T) {
	f := newFixture(t)
	h, err := f.Home(t.Context(), ali)
	if err != nil {
		t.Fatal(err)
	}
	if h.Child.FirstName != "Ali" || h.Today != "2026-12-24" || h.Unread != 2 {
		t.Errorf("%+v", h)
	}
	if len(h.LessonsToday) != 2 || h.LessonsToday[0].Group.Name != "English B" || h.LessonsToday[0].State != homework.LessonNotRecorded ||
		h.LessonsToday[1].State != homework.LessonPlanned || h.NextLesson == nil || h.NextLesson.Group.ID != 7 || *h.NextLesson.Begin != "14:00" {
		t.Errorf("today: %s next %s", text(t, h.LessonsToday), text(t, h.NextLesson))
	}
	// Attention first (homework not done and the absence of the 22nd), then the newest.
	var got []string
	for _, n := range h.News {
		got = append(got, fmt.Sprintf("%s %s %v %s", n.Kind, n.Date, n.Attention, n.Open))
	}
	want := []string{
		"lesson 2026-12-22 true /parent/attendance/7?day=2026-12-22",
		"lesson 2026-12-22 true /parent/attendance/8?day=2026-12-22",
		"week 2026-12-19 false /parent/rating?week=2026-12-14&group=7",
		"exam 2026-12-14 false /parent/rating?exam=00000000-0000-4000-8000-0000000000e1&group=7",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("news:\n%s", strings.Join(got, "\n"))
	}
	if w := h.News[2].Week; w == nil || w.Grade != 4.4 || w.Homework != 5 || *w.Comment != "Good week" || *w.TeacherName != "Sarvar Karimov" || *w.Subject != "math" {
		t.Errorf("the week: %s", text(t, h.News[2]))
	}
	if e := h.News[3].Exam; e == nil || *e.Grade != 3.9 || *e.Percent != 77.5 || *e.Score != 31 {
		t.Errorf("the exam: %s", text(t, h.News[3]))
	}

	// A child with nothing: empty lists, no nulls where the app expects lists.
	h, err = f.Home(t.Context(), parents.Session{Student: 13, DeviceID: "p"})
	if err != nil || !strings.Contains(text(t, h), `"lessons_today":[],"next_lesson":null,"unread":0,"news":[]`) {
		t.Errorf("nothing yet: %s %v", text(t, h), err)
	}
}

func TestGrades(t *testing.T) {
	f := newFixture(t)
	g, err := f.Grades(t.Context(), 11)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text(t, g), "Bek") {
		t.Errorf("another child's: %s", text(t, g))
	}
	if len(g.Subjects) != 3 || g.Subjects[0].Group.Name != "English B" || g.Subjects[1].Group.Name != "Math A" || g.Subjects[2].Group.Name != "Old Math" ||
		!g.Subjects[0].Now || !g.Subjects[1].Now || g.Subjects[2].Now {
		t.Fatalf("subjects: %s", text(t, g))
	}
	// Nothing yet is null, never 0.
	if e := g.Subjects[0]; !strings.Contains(text(t, e), `"course":{"grade":null,"percent":null,"so_far":true,"from":null,"to":null,"parts":[]},"weeks":[],"exams":[],"earlier":[]`) || *e.Subject != "english" {
		t.Errorf("nothing yet: %s", text(t, e))
	}
	// Ratings 88 and 40 (64), exams 77.5 and a missed one (38.75): (10 x 64 + 20 x 38.75) / 30 = 47.2.
	m := g.Subjects[1]
	want := `{"grade":2.4,"percent":47.2,"so_far":true,"from":null,"to":null,"parts":[` +
		`{"part":"teachers","grade":3.2,"percent":64,"weight":33.3,"count":2},{"part":"monthly","grade":1.9,"percent":38.8,"weight":66.7,"count":2}]}`
	if text(t, m.Course) != want {
		t.Errorf("the course: %s", text(t, m.Course))
	}
	if len(m.Weeks) != 2 || m.Weeks[0].Week != "2026-12-14" || m.Weeks[0].GivenOn != "2026-12-19" || m.Weeks[1].Grade != 2 {
		t.Errorf("weeks: %s", text(t, m.Weeks))
	}
	if len(m.Exams) != 2 || m.Exams[0].Title != "December test" || m.Exams[1].Status != "absent" || m.Exams[1].Grade != nil || m.Exams[1].Percent != nil {
		t.Errorf("exams: %s", text(t, m.Exams))
	}
	if o := g.Subjects[2]; len(o.Weeks) != 0 && (o.Weeks[0].From != "lessons" || o.Weeks[0].Grade != 5 || o.Weeks[0].Comment != nil) || o.Course.Grade == nil || *o.Course.Grade != 5 {
		t.Errorf("the group before: %s", text(t, o))
	}
	if g.Month == nil || g.Month.Month != "2026-12" || g.Month.Place != nil {
		t.Errorf("the month: %s", text(t, g.Month))
	}
	for percent, grade := range map[float64]float64{0: 0, 100: 5, 78.3: 3.9, 50: 2.5, 99.1: 5} {
		if got := exams.OutOfFive(percent); got != grade {
			t.Errorf("%v%% is %v, want %v", percent, got, grade)
		}
	}
}

func TestDiary(t *testing.T) {
	f := newFixture(t)
	d, err := f.Diary(t.Context(), 11, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Month != "2026-12" || !reflect.DeepEqual(d.Months, []string{"2026-12", "2026-09"}) || len(d.Days) != 2 || len(d.Coming) != 1 ||
		d.Days[0].Date != "2026-12-24" || d.Days[1].Date != "2026-12-22" || d.Coming[0].Date != "2026-12-26" || len(d.Coming[0].Lessons) != 2 {
		t.Fatalf("the month: %s", text(t, d))
	}
	if want := (Summary{Lessons: 2, Came: 1, Absent: 1, HomeworkNotDone: 1}); d.Summary != want {
		t.Errorf("summary: %+v", d.Summary)
	}
	english, math := d.Days[1].Lessons[0], d.Days[1].Lessons[1]
	if english.State != homework.LessonAbsent || english.Homework != nil || math.State != homework.LessonPresent || *math.Homework != homework.HomeworkNotDone || math.Room != "7" {
		t.Errorf("22 December: %s", text(t, d.Days[1]))
	}
	// A month of a group the child has left; a lesson the schedule has forgotten has no times.
	d, err = f.Diary(t.Context(), 11, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(d.Days) != 1 || d.Days[0].Lessons[0].Begin != nil || d.Days[0].Lessons[0].Group.Name != "Old Math" || d.Summary.Came != 1 {
		t.Errorf("September: %s %v", text(t, d), err)
	}
	for _, m := range []time.Time{time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)} {
		if _, err := f.Diary(t.Context(), 11, m); !errors.Is(err, ErrMonth) {
			t.Errorf("%v: %v", m, err)
		}
	}
}

func TestTeachers(t *testing.T) {
	f := newFixture(t)
	page := func() (Teachers, string) {
		t.Helper()
		out, err := f.Teachers(t.Context(), 11)
		if err != nil {
			t.Fatal(err)
		}
		return out, text(t, out)
	}
	_, raw := page()
	// Not the substitute of three days, not the one who left, not another group's;
	// a photo only of the school's; a support teacher without a number or a username.
	want := `{"teachers":[{"id":4,"name":"Dilnoza Aliyeva","photo_url":null,"phone":null,"telegram":null,"groups":[{"id":8,"name":"English B","subject":"english"}]},` +
		`{"id":3,"name":"Sarvar Karimov","photo_url":"/v1/photos/portrait3","phone":"+998900000003","telegram":"sarvar_math","groups":[{"id":7,"name":"Math A","subject":"math"}]}],` +
		`"support_teachers":[{"id":20,"name":"Aziz Support","photo_url":null,"groups":[{"id":7,"name":"Math A","subject":"math"}]}],"school":{"phone":"+998712000000"}}`
	if raw != want {
		t.Fatalf("teachers:\n%s\n%s", raw, want)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := f.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	phone := func() string {
		out, _ := page()
		if out.Teachers[0].Phone == nil {
			return ""
		}
		return *out.Teachers[0].Phone
	}
	// The staff list's number where HolliHop has none, unless it is somebody else's too.
	exec(`INSERT INTO staff (name, phone, teacher_id) VALUES ('Dilnoza Aliyeva', '+998900000044', 4)`)
	if phone() != "+998900000044" {
		t.Errorf("the staff list's: %q", phone())
	}
	for name, sql := range map[string]string{
		"a colleague's on the staff list": `INSERT INTO staff (name, phone) VALUES ('Mentor', '+998900000044')`,
		"another teacher's in HolliHop":   `UPDATE staff SET phone = '+998900000005'`,
		"not a number":                    `UPDATE staff SET phone = 'ask the office'`,
		"they have left":                  `UPDATE staff SET left_at = now()`,
	} {
		exec(sql)
		if got := phone(); got != "" {
			t.Errorf("%s: %q", name, got)
		}
		exec(`DELETE FROM staff WHERE teacher_id IS NULL; UPDATE staff SET phone = '+998900000044', left_at = NULL`)
	}
	// Nobody for a child with no group, and still the school's phone.
	if out, err := f.Teachers(t.Context(), 13); err != nil || text(t, out) != `{"teachers":[],"support_teachers":[],"school":{"phone":"+998712000000"}}` {
		t.Errorf("no groups: %+v %v", out, err)
	}
}

func TestTeachersOf(t *testing.T) {
	today := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	day := func(d int) pgtype.Date { return pgtype.Date{Time: today.AddDate(0, 0, d), Valid: true} }
	none := pgtype.Date{}
	slot := func(from, to pgtype.Date, weekdays int16, ids ...int32) parentpagesdb.GroupSlotsRow {
		return parentpagesdb.GroupSlotsRow{GroupID: 7, BeginDate: from, EndDate: to, Weekdays: weekdays, TeacherIds: ids}
	}
	type slots = []parentpagesdb.GroupSlotsRow
	for name, c := range map[string]struct {
		slots    slots
		weekdays int32
		want     []int32
	}{
		"now, not the next":           {slots{slot(none, day(10), 1, 3), slot(day(11), none, 1, 4)}, 0, []int32{3}},
		"it begins later":             {slots{slot(day(5), none, 1, 4), slot(day(5), none, 2, 5), slot(day(20), none, 1, 6)}, 0, []int32{4, 5}},
		"a substitute for one lesson": {slots{slot(none, none, 1, 3), slot(day(0), day(0), 8, 5)}, 0, []int32{3}},
		"a whole week isn't one-time": {slots{slot(day(-6), day(0), 1, 5)}, 0, []int32{5}},
		"two teachers, once each":     {slots{slot(none, none, 1, 3, 4), slot(none, none, 4, 4)}, 0, []int32{3, 4}},
		"only the child's weekdays":   {slots{slot(none, none, 1, 3), slot(none, none, 2, 4)}, 2, []int32{4}},
		"another group's":             {slots{{GroupID: 8, TeacherIds: []int32{3}}}, 0, nil},
	} {
		if got := teachersOf(c.slots, 7, c.weekdays, today); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
