package exams

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

const fixtures = `
INSERT INTO offices (id, name) VALUES (1, 'Main'), (2, 'Other');
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES
  (7, 'Math A', 'ADV MATH', '', 'GROUP', 1), (8, 'English A', 'PRE SAT ENGLISH', '', 'GROUP', 1), (9, 'Math B', 'ADV MATH', '', 'GROUP', 2);
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES
  (3, 'Sarvar', 'Karimov', '', false), (4, 'Dilnoza', 'Aliyeva', '', false), (5, 'Room', 'Keeper', '', false);
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
  (1, 7, '10:00', '12:00', 5, '', '{3}'), (2, 8, '14:00', '15:00', 10, '', '{4}'), (3, 9, '14:00', '15:00', 10, '', '{5}');
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES
  (11, 1, 'Ali', 'Valiyev', '', '{1}'), (12, 2, 'Bek', 'Aliyev', '', '{1}'), (13, 3, 'Dana', 'Usmonova', '', '{1}');
INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, 11, 5), (7, 12, 5), (7, 13, 5), (8, 11, 2);
INSERT INTO questions (id, subject, type, content_hash, stem, choices, correct, accepted, explanation, domain, skill, status, approved_at) VALUES
  ('00000000-0000-4000-8000-000000000001', 'math', 'mcq', 'h1', 'One?', '{"A":"1","B":"2","C":"3","D":"4"}', 'B', NULL, 'e', 'Algebra', 'Linear equations in one variable', 'approved', now()),
  ('00000000-0000-4000-8000-000000000002', 'math', 'mcq', 'h2', 'Two?', '{"A":"1","B":"2","C":"3","D":"4"}', 'C', NULL, 'e', 'Algebra', 'Linear equations in one variable', 'approved', now()),
  ('00000000-0000-4000-8000-000000000003', 'math', 'grid_in', 'h3', 'Three?', NULL, NULL, '{"1/2"}', 'e', 'Algebra', 'Linear equations in one variable', 'approved', now()),
  ('00000000-0000-4000-8000-000000000004', 'math', 'mcq', 'h4', 'Four?', '{"A":"1","B":"2","C":"3","D":"4"}', 'A', NULL, 'e', 'Algebra', 'Linear equations in one variable', 'approved', now()),
  ('00000000-0000-4000-8000-000000000005', 'math', 'mcq', 'h5', 'Five?', '{"A":"1","B":"2","C":"3","D":"4"}', 'D', NULL, 'e', 'Algebra', 'Linear equations in one variable', 'approved', now());
INSERT INTO practice_tests (id, code, title) VALUES
  ('10000000-0000-4000-8000-000000000001', 'EX1', 'Exam one'), ('10000000-0000-4000-8000-000000000002', 'EX2', 'Exam two'),
  ('10000000-0000-4000-8000-000000000003', 'DAY1', 'Day one'), ('10000000-0000-4000-8000-000000000004', 'EX3', 'Shares');
INSERT INTO practice_test_questions (test_id, subject, module, position, question_id) VALUES
  ('10000000-0000-4000-8000-000000000001', 'math', 1, 1, '00000000-0000-4000-8000-000000000001'),
  ('10000000-0000-4000-8000-000000000001', 'math', 1, 2, '00000000-0000-4000-8000-000000000002'),
  ('10000000-0000-4000-8000-000000000001', 'math', 2, 1, '00000000-0000-4000-8000-000000000003'),
  ('10000000-0000-4000-8000-000000000002', 'math', 1, 1, '00000000-0000-4000-8000-000000000004'),
  ('10000000-0000-4000-8000-000000000003', 'math', 1, 1, '00000000-0000-4000-8000-000000000005'),
  ('10000000-0000-4000-8000-000000000004', 'math', 1, 1, '00000000-0000-4000-8000-000000000005');
INSERT INTO practice_test_versions (test_id, version, content_hash, package, bytes) VALUES ('10000000-0000-4000-8000-000000000003', 1, 'x', '{}', 1);
`

func setup(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), fixtures); err != nil {
		t.Fatal(err)
	}
	return NewService(pool, practice.NewService(pool, nil).BankQuestions, time.UTC, nil), pool
}

