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
	"github.com/nazacd/makonbook-api/internal/platform/scope"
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
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired, telegram_username, telegram_confirmed_at) VALUES
  (3, 'Sarvar', 'Karimov', '90 000 00 03', '+998900000003', false, 'sarvar_math', now()),
  (4, 'Dilnoza', 'Aliyeva', '', NULL, false, 'not_confirmed', NULL),
  (5, 'Once', 'Substitute', '90 000 00 05', '+998900000005', false, NULL, NULL),
  (6, 'Gone', 'Teacher', '90 000 00 06', NULL, true, NULL, NULL),
  (20, 'Aziz', 'Support', '90 000 00 20', '+998900000020', false, 'private_support', now()),
  (21, 'Other', 'Support', '90 000 00 21', '+998900000021', false, NULL, NULL);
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
	if want := `{"lessons":0,"came":0,"late":0,"absent":0,"absent_hollihop":1,"homework_done":0,"homework_not_done":1}`; text(t, d.Summary) != want {
		t.Errorf("summary, with HolliHop's attendance alone: %s", text(t, d.Summary))
	}
	english, math := d.Days[1].Lessons[0], d.Days[1].Lessons[1]
	if english.State != homework.LessonAbsent || english.Homework != nil || math.State != homework.LessonNotRecorded || *math.Homework != homework.HomeworkNotDone || math.Room != "7" {
		t.Errorf("22 December: %s", text(t, d.Days[1]))
	}
	// A month of a group the child has left; a lesson the schedule has forgotten has no times.
	d, err = f.Diary(t.Context(), 11, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(d.Days) != 1 || d.Days[0].Lessons[0].Begin != nil || d.Days[0].Lessons[0].Group.Name != "Old Math" ||
		d.Days[0].Lessons[0].State != homework.LessonNotRecorded || d.Summary.Lessons != 0 {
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
		if got := teachersOf(slotsOf(c.slots, 7, c.weekdays, today), nil, nil, today); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

func (f *fixture) exec(t *testing.T, sql string) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// What a parent reads is known (spec 12.6): the app's attendance for good, and
// of HolliHop only what a person must have set there.
func TestOnlyWhatIsKnown(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) SELECT 7, d::date, 90, '{1}' FROM generate_series('2026-12-01'::date, '2026-12-10', '1 day') d`)
	// day: the app's mark of Ali ("" none), of Bek, who closed it, what became of
	// the write to HolliHop, HolliHop's marks of the two ("" none).
	for _, c := range []struct{ day, ali, bek, by, write, hhAli, hhBek, want string }{
		{"01", "absent", "present", "teacher", "", "false", "false", "absent"},       // told by a message; the write never got there
		{"02", "", "", "", "", "false", "false", "not_recorded"},                     // nobody took it
		{"03", "absent", "absent", "auto", "", "false", "false", "not_recorded"},     // closed by itself
		{"04", "", "", "", "", "false", "true", "not_recorded"},                      // HolliHop alone never says that somebody came
		{"05", "", "", "", "", "true", "false", "absent"},                            // a person set it there
		{"06", "absent", "absent", "auto", "sent", "true", "true", "not_recorded"},   // HolliHop repeats what nobody took
		{"07", "absent", "absent", "auto", "set_manually", "true", "true", "absent"}, // a person had set it there
		{"08", "present", "absent", "teacher", "sent", "true", "true", "present"},    // the app says they came
		{"09", "absent", "absent", "auto", "dry_run", "true", "true", "absent"},      // the app wrote nothing: a person did
		{"10", "absent", "absent", "auto", "sent", "false", "true", "not_recorded"},  // and "not absent" is no "came"
	} {
		day := "2026-12-" + c.day
		if c.ali != "" {
			f.exec(t, fmt.Sprintf(`WITH s AS (INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at, finished_at, finished_by)
					VALUES (7, '%[1]s', 3, '\x00', '%[1]sT14:00+05', '%[1]sT15:30+05', '%[1]sT15:45+05', '%[2]s') RETURNING id),
				m AS (INSERT INTO attendance_marks (session_id, student_client_id, state, source, updated_at) SELECT s.id, x.st, x.state, 'auto', timestamptz '%[1]sT15:45+05'
					FROM s, (VALUES (11, '%[3]s'), (12, '%[4]s')) x(st, state))
				INSERT INTO hollihop_outbox (session_id, group_id, student_client_id, date, pass, status, created_at) SELECT s.id, 7, 11, '%[1]s', true, x, now() FROM s, unnest(string_to_array('%[5]s', ',')) x WHERE x <> ''`,
				day, c.by, c.ali, c.bek, c.write))
		}
		f.exec(t, fmt.Sprintf(`INSERT INTO attendance_records (group_id, student_client_id, date, pass) VALUES (7, 11, '%[1]s', %[2]s), (7, 12, '%[1]s', %[3]s)`, day, c.hhAli, c.hhBek))
		list, err := f.homework.ChildLessons(t.Context(), 11, mustDay(day), mustDay(day))
		if err != nil || len(list) != 1 || list[0].State != c.want {
			t.Errorf("%s (%s, %s in HolliHop, %s): %s, want %s (%v)", day, c.ali, c.hhAli, c.write, text(t, list), c.want, err)
		}
	}
	// "X of Y" is of the app's attendance alone; HolliHop's absences are apart
	// (those of the 5th, 7th, 9th, and English on the 22nd).
	d, err := f.Diary(t.Context(), 11, time.Time{})
	if want := `{"lessons":2,"came":1,"late":0,"absent":1,"absent_hollihop":4,"homework_done":0,"homework_not_done":1}`; err != nil || text(t, d.Summary) != want {
		t.Errorf("summary: %s %v", text(t, d.Summary), err)
	}
}

func mustDay(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

// Two lessons of a group on one day are two (S3), and the lessons before a
// renewed enrollment stay in the diary (S4).
func TestTwoLessonsADayAndARenewal(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (11, 7, '15:35', '16:30', 127, '7', '{3}'), (12, 7, '18:00', '19:30', 127, '8', '{3}');
UPDATE lesson_days SET schedule_item_ids = '{12,1,11}' WHERE group_id = 7 AND date = '2026-12-24';
UPDATE enrollments SET begin_date = '2026-12-23', joined = '2026-10-01' WHERE group_id = 7 AND student_client_id = 11;
DELETE FROM attendance_records; INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (7, '2026-12-15', 90, '{1}')`)
	h, err := f.Home(t.Context(), ali)
	if err != nil {
		t.Fatal(err)
	}
	var times []string
	for _, l := range h.LessonsToday {
		times = append(times, *l.Begin+"-"+*l.End+" "+l.Room+" "+l.State)
	}
	if want := []string{"10:00-11:30  not_recorded", "14:00-16:30 7 planned", "18:00-19:30 8 planned"}; !reflect.DeepEqual(times, want) {
		t.Errorf("today: %q", times)
	}
	f.now = f.now.Add(4 * time.Hour) // 17:00
	if h, err = f.Home(t.Context(), ali); err != nil || h.NextLesson == nil || *h.NextLesson.Begin != "18:00" || h.NextLesson.Date != "2026-12-24" {
		t.Errorf("next at 17:00: %s %v", text(t, h.NextLesson), err)
	}
	d, err := f.Diary(t.Context(), 11, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var math []string
	for _, day := range d.Days {
		for _, l := range day.Lessons {
			if l.Group.ID == 7 && l.Date < "2026-12-24" {
				math = append(math, l.Date)
			}
		}
	}
	if want := []string{"2026-12-22", "2026-12-15"}; !reflect.DeepEqual(math, want) {
		t.Errorf("before the renewal: %v", math)
	}
}

