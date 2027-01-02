package rating

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

func day(s string) time.Time {
	d, err := time.Parse(dayLayout, s)
	if err != nil {
		panic(err)
	}
	return d
}

// row is a rating of all five at v (in points), for compute.
func row(id int64, student, group int32, date string, v float64, first, last string) ratingdb.SpanRatingsRow {
	h := v * 2
	return ratingdb.SpanRatingsRow{ID: id, StudentClientID: student, FirstName: first, LastName: last, GroupID: group, GroupName: map[int32]string{7: "Math", 8: "English"}[group],
		Day: pgtype.Date{Time: day(date), Valid: true}, Homework: h, Progress: h, Activity: h, Attendance: h, Behavior: h}
}

// defaults are the rules as the migration sets them.
var defaults = Settings{Alpha: 0.4, MinRatings: 2, MinGroups: 2, Top: 30, EditDays: 0, RequiredPerWeek: 3, FineUZS: 5000, ReminderHour: 21}

func TestCompute(t *testing.T) {
	rows := []ratingdb.SpanRatingsRow{
		// Ali: Math 6 then 10 (0.4·10 + 0.6·6 = 7.6), English 8, 8, 9 (8.4): both count, (7.6 + 8.4) / 2 = 8.
		row(1, 11, 7, "2026-12-01", 6, "Ali", "Valiyev"), row(2, 11, 7, "2026-12-03", 10, "Ali", "Valiyev"),
		row(3, 11, 8, "2026-12-01", 8, "Ali", "Valiyev"), row(4, 11, 8, "2026-12-02", 8, "Ali", "Valiyev"), row(5, 11, 8, "2026-12-04", 9, "Ali", "Valiyev"),
		// Bek: two groups, but one rating in English: only Math counts, so no place.
		row(6, 12, 7, "2026-12-01", 10, "Bek", "Aliyev"), row(7, 12, 7, "2026-12-03", 10, "Bek", "Aliyev"), row(8, 12, 8, "2026-12-01", 2, "Bek", "Aliyev"),
		// Two Madina K.s, both on the board, the same figure: more ratings first, then the name.
		row(9, 14, 7, "2026-12-01", 9, "Madina", "Karimova"), row(10, 14, 7, "2026-12-02", 9, "Madina", "Karimova"), row(11, 14, 8, "2026-12-01", 9, "Madina", "Karimova"), row(12, 14, 8, "2026-12-02", 9, "Madina", "Karimova"),
		row(13, 13, 7, "2026-12-01", 9, "Madina", "Kadirova"), row(14, 13, 7, "2026-12-02", 9, "Madina", "Kadirova"), row(15, 13, 8, "2026-12-01", 9, "Madina", "Kadirova"), row(16, 13, 8, "2026-12-02", 9, "Madina", "Kadirova"), row(17, 13, 8, "2026-12-03", 9, "Madina", "Kadirova"),
		// Dana: one rating, nothing counts yet: her figure is a first idea.
		row(18, 15, 7, "2026-12-01", 7, "Dana", "Usmonova"),
	}
	b := compute(rows, defaults, nil)
	ali := b.by[11]
	if ali.rating != 8 || !ali.eligible || ali.ratings != 5 || len(ali.streams) != 2 {
		t.Fatalf("Ali: %+v", ali)
	}
	// By group name: English, then Math.
	if ali.streams[0].GroupName != "English" || ali.streams[0].Rating != 8.4 || ali.streams[1].Rating != 7.6 || !ali.streams[1].Qualifies {
		t.Fatalf("Ali's groups: %+v", ali.streams)
	}
	bek := b.by[12]
	if bek.eligible || bek.rating != 10 || bek.rank != 0 || bek.streams[0].Qualifies {
		t.Fatalf("Bek: only Math counts, so 10 and no place: %+v", bek)
	}
	if d := b.by[15]; d.eligible || d.rating != 7 {
		t.Fatalf("Dana: %+v", d)
	}
	if len(b.ranked) != 3 {
		t.Fatalf("on the board: %d", len(b.ranked))
	}
	// 9 with five ratings, 9 with four, then Ali's 8.
	if b.ranked[0].student != 13 || b.ranked[1].student != 14 || b.ranked[2].student != 11 || b.ranked[2].rank != 3 {
		t.Fatalf("order: %d %d %d", b.ranked[0].student, b.ranked[1].student, b.ranked[2].student)
	}
	if b.by[13].name != "Madina K." || b.by[14].name != "Madina K. 2" || ali.name != "Ali V." {
		t.Fatalf("names: %q %q %q", b.by[13].name, b.by[14].name, ali.name)
	}

	// The first one kept off the board: she keeps her figure, the others move up.
	b = compute(rows, defaults, map[int32]bool{13: true})
	if h := b.by[13]; !h.hidden || !h.eligible || h.rating != 9 || h.rank != 0 || len(b.ranked) != 2 || b.ranked[0].student != 14 || b.by[14].name != "Madina K." || b.by[11].rank != 2 {
		t.Fatalf("hidden: %+v, ranked %d", b.by[13], len(b.ranked))
	}
	// Other rules: one rating makes a group count and one group a place, the newest rating is all that counts.
	b = compute(rows, Settings{Alpha: 1, MinRatings: 1, MinGroups: 1, Top: 30}, nil)
	if len(b.ranked) != 5 || b.by[11].streams[1].Rating != 10 || !b.by[15].eligible || b.by[12].rating != 6 {
		t.Fatalf("other rules: %d on the board, Ali's Math %v, Bek %v", len(b.ranked), b.by[11].streams[1].Rating, b.by[12].rating)
	}
}

