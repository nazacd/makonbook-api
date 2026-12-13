package exams

import (
	"errors"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

func defaultSettings() GradeSettings {
	return GradeSettings{Weights: Weights{Rating: 10, Monthly: 20, Midterm: 30, Final: 40}, Scale: []Band{
		{93, "A", 4}, {90, "A−", 3.7}, {87, "B+", 3.3}, {83, "B", 3}, {80, "B−", 2.7}, {77, "C+", 2.3}, {73, "C", 2},
		{70, "C−", 1.7}, {67, "D+", 1.3}, {65, "D", 1}, {0, "F", 0}}}
}

func TestBookOf(t *testing.T) {
	b := bookOf([]CourseExam{
		{ID: "m1", Kind: "monthly", Date: "2026-10-01", Published: true},
		{ID: "f1", Kind: "final", Date: "2026-11-30", Published: true},
		{ID: "f1b", Kind: "final", Date: "2026-11-30", Published: false},
		{ID: "m2", Kind: "monthly", Date: "2026-12-10"},
		{ID: "f2", Kind: "final", Date: "2027-03-01", Published: true},
	})
	if len(b.courses) != 3 {
		t.Fatalf("courses: %+v", b.courses)
	}
	c1, c2, c3 := b.courses[0], b.courses[1], b.courses[2]
	if c1.From != nil || *c1.To != "2026-11-30" || len(c1.Finals) != 2 || !c1.SoFar || c1.Current {
		t.Fatalf("first: %+v", c1)
	}
	if *c2.From != "2026-12-01" || *c2.To != "2027-03-01" || c2.SoFar || len(c2.Finals) != 1 {
		t.Fatalf("second: %+v", c2)
	}
	if *c3.From != "2027-03-02" || c3.To != nil || !c3.SoFar || !c3.Current {
		t.Fatalf("current: %+v", c3)
	}
	for day, want := range map[string]int{"2026-09-01": 0, "2026-11-30": 0, "2026-12-01": 1, "2027-03-01": 1, "2027-03-02": 2} {
		if got := b.courseOf(day); got != want {
			t.Errorf("courseOf(%s) = %d, want %d", day, got, want)
		}
	}
	if ex := b.examsIn(1); len(ex) != 2 || ex[0].ID != "m2" || ex[1].ID != "f2" {
		t.Fatalf("second's exams: %+v", ex)
	}
	if none := bookOf(nil); len(none.courses) != 1 || !none.courses[0].Current {
		t.Fatalf("no exams: %+v", none.courses)
	}
}

func TestGradeOf(t *testing.T) {
	set := defaultSettings()
	res := func(kind string, percent float64) CourseResult {
		return CourseResult{Kind: kind, Status: StatusChecked, Percent: percent, Date: "2026-10-01"}
	}
	// Everything there: the weights as set.
	g := gradeOf(&tally{ratings: []int{90, 80}, results: []CourseResult{res("monthly", 80), res("monthly", 60), res("midterm", 80), res("final", 90)}}, set)
	// (10×85 + 20×70 + 30×80 + 40×90) ÷ 100
	if g.Grade == nil || g.Grade.Percent != 82.5 || g.Grade.Letter != "B−" || g.Grade.Points != 2.7 {
		t.Fatalf("all four: %+v", g.Grade)
	}
	if g.Parts.Monthly.Percent != 70 || g.Parts.Monthly.Count != 2 || g.Parts.Final.Weight != 40 {
		t.Fatalf("parts: %+v %+v", g.Parts.Monthly, g.Parts.Final)
	}
	// Before the final: the others scaled up (spec 40.2's example).
	g = gradeOf(&tally{ratings: []int{90}, results: []CourseResult{res("monthly", 70), res("midterm", 80)}}, set)
	if g.Grade.Percent != 78.3 || g.Parts.Final != nil || g.Parts.Midterm.Weight != 50 || g.Parts.Rating.Weight != 16.7 {
		t.Fatalf("so far: %+v %+v", g.Grade, g.Parts)
	}
	// Drop the lowest of three monthly exams.
	set.DropLowestMonthly = true
	g = gradeOf(&tally{results: []CourseResult{res("monthly", 90), res("monthly", 30), res("monthly", 70)}}, set)
	if g.Grade.Percent != 80 || g.Parts.Monthly.Count != 2 || !g.Results[1].Dropped {
		t.Fatalf("dropped: %+v %+v", g.Grade, g.Results)
	}
	// Two are kept.
	g = gradeOf(&tally{results: []CourseResult{res("monthly", 90), res("monthly", 30)}}, set)
	if g.Grade.Percent != 60 {
		t.Fatalf("two monthly: %+v", g.Grade)
	}
	// Nothing, and only parts that weigh nothing.
	if g := gradeOf(nil, set); g.Grade != nil || len(g.Results) != 0 {
		t.Fatalf("nothing: %+v", g)
	}
	set.Weights = Weights{Midterm: 50, Final: 50}
	if g := gradeOf(&tally{ratings: []int{90}}, set); g.Grade != nil || g.Parts.Rating == nil || g.Parts.Rating.Weight != 0 {
		t.Fatalf("weightless: %+v", g)
	}
}

func TestCheckGradeSettings(t *testing.T) {
	ok := defaultSettings()
	if _, err := checkGradeSettings(ok); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(*GradeSettings){
		"not 100":         func(s *GradeSettings) { s.Weights.Final = 30 },
		"negative":        func(s *GradeSettings) { s.Weights = Weights{Rating: -10, Monthly: 40, Midterm: 30, Final: 40} },
		"no zero":         func(s *GradeSettings) { s.Scale = []Band{{50, "P", 1}, {10, "F", 0}} },
		"same from":       func(s *GradeSettings) { s.Scale = []Band{{50, "P", 1}, {50, "Q", 1}, {0, "F", 0}} },
		"same letter":     func(s *GradeSettings) { s.Scale = []Band{{50, "F", 1}, {0, "F", 0}} },
		"empty letter":    func(s *GradeSettings) { s.Scale = []Band{{50, " ", 1}, {0, "F", 0}} },
		"no scale":        func(s *GradeSettings) { s.Scale = nil },
		"over 100":        func(s *GradeSettings) { s.Scale = []Band{{101, "A", 4}, {0, "F", 0}} },
		"too many points": func(s *GradeSettings) { s.Scale = []Band{{50, "A", 11}, {0, "F", 0}} },
	}
	for name, change := range bad {
		in := defaultSettings()
		change(&in)
		if _, err := checkGradeSettings(in); !isInput(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := GradeSettings{Weights: ok.Weights, Scale: []Band{{0, " F ", 0}, {60.04, "P", 2.345}}}
	scale, err := checkGradeSettings(in)
	if err != nil || len(scale) != 2 || scale[0].Letter != "P" || scale[0].From != 60 || scale[0].Points != 2.35 || scale[1].Letter != "F" {
		t.Fatalf("tidied: %+v %v", scale, err)
	}
}

// The grades of a group of three across two courses (spec 40.1, 40.2).
func TestCourseGrades(t *testing.T) {
	svc, pool := setup(t)
	ctx := t.Context()
	all := scope.Offices{All: true}
	if _, err := pool.Exec(ctx, `
INSERT INTO exam_tests (id, code, title, subject, source, state, created_by, approved_by, approved_at) VALUES
  ('e0000000-0000-4000-8000-000000000011', 'G1', 'G1', 'math', 'import', 'ready', 'Super', 'Super', now()),
  ('e0000000-0000-4000-8000-000000000012', 'G2', 'G2', 'math', 'import', 'ready', 'Super', 'Super', now()),
  ('e0000000-0000-4000-8000-000000000013', 'G3', 'G3', 'math', 'import', 'ready', 'Super', 'Super', now()),
  ('e0000000-0000-4000-8000-000000000014', 'G4', 'G4', 'math', 'import', 'ready', 'Super', 'Super', now()),
  ('e0000000-0000-4000-8000-000000000015', 'G5', 'G5', 'math', 'import', 'ready', 'Super', 'Super', now());
INSERT INTO exams (id, kind, academic_year, title, created_by) VALUES
  ('20000000-0000-4000-8000-000000000001', 'monthly', '2026/2027', 'October monthly', 'Super'),
  ('20000000-0000-4000-8000-000000000002', 'midterm', '2026/2027', 'Mid-term', 'Super'),
  ('20000000-0000-4000-8000-000000000003', 'final', '2026/2027', 'Final', 'Super'),
  ('20000000-0000-4000-8000-000000000004', 'monthly', '2026/2027', 'December monthly', 'Super');
INSERT INTO exam_groups (exam_id, group_id, subject) VALUES
  ('20000000-0000-4000-8000-000000000001', 7, 'math'), ('20000000-0000-4000-8000-000000000002', 7, 'math'),
  ('20000000-0000-4000-8000-000000000003', 7, 'math'), ('20000000-0000-4000-8000-000000000004', 7, 'math');
INSERT INTO exam_sessions (id, exam_id, subject, retake, paper_id, starts_at, minutes, created_by, published_at) VALUES
  ('30000000-0000-4000-8000-000000000001', '20000000-0000-4000-8000-000000000001', 'math', false, 'e0000000-0000-4000-8000-000000000011', '2026-10-01 09:00Z', 70, 'Super', '2026-10-03'),
  ('30000000-0000-4000-8000-000000000002', '20000000-0000-4000-8000-000000000002', 'math', false, 'e0000000-0000-4000-8000-000000000012', '2026-10-20 09:00Z', 70, 'Super', '2026-10-22'),
  ('30000000-0000-4000-8000-000000000003', '20000000-0000-4000-8000-000000000003', 'math', false, 'e0000000-0000-4000-8000-000000000013', '2026-11-30 09:00Z', 70, 'Super', '2026-12-02'),
  ('30000000-0000-4000-8000-000000000004', '20000000-0000-4000-8000-000000000003', 'math', true, 'e0000000-0000-4000-8000-000000000014', '2026-12-05 09:00Z', 70, 'Super', '2026-12-06'),
  ('30000000-0000-4000-8000-000000000005', '20000000-0000-4000-8000-000000000004', 'math', false, 'e0000000-0000-4000-8000-000000000015', '2026-12-10 09:00Z', 70, 'Super', NULL);
INSERT INTO exam_seats (session_id, student_client_id, group_id, status, correct, total) VALUES
  ('30000000-0000-4000-8000-000000000001', 11, 7, 'checked', 8, 10),
  ('30000000-0000-4000-8000-000000000001', 12, 7, 'absent', NULL, NULL),
  ('30000000-0000-4000-8000-000000000001', 13, 7, 'checked', 5, 10),
  ('30000000-0000-4000-8000-000000000002', 11, 7, 'checked', 8, 10),
  ('30000000-0000-4000-8000-000000000003', 11, 7, 'checked', 9, 10),
  ('30000000-0000-4000-8000-000000000003', 12, 7, 'absent', NULL, NULL),
  ('30000000-0000-4000-8000-000000000004', 12, 7, 'checked', 6, 10),
  ('30000000-0000-4000-8000-000000000005', 11, 7, 'pending', NULL, NULL);
INSERT INTO term_grades (student_client_id, group_id, exam_id, academic_year, term, score, maximum, awarded_on, updated_by) VALUES
  (11, 7, '20000000-0000-4000-8000-000000000001', '2026/2027', 'monthly', 8, 10, '2026-10-01', 'October monthly'),
  (13, 7, '20000000-0000-4000-8000-000000000001', '2026/2027', 'monthly', 5, 10, '2026-10-01', 'October monthly'),
  (11, 7, '20000000-0000-4000-8000-000000000002', '2026/2027', 'midterm', 8, 10, '2026-10-20', 'Mid-term'),
  (11, 7, '20000000-0000-4000-8000-000000000003', '2026/2027', 'final', 9, 10, '2026-11-30', 'Final'),
  (12, 7, '20000000-0000-4000-8000-000000000003', '2026/2027', 'final', 6, 10, '2026-12-05', 'Final');
INSERT INTO term_grades (student_client_id, group_id, academic_year, term, score, maximum, awarded_on, updated_by) VALUES
  (13, 7, '2026/2027', 'midterm', 60, 100, '2026-10-21', 'Super');
INSERT INTO lesson_ratings (group_id, student_client_id, lesson_date, teacher_id, homework, progress, activity, attendance, behavior) VALUES
  (7, 11, '2026-10-05', 3, 18, 18, 18, 18, 18), (7, 11, '2026-11-01', 3, 16, 16, 16, 16, 16), (7, 11, '2026-12-08', 3, 14, 14, 14, 14, 14);
`); err != nil {
		t.Fatal(err)
	}

	first, err := svc.GroupGrades(ctx, all, 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Courses) != 2 || first.Course.Number != 1 || first.Course.SoFar || *first.Course.To != "2026-11-30" || len(first.Exams) != 3 {
		t.Fatalf("first course: %+v, %d exams", first.Course, len(first.Exams))
	}
	by := map[int32]GroupGradeStudent{}
	for _, st := range first.Students {
		by[st.ClientID] = st
	}
	// Ali: (10×85 + 20×80 + 30×80 + 40×90) ÷ 100.
	if g := by[11].Grade; g == nil || g.Percent != 84.5 || g.Letter != "B" {
		t.Fatalf("Ali: %+v", by[11].StudentGrade)
	}
	// Bek: absent from the monthly (0), the final's retake (60): (20×0 + 40×60) ÷ 60.
	bek := by[12]
	if g := bek.Grade; g == nil || g.Percent != 40 || g.Letter != "F" || len(bek.Results) != 2 {
		t.Fatalf("Bek: %+v", bek.StudentGrade)
	}
	if r := bek.Results[0]; r.Status != StatusAbsent || r.Score != nil || r.Percent != 0 {
		t.Fatalf("Bek's monthly: %+v", r)
	}
	if r := bek.Results[1]; r.Status != StatusChecked || r.Date != "2026-11-30" || r.Title != "Final" || r.Percent != 60 {
		t.Fatalf("Bek's retake belongs to the final's day: %+v", r)
	}
	// Dana: the monthly (50) and a mid-term entered by hand (60): (20×50 + 30×60) ÷ 50.
	dana := by[13]
	if g := dana.Grade; g == nil || g.Percent != 56 || dana.Parts.Midterm == nil || dana.Parts.Midterm.Weight != 60 {
		t.Fatalf("Dana: %+v", dana.StudentGrade)
	}
	if r := dana.Results[1]; r.Status != "by_hand" || r.ExamID != nil || r.Title != "Mid-term exam" {
		t.Fatalf("Dana's mid-term: %+v", r)
	}

	// The current course: the December monthly isn't published; Ali's rating.
	cur, err := svc.GroupGrades(ctx, all, 7, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cur.Course.Number != 2 || !cur.Course.Current || !cur.Course.SoFar || *cur.Course.From != "2026-12-01" || len(cur.Exams) != 1 || len(cur.Students) != 3 {
		t.Fatalf("current: %+v, %d students", cur.Course, len(cur.Students))
	}
	for _, st := range cur.Students {
		switch st.ClientID {
		case 11:
			if st.Grade == nil || st.Grade.Percent != 70 || st.Parts.Rating.Weight != 100 || len(st.Results) != 0 {
				t.Fatalf("Ali now: %+v", st.StudentGrade)
			}
		default:
			if st.Grade != nil {
				t.Fatalf("%d now: %+v", st.ClientID, st.StudentGrade)
			}
		}
	}
	if _, err := svc.GroupGrades(ctx, all, 7, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a course that isn't: %v", err)
	}
	if _, err := svc.GroupGrades(ctx, scope.Offices{IDs: []int32{2}}, 7, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch's group: %v", err)
	}

	// Ali reads his: the current course first.
	mine, err := svc.StudentGrades(ctx, 11)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine.Courses) != 2 || !mine.Courses[0].Course.Current || mine.Courses[1].Grade.Percent != 84.5 || mine.Weights.Final != 40 {
		t.Fatalf("Ali's: %+v", mine)
	}

	// The settings: the weights change every grade at once.
	set, err := svc.GradeSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if set.Weights != (Weights{10, 20, 30, 40}) || len(set.Scale) != 11 || set.Scale[0].Letter != "A" || set.UpdatedBy != nil {
		t.Fatalf("defaults: %+v", set)
	}
	set.Weights = Weights{Rating: 0, Monthly: 0, Midterm: 50, Final: 50}
	if _, err := svc.SaveGradeSettings(ctx, "Examiner", set); err != nil {
		t.Fatal(err)
	}
	first, _ = svc.GroupGrades(ctx, all, 7, 1)
	for _, st := range first.Students {
		if st.ClientID == 11 && st.Grade.Percent != 85 {
			t.Fatalf("Ali, mid-term and final alone: %+v", st.Grade)
		}
	}
	set.Weights.Final = 60
	if _, err := svc.SaveGradeSettings(ctx, "Examiner", set); !isInput(err) {
		t.Fatalf("weights over 100: %v", err)
	}
}