// A planned final ends no course, and the big grade stays (P2).
func TestTheGradeStays(t *testing.T) {
	f := newFixture(t)
	math := func() SubjectGrades {
		t.Helper()
		g, err := f.Grades(t.Context(), 11)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range g.Subjects {
			if s.Group.ID == 7 {
				return s
			}
		}
		t.Fatal("no Math A")
		return SubjectGrades{}
	}
	f.exec(t, `INSERT INTO exams (id, kind, academic_year, title, created_by) VALUES ('00000000-0000-4000-8000-0000000000e3', 'final', '2026/2027', 'Final', 't');
INSERT INTO exam_groups (exam_id, group_id, subject) VALUES ('00000000-0000-4000-8000-0000000000e3', 7, 'math');
INSERT INTO exam_tests (id, code, title, subject, source, state, created_by) VALUES ('00000000-0000-4000-8000-0000000000f3', 'P3', 'Paper', 'math', 'import', 'review', 't');
INSERT INTO exam_sessions (id, exam_id, paper_id, subject, starts_at, minutes, created_by) VALUES
  ('00000000-0000-4000-8000-0000000000a3', '00000000-0000-4000-8000-0000000000e3', '00000000-0000-4000-8000-0000000000f3', 'math', '2027-01-20T10:00+05', 70, 't')`)
	if m := math(); m.Course.Grade == nil || *m.Course.Grade != 2.4 || !m.Course.SoFar || *m.Course.To != "2027-01-20" || len(m.Earlier) != 0 {
		t.Errorf("a final is planned: %s", text(t, m))
	}
	// It is over, its results aren't out, nothing yet in the next course.
	f.now = f.now.AddDate(0, 0, 30)
	if m := math(); m.Course.Grade == nil || *m.Course.Grade != 2.4 || !m.Course.SoFar || len(m.Earlier) != 0 {
		t.Errorf("the final was sat: %s", text(t, m))
	}
	// They are out: the finished course's grade stays until the next has one.
	f.exec(t, `UPDATE exam_sessions SET published_at = '2027-01-21T10:00+05' WHERE id = '00000000-0000-4000-8000-0000000000a3';
INSERT INTO exam_seats (session_id, student_client_id, group_id, status, correct, total) VALUES ('00000000-0000-4000-8000-0000000000a3', 11, 7, 'checked', 40, 40);
INSERT INTO term_grades (student_client_id, group_id, academic_year, term, exam_id, score, maximum, awarded_on, updated_by) VALUES (11, 7, '2026/2027', 'final', '00000000-0000-4000-8000-0000000000e3', 40, 40, '2027-01-20', 't')`)
	if m := math(); m.Course.Grade == nil || m.Course.SoFar || *m.Course.Percent != 77.4 || len(m.Earlier) != 0 {
		t.Errorf("the final is out: %s", text(t, m))
	}
	// One good week isn't enough to take its place; three are (T4), or an exam.
	f.exec(t, `INSERT INTO week_ratings (group_id, student_client_id, week, teacher_id, homework, progress, activity, attendance, behavior, given_at) VALUES (7, 11, '2027-01-25', 3, 20, 20, 20, 20, 20, now())`)
	f.now = f.now.AddDate(0, 0, 5)
	if m := math(); m.Course.SoFar || *m.Course.Percent != 77.4 || len(m.Earlier) != 0 || len(m.Weeks) != 3 {
		t.Errorf("one week of the next course: %s", text(t, m))
	}
	f.exec(t, `INSERT INTO week_ratings (group_id, student_client_id, week, teacher_id, homework, progress, activity, attendance, behavior, given_at) SELECT 7, 11, w::date, 3, 20, 20, 20, 20, 20, now() FROM unnest(ARRAY['2027-02-01', '2027-02-08']) w`)
	f.now = f.now.AddDate(0, 0, 14)
	if m := math(); m.Course.Grade == nil || *m.Course.Grade != 5 || !m.Course.SoFar || len(m.Earlier) != 1 || m.Earlier[0].SoFar || *m.Earlier[0].Percent != 77.4 {
		t.Errorf("the next course has a grade: %s", text(t, m))
	}
}