func TestScores(t *testing.T) {
	for v, want := range map[float64]int16{0: 0, 0.5: 1, 8: 16, 9.5: 19, 10: 20} {
		if got, ok := halves(v); !ok || got != want {
			t.Errorf("halves(%v) = %d %v", v, got, ok)
		}
	}
	for _, v := range []float64{-0.5, 10.5, 8.3, 7.25} {
		if _, ok := halves(v); ok {
			t.Errorf("halves(%v) should be refused", v)
		}
	}
	if m := (Scores{8, 9, 7.5, 10, 9}).Mean(); m != 8.7 {
		t.Errorf("mean %v", m)
	}
	if trim(8.4) != "8.4" || trim(9) != "9" || trim(8.75) != "8.75" {
		t.Error("trim")
	}
}

func TestRating(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	// Ali and Bek are in Math (7) and English (8), both taught by teacher 3; Dana is in Math only.
	// Teacher 4 teaches neither. Math meets on Mondays and Wednesdays, English on Tuesdays and Thursdays.
	if _, err := pool.Exec(ctx, `
		INSERT INTO offices (id, name) VALUES (1, 'Main');
		INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (7, 'Math', 'SAT', '', 'GROUP', 1), (8, 'English', 'SAT', '', 'GROUP', 1);
		INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (3, 'Sarvar', 'Karimov', '', false), (4, 'Other', 'Teacher', '', false);
		INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (1, 7, '10:00', '12:00', 5, '', '{3}'), (2, 8, '14:00', '15:00', 10, '', '{3}');
		INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
		VALUES (11, 1, 'Ali', 'Valiyev', '', '{1}'), (12, 2, 'Bek', 'Aliyev', '', '{1}'), (13, 3, 'Dana', 'Karimova', '', '{1}');
		INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, 11, 5), (7, 12, 5), (7, 13, 5), (8, 11, 2), (8, 12, 2);`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool)
	today := day("2026-12-09") // a Wednesday
	// This test is about the ratings: lessons stay open for a week, as a school may set.
	week := defaults
	week.EditDays = 7
	if _, err := svc.SaveSettings(ctx, "Admin", week); err != nil {
		t.Fatal(err)
	}
	all := func(id int32, v float64) Input {
		return Input{ClientID: id, Scores: Scores{v, v, v, v, v}}
	}

	// The sheet before anything: the roster by surname, the week's lesson days, nothing rated.
	sh, err := svc.Sheet(ctx, 3, 7, today, today)
	if err != nil {
		t.Fatal(err)
	}
	if !sh.Editable || !sh.Lesson || sh.Required || sh.ClosesOn != "2026-12-16" || sh.Rules.EditDays != 7 || sh.Group.Name != "Math" || len(sh.Students) != 3 || sh.Students[0].LastName != "Aliyev" || sh.Students[0].Rating != nil || sh.Students[0].Month.Rating != nil {
		t.Fatalf("an empty sheet: %+v", sh)
	}
	// Wed 2, Mon 7 and Wed 9 December are in the window (2 to 9).
	if len(sh.LessonDays) != 3 || sh.LessonDays[0] != "2026-12-02" || sh.LessonDays[2] != "2026-12-09" || sh.Window.From != "2026-12-02" || len(sh.RatedDays) != 0 {
		t.Fatalf("days: %v, window %+v", sh.LessonDays, sh.Window)
	}

	// Who may and what may be saved.
	if _, err := svc.Sheet(ctx, 4, 7, today, today); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another teacher: %v", err)
	}
	if _, err := svc.Sheet(ctx, 3, 99, today, today); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such group: %v", err)
	}
	var bad *InputError
	for name, in := range map[string][]Input{
		"none":       nil,
		"not in":     {all(99, 8)},
		"dana in 8":  nil, // below, against English
		"too high":   {{ClientID: 11, Scores: Scores{10.5, 8, 8, 8, 8}}},
		"not a half": {{ClientID: 11, Scores: Scores{8, 8.3, 8, 8, 8}}},
		"twice":      {all(11, 8), all(11, 9)},
		"long":       {{ClientID: 11, Scores: Scores{8, 8, 8, 8, 8}, Comment: strings.Repeat("a", 501)}},
	} {
		group, on := int32(7), today
		if name == "dana in 8" {
			group, on, in = 8, day("2026-12-08"), []Input{all(13, 8)} // English's Tuesday
		}
		if _, err := svc.Save(ctx, 3, group, on, today, in); !errors.As(err, &bad) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := svc.Save(ctx, 3, 7, day("2026-12-10"), today, []Input{all(11, 8)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("tomorrow: %v", err)
	}
	if _, err := svc.Save(ctx, 3, 7, day("2026-12-01"), today, []Input{all(11, 8)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("eight days ago: %v", err)
	}
	// Math has no lesson on a Tuesday: nothing to rate, and the sheet says so.
	if _, err := svc.Save(ctx, 3, 7, day("2026-12-08"), today, []Input{all(11, 8)}); !errors.Is(err, ErrNotLesson) {
		t.Fatalf("not a lesson day: %v", err)
	}
	if sh, _ := svc.Sheet(ctx, 3, 7, day("2026-12-08"), today); sh.Lesson || sh.Editable {
		t.Fatalf("a Tuesday's sheet: %+v", sh)
	}

	// The app's attendance for today's Math lesson: Bek was late.
	if _, err := pool.Exec(ctx, `
		INSERT INTO attendance_sessions (id, group_id, date, teacher_id, secret, starts_at, ends_at) VALUES ('a0000000-0000-4000-8000-000000000001', 7, '2026-12-09', 3, '\x00', now(), now());
		INSERT INTO attendance_marks (session_id, student_client_id, state) VALUES ('a0000000-0000-4000-8000-000000000001', 12, 'late'), ('a0000000-0000-4000-8000-000000000001', 13, 'pending');`); err != nil {
		t.Fatal(err)
	}

	// Math: Ali 6 last Wednesday (the window's first day) and 10 today; Bek 9 and 9. English: Ali 8 and 9, Bek 7 once.
	save := func(group int32, d string, in ...Input) Sheet {
		t.Helper()
		sh, err := svc.Save(ctx, 3, group, day(d), today, in)
		if err != nil {
			t.Fatalf("save %d %s: %v", group, d, err)
		}
		return sh
	}
	save(7, "2026-12-02", all(11, 6), all(12, 9))
	sh = save(7, "2026-12-09", Input{ClientID: 11, Scores: Scores{10, 10, 10, 10, 10}, Comment: "  Great work.  "}, all(12, 9))
	save(8, "2026-12-03", all(11, 8), all(12, 7))
	save(8, "2026-12-08", all(11, 9))

	// The sheet after: the rating with its teacher, the month in this group, the late mark, the rated days.
	bek, ali := sh.Students[0], sh.Students[2]
	if ali.Rating == nil || ali.Rating.Homework != 10 || ali.Rating.Comment != "Great work." || ali.Rating.TeacherName != "Sarvar Karimov" || ali.Month.Rating == nil || *ali.Month.Rating != 7.6 || ali.Month.Ratings != 2 {
		t.Fatalf("Ali on the sheet: %+v %+v", ali.Rating, ali.Month)
	}
	if bek.Attendance == nil || *bek.Attendance != "late" || sh.Students[1].Attendance != nil || sh.Students[1].Rating != nil {
		t.Fatalf("attendance: %+v, Dana %+v", bek.Attendance, sh.Students[1])
	}
	if len(sh.RatedDays) != 2 || sh.RatedDays[0].Date != "2026-12-02" || sh.RatedDays[0].Students != 2 {
		t.Fatalf("rated days: %+v", sh.RatedDays)
	}

	// Each new rating told its student once; saving again changes it and tells nobody.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'rating' AND person_kind = 'student' AND person_id = 11 AND link = '/rating'`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("Ali's notifications: %d %v", n, err)
	}
	save(8, "2026-12-08", all(11, 8.5))
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'rating' AND person_id = 11`).Scan(&n); err != nil || n != 4 {
		t.Fatalf("after a change: %d %v", n, err)
	}

	// Ali's month: Math 7.6, English 0.4·8.5 + 0.6·8 = 8.2, both count: 7.9, first of one.
	mine, err := svc.Mine(ctx, 11, MonthOf(today), today)
	if err != nil {
		t.Fatal(err)
	}
	m := mine.Mine
	if m.Rating == nil || *m.Rating != 7.9 || m.Rank == nil || *m.Rank != 1 || !m.Eligible || m.Ratings != 4 || len(m.Groups) != 2 || m.Groups[0].Rating != 8.2 {
		t.Fatalf("Ali's month: %+v", m)
	}
	// Homework over the four: (6 + 10 + 8 + 8.5) / 4.
	if m.Criteria == nil || m.Criteria.Homework != 8.13 {
		t.Fatalf("criteria: %+v", m.Criteria)
	}
	if mine.Participants != 1 || len(mine.Board) != 1 || mine.Board[0].Name != "Ali V." || !mine.Board[0].Me || mine.Month != "2026-12" || len(mine.Months) != 1 || mine.Rules.MinGroups != 2 || mine.Mine.Hidden || len(mine.TermGrades) != 0 {
		t.Fatalf("board: %+v, months %v", mine.Board, mine.Months)
	}
	// Newest first, with the group and the teacher.
	if len(mine.History) != 4 || mine.History[0].Date != "2026-12-09" || mine.History[0].Mean != 10 || mine.History[0].Comment != "Great work." || mine.History[0].TeacherName != "Sarvar Karimov" || mine.History[3].GroupName != "Math" {
		t.Fatalf("history: %+v", mine.History)
	}

	// Bek: Math counts (9), English has one rating: a figure, no place yet.
	mine, _ = svc.Mine(ctx, 12, MonthOf(today), today)
	if m := mine.Mine; m.Rating == nil || *m.Rating != 9 || m.Rank != nil || m.Eligible || len(mine.Board) != 1 || mine.Board[0].Me {
		t.Fatalf("Bek: %+v", mine.Mine)
	}
	// Dana has nothing; another month is empty but listed beside this one.
	mine, _ = svc.Mine(ctx, 13, MonthOf(today), today)
	if mine.Mine.Rating != nil || mine.Mine.Criteria != nil || len(mine.History) != 0 || len(mine.Mine.Groups) != 0 {
		t.Fatalf("Dana: %+v", mine.Mine)
	}
	mine, _ = svc.Mine(ctx, 11, day("2026-11-01"), today)
	if mine.Mine.Rating != nil || len(mine.Board) != 0 || len(mine.Months) != 2 || mine.Months[0] != "2026-12" {
		t.Fatalf("November: %+v months %v", mine.Mine, mine.Months)
	}

	// The teachers' board is the same, with nobody marked.
	b, err := svc.Board(ctx, MonthOf(today))
	if err != nil || b.Participants != 1 || b.Board[0].Me || b.Board[0].Rating != 7.9 {
		t.Fatalf("teachers' board: %+v %v", b, err)
	}

	// A rating taken back: Ali's English drops to one rating, and he leaves the board.
	if err := svc.Remove(ctx, 4, 8, day("2026-12-08"), today, 11); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another teacher removing: %v", err)
	}
	if err := svc.Remove(ctx, 3, 8, day("2026-12-08"), today, 11); err != nil {
		t.Fatal(err)
	}
	if err := svc.Remove(ctx, 3, 8, day("2026-12-08"), today, 11); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing again: %v", err)
	}
	mine, _ = svc.Mine(ctx, 11, MonthOf(today), today)
	if mine.Mine.Eligible || mine.Mine.Rank != nil || mine.Participants != 0 || *mine.Mine.Rating != 7.6 {
		t.Fatalf("after taking one back: %+v", mine.Mine)
	}

	// A week later the first lesson can be read but no longer changed.
	later := day("2026-12-12")
	sh, err = svc.Sheet(ctx, 3, 7, day("2026-12-02"), later)
	if err != nil || sh.Editable || sh.Students[2].Rating == nil {
		t.Fatalf("an old sheet: %+v %v", sh, err)
	}
	if err := svc.Remove(ctx, 3, 7, day("2026-12-02"), later, 11); !errors.Is(err, ErrClosed) {
		t.Fatalf("removing an old one: %v", err)
	}
}

// A lesson is open from its own day to the Sunday of its week, and closed on Monday.
func TestLessonClosesOnSunday(t *testing.T) {
	for _, c := range []struct {
		lesson, today string
		edit          int
		open          bool
	}{
		{"2026-12-08", "2026-12-07", 0, false}, // Tuesday's, on Monday: not yet
		{"2026-12-08", "2026-12-08", 0, true},
		{"2026-12-08", "2026-12-13", 0, true},  // Sunday
		{"2026-12-08", "2026-12-14", 0, false}, // the next Monday
		{"2026-12-13", "2026-12-13", 0, true},  // Sunday's own lesson
		{"2026-12-13", "2026-12-14", 0, false},
		{"2026-12-08", "2026-12-13", 2, true}, // two days would end on Thursday
		{"2026-12-12", "2026-12-14", 2, true}, // Saturday's and two days: Monday
		{"2026-12-12", "2026-12-15", 2, false},
		{"2026-12-31", "2027-01-03", 0, true}, // over the new year
		{"2026-12-31", "2027-01-04", 0, false},
	} {
		if got := open(day(c.lesson), day(c.today), c.edit); got != c.open {
			t.Errorf("the lesson of %s on %s with %d days: open %v", c.lesson, c.today, c.edit, got)
		}
	}
	if got := closes(day("2026-12-08"), 0).Format(dayLayout); got != "2026-12-13" {
		t.Errorf("closes on %s", got)
	}
}