func stateCode(err error) string {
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

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestExamFlow(t *testing.T) {
	svc, pool := setup(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	mine := scope.Offices{IDs: []int32{1}}
	other := scope.Offices{IDs: []int32{2}}

	// Variants: a published test and one sharing a practice test's question can't be one.
	if err := svc.SetVariant(ctx, "DAY1", true); stateCode(err) != CodeVariantFresh {
		t.Fatalf("published test: %v", err)
	}
	if err := svc.SetVariant(ctx, "EX3", true); stateCode(err) != CodeVariantFresh {
		t.Fatalf("shared question: %v", err)
	}
	if err := svc.SetVariant(ctx, "EX1", true); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM held_questions WHERE question_id::text LIKE '00000000-0000-4000-8000-00000000000%'`); n != 3 {
		t.Fatalf("held questions: %d", n)
	}

	// An exam for two groups of branch 1.
	in := ExamInput{Kind: "midterm", AcademicYear: "2026/2027"}
	in.Groups = append(in.Groups, struct {
		GroupID int32  `json:"group_id"`
		Subject string `json:"subject"`
	}{7, "math"}, struct {
		GroupID int32  `json:"group_id"`
		Subject string `json:"subject"`
	}{8, "english"})
	if _, err := svc.SaveExam(ctx, other, "Other admin", "", in); !isInput(err) {
		t.Fatalf("groups of another branch: %v", err)
	}
	exam, err := svc.SaveExam(ctx, mine, "Aziza", "", in)
	if err != nil {
		t.Fatal(err)
	}
	if exam.Title != "Mid-term exam 2026/2027" || len(exam.Groups) != 2 || !exam.Editable {
		t.Fatalf("exam: %+v", exam)
	}
	if list, _ := svc.Exams(ctx, other); len(list) != 0 {
		t.Fatalf("another branch sees %d exams", len(list))
	}
	// A group sits as many exams as the examiners set (D61): a second mid-term
	// of the year is fine.
	second, err := svc.SaveExam(ctx, all, "Super", "", in)
	if err != nil {
		t.Fatalf("a second mid-term of the year: %v", err)
	}
	if err := svc.DeleteExam(ctx, all, second.ID); err != nil {
		t.Fatal(err)
	}
	// A monthly exam without a title is named after the month.
	monthly := in
	monthly.Kind = "monthly"
	svc.SetClock(func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) })
	third, err := svc.SaveExam(ctx, all, "Super", "", monthly)
	svc.SetClock(time.Now)
	if err != nil || third.Title != "Monthly exam, December" || third.Kind != "monthly" {
		t.Fatalf("a monthly exam: %+v %v", third, err)
	}
	if err := svc.DeleteExam(ctx, all, third.ID); err != nil {
		t.Fatal(err)
	}

	// The main Math sitting, two hours ago, kept by teacher 5.
	keeper := int32(5)
	start := time.Now().Add(-2 * time.Hour)
	if _, err := svc.AddSession(ctx, mine, "Aziza", exam.ID, SessionInput{Subject: "math", TestCode: "EX2", StartsAt: start, Minutes: 70}); stateCode(err) != CodeVariantNoExam {
		t.Fatalf("not a variant: %v", err)
	}
	main, err := svc.AddSession(ctx, mine, "Aziza", exam.ID, SessionInput{Subject: "math", TestCode: "EX1", StartsAt: start, Minutes: 70, Room: "Room 4", TeacherID: &keeper})
	if err != nil {
		t.Fatal(err)
	}
	if len(main.Seats) != 3 || main.Questions != 3 || main.Ready || main.Waiting != "3 students are not checked yet." {
		t.Fatalf("main sitting: %d seats, %d questions, %v %q", len(main.Seats), main.Questions, main.Ready, main.Waiting)
	}
	seat := map[int32]int64{}
	for _, st := range main.Seats {
		seat[st.Student.ClientID] = st.ID
	}

	// The sitting is over: the sheet shows every paper and the key, by module.
	sheet, err := svc.SessionDetail(ctx, mine, main.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sheet.Seats) != 3 || len(sheet.Key) != 3 || !sheet.Open || *sheet.Key[0].Correct != "B" || sheet.Key[1].Module != 1 || sheet.Key[2].Module != 2 {
		t.Fatalf("sheet: %d seats, key %+v, open %v", len(sheet.Seats), sheet.Key, sheet.Open)
	}

	// Typing: Ali 2 of 3 (".5" is 1/2), Bek absent, Dana annulled only with a reason.
	if _, err := svc.SaveSheet(ctx, other, "Other", main.ID, []SeatInput{{ID: seat[12], Status: StatusAbsent}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch types: %v", err)
	}
	if _, err := svc.SaveSheet(ctx, mine, "Nodira", main.ID, []SeatInput{{ID: 999999, Status: StatusAbsent}}); !isInput(err) {
		t.Fatalf("a paper of no sitting: %v", err)
	}
	if _, err := svc.SaveSheet(ctx, mine, "Nodira", main.ID, []SeatInput{{ID: seat[13], Status: StatusAnnulled}}); !isInput(err) {
		t.Fatalf("annulled without a reason: %v", err)
	}
	sheet, err = svc.SaveSheet(ctx, mine, "Nodira", main.ID, []SeatInput{
		{ID: seat[11], Answers: map[string]string{"1": "b", "2": "A", "3": " .5 ", "9": "C"}, Status: StatusPending},
		{ID: seat[12], Status: StatusAbsent},
		{ID: seat[13], Status: StatusAnnulled, Reason: "Copied"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range sheet.Seats {
		if st.Student.ClientID == 11 && (st.Result == nil || st.Result.Correct != 2 || st.Answers["1"] != "B" || st.Answers["9"] != "" ||
			st.Marks[0] != "right" || st.Marks[1] != "wrong" || st.Marks[2] != "right") {
			t.Fatalf("Ali's paper: %+v", st)
		}
	}
	// A typed answer changed is journalled.
	if sheet, err = svc.SaveSheet(ctx, mine, "Nodira", main.ID, []SeatInput{{ID: seat[11], Answers: map[string]string{"1": "B", "2": "D", "3": ".5"}, Status: StatusPending}}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM exam_changes WHERE seat_id = $1 AND field = '2' AND old_value = 'A' AND new_value = 'D' AND changed_by = 'Nodira'`, seat[11]); n != 1 {
		t.Fatalf("journal: %d", n)
	}
	if len(sheet.Changes) == 0 || sheet.Changes[0].By != "Nodira" {
		t.Fatalf("the sheet's journal: %+v", sheet.Changes)
	}

	// Not ready while Ali is pending; checking the typed papers makes it ready.
	if _, err := svc.Publish(ctx, mine, "Aziza", main.ID, nil); stateCode(err) != CodeNotReady {
		t.Fatalf("publish with a pending paper: %v", err)
	}
	if sheet, err = svc.CheckEntered(ctx, mine, "Nodira", main.ID); err != nil || sheet.Counts.Pending != 0 || !sheet.Ready {
		t.Fatalf("check entered: %v, %+v", err, sheet.Counts)
	}
	if _, err := svc.Publish(ctx, other, "Other", main.ID, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch publishes: %v", err)
	}
	pub, err := svc.Publish(ctx, mine, "Aziza", main.ID, nil)
	if err != nil || pub.PublishedAt == nil || *pub.PublishedBy != "Aziza" {
		t.Fatalf("publish: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM term_grades WHERE student_client_id = 11 AND group_id = 7 AND term = 'midterm' AND score = 2 AND maximum = 3 AND updated_by = 'Mid-term exam 2026/2027'`); n != 1 {
		t.Fatalf("Ali's term grade: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM term_grades`); n != 1 {
		t.Fatalf("term grades: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE person_kind = 'student' AND person_id = 11 AND kind = 'exam' AND title = 'Results are out: Mid-term exam, Math'`); n != 1 {
		t.Fatalf("Ali told: %d", n)
	}
	if _, err := svc.SaveSheet(ctx, mine, "Nodira", main.ID, []SeatInput{{ID: seat[11], Status: StatusChecked}}); stateCode(err) != CodePublished {
		t.Fatalf("sheet after publication: %v", err)
	}

	// Ali sees right, wrong, right and asks for a re-check, once; Bek is told he was absent.
	mineExam, err := svc.StudentExam(ctx, 11, seat[11])
	if err != nil || mineExam.State != "published" || mineExam.Result.Percent != 67 || len(mineExam.Marks) != 3 || mineExam.Marks[1] != "wrong" || !mineExam.CanAppeal {
		t.Fatalf("Ali's result: %v %+v", err, mineExam)
	}
	if _, err := svc.StudentExam(ctx, 12, seat[11]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another's paper: %v", err)
	}
	if list, _ := svc.StudentExams(ctx, 12); len(list) != 1 || list[0].State != "absent" || list[0].Result != nil {
		t.Fatalf("Bek: %+v", list)
	}
	if _, err := svc.Appeal(ctx, 11, seat[11], "Question 2 was C"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Appeal(ctx, 11, seat[11], "Again"); stateCode(err) != CodeAppealClosed {
		t.Fatalf("second re-check: %v", err)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE person_kind = 'teacher'`); n != 0 {
		t.Fatalf("teachers told: %d", n)
	}
	appeals, err := svc.Appeals(ctx, mine)
	if err != nil || len(appeals) != 1 || appeals[0].Status != "open" || appeals[0].Result == nil || appeals[0].Exam.ID != exam.ID {
		t.Fatalf("appeals: %v %+v", err, appeals)
	}
	if list, _ := svc.Appeals(ctx, other); len(list) != 0 {
		t.Fatalf("another branch sees %d re-checks", len(list))
	}
	if sheet, _ = svc.SessionDetail(ctx, mine, main.ID); sheet.Counts.Appeals != 1 {
		t.Fatalf("open re-checks: %+v", sheet.Counts)
	}
	for _, st := range sheet.Seats {
		if (st.Student.ClientID == 11) != (st.Appeal != nil) {
			t.Fatalf("the re-check on its paper: %+v", st)
		}
	}

	// The correction answers it: 3 of 3, the grade follows.
	if _, err := svc.Correct(ctx, mine, "Nodira", seat[11], CorrectionInput{Answers: map[string]string{"1": "B", "2": "C", "3": ".5"}, Status: StatusChecked}); !isInput(err) {
		t.Fatalf("a correction without a reason: %v", err)
	}
	if _, err := svc.Correct(ctx, other, "Other", seat[11], CorrectionInput{Answers: map[string]string{"2": "C"}, Status: StatusChecked, Reason: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch corrects: %v", err)
	}
	if err := svc.KeepResult(ctx, other, "Other", appeals[0].ID, "no"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch answers: %v", err)
	}
	if sheet, err = svc.Correct(ctx, mine, "Nodira", seat[11], CorrectionInput{Answers: map[string]string{"1": "B", "2": "C", "3": ".5"}, Status: StatusChecked, Reason: "Misread question 2"}); err != nil || sheet.Counts.Appeals != 0 {
		t.Fatalf("correct: %v %+v", err, sheet.Counts)
	}
	if n := count(t, pool, `SELECT count(*) FROM term_grades WHERE student_client_id = 11 AND score = 3`); n != 1 {
		t.Fatalf("corrected grade: %d", n)
	}
	if appeals, _ = svc.Appeals(ctx, mine); appeals[0].Status != "accepted" || appeals[0].Response != "Misread question 2" || *appeals[0].ResolvedBy != "Nodira" {
		t.Fatalf("the re-check answered: %+v", appeals[0])
	}
	if err := svc.KeepResult(ctx, mine, "Nodira", appeals[0].ID, "no"); stateCode(err) != CodeAppealDone {
		t.Fatalf("answering twice: %v", err)
	}

	// The main sitting stays; a retake needs a new variant; Bek (absent) comes first.
	if err := svc.DeleteSession(ctx, mine, main.ID); stateCode(err) != CodeTouched {
		t.Fatalf("delete a typed sitting: %v", err)
	}
	if _, err := svc.AddSession(ctx, mine, "Aziza", exam.ID, SessionInput{Subject: "math", Retake: true, TestCode: "EX1", StartsAt: time.Now().Add(10 * time.Hour)}); stateCode(err) != CodeVariantUsed {
		t.Fatalf("a used variant: %v", err)
	}
	if err := svc.SetVariant(ctx, "EX2", true); err != nil {
		t.Fatal(err)
	}
	retake, err := svc.AddSession(ctx, mine, "Aziza", exam.ID, SessionInput{Subject: "math", Retake: true, TestCode: "EX2", StartsAt: time.Now().Add(10 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(retake.Seats) != 0 || len(retake.Candidates) != 3 || retake.Candidates[0].ClientID != 12 || retake.Minutes != 70 {
		t.Fatalf("retake: %d seats, candidates %+v", len(retake.Seats), retake.Candidates)
	}
	if retake, err = svc.AddSeats(ctx, mine, retake.ID, []int32{12}); err != nil || len(retake.Seats) != 1 {
		t.Fatalf("add Bek: %v", err)
	}
	if err := svc.SetVariant(ctx, "EX2", false); stateCode(err) != CodeVariantUsed {
		t.Fatalf("give a used variant back: %v", err)
	}

	// Bek is reminded once, ten hours before.
	if n, err := svc.Remind(ctx); err != nil || n != 1 {
		t.Fatalf("reminders: %d %v", n, err)
	}
	if n, _ := svc.Remind(ctx); n != 0 {
		t.Fatalf("reminded twice: %d", n)
	}

	// A scheduled publication waits until the sitting is ready.
	at := time.Now().Add(time.Minute)
	if _, err := svc.Publish(ctx, mine, "Aziza", retake.ID, &at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE exam_sessions SET publish_at = now() - interval '1 minute', starts_at = now() - interval '3 hours' WHERE id = $1`, retake.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.PublishDue(ctx); err != nil || n != 0 {
		t.Fatalf("publish a pending retake: %d %v", n, err)
	}
	if _, err := svc.SaveSheet(ctx, mine, "Nodira", retake.ID, []SeatInput{{ID: retake.Seats[0].ID, Answers: map[string]string{"1": "A"}, Status: StatusChecked}}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.PublishDue(ctx); err != nil || n != 1 {
		t.Fatalf("publish the ready retake: %d %v", n, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM term_grades WHERE student_client_id = 12 AND score = 1 AND maximum = 1`); n != 1 {
		t.Fatalf("Bek's grade: %d", n)
	}
	// Annulling Bek's retake after publication takes his grade back.
	if _, err := svc.Correct(ctx, mine, "Nodira", retake.Seats[0].ID, CorrectionInput{Status: StatusAnnulled, Reason: "Phone"}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM term_grades WHERE student_client_id = 12`); n != 0 {
		t.Fatalf("annulled grade kept: %d", n)
	}

	// The exam's term stays once published; groups with papers stay.
	in.Kind = "final"
	if _, err := svc.SaveExam(ctx, mine, "Aziza", exam.ID, in); stateCode(err) != CodePublished {
		t.Fatalf("change a published exam's term: %v", err)
	}
	in.Kind = "midterm"
	in.Groups = in.Groups[1:]
	if _, err := svc.SaveExam(ctx, mine, "Aziza", exam.ID, in); stateCode(err) != CodeGroupSeated {
		t.Fatalf("drop a seated group: %v", err)
	}
	if err := svc.DeleteExam(ctx, mine, exam.ID); stateCode(err) != CodeHasSessions {
		t.Fatalf("delete an exam with sittings: %v", err)
	}
}

func TestSheetBeforeTheEnd(t *testing.T) {
	svc, _ := setup(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	if err := svc.SetVariant(ctx, "EX1", true); err != nil {
		t.Fatal(err)
	}
	in := ExamInput{Kind: "final", AcademicYear: "2026/2027", Title: "Final"}
	in.Groups = append(in.Groups, struct {
		GroupID int32  `json:"group_id"`
		Subject string `json:"subject"`
	}{7, "math"})
	exam, err := svc.SaveExam(ctx, all, "Super", "", in)
	if err != nil {
		t.Fatal(err)
	}
	s, err := svc.AddSession(ctx, all, "Super", exam.ID, SessionInput{Subject: "math", TestCode: "EX1", StartsAt: time.Now().Add(time.Hour), Minutes: 60})
	if err != nil {
		t.Fatal(err)
	}
	if s.Open || len(s.Key) != 0 || s.Questions != 3 || len(s.Seats[0].Marks) != 0 {
		t.Fatalf("before the end the key is hidden: %+v", s.Key)
	}
	if _, err := svc.SaveSheet(ctx, all, "Super", s.ID, []SeatInput{{ID: s.Seats[0].ID, Status: StatusAbsent}}); stateCode(err) != CodeNotOver {
		t.Fatalf("typing before the end: %v", err)
	}
	if list, _ := svc.StudentExams(ctx, 11); len(list) != 1 || list[0].State != "upcoming" {
		t.Fatalf("upcoming: %+v", list)
	}
	if _, err := svc.Publish(ctx, all, "Super", s.ID, nil); stateCode(err) != CodeNotReady {
		t.Fatalf("publish before the end: %v", err)
	}
	if err := svc.DeleteSession(ctx, all, s.ID); err != nil {
		t.Fatalf("delete an untouched sitting: %v", err)
	}
}

func TestClean(t *testing.T) {
	got := clean(map[string]string{"1": " b ", "2": "3 / 4", "3": "", "04": "A", "5": "averyveryverylonganswer", "6": "x"}, 5)
	if got["1"] != "B" || got["2"] != "3 / 4" || got["3"] != "" || got["04"] != "" || got["5"] != "averyveryver" || got["6"] != "" || len(got) != 3 {
		t.Fatalf("clean: %v", got)
	}
}

func TestSubjectOf(t *testing.T) {
	for d, want := range map[string]string{"ADV MATH": "math", "PRE SAT ENGLISH": "english", "SAT": "", "Math and English": ""} {
		if got := SubjectOf(d); got != want {
			t.Errorf("%q: %q, want %q", d, got, want)
		}
	}
}