// The lowest monthly test that is left out says so (S5); a grade is rounded
// once (S6): 78.95 % is 3.9 of 5, though it reads 79 %.
func TestDroppedAndRoundedOnce(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE grade_settings SET drop_lowest_monthly = true;
DELETE FROM week_ratings; DELETE FROM lesson_ratings; DELETE FROM exam_seats; DELETE FROM term_grades;
INSERT INTO term_grades (student_client_id, group_id, academic_year, term, exam_id, score, maximum, awarded_on, updated_by) VALUES
  (11, 7, '2026/2027', 'monthly', '00000000-0000-4000-8000-0000000000e1', 75, 95, '2026-12-12', 't'), (11, 7, '2026/2027', 'monthly', '00000000-0000-4000-8000-0000000000e2', 75, 95, '2026-12-01', 't')`)
	g, err := f.Grades(t.Context(), 11)
	if err != nil {
		t.Fatal(err)
	}
	m := g.Subjects[1]
	if *m.Course.Percent != 78.9 || *m.Course.Grade != 3.9 || *m.Exams[0].Grade != 3.9 || !m.Exams[0].Counts {
		t.Errorf("75 of 95: %s", text(t, m))
	}
	f.exec(t, `UPDATE term_grades SET score = 78.96, maximum = 100; INSERT INTO exams (id, kind, academic_year, title, created_by) VALUES ('00000000-0000-4000-8000-0000000000e4', 'monthly', '2026/2027', 'October test', 't');
INSERT INTO exam_groups (exam_id, group_id, subject) VALUES ('00000000-0000-4000-8000-0000000000e4', 7, 'math');
INSERT INTO term_grades (student_client_id, group_id, academic_year, term, exam_id, score, maximum, awarded_on, updated_by) VALUES
  (11, 7, '2026/2027', 'monthly', '00000000-0000-4000-8000-0000000000e4', 10, 100, '2026-10-12', 't')`)
	if g, err = f.Grades(t.Context(), 11); err != nil {
		t.Fatal(err)
	}
	m = g.Subjects[1]
	if *m.Course.Percent != 79 || *m.Course.Grade != 3.9 || m.Course.Parts[0].Grade != 3.9 || m.Course.Parts[0].Count != 2 {
		t.Errorf("78.96 %%: %s", text(t, m.Course))
	}
	if len(m.Exams) != 3 || !m.Exams[0].Counts || m.Exams[2].Counts || *m.Exams[0].Grade != 3.9 {
		t.Errorf("the one left out: %s", text(t, m.Exams))
	}
}

// A group that starts next month isn't the child's yet, nor its teacher (S2).
func TestNotYetInTheGroup(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `INSERT INTO enrollments (group_id, student_client_id, weekdays, begin_date) VALUES (10, 11, 127, '2027-01-10');
DELETE FROM attendance_records WHERE student_client_id = 11 AND group_id = 10`)
	out, err := f.Teachers(t.Context(), 11)
	if err != nil || len(out.Teachers) != 2 {
		t.Errorf("teachers: %s %v", text(t, out), err)
	}
	g, err := f.Grades(t.Context(), 11)
	if err != nil || len(g.Subjects) != 3 {
		t.Errorf("grades: %s %v", text(t, g.Subjects), err)
	}
	// A renewal that begins on Monday is no new group.
	f.exec(t, `UPDATE enrollments SET joined = '2026-10-01' WHERE begin_date = '2027-01-10'`)
	if out, err = f.Teachers(t.Context(), 11); err != nil || len(out.Teachers) != 3 {
		t.Errorf("a renewal: %s %v", text(t, out), err)
	}
}

// A substitute the office puts in the teacher's place isn't shown with a
// number, and the teacher stays (spec 12.7); one who goes on is the teacher.
func TestSubstituteInPlace(t *testing.T) {
	f := newFixture(t)
	math := func() (names []string) {
		t.Helper()
		out, err := f.Teachers(t.Context(), 11)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range out.Teachers {
			for _, g := range x.Groups {
				if g.ID == 7 {
					names = append(names, x.Name)
				}
			}
		}
		return names
	}
	taught := func(teacher, from, to int) {
		f.exec(t, fmt.Sprintf(`INSERT INTO week_lesson_teachers (group_id, day, teacher_ids, seen_at) SELECT 7, d::date, '{%d}', now() FROM generate_series('2026-12-24'::date - %d, '2026-12-24'::date - %d, '2 days') d
			ON CONFLICT (group_id, day) DO UPDATE SET teacher_ids = EXCLUDED.teacher_ids`, teacher, from, to))
	}
	f.exec(t, `DELETE FROM schedule_items WHERE id = 3`)
	taught(3, 20, 2)
	if got := math(); !reflect.DeepEqual(got, []string{"Sarvar Karimov"}) {
		t.Errorf("an ordinary day: %v", got)
	}
	f.exec(t, `UPDATE schedule_items SET teacher_ids = '{5}' WHERE id = 1`)
	if got := math(); !reflect.DeepEqual(got, []string{"Sarvar Karimov"}) {
		t.Errorf("the substitute's day, before the lesson: %v", got)
	}
	taught(5, 0, 0)
	if got := math(); !reflect.DeepEqual(got, []string{"Sarvar Karimov"}) {
		t.Errorf("the substitute's day: %v", got)
	}
	taught(5, 8, 0) // for over a week: the group's teacher now
	if got := math(); !reflect.DeepEqual(got, []string{"Once Substitute"}) {
		t.Errorf("a week later: %v", got)
	}
	// Before the worker has written anything, who took the attendance tells it.
	f.exec(t, `DELETE FROM week_lesson_teachers;
INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at) SELECT 7, d::date, 3, '\x00', d, d FROM generate_series('2026-12-06'::timestamptz, '2026-12-20', '2 days') d`)
	if got := math(); !reflect.DeepEqual(got, []string{"Sarvar Karimov"}) {
		t.Errorf("by the attendance: %v", got)
	}
	// The teacher has left the school: whoever came for them is the teacher at once.
	taught(3, 20, 2)
	f.exec(t, `UPDATE teachers SET fired = true WHERE id = 3`)
	if got := math(); !reflect.DeepEqual(got, []string{"Once Substitute"}) {
		t.Errorf("the teacher left the school: %v", got)
	}
}

// A teacher's number is shown only when nobody else at the school has it (P3),
// however it is typed; the office reads why, and only the names it may see.
func TestOnlyTheTeachersOwnNumber(t *testing.T) {
	f := newFixture(t)
	shown := func(teacher int32) string {
		t.Helper()
		out, err := f.Teachers(t.Context(), 11)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range out.Teachers {
			if x.ID == teacher && x.Phone != nil {
				return *x.Phone
			}
		}
		return ""
	}
	why := func(sc scope.Offices) (string, []people.NumberHolder) {
		t.Helper()
		list, err := f.people.TeachersWithoutPhone(t.Context(), sc, mustDay("2026-12-24"))
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.ID == 3 {
				return x.Kind, x.Others
			}
		}
		return "", nil
	}
	novza, buxoro := scope.Offices{IDs: []int32{1}}, scope.Offices{IDs: []int32{2}}
	f.exec(t, `INSERT INTO offices (id, name) VALUES (2, 'Buxoro'); UPDATE groups SET office_id = 2 WHERE id = 10;
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (9, 10, '18:00', '19:00', 127, '', '{3}')`) // Sarvar in both branches
	if got := shown(3); got != "+998900000003" {
		t.Fatalf("theirs alone: %q", got)
	}
	undo := `DELETE FROM staff; DELETE FROM parent_contacts; DELETE FROM students WHERE client_id >= 50 OR client_id < 0; UPDATE teachers SET phone_raw = '90 000 00 05', first_name = 'Once', last_name = 'Substitute' WHERE id = 5;
