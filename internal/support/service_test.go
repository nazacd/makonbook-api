package support

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// Branch 1 (Novza) and 2 (Buxoro). Teacher 3 teaches in Novza, 4 in Buxoro,
// 5 no group, 6 was fired. Students 11 and 12 are Novza's, 13 Buxoro's.
const fixtures = `
INSERT INTO offices (id, name) VALUES (1, 'Novza'), (2, 'Buxoro');
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES
  (7, 'Math A', 'ADV MATH', '', 'GROUP', 1), (9, 'Math B', 'ADV MATH', '', 'GROUP', 2);
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES
  (3, 'Sarvar', 'Karimov', '', false), (4, 'Dilnoza', 'Aliyeva', '', false), (5, 'Kamola', 'Nazarova', '', false),
  (6, 'Gone', 'Teacher', '', true);
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
  (1, 7, '10:00', '12:00', 5, '', '{3}'), (2, 9, '14:00', '15:00', 10, '', '{4}');
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES
  (11, 1, 'Ali', 'Valiyev', '', '{1}'), (12, 2, 'Bek', 'Aliyev', '', '{}'), (13, 3, 'Dana', 'Usmonova', '', '{2}');
INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, 11, 5), (7, 12, 5), (9, 13, 5);
`

// Monday 7 December 2026, 09:00 UTC (the tests' school time).
var monday = time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