UPDATE teachers SET phone_raw = '90 000 00 06', first_name = 'Gone', last_name = 'Teacher' WHERE id = 6`
	for name, c := range map[string]struct{ sql, shown, kind, holder string }{
		"another employee's": {`INSERT INTO staff (name, office_id, phone) VALUES ('Other Person', 1, '+998900000003')`, "", "phone_shared", "employee Other Person"},
		"another employee's, but the list has the teacher's own": {`INSERT INTO staff (name, phone) VALUES ('Other Person', '+998900000003');
			INSERT INTO staff (name, phone, teacher_id) VALUES ('Sarvar Karimov', '+998900000033', 3)`, "+998900000033", "", ""},
		"another teacher's, typed another way":  {`UPDATE teachers SET phone_raw = '8 (90) 000-00-03' WHERE id = 5`, "", "phone_shared", "teacher Once Substitute"},
		"a teacher's who left":                  {`UPDATE teachers SET phone_raw = '998900000003' WHERE id = 6`, "+998900000003", "", ""},
		"an employee's who left":                {`INSERT INTO staff (name, office_id, phone, left_at) VALUES ('Other Person', 1, '+998900000003', now())`, "+998900000003", "", ""},
		"their own row on the list, not joined": {`INSERT INTO staff (name, office_id, phone) VALUES ('Karimov Sarvar Aliyevich', 1, '+998900000003')`, "+998900000003", "", ""},
		"their own child's": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (50, 50, 'Lola', 'KARIMOVA', '900000003', '{1}')`,
			"+998900000003", "", ""},
		"their own child's parent": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (50, 50, 'Aziz', 'Karimov', '', '{1}');
			INSERT INTO parent_contacts (student_client_id, phone, position) VALUES (50, '+998900000003', 1)`, "+998900000003", "", ""},
		"a web account with the same first name": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, office_ids, source) VALUES (-1000009, -1000009, 'Sarvar', 'K', '+998900000003', '+998900000003', '{}', 'self')`,
			"", "phone_shared", "account Sarvar K"},
		"a web account with the same surname": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, office_ids, source) VALUES (-1000009, -1000009, 'Laziz', 'Karimov', '+998900000003', '+998900000003', '{}', 'self')`,
			"", "phone_shared", "account Laziz Karimov"},
		"their own web account": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, office_ids, source) VALUES (-1000009, -1000009, 'karimov', 'sarvar', '+998900000003', '+998900000003', '{}', 'self')`,
			"+998900000003", "", ""},
		"their own card from before": {`UPDATE teachers SET phone_raw = '998900000003', first_name = 'KARIMOV', last_name = 'Sarvar' WHERE id = 6`, "+998900000003", "", ""},
		"a student's": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (50, 50, 'Sonia', 'Umarova', '+998 90 000 00 03', '{1}')`,
			"", "phone_shared", "student Sonia Umarova"},
		"two students'": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (50, 50, 'Sonia', 'One', '900000003', '{1}'), (51, 51, 'Lola', 'Two', '900000003', '{1}')`,
			"", "phone_shared", "student Sonia One"},
		"a student's who left": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids, deactivated_at) VALUES (50, 50, 'Sonia', 'Karimova', '900000003', '{1}', now())`,
			"+998900000003", "", ""},
		"a parent's": {`INSERT INTO parent_contacts (student_client_id, phone, position) VALUES (12, '+998900000003', 1)`, "", "phone_shared", "parent Bek Other"},
		"a web account's": {`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, office_ids, source) VALUES (-1000009, -1000009, 'Web', 'Person', '+998900000003', '+998900000099', '{}', 'self')`,
			"", "phone_shared", "account Web Person"},
	} {
		f.exec(t, c.sql)
		if got := shown(3); got != c.shown {
			t.Errorf("%s: shown %q, want %q", name, got, c.shown)
		}
		kind, others := why(scope.Offices{All: true})
		if kind != c.kind || c.holder != "" && (len(others) == 0 || others[0].Name == nil || others[0].Kind+" "+*others[0].Name != c.holder) {
			t.Errorf("%s: the office reads %q %s", name, kind, text(t, others))
		}
		if c.holder != "" && strings.HasPrefix(c.holder, "account") {
			c.holder = "" // of no branch: nobody but who sees every branch
			if _, others := why(novza); len(others) != 1 || others[0].Name != nil {
				t.Errorf("%s: a branch reads %s", name, text(t, others))
			}
		}
		if _, others := why(buxoro); c.kind != "" && name != "another teacher's, typed another way" && !strings.HasPrefix(name, "a parent") && (len(others) == 0 || others[0].Name != nil) {
			t.Errorf("%s: another branch reads the name: %s", name, text(t, others))
		}
		f.exec(t, undo)
	}
	// The office says that it is the teacher's (T2): who and when, and back.
	f.exec(t, `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (50, 50, 'Sonia', 'Umarova', '900000003', '{1}')`)
	for name, c := range map[string]struct {
		sc    scope.Offices
		phone string
		err   error
	}{"another branch's admin": {scope.Offices{IDs: []int32{9}}, "+998900000003", people.ErrNotFound}, "a number that isn't theirs": {novza, "+998900000005", people.ErrNotTheirNumber}} {
		if err := f.people.SayPhone(t.Context(), c.sc, "Admin", 3, c.phone, true, mustDay("2026-12-24")); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := f.people.SayPhone(t.Context(), novza, "Nodira", 3, "90 000 00 03", true, mustDay("2026-12-24")); err != nil || shown(3) != "+998900000003" {
		t.Errorf("confirmed: %v, shown %q", err, shown(3))
	}
	said, err := f.people.SaidPhones(t.Context(), novza, mustDay("2026-12-24"))
	if err != nil || len(said) != 1 || said[0].By != "Nodira" || !said[0].Theirs || said[0].Phone != "+998900000003" || said[0].Name != "Sarvar Karimov" || time.Since(said[0].At) > time.Minute {
		t.Errorf("who said it: %s %v", text(t, said), err)
	}
	// Another number in HolliHop is another question.
	f.exec(t, `UPDATE teachers SET phone_raw = '90 000 00 05' WHERE id = 3`)
	if got := shown(3); got != "" {
		t.Errorf("another number since: %q", got)
	}
	f.exec(t, `UPDATE teachers SET phone_raw = '90 000 00 03' WHERE id = 3`)
	if err := f.people.TakeBackPhone(t.Context(), novza, 3, mustDay("2026-12-24")); err != nil || shown(3) != "" {
		t.Errorf("taken back: %v, shown %q", err, shown(3))
	}
	f.exec(t, undo)
	// A child of the same surname is family, and the number may be the mother's
	// (U2): the office sees which are shown so, and can say it isn't theirs.
	f.exec(t, `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (50, 50, 'Aziz', 'Karimov', '', '{1}');
INSERT INTO parent_contacts (student_client_id, phone, position) VALUES (50, '+998900000003', 1)`)
	family, err := f.people.FamilyPhones(t.Context(), novza, mustDay("2026-12-24"))
	if err != nil || len(family) != 1 || family[0].ID != 3 || family[0].Phone != "+998900000003" || len(family[0].Others) != 1 || *family[0].Others[0].Name != "Aziz Karimov" {
		t.Errorf("shown as family: %s %v", text(t, family), err)
	}
	if err := f.people.SayPhone(t.Context(), novza, "Nodira", 3, "+998900000003", false, mustDay("2026-12-24")); err != nil || shown(3) != "" {
		t.Errorf("not theirs: %v, shown %q", err, shown(3))
	}
	if kind, _ := why(novza); kind != "phone_refused" {
		t.Errorf("the office's list: %q", kind)
	}
	if family, _ := f.people.FamilyPhones(t.Context(), novza, mustDay("2026-12-24")); len(family) != 0 {
		t.Errorf("still shown as family: %s", text(t, family))
	}
	if err := f.people.TakeBackPhone(t.Context(), novza, 3, mustDay("2026-12-24")); err != nil || shown(3) != "+998900000003" {
		t.Errorf("taken back: %v, shown %q", err, shown(3))
	}
	f.exec(t, undo)
	// None at all, and no number.
	for raw, want := range map[string]string{"": "phone_missing", "ask the office": "phone_invalid"} {
		f.exec(t, `UPDATE teachers SET login_phone = NULL, phone_raw = '`+raw+`' WHERE id = 3`)
		if kind, _ := why(novza); kind != want || shown(3) != "" {
			t.Errorf("%q: %s", raw, kind)
		}
	}
}

// A teacher with one of the week's lessons stays (T4): who taught that
// weekday's lessons counts, not who taught most of the group's.
func TestOneLessonAWeek(t *testing.T) {
	f := newFixture(t)
	shown := func() (names []string) {
		t.Helper()
		out, err := f.Teachers(t.Context(), 11)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range out.Teachers {
			for _, g := range x.Groups {
				if g.ID == 7 {
					names = append(names, x.Name)
				}
			}
		}
		return names
	}
	// Sarvar on Monday to Friday (31), Once on Saturday (32), since 28 November.
	f.exec(t, `UPDATE schedule_items SET weekdays = 31, teacher_ids = '{3}' WHERE id = 1; UPDATE schedule_items SET weekdays = 32, begin_date = NULL, end_date = NULL WHERE id = 3;
INSERT INTO week_lesson_teachers (group_id, day, teacher_ids, seen_at) SELECT 7, d::date, CASE extract(isodow FROM d) WHEN 6 THEN '{5}'::int[] ELSE '{3}' END, now()
  FROM generate_series('2026-11-28'::date, '2026-12-23', '1 day') d WHERE extract(isodow FROM d) < 7`)
	both := []string{"Once Substitute", "Sarvar Karimov"}
	for day := range 14 {
		f.now = time.Date(2026, 12, 10+day, 13, 0, 0, 0, f.now.Location())
		if got := shown(); !reflect.DeepEqual(got, both) {
			t.Errorf("%s: %v", f.now.Format(time.DateOnly), got)
		}
	}
	// Somebody in the Saturday teacher's place for a day changes nothing.
	f.now = time.Date(2026, 12, 19, 13, 0, 0, 0, f.now.Location())
	f.exec(t, `UPDATE schedule_items SET teacher_ids = '{4}' WHERE id = 3; UPDATE week_lesson_teachers SET teacher_ids = '{4}' WHERE day = '2026-12-19'`)
	if got := shown(); !reflect.DeepEqual(got, both) {
		t.Errorf("a substitute on Saturday: %v", got)
	}
}