func setup(t *testing.T) (*Service, *pgxpool.Pool, *time.Time) {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), fixtures); err != nil {
		t.Fatal(err)
	}
	// The migrations bring the old MakonBook's topics; the tests make their own.
	if n := count(t, pool, `SELECT count(*) FROM support_topics WHERE subject = 'math'`); n != 9 {
		t.Fatalf("math topics from the migrations: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM support_topics WHERE subject = 'english'`); n != 9 {
		t.Fatalf("english topics from the migrations: %d", n)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM support_topics`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool, time.UTC, nil)
	now := monday
	svc.SetClock(func() time.Time { return now })
	return svc, pool, &now
}

func code(err error) string {
	var s *StateError
	if errors.As(err, &s) {
		return s.Code
	}
	return ""
}

func isInput(err error) bool {
	var in *InputError
	return errors.As(err, &in)
}

func count(t *testing.T, pool *pgxpool.Pool, sql string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func requestOf(t *testing.T, svc *Service, student int32, id string) StudentRequest {
	t.Helper()
	v, err := svc.StudentView(t.Context(), student)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range v.Requests {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("request %s not found", id)
	return StudentRequest{}
}

func TestSupportTeachersByBranch(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	novza := scope.Offices{IDs: []int32{1}}
	buxoro := scope.Offices{IDs: []int32{2}}

	// HolliHop has no mark: a branch admin chooses among the teachers of
	// their branch's groups and those teaching no group; never the fired.
	opts, err := svc.Candidates(ctx, novza, "")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[int32]bool{}
	for _, c := range opts.Candidates {
		ids[c.ID] = true
	}
	if len(ids) != 2 || !ids[3] || !ids[5] || len(opts.Offices) != 1 || opts.Offices[0].Name != "Novza" {
		t.Fatalf("Novza's candidates: %+v", opts)
	}
	if opts, _ := svc.Candidates(ctx, all, "nazar"); len(opts.Candidates) != 1 || opts.Candidates[0].ID != 5 {
		t.Fatalf("search: %+v", opts.Candidates)
	}
	if opts, _ := svc.Candidates(ctx, all, ""); len(opts.Candidates) != 3 {
		t.Fatalf("every working teacher: %+v", opts.Candidates)
	}

	in := TeacherInput{TeacherID: 4, OfficeID: 1, Subjects: []string{"math"}, NoticeHours: 2, Active: true}
	if _, err := svc.AddTeacher(ctx, novza, "Aziza", in); !isInput(err) {
		t.Fatalf("Buxoro's teacher by Novza: %v", err)
	}
	in.TeacherID, in.OfficeID = 3, 2
	if _, err := svc.AddTeacher(ctx, novza, "Aziza", in); !isInput(err) {
		t.Fatalf("into another branch: %v", err)
	}
	in.TeacherID = 6
	in.OfficeID = 1
	if _, err := svc.AddTeacher(ctx, all, "Super", in); !isInput(err) {
		t.Fatalf("a fired teacher: %v", err)
	}
	in.TeacherID, in.MeetingLink = 3, "zoom"
	if _, err := svc.AddTeacher(ctx, novza, "Aziza", in); !isInput(err) {
		t.Fatalf("a link that isn't one: %v", err)
	}
	in.MeetingLink = "https://meet.example.com/abc"
	d, err := svc.AddTeacher(ctx, novza, "Aziza", in)
	if err != nil {
		t.Fatal(err)
	}
	if d.Profile.Name != "Sarvar Karimov" || d.Profile.Office.Name != "Novza" || d.AddedBy != "Aziza" || !d.Removable {
		t.Fatalf("added: %+v", d)
	}
	if _, err := svc.AddTeacher(ctx, all, "Super", in); code(err) != CodeTaken {
		t.Fatalf("twice: %v", err)
	}
	// Buxoro's admin doesn't see Novza's.
	if list, _ := svc.Teachers(ctx, buxoro); len(list) != 0 {
		t.Fatalf("Buxoro sees %d", len(list))
	}
	if _, err := svc.Teacher(ctx, buxoro, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Buxoro opens Novza's: %v", err)
	}
	if _, err := svc.ChangeTeacher(ctx, buxoro, "Admin", 3, TeacherInput{OfficeID: 2}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Buxoro changes Novza's: %v", err)
	}
	// Buxoro adds its own, and one teaching no group.
	if _, err := svc.AddTeacher(ctx, buxoro, "Bobur", TeacherInput{TeacherID: 4, OfficeID: 2, Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddTeacher(ctx, buxoro, "Bobur", TeacherInput{TeacherID: 5, OfficeID: 2, Active: true}); err != nil {
		t.Fatal(err)
	}
	if list, _ := svc.Teachers(ctx, all); len(list) != 3 {
		t.Fatalf("all: %d", len(list))
	}
	if ok, _ := svc.IsSupportTeacher(ctx, 3); !ok {
		t.Fatal("3 is a support teacher")
	}
	if ok, _ := svc.IsSupportTeacher(ctx, 6); ok {
		t.Fatal("6 isn't")
	}
	if err := svc.RemoveTeacher(ctx, buxoro, "Admin", 5); err != nil {
		t.Fatal(err)
	}

	// Topics are everyone's: super admins only.
	if _, err := svc.SaveTopic(ctx, novza, 0, TopicInput{Subject: "math", Name: "Linear equations", Minutes: 60, Capacity: 3, Active: true}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a branch admin adds a topic: %v", err)
	}
	if _, err := svc.SaveTopic(ctx, all, 0, TopicInput{Subject: "math", Name: "Linear equations", Minutes: 60, Capacity: 3, Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveTopic(ctx, all, 0, TopicInput{Subject: "math", Name: "linear EQUATIONS", Minutes: 60, Capacity: 3, Active: true}); !isInput(err) {
		t.Fatalf("the same name: %v", err)
	}
}

func TestSupportLessons(t *testing.T) {
	svc, pool, now := setup(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	if _, err := svc.AddTeacher(ctx, all, "Super", TeacherInput{TeacherID: 3, OfficeID: 1, Subjects: []string{"math"}, NoticeHours: 2,
		Room: "7", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddTeacher(ctx, all, "Super", TeacherInput{TeacherID: 4, OfficeID: 2, Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveTopic(ctx, all, 0, TopicInput{Subject: "math", Name: "Linear equations", Minutes: 60, Capacity: 2, Active: true}); err != nil {
		t.Fatal(err)
	}
	topics, err := svc.SaveTopic(ctx, all, 0, TopicInput{Subject: "english", Name: "Commas", Minutes: 45, Capacity: 5, Active: true})
	if err != nil {
		t.Fatal(err)
	}
	var linear, commas int64
	for _, tp := range topics {
		if tp.Name == "Commas" {
			commas = tp.ID
		} else {
			linear = tp.ID
		}
	}

	// Hours: no overlap within a day.
	if _, err := svc.SaveOwnHours(ctx, 3, []Window{{1, "14:00", "16:00"}, {1, "15:00", "17:00"}}); !isInput(err) {
		t.Fatalf("overlap: %v", err)
	}
	p, err := svc.SaveOwnHours(ctx, 3, []Window{{3, "14:00", "18:00"}, {1, "14:00", "18:00"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Hours) != 2 || p.Hours[0].Weekday != 1 || len(p.Topics) != 1 {
		t.Fatalf("planner: %+v", p)
	}
	if _, err := svc.Planner(ctx, 5); !errors.Is(err, ErrForbidden) {
		t.Fatalf("not a support teacher: %v", err)
	}

	// Students see the support teachers of their branches.
	v, err := svc.StudentView(ctx, 12) // no HolliHop office, but a Novza group
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Teachers) != 1 || v.Teachers[0].ID != 3 || len(v.Teachers[0].Hours) != 2 {
		t.Fatalf("Novza's student sees: %+v", v.Teachers)
	}
	if _, err := svc.Request(ctx, 13, RequestInput{TeacherID: 3, TopicID: linear}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Buxoro's student asks Novza's teacher: %v", err)
	}
	if _, err := svc.Request(ctx, 11, RequestInput{TeacherID: 3, TopicID: commas}); !isInput(err) {
		t.Fatalf("a subject they don't give: %v", err)
	}

	// Ali asks; it waits; the teacher is told.
	ali, err := svc.Request(ctx, 11, RequestInput{TeacherID: 3, TopicID: linear, Note: "slope"})
	if err != nil {
		t.Fatal(err)
	}
	if ali.Status != StatusWaiting || !ali.CanCancel || ali.Teacher.Name != "Sarvar Karimov" {
		t.Fatalf("Ali's request: %+v", ali)
	}
	if _, err := svc.Request(ctx, 11, RequestInput{TeacherID: 3, TopicID: linear}); code(err) != CodeRequested {
		t.Fatalf("twice: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE kind = 'support' AND person_kind = 'teacher' AND person_id = 3`); n != 1 {
		t.Fatalf("the teacher told: %d", n)
	}
	p, _ = svc.Planner(ctx, 3)
	if len(p.Waiting) != 1 || len(p.Waiting[0].Requests) != 1 || p.Waiting[0].Requests[0].Note != "slope" {
		t.Fatalf("waiting: %+v", p.Waiting)
	}

	// Plan: inside the hours (Monday 14:00 to 18:00), not over another.
	wed := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	if _, err := svc.Plan(ctx, 3, PlanInput{TopicID: linear, StartsAt: wed.Add(2*time.Hour + 30*time.Minute)}); !isInput(err) {
		t.Fatalf("running past the hours: %v", err)
	}
	if _, err := svc.Plan(ctx, 3, PlanInput{TopicID: linear, StartsAt: wed.AddDate(0, 0, 1)}); !isInput(err) {
		t.Fatalf("a day without hours: %v", err)
	}
	res, err := svc.Plan(ctx, 3, PlanInput{TopicID: linear, StartsAt: wed, Open: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Joined != 1 || len(res.Planner.Sessions) != 1 || res.Planner.Sessions[0].Room != "7" || res.Planner.Sessions[0].Capacity != 2 ||
		!res.Planner.Sessions[0].EndsAt.Equal(wed.Add(time.Hour)) || len(res.Planner.Waiting) != 0 {
		t.Fatalf("planned: %+v", res)
	}
	if _, err := svc.Plan(ctx, 3, PlanInput{TopicID: linear, StartsAt: wed.Add(30 * time.Minute)}); code(err) != CodeClash {
		t.Fatalf("over another: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE kind = 'support' AND person_kind = 'student' AND person_id = 11`); n != 1 {
		t.Fatalf("Ali told: %d", n)
	}
	ali = requestOf(t, svc, 11, ali.ID)
	if ali.Status != StatusBooked || ali.Session == nil || !ali.CanCancel || !ali.CancelUntil.Equal(wed.Add(-2*time.Hour)) {
		t.Fatalf("Ali booked: %+v", ali)
	}

	// Bek asks later: the open session takes him at once; it's full then.
	bek, err := svc.Request(ctx, 12, RequestInput{TeacherID: 3, TopicID: linear})
	if err != nil {
		t.Fatal(err)
	}
	if bek.Status != StatusBooked || bek.Session.ID != res.Session {
		t.Fatalf("Bek joins: %+v", bek)
	}
	if v, _ := svc.StudentView(ctx, 11); len(v.Teachers[0].Sessions) != 0 {
		t.Fatalf("a full session is offered: %+v", v.Teachers[0].Sessions)
	}
	if _, err := svc.ChangeSession(ctx, 3, res.Session, SessionChange{Capacity: 1, Open: true}); !isInput(err) {
		t.Fatalf("fewer seats than booked: %v", err)
	}
	if _, err := svc.ChangeSession(ctx, 3, res.Session, SessionChange{Capacity: 3, Room: "12", Open: true}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE title LIKE 'Support lesson changed%'`); n != 2 {
		t.Fatalf("told of the change: %d", n)
	}

	// Cancelling online closes two hours before.
	*now = wed.Add(-90 * time.Minute)
	if _, err := svc.Cancel(ctx, 12, bek.ID, ""); code(err) != CodeTooLate {
		t.Fatalf("too late: %v", err)
	}
	*now = monday

	// The teacher cancels the session: both wait again, and are told.
	if _, err := svc.CancelSession(ctx, 3, res.Session, "I'm ill"); err != nil {
		t.Fatal(err)
	}
	if ali = requestOf(t, svc, 11, ali.ID); ali.Status != StatusWaiting || ali.Session != nil {
		t.Fatalf("Ali waits again: %+v", ali)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE title LIKE 'Support lesson cancelled%'`); n != 2 {
		t.Fatalf("told of the cancelling: %d", n)
	}

	// A new session; Ali cancels his; Bek has it and is marked; it closes.
	res, err = svc.Plan(ctx, 3, PlanInput{TopicID: linear, StartsAt: wed, Minutes: 90})
	if err != nil {
		t.Fatal(err)
	}
	if res.Joined != 2 {
		t.Fatalf("joined: %+v", res)
	}
	if ali, err = svc.Cancel(ctx, 11, ali.ID, "a test at school"); err != nil || ali.Status != StatusCancelled {
		t.Fatalf("Ali cancels: %+v %v", ali, err)
	}
	if _, err := svc.CompleteSession(ctx, 3, res.Session); code(err) != CodeClosed {
		t.Fatalf("closed before it starts: %v", err)
	}
	if _, err := svc.Rate(ctx, 12, bek.ID, RateInput{Rating: 5}); code(err) != CodeClosed {
		t.Fatalf("rated before: %v", err)
	}
	*now = wed.Add(100 * time.Minute)
	if _, err := svc.SetMissed(ctx, 3, bek.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetMissed(ctx, 3, bek.ID, false); err != nil {
		t.Fatal(err)
	}
	p, err = svc.CompleteSession(ctx, 3, res.Session)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Sessions) != 0 || len(p.History) != 2 || (p.History[0].Status != SessionDone && p.History[1].Status != SessionDone) {
		t.Fatalf("history: %+v", p.History)
	}
	bek = requestOf(t, svc, 12, bek.ID)
	if bek.Status != StatusDone || !bek.CanRate {
		t.Fatalf("Bek had it: %+v", bek)
	}
	if _, err := svc.Rate(ctx, 12, bek.ID, RateInput{Rating: 6}); !isInput(err) {
		t.Fatalf("a 6: %v", err)
	}
	if bek, err = svc.Rate(ctx, 12, bek.ID, RateInput{Rating: 4, Feedback: "clear"}); err != nil || *bek.Rating != 4 || bek.CanRate {
		t.Fatalf("rated: %+v %v", bek, err)
	}
	if _, err := svc.Rate(ctx, 12, bek.ID, RateInput{Rating: 5}); code(err) != CodeClosed {
		t.Fatalf("rated twice: %v", err)
	}
	p, _ = svc.Planner(ctx, 3)
	if p.Reviews.Count != 1 || p.Reviews.Average != 4 || p.Reviews.Recent[0].Feedback != "clear" {
		t.Fatalf("reviews: %+v", p.Reviews)
	}
	d, err := svc.Teacher(ctx, all, 3)
	if err != nil {
		t.Fatal(err)
	}
	if d.Removable || len(d.Reviews) != 1 || d.Reviews[0].Student != "Bek Aliyev" {
		t.Fatalf("the office's page: %+v", d)
	}
	if err := svc.RemoveTeacher(ctx, all, "Manager", 3); code(err) != CodeUsed {
		t.Fatalf("removing one with lessons: %v", err)
	}

	// A session nobody closed is closed a day after it ends.
	res, err = svc.Plan(ctx, 3, PlanInput{TopicID: linear, StartsAt: time.Date(2026, 12, 14, 14, 0, 0, 0, time.UTC), Open: true})
	if err != nil {
		t.Fatal(err)
	}
	bek2, err := svc.Request(ctx, 12, RequestInput{TeacherID: 3, TopicID: linear})
	if err != nil || bek2.Status != StatusBooked {
		t.Fatalf("Bek again: %+v %v", bek2, err)
	}
	*now = time.Date(2026, 12, 15, 16, 0, 0, 0, time.UTC)
	if bek2 = requestOf(t, svc, 12, bek2.ID); bek2.Status != StatusDone || !bek2.CanRate {
		t.Fatalf("closed by itself: %+v", bek2)
	}

	// The office's lessons, by branch.
	l, err := svc.Lessons(ctx, scope.Offices{IDs: []int32{2}}, monday, monday.AddDate(0, 1, 0), 0)
	if err != nil || len(l.Sessions) != 0 {
		t.Fatalf("Buxoro's lessons: %+v %v", l, err)
	}
	l, err = svc.Lessons(ctx, all, monday, monday.AddDate(0, 1, 0), 3)
	if err != nil || len(l.Sessions) != 3 || l.Sessions[0].Teacher.Name != "Sarvar Karimov" {
		t.Fatalf("all lessons: %+v %v", l, err)
	}
}

func TestSupportLimits(t *testing.T) {
	svc, _, _ := setup(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	if _, err := svc.AddTeacher(ctx, all, "Super", TeacherInput{TeacherID: 3, OfficeID: 1, Active: true}); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, n := range []string{"A", "B", "C", "D", "E", "F"} {
		topics, err := svc.SaveTopic(ctx, all, 0, TopicInput{Subject: "math", Name: n, Minutes: 60, Capacity: 5, Active: true})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, topics[len(topics)-1].ID)
	}
	for i, id := range ids {
		_, err := svc.Request(ctx, 11, RequestInput{TeacherID: 3, TopicID: id})
		if i < OpenLimit && err != nil {
			t.Fatal(err)
		}
		if i == OpenLimit && code(err) != CodeTooMany {
			t.Fatalf("the sixth: %v", err)
		}
	}
	// Turned off: students no longer find them.
	if _, err := svc.ChangeTeacher(ctx, all, "Manager", 3, TeacherInput{OfficeID: 1, Active: false}); err != nil {
		t.Fatal(err)
	}
	if v, _ := svc.StudentView(ctx, 11); len(v.Teachers) != 0 || len(v.Requests) != OpenLimit {
		t.Fatalf("turned off: %+v", v)
	}
	if _, err := svc.Request(ctx, 12, RequestInput{TeacherID: 3, TopicID: ids[0]}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("asking one turned off: %v", err)
	}
	// They keep their planner.
	if p, err := svc.Planner(ctx, 3); err != nil || p.Profile.Active {
		t.Fatalf("planner: %+v %v", p.Profile, err)
	}
}
