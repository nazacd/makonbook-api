package rating

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

var tashkent = time.FixedZone("Asia/Tashkent", 5*3600)

// at is a school day at a time: at("2027-01-04", "21:30").
func at(d, clock string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", d+" "+clock, tashkent)
	if err != nil {
		panic(err)
	}
	return t
}

// weekEnv is a school with weekly ratings on from Monday 4 January 2027.
// Math (7, Novza) meets on Mondays, Wednesdays and Fridays with teacher 3;
// English (8, Chilonzor) on Tuesdays (teacher 3) and Thursdays (teacher 4).
// Ali, Bek and Dana are in Math, Ali and Bek in English.
type weekEnv struct {
	*testing.T
	pool *pgxpool.Pool
	svc  *Service
}

const weekSchool = `
	INSERT INTO offices (id, name) VALUES (1, 'Novza'), (2, 'Chilonzor');
	INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (7, 'Math', 'SAT', '', 'GROUP', 1), (8, 'English', 'SAT', '', 'GROUP', 2);
	INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (3, 'Sarvar', 'Karimov', '', false), (4, 'Nodira', 'Aliyeva', '', false), (5, 'Other', 'Teacher', '', false);
	INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES
		(1, 7, '10:00', '12:00', 21, '', '{3}'), (2, 8, '14:00', '15:00', 2, '', '{3}'), (3, 8, '14:00', '15:00', 8, '', '{4}');
	INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
	VALUES (11, 1, 'Ali', 'Valiyev', '', '{1,2}'), (12, 2, 'Bek', 'Aliyev', '', '{1,2}'), (13, 3, 'Dana', 'Karimova', '', '{1}');
	INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, 11, 0), (7, 12, 0), (7, 13, 0), (8, 11, 0), (8, 12, 0);
	INSERT INTO rating_groups (group_id, required, updated_by, updated_at) VALUES (7, true, 'Aziz', '2026-12-01'), (8, true, 'Aziz', '2026-12-01');
	UPDATE rating_settings SET weekly_from = '2027-01-04';`

func newWeek(t *testing.T) weekEnv {
	e := weekEnv{t, testdb.New(t), nil}
	e.exec(weekSchool)
	e.hollihop("2026-12-28", "2027-02-28")
	// Who taught each lesson, as the worker would have written it on its day.
	e.exec(`INSERT INTO week_lesson_teachers (group_id, day, teacher_ids, seen_at)
		SELECT d.group_id, d.date, array_agg(DISTINCT t), now() FROM lesson_days d JOIN schedule_items s ON s.id = ANY (d.schedule_item_ids), unnest(s.teacher_ids) t
		WHERE d.date >= '2027-01-04' GROUP BY 1, 2`)
	e.svc = NewService(e.pool).WithLocation(tashkent)
	setClock(e.svc, at("2027-01-04", "09:00"))
	return e
}

func (e weekEnv) exec(sql string, args ...any) {
	e.Helper()
	if _, err := e.pool.Exec(e.Context(), sql, args...); err != nil {
		e.Fatalf("%s: %v", sql, err)
	}
}

func (e weekEnv) count(sql string) (n int) {
	e.Helper()
	if err := e.pool.QueryRow(e.Context(), sql).Scan(&n); err != nil {
		e.Fatalf("%s: %v", sql, err)
	}
	return n
}

// tick is the worker's round at now.
func (e weekEnv) tick(now time.Time) (fines int64) {
	e.Helper()
	ctx, today := e.Context(), e.svc.today(now)
	setClock(e.svc, now)
	if _, err := e.svc.Prepare(ctx, today); err != nil {
		e.Fatal(err)
	}
	if _, err := e.svc.PrepareWeeks(ctx, now); err != nil {
		e.Fatal(err)
	}
	a, err := e.svc.Settle(ctx, today)
	if err != nil {
		e.Fatal(err)
	}
	b, err := e.svc.SettleWeeks(ctx, now)
	if err != nil {
		e.Fatal(err)
	}
	return a + b
}

func all5(id int32, v float64) WeekInput {
	return WeekInput{ClientID: id, Homework: &v, Progress: &v, Activity: &v, Attendance: &v, Behavior: &v}
}

func (e weekEnv) save(teacher, group int32, now time.Time, in ...WeekInput) WeekSaved {
	e.Helper()
	out, err := e.svc.SaveWeek(e.Context(), teacher, group, e.svc.today(now), now, nil, in)
	if err != nil {
		e.Fatal(err)
	}
	return out
}

// due are the students with something due and not settled, "group/student".
func (e weekEnv) due(week string) string {
	e.Helper()
	var s string
	if err := e.pool.QueryRow(e.Context(), `SELECT coalesce(string_agg(group_id || '/' || student_client_id, ' ' ORDER BY group_id, student_client_id), '')
		FROM week_obligations WHERE week = $1 AND settled_at IS NULL`, week).Scan(&s); err != nil {
		e.Fatal(err)
	}
	return s
}

// attend records a lesson's attendance: finished by the teacher or by itself.
func (e weekEnv) attend(group int32, day, by string, marks map[int32]string) {
	e.Helper()
	e.exec(`INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at, finished_at, finished_by)
		VALUES ($1, $2::date, 3, 'x', $2::date + interval '5 hours', $2::date + interval '7 hours', $2::date + interval '7 hours', $3)`, group, day, by)
	for id, m := range marks {
		state, source, _ := strings.Cut(m, "/")
		if source == "" {
			source = "auto"
		}
		e.exec(`INSERT INTO attendance_marks (session_id, student_client_id, state, source) SELECT id, $3, $4, $5 FROM attendance_sessions WHERE group_id = $1 AND date = $2::date`,
			group, day, id, state, source)
	}
}

func TestAWeek(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()

	// Monday: every group's students are due, by the worker and on the teacher's page alike.
	mon := at("2027-01-04", "09:00")
	if n := e.tick(mon); n != 0 {
		t.Fatalf("fines on Monday: %d", n)
	}
	if d := e.due("2027-01-04"); d != "7/11 7/12 7/13 8/11 8/12" {
		t.Fatalf("due: %s", d)
	}
	// Nothing is due for the lesson any more, and its own sheet says so.
	if n := e.count(`SELECT count(*) FROM rating_obligations`); n != 0 {
		t.Fatalf("lessons due in a week: %d", n)
	}
	if sh, err := e.svc.Sheet(ctx, 3, 7, day("2027-01-04"), day("2027-01-04")); err != nil || !sh.Editable || sh.Required || sh.Students[0].Due || *sh.Rules.WeeklyFrom != "2027-01-04" {
		t.Fatalf("the lesson's sheet: %+v %v", sh, err)
	}
	tw, err := e.svc.TeacherWeek(ctx, 3, day("2027-01-06"), mon)
	if err != nil || !tw.On || tw.Week != "2027-01-04" || tw.Until != "2027-01-10" || tw.ClosesOn != "2027-01-10" || !tw.ClosesAt.Equal(at("2027-01-11", "00:00")) || !tw.AcceptsUntil.Equal(at("2027-01-11", "12:00")) ||
		tw.State != WeekOpen || len(tw.Groups) != 2 || tw.Students != 5 || tw.Due != 5 || tw.Missing != 5 || len(tw.OpenWeeks) != 1 || tw.OpenWeeks[0].Missing != 5 {
		t.Fatalf("teacher 3's week: %+v %v", tw, err)
	}
	// English is by name first; its first lesson is on Tuesday.
	if g := tw.Groups[0]; g.Name != "English" || g.State != WeekNotOpen || *g.OpensOn != "2027-01-05" || len(g.Lessons) != 2 || g.Office != "Chilonzor" {
		t.Fatalf("English on Monday: %+v", g)
	}
	if r := e.save(3, 8, mon, all5(11, 4)); r.Results[0].Status != SaveRefused || *r.Results[0].Code != CodeNotOpen {
		t.Fatalf("before the first lesson: %+v", r)
	}
	if _, err := e.svc.SaveWeek(ctx, 5, 7, day("2027-01-04"), mon, nil, []WeekInput{all5(11, 4)}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another teacher: %v", err)
	}
	if _, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-03"), mon, nil, []WeekInput{all5(11, 4)}); !errors.Is(err, ErrWeeklyOff) {
		t.Fatalf("the week before: %v", err)
	}

	// Each student on their own: one wrong, one not of the group; the rest is saved, a point is two of ten.
	bad := all5(12, 4)
	v := 4.5
	bad.Homework = &v
	good, comment := all5(11, 4), " Good week "
	good.Comment = &comment
	r := e.save(3, 7, mon, good, bad, all5(99, 3), WeekInput{ClientID: 13})
	if len(r.Results) != 4 || r.Results[0].Status != SaveSaved || r.Results[0].Rating.Grade != 4 || r.Results[0].Rating.Comment != "Good week" || r.Results[0].Rating.TeacherName != "Sarvar Karimov" ||
		*r.Results[1].Code != CodeInvalidRating || *r.Results[2].Code != CodeNotInGroup || *r.Results[3].Code != CodeInvalidRating || r.Rated != 1 || r.Due != 3 || r.Missing != 2 {
		t.Fatalf("saved: %+v", r)
	}
	if n := e.count(`SELECT homework FROM week_ratings`); n != 16 {
		t.Fatalf("stored as halves of ten: %d", n)
	}
	// The same again, and changed without a comment: it stays; the student is told once, without the grade.
	e.save(3, 7, mon.Add(time.Minute), good)
	if r = e.save(3, 7, mon.Add(2*time.Minute), all5(11, 5)); r.Results[0].Rating.Comment != "Good week" || r.Results[0].Rating.Grade != 5 {
		t.Fatalf("changed: %+v", r.Results[0].Rating)
	}
	empty := ""
	again := all5(11, 5)
	again.Comment = &empty
	if r = e.save(3, 7, mon.Add(3*time.Minute), again); r.Results[0].Rating.Comment != "" {
		t.Fatalf("a comment taken away: %+v", r.Results[0].Rating)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE person_id = 11 AND kind = 'rating' AND body = 'Your teacher rated your week, 4 to 10 January.'`); n != 1 {
		t.Fatalf("told: %d", n)
	}

	// A single lesson's rating counts for the week, 0 to 10 in halves as before.
	if _, err := e.svc.Save(ctx, 3, 7, day("2027-01-06"), day("2027-01-06"), []Input{{ClientID: 12, Scores: Scores{8, 9, 8, 9, 9}}}); err != nil {
		t.Fatal(err)
	}
	ws, err := e.svc.WeekSheet(ctx, 3, 7, day("2027-01-04"), at("2027-01-06", "13:00"))
	if err != nil || ws.Rated != 2 || ws.Missing != 1 || len(ws.Students) != 3 || ws.State != WeekOpen || len(ws.Teachers) != 1 {
		t.Fatalf("the group's sheet: %+v %v", ws, err)
	}
	if b := ws.Students[0]; b.ClientID != 12 || !b.Rated || b.Rating != nil || *b.Grade != 4.3 || b.LessonRatings[0].Grade != 4.3 || !b.Due || b.NotDue != nil || len(b.Attendance) != 3 || b.Attendance[0].State != nil {
		t.Fatalf("Bek: %+v", b)
	}

	// Friday, 21:00: Math's last lesson was today; Dana is missing. One message. (English ended on Thursday.)
	if n, err := e.svc.RemindWeeks(ctx, at("2027-01-08", "20:59")); err != nil || n != 0 {
		t.Fatalf("too early: %d %v", n, err)
	}
	for i, want := range []int{1, 0} {
		if n, err := e.svc.RemindWeeks(ctx, at("2027-01-08", "21:05")); err != nil || n != want {
			t.Fatalf("Friday's reminder %d: %d %v", i, n, err)
		}
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE person_kind = 'teacher' AND person_id = 3 AND link = '/rating'
		AND body = '1 student has no rating for the week of 4 to 10 January yet. You can rate until Sunday, 23:59.'`); n != 1 {
		t.Fatal("Friday's words")
	}
	// Sunday: everything missing, of both teachers.
	if n, err := e.svc.RemindWeeks(ctx, at("2027-01-10", "21:05")); err != nil || n != 2 {
		t.Fatalf("Sunday's reminder: %d %v", n, err)
	}
	if n := e.count(`SELECT count(*) FROM notifications WHERE person_id = 3 AND title = 'Weekly ratings close tonight' AND expires_at = '2027-01-11 00:00+05'
		AND body = '3 students in 2 groups have no rating for the week of 4 to 10 January yet. Please rate before midnight.'`); n != 1 {
		t.Fatal("Sunday's words")
	}

	// Sunday 23:59 is in time; midnight isn't. Nothing is fined yet.
	if r := e.save(4, 8, at("2027-01-10", "23:59"), all5(12, 3)); r.Results[0].Status != SaveSaved {
		t.Fatalf("Sunday, 23:59: %+v", r)
	}
	if r := e.save(4, 8, at("2027-01-11", "00:00"), all5(11, 3)); len(r.Results) != 1 {
		t.Fatalf("%+v", r)
	}
	late, err := e.svc.SaveWeek(ctx, 4, 8, day("2027-01-04"), at("2027-01-11", "00:00"), nil, []WeekInput{all5(11, 3)})
	if err != nil || *late.Results[0].Code != CodeRatingClosed || late.State != WeekClosed {
		t.Fatalf("Monday, 0:00: %+v %v", late, err)
	}
	e.tick(at("2027-01-10", "23:50"))
	if n := e.tick(at("2027-01-11", "11:59")); n != 0 {
		t.Fatalf("fined while late ones may come: %d", n)
	}
	var told notes
	if n, _ := e.svc.ReportWeeks(ctx, day("2027-01-11"), &told, ""); n != 0 {
		t.Fatal("reported before it is settled")
	}
	// Monday noon: Dana in Math (teacher 3), Ali in English (teachers 3 and 4).
	if n := e.tick(at("2027-01-11", "12:00")); n != 2 {
		t.Fatalf("fines: %d", n)
	}
	for range 3 {
		if n := e.tick(at("2027-01-11", "12:10")); n != 0 {
			t.Fatalf("fined again: %d", n)
		}
	}
	if n, err := e.svc.ReportWeeks(ctx, day("2027-01-11"), &told, "https://admin.example"); err != nil || n != 1 ||
		told[0] != "Weekly ratings, 4 to 10 January 2027: 5 due, 3 given, 2 missed (10,000 UZS in fines to review).\nhttps://admin.example/rating/weeks?week=2027-01-04" {
		t.Fatalf("the summary: %d %v %q", n, err, told)
	}
	if n, _ := e.svc.ReportWeeks(ctx, day("2027-01-12"), &told, ""); n != 0 {
		t.Fatal("reported twice")
	}

	// The month as before: totals, shares, the sheet, waiving.
	all := scope.Offices{All: true}
	rep, err := e.svc.AdminReport(ctx, all, day("2027-01-01"))
	if err != nil || rep.Totals.Expected != 5 || rep.Totals.Completed != 3 || rep.Totals.Missed != 2 || rep.Totals.OpenUZS != 10000 || len(rep.Weeks) != 1 || len(rep.Days) != 0 || rep.Weeks[0].Until != "2027-01-10" {
		t.Fatalf("January: %+v %v", rep, err)
	}
	if rep.Teachers[0].Name != "Sarvar Karimov" || rep.Teachers[0].OpenUZS != 7500 || rep.Teachers[1].OpenUZS != 2500 || rep.Penalties[0].Date != "2027-01-10" || *rep.Penalties[0].Week != "2027-01-04" {
		t.Fatalf("by teacher: %+v", rep)
	}
	var csv bytes.Buffer
	if err := e.svc.PenaltiesCSV(ctx, all, day("2027-01-01"), &csv); err != nil || !strings.Contains(csv.String(), "2027-01-10,Novza,Math,Sarvar Karimov,Karimova Dana,5000,open,,,2027-01-04") {
		t.Fatalf("the sheet: %s %v", csv.String(), err)
	}
	mine, err := e.svc.Missed(ctx, 4, day("2027-01-01"))
	if err != nil || len(mine.Items) != 1 || mine.OpenUZS != 2500 || *mine.Items[0].Week != "2027-01-04" || mine.Items[0].Date != "2027-01-10" {
		t.Fatalf("teacher 4's: %+v %v", mine, err)
	}
	var math int64
	for _, p := range rep.Penalties {
		if p.GroupName == "Math" {
			math = p.ID
		}
	}
	if err := e.svc.ReviewPenalty(ctx, scope.Offices{IDs: []int32{2}}, "Aziz", math, "waived", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch's: %v", err)
	}
	if err := e.svc.ReviewPenalty(ctx, scope.Offices{IDs: []int32{1}}, "Aziz", math, "waived", "Ill"); err != nil {
		t.Fatal(err)
	}
	aw, err := e.svc.AdminWeek(ctx, all, day("2027-01-05"), at("2027-01-11", "13:00"))
	if err != nil || aw.Missing != 2 || aw.Due != 5 || aw.Fines != 2 || aw.OpenUZS != 5000 || len(aw.Groups) != 2 || !aw.Groups[1].Settled || aw.Groups[1].MissingStudents[0].Name != "Karimova Dana" ||
		aw.Groups[1].MissingStudents[0].Fine.Status != "waived" || aw.Teachers[0].Name != "Sarvar Karimov" || aw.Teachers[0].Missing != 2 || aw.Teachers[0].OpenUZS != 2500 {
		t.Fatalf("the week for the office: %+v %v", aw, err)
	}

	// Closed for good: nothing is saved or taken back, not even when the office gives extra days later.
	cfg, _ := e.svc.GetSettings(ctx)
	cfg.EditDays = 7
	if _, err := e.svc.SaveSettings(ctx, "Aziz", cfg); err != nil {
		t.Fatal(err)
	}
	late, err = e.svc.SaveWeek(ctx, 4, 8, day("2027-01-04"), at("2027-01-11", "14:00"), nil, []WeekInput{all5(11, 3)})
	if err != nil || late.Results[0].Status != SaveRefused {
		t.Fatalf("after it was settled: %+v %v", late, err)
	}
	if err := e.svc.RemoveWeek(ctx, 3, 7, day("2027-01-04"), at("2027-01-11", "14:00"), 11); !errors.Is(err, ErrClosed) {
		t.Fatalf("taking back a settled one: %v", err)
	}
	if n := e.tick(at("2027-01-11", "14:10")); n != 0 || e.count(`SELECT count(*) FROM rating_penalties`) != 2 {
		t.Fatalf("a reopened week is fined again")
	}
}

// Who is due: the office switched the group on in time, the student was in
// the group before the last lesson and there for at least one.
func TestWhoIsDue(t *testing.T) {
	week := "2027-01-04"
	friday, sunday := at("2027-01-08", "13:00"), at("2027-01-10", "18:00")
	for name, c := range map[string]struct {
		change string
		now    time.Time
		want   string // of Math
		why    string // Dana's reason
	}{
		"everybody":                     {"", friday, "7/11 7/12 7/13", ""},
		"not switched on":               {`UPDATE rating_groups SET required = false WHERE group_id = 7`, friday, "", NotDueNotRequired},
		"never switched on":             {`DELETE FROM rating_groups WHERE group_id = 7`, friday, "", NotDueNotRequired},
		"switched on on the last day":   {`UPDATE rating_groups SET updated_at = '2027-01-08 11:00+05' WHERE group_id = 7`, friday, "7/11 7/12 7/13", ""},
		"switched on after it":          {`UPDATE rating_groups SET updated_at = '2027-01-09 00:10+05' WHERE group_id = 7`, sunday, "", NotDueNotRequired},
		"joined on Wednesday":           {`UPDATE enrollments SET begin_date = '2027-01-06', joined = '2027-01-06' WHERE student_client_id = 13`, friday, "7/11 7/12 7/13", ""},
		"joined on the last day":        {`UPDATE enrollments SET begin_date = '2027-01-08', joined = '2027-01-08' WHERE student_client_id = 13`, friday, "7/11 7/12", NotDueJoinedLate},
		"renewed on the last day":       {`UPDATE enrollments SET begin_date = '2027-01-08', joined = '2026-10-01' WHERE student_client_id = 13`, friday, "7/11 7/12 7/13", ""},
		"left on Saturday":              {`UPDATE enrollments SET end_date = '2027-01-09' WHERE student_client_id = 13`, sunday, "7/11 7/12", "gone"},
		"deactivated":                   {`UPDATE students SET deactivated_at = now() WHERE client_id = 13`, friday, "7/11 7/12", "gone"},
		"comes on no day of the week":   {`UPDATE enrollments SET weekdays = 32 WHERE student_client_id = 13`, friday, "7/11 7/12", NotDueNoLessons},
		"a week off for the school":     {`INSERT INTO rating_weeks_off (week, reason, created_by) VALUES ('2027-01-04', 'New Year', 'x')`, friday, "7/11 7/12 7/13", NotDueNotCounted},
		"a week off for the branch":     {`INSERT INTO rating_weeks_off (week, office_id, created_by) VALUES ('2027-01-04', 1, 'x')`, friday, "7/11 7/12 7/13", NotDueNotCounted},
		"a week off for another branch": {`INSERT INTO rating_weeks_off (week, office_id, created_by) VALUES ('2027-01-04', 2, 'x')`, friday, "7/11 7/12 7/13", ""},
		"HolliHop's days not read":      {`DELETE FROM lesson_days_read WHERE day = '2027-01-10'`, friday, "", NotDueNotCounted},
		"a cancelled week":              {`INSERT INTO rating_exceptions (group_id, date, action, created_by) SELECT 7, d, 'cancelled', 'x' FROM unnest('{2027-01-04,2027-01-06,2027-01-08}'::date[]) d`, friday, "", NotDueNoLessons},
		"one lesson left":               {`INSERT INTO rating_exceptions (group_id, date, action, created_by) SELECT 7, d, 'cancelled', 'x' FROM unnest('{2027-01-06,2027-01-08}'::date[]) d`, friday, "7/11 7/12 7/13", ""},
		"called off in HolliHop":        {`DELETE FROM lesson_days WHERE group_id = 7`, friday, "", NotDueNoLessons},
		"HolliHop's days":               {`DELETE FROM lesson_days WHERE group_id = 7 AND date > '2027-01-04'; UPDATE enrollments SET begin_date = '2027-01-04', joined = '2027-01-04' WHERE student_client_id = 13`, friday, "7/11 7/12", NotDueJoinedLate},
		"the teacher left":              {`UPDATE teachers SET deactivated_at = now() WHERE id = 3`, friday, "", ""},
		"the group is gone":             {`UPDATE groups SET removed_at = now() WHERE id = 7`, friday, "", "no group"},
		"absent from all in HolliHop":   {`INSERT INTO attendance_records (group_id, student_client_id, date, pass) SELECT 7, 13, d, true FROM unnest('{2027-01-04,2027-01-06,2027-01-08}'::date[]) d`, friday, "7/11 7/12", NotDueAbsent},
		"absent from two of three":      {`INSERT INTO attendance_records (group_id, student_client_id, date, pass) SELECT 7, 13, d, d < '2027-01-08' FROM unnest('{2027-01-04,2027-01-06,2027-01-08}'::date[]) d`, friday, "7/11 7/12 7/13", ""},
		"an added lesson, days or none": {`INSERT INTO rating_exceptions (group_id, date, action, created_by) VALUES (7, '2027-01-09', 'added', 'x'); UPDATE enrollments SET weekdays = 64 WHERE student_client_id = 13`, sunday, "7/11 7/12 7/13", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newWeek(t)
			e.exec(`UPDATE rating_groups SET required = false WHERE group_id = 8`)
			// It was all due before the change: what is due follows it.
			e.tick(at("2027-01-04", "09:00"))
			if c.change != "" {
				e.exec(c.change)
			}
			e.tick(c.now)
			if d := e.due(week); d != c.want {
				t.Fatalf("due: %q, want %q", d, c.want)
			}
			if c.why == "no group" {
				return
			}
			sh, err := e.svc.WeekSheet(e.Context(), 3, 7, day(week), c.now)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(sh.Students, func(s WeekSheetStudent) bool { return s.ClientID == 13 })
			switch {
			case c.why == "gone":
				if i >= 0 {
					t.Fatalf("still listed: %+v", sh.Students[i])
				}
			case c.why == "":
				if !sh.Students[i].Due || sh.Students[i].NotDue != nil {
					t.Fatalf("Dana isn't due: %+v", sh.Students[i])
				}
			case sh.Students[i].Due || *sh.Students[i].NotDue != c.why:
				t.Fatalf("Dana: %+v, want %s", sh.Students[i], c.why)
			}
		})
	}
}

// Absent from every lesson of the week, by the app's attendance: only when
// it looks taken, or by somebody's hand.
func TestAbsentAllWeek(t *testing.T) {
	e := newWeek(t)
	friday := at("2027-01-08", "13:00")
	e.attend(7, "2027-01-04", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "absent"})
	e.attend(7, "2027-01-06", "teacher", map[int32]string{11: "late/scan", 12: "absent/teacher", 13: "absent"})
	e.tick(friday)
	// Friday's isn't taken: Dana may have been there.
	if d := e.due("2027-01-04"); d != "7/11 7/12 7/13 8/11 8/12" {
		t.Fatalf("one lesson not known: %s", d)
	}
	e.attend(7, "2027-01-08", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "absent"})
	e.tick(friday)
	if d := e.due("2027-01-04"); d != "7/11 7/12 8/11 8/12" {
		t.Fatalf("absent from all: %s", d)
	}
	// Closed by itself with nobody marked: it wasn't taken, so nobody is let off. One set by hand is.
	e.attend(8, "2027-01-05", "auto", map[int32]string{11: "absent", 12: "absent"})
	e.attend(8, "2027-01-07", "auto", map[int32]string{11: "absent/teacher", 12: "absent"})
	e.exec(`INSERT INTO attendance_records (group_id, student_client_id, date, pass) SELECT 8, s, d, true FROM unnest('{11,12}'::int[]) s, unnest('{2027-01-05,2027-01-07}'::date[]) d`)
	e.tick(friday)
	if d := e.due("2027-01-04"); d != "7/11 7/12 8/11 8/12" {
		t.Fatalf("an attendance not taken: %s", d)
	}
	e.exec(`UPDATE attendance_marks m SET source = 'teacher' FROM attendance_sessions s WHERE s.id = m.session_id AND s.group_id = 8 AND m.student_client_id = 11`)
	e.tick(friday)
	if d := e.due("2027-01-04"); d != "7/11 7/12 8/12" {
		t.Fatalf("absent by hand: %s", d)
	}
	// Absent, but rated all the same: nothing is lost.
	if r := e.save(3, 7, friday, all5(13, 2)); r.Results[0].Status != SaveSaved || r.Rated != 1 || r.Due != 2 || r.Missing != 2 {
		t.Fatalf("rating an absent one: %+v", r)
	}
}

// What changes between the week's end and its settling can only take fines
// away; the worker down for the week leaves none.
func TestSettlingLooksAgain(t *testing.T) {
	e := newWeek(t)
	e.exec(`UPDATE rating_groups SET required = false WHERE group_id = 8`)
	e.tick(at("2027-01-10", "20:00"))
	if d := e.due("2027-01-04"); d != "7/11 7/12 7/13" {
		t.Fatalf("due: %s", d)
	}
	e.tick(at("2027-01-10", "23:55"))
	// Monday morning's sync: Ali left on Friday, Bek is a new student who was enrolled backdated; the attendance of all
	// three days is in, and Dana was at none of them.
	e.exec(`UPDATE enrollments SET end_date = '2027-01-08' WHERE student_client_id = 11;
		INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (14, 4, 'Ergash', 'Test', '', '{1}');
		INSERT INTO enrollments (group_id, student_client_id, begin_date, joined, weekdays) VALUES (7, 14, '2026-12-01', '2026-12-01', 0);
		INSERT INTO attendance_records (group_id, student_client_id, date, pass) SELECT 7, 13, d, true FROM unnest('{2027-01-04,2027-01-06,2027-01-08}'::date[]) d`)
	if n := e.tick(at("2027-01-11", "12:05")); n != 1 {
		t.Fatalf("fines: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM rating_penalties p JOIN week_obligations o ON o.id = p.week_obligation_id WHERE o.student_client_id = 12`); n != 1 {
		t.Fatal("only Bek's is left")
	}
	if n := e.count(`SELECT count(*) FROM week_obligations WHERE outcome = 'excused'`); n != 2 {
		t.Fatalf("excused: %d", n)
	}
	// Dana's attendance is set right afterwards: she isn't fined for weeks later.
	e.exec(`DELETE FROM attendance_records`)
	if n := e.tick(at("2027-01-13", "12:05")); n != 0 {
		t.Fatalf("fined later: %d", n)
	}

	// The next week the worker is down until Sunday 22:00: nothing becomes due that late, and nothing afterwards.
	e.exec(`DELETE FROM week_obligations WHERE week = '2027-01-11'`)
	e.tick(at("2027-01-17", "22:00"))
	if d := e.due("2027-01-11"); d != "" {
		t.Fatalf("due in the last hours: %s", d)
	}
	if n := e.tick(at("2027-01-18", "12:05")); n != 0 {
		t.Fatalf("a week the worker didn't run: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM week_obligations WHERE week = '2027-01-11'`); n != 0 {
		t.Fatal("backdated")
	}
	// Due since earlier, it stays due in the last hours, and follows the changes. The office switches the group off on
	// Monday morning: nothing.
	e.tick(at("2027-01-22", "10:00"))
	e.tick(at("2027-01-24", "23:30"))
	if d := e.due("2027-01-18"); d != "7/12 7/13 7/14" {
		t.Fatalf("Sunday, 23:30: %s", d)
	}
	if err := e.svc.SetRequired(e.Context(), scope.Offices{All: true}, "Aziz", 7, false); err != nil {
		t.Fatal(err)
	}
	if n := e.tick(at("2027-01-25", "12:05")); n != 0 {
		t.Fatalf("switched off: %d", n)
	}
	// The worker down from Friday to Tuesday: the week isn't fined.
	if err := e.svc.SetRequired(e.Context(), scope.Offices{All: true}, "Aziz", 7, true); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE rating_groups SET updated_at = '2027-01-25'`)
	e.tick(at("2027-01-29", "10:00"))
	if n := e.tick(at("2027-02-02", "09:00")); n != 0 {
		t.Fatalf("after an outage: %d", n)
	}
	// The same, but it ran on Sunday evening: it is, however late it comes back.
	e.tick(at("2027-02-05", "10:00"))
	e.tick(at("2027-02-07", "21:00"))
	if n := e.tick(at("2027-02-10", "09:00")); n != 3 {
		t.Fatalf("after a short outage: %d", n)
	}
}

// The switch: what was before is settled by the old rules, what is after by
// the new ones, and never by both.
func TestSwitchingOver(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	e.exec(`UPDATE rating_settings SET weekly_from = NULL, edit_days = 2; INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (4, 7, '10:00', '12:00', 64, '', '{3}');
		UPDATE rating_settings SET required_per_week = 7`)
	next := day("2027-01-04")
	var bad *InputError
	thu := at("2026-12-31", "10:00")
	for name, d := range map[string]time.Time{"a Tuesday": day("2027-01-05"), "this Monday": day("2026-12-28"), "long ago": day("2026-12-07")} {
		if _, err := e.svc.SaveWeeklyFrom(ctx, "Aziz", &d, thu); !errors.As(err, &bad) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if d := day("2027-01-04"); true {
		if _, err := e.svc.SaveWeeklyFrom(ctx, "Aziz", &d, at("2027-01-04", "00:00")); !errors.As(err, &bad) {
			t.Errorf("today: %v", err)
		}
	}
	// Set, taken back, moved, set again: nothing happens until the Monday.
	later := day("2027-01-18")
	for _, d := range []*time.Time{&next, nil, &later, &next} {
		c, err := e.svc.SaveWeeklyFrom(ctx, "Aziz", d, thu)
		if err != nil || (c.WeeklyFrom == nil) != (d == nil) || c.UpdatedBy != "Aziz" {
			t.Fatalf("%v: %+v %v", d, c, err)
		}
	}
	// The other rules, saved by a page that knows nothing of it, leave it as it is.
	cfg, _ := e.svc.GetSettings(ctx)
	cfg.WeeklyFrom = nil
	if c, err := e.svc.SaveSettings(ctx, "Aziz", cfg); err != nil || c.WeeklyFrom == nil {
		t.Fatalf("the other rules: %+v %v", c, err)
	}
	// Friday to Sunday before it: by lesson, as today.
	fri, sun := at("2027-01-01", "10:00"), at("2027-01-03", "10:00")
	e.tick(fri)
	e.tick(sun)
	if n := e.count(`SELECT count(*) FROM rating_obligations WHERE lesson_date IN ('2027-01-01', '2027-01-03')`); n != 6 || e.count(`SELECT count(*) FROM week_obligations`) != 0 {
		t.Fatalf("before the switch: %d lessons' ratings due", n)
	}
	if tw, err := e.svc.TeacherWeek(ctx, 3, day("2027-01-03"), sun); err != nil || tw.On || len(tw.Groups) != 0 || *tw.WeeklyFrom != "2027-01-04" || len(tw.OpenWeeks) != 0 {
		t.Fatalf("the teacher's week before: %+v %v", tw, err)
	}
	if _, err := e.svc.WeekSheet(ctx, 3, 7, day("2027-01-03"), sun); !errors.Is(err, ErrWeeklyOff) {
		t.Fatalf("a week before the switch: %v", err)
	}

	// Monday: the week is due, its lessons aren't, even for an older worker; Sunday's lesson is still open (extra days).
	mon := at("2027-01-04", "10:00")
	if n := e.tick(mon); n != 3 { // Friday's lesson closed after Sunday
		t.Fatalf("Friday's fines: %d", n)
	}
	e.exec(`INSERT INTO rating_obligations (group_id, student_client_id, lesson_date, teacher_ids) VALUES (7, 11, '2027-01-04', '{3}')`)
	if n := e.count(`SELECT count(*) FROM rating_obligations WHERE lesson_date >= '2027-01-04'`); n != 0 {
		t.Fatal("a lesson is due in a week")
	}
	if _, err := e.svc.SaveWeeklyFrom(ctx, "Aziz", nil, mon); !errors.Is(err, ErrWeeklyStarted) {
		t.Fatalf("taking it back after it began: %v", err)
	}
	if _, err := e.svc.SaveWeeklyFrom(ctx, "Aziz", &later, mon); !errors.Is(err, ErrWeeklyStarted) {
		t.Fatalf("moving it after it began: %v", err)
	}
	if _, err := e.svc.SaveWeeklyFrom(ctx, "Aziz", &next, mon); err != nil {
		t.Fatalf("the same again: %v", err)
	}
	if _, err := e.svc.Save(ctx, 3, 7, day("2027-01-03"), day("2027-01-04"), []Input{{ClientID: 11, Scores: Scores{8, 8, 8, 8, 8}}}); err != nil {
		t.Fatalf("Sunday's lesson on Monday: %v", err)
	}
	// Sunday's closed after Tuesday, by the old rules too. Its rating of Ali isn't the week's.
	if n := e.tick(at("2027-01-06", "10:00")); n != 2 {
		t.Fatalf("Sunday's fines: %d", n)
	}
	// The first week closes on Sunday, with two extra days on Tuesday; it is settled on Wednesday noon.
	e.tick(at("2027-01-12", "22:00"))
	if n := e.tick(at("2027-01-13", "11:50")); n != 0 {
		t.Fatalf("too early: %d", n)
	}
	if n := e.tick(at("2027-01-13", "12:00")); n != 5 {
		t.Fatalf("the first week's fines: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM rating_penalties`); n != 10 {
		t.Fatalf("all fines: %d", n)
	}
	// The month's report has both, each once.
	rep, err := e.svc.AdminReport(ctx, scope.Offices{All: true}, day("2027-01-01"))
	if err != nil || rep.Totals.Missed != 10 || rep.Totals.Expected != 11 || len(rep.Days) != 2 || len(rep.Weeks) != 1 {
		t.Fatalf("January: %+v %v", rep, err)
	}
}

// The database keeps the two rules apart by itself: one fine a week and
// student, and never of both kinds.
func TestOneFineInTheDatabase(t *testing.T) {
	e := newWeek(t)
	e.tick(at("2027-01-08", "10:00"))
	e.exec(`INSERT INTO rating_penalties (week_obligation_id, amount_uzs) SELECT min(id), 5000 FROM week_obligations`)
	for _, sql := range []string{
		`INSERT INTO rating_penalties (week_obligation_id, amount_uzs) SELECT min(id), 5000 FROM week_obligations`,
		`INSERT INTO rating_penalties (amount_uzs) VALUES (5000)`,
		`INSERT INTO week_obligations (group_id, student_client_id, week, last_lesson, teacher_ids) VALUES (7, 11, '2027-01-04', '2027-01-08', '{3}')`,
		`UPDATE rating_settings SET weekly_from = '2027-01-05'`,
	} {
		if _, err := e.pool.Exec(t.Context(), sql); err == nil {
			t.Errorf("allowed: %s", sql)
		}
	}
}

// Workers and teachers at the same moment: a rating is either in time or a
// fine, never both, and nothing is fined twice.
func TestSettlingAndSavingTogether(t *testing.T) {
	e := newWeek(t)
	e.tick(at("2027-01-10", "20:00"))
	e.tick(at("2027-01-10", "23:55"))
	ctx := context.WithoutCancel(t.Context())
	var wg sync.WaitGroup
	sent, made := at("2027-01-11", "11:59"), at("2027-01-10", "23:00")
	for i := range 8 {
		wg.Go(func() {
			if i%2 == 0 {
				if _, err := e.svc.SettleWeeks(ctx, at("2027-01-11", "12:00")); err != nil {
					t.Error(err)
				}
				return
			}
			in := all5(11, 4)
			in.SavedAt = &made
			if _, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-04"), sent, &sent, []WeekInput{in}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := e.count(`SELECT count(*) FROM week_obligations o JOIN week_ratings r USING (group_id, student_client_id, week) JOIN rating_penalties p ON p.week_obligation_id = o.id`); n != 0 {
		t.Fatalf("rated and fined: %d", n)
	}
	if n, rated := e.count(`SELECT count(*) FROM rating_penalties`), e.count(`SELECT count(*) FROM week_ratings`); n+rated != 5 {
		t.Fatalf("fines %d, ratings %d", n, rated)
	}
}

// A phone without a connection: a rating counts from when the teacher made
// it, by the time between saving and sending, whatever its clock says.
func TestOffline(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	e.tick(at("2027-01-10", "20:00"))
	e.tick(at("2027-01-10", "23:55"))
	send := func(now, sent, saved time.Time, in WeekInput) WeekResult {
		t.Helper()
		in.SavedAt = &saved
		out, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-04"), now, &sent, []WeekInput{in})
		if err != nil {
			t.Fatal(err)
		}
		return out.Results[0]
	}
	monday9 := at("2027-01-11", "09:00")
	// Made ten hours ago (Sunday, 23:00), on a phone whose clock is a day ahead.
	if r := send(monday9, monday9.AddDate(0, 0, 1), monday9.AddDate(0, 0, 1).Add(-10*time.Hour), all5(11, 4)); r.Status != SaveSaved || !r.Rating.GivenAt.Equal(at("2027-01-10", "23:00")) {
		t.Fatalf("made on Sunday: %+v", r)
	}
	// Made this morning; and one "made" in the future counts as made now.
	if r := send(monday9, monday9, monday9.Add(-time.Hour), all5(12, 4)); r.Status != SaveRefused || *r.Code != CodeRatingClosed {
		t.Fatalf("made on Monday: %+v", r)
	}
	if r := send(monday9, monday9, monday9.Add(30*time.Second), all5(12, 4)); r.Status != SaveRefused {
		t.Fatalf("made a moment later than sent: %+v", r)
	}
	// An older one doesn't take the place of a newer one; the same again does nothing.
	if r := send(monday9, monday9, monday9.Add(-11*time.Hour), all5(11, 1)); r.Status != SaveOlder || r.Rating.Grade != 4 {
		t.Fatalf("an older one: %+v", r)
	}
	if r := send(monday9.Add(time.Second), monday9, monday9.Add(-10*time.Hour), all5(11, 4)); r.Status != SaveSaved || e.count(`SELECT count(*) FROM week_ratings`) != 1 {
		t.Fatalf("the same again: %+v", r)
	}
	// From noon on it is too late, whenever it was made.
	noon := at("2027-01-11", "12:00")
	if r := send(noon, noon, noon.Add(-20*time.Hour), all5(12, 4)); r.Status != SaveRefused || *r.Code != CodeRatingClosed {
		t.Fatalf("after noon: %+v", r)
	}
	if n := e.tick(noon); n != 4 {
		t.Fatalf("fines: %d", n)
	}
}

// The teachers who share a fine: those of the week's lessons still on the
// schedule at its last one.
func TestWhoShares(t *testing.T) {
	e := newWeek(t)
	share := func() (s string) {
		if err := e.pool.QueryRow(t.Context(), `SELECT teacher_ids::text FROM week_obligations WHERE group_id = 8 LIMIT 1`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	e.tick(at("2027-01-05", "10:00"))
	if s := share(); s != "{3,4}" {
		t.Fatalf("both: %s", s)
	}
	// Teacher 3 gives English up after Tuesday's lesson: they taught it, so they can rate the week and share it, whatever
	// the schedule says since.
	e.exec(`UPDATE schedule_items SET end_date = '2027-01-05' WHERE id = 2`)
	e.tick(at("2027-01-07", "10:00"))
	if s := share(); s != "{3,4}" {
		t.Fatalf("after Tuesday: %s", s)
	}
	e.exec(`UPDATE schedule_items SET teacher_ids = '{4}' WHERE id = 2`)
	if tw, err := e.svc.TeacherWeek(t.Context(), 3, day("2027-01-07"), at("2027-01-07", "10:00")); err != nil || len(tw.Groups) != 2 {
		t.Fatalf("their groups: %+v %v", tw.Groups, err)
	}
	if r := e.save(3, 8, at("2027-01-07", "10:00"), all5(11, 5)); r.Results[0].Status != SaveSaved {
		t.Fatalf("still their week: %+v", r)
	}
	// The group's schedule ends on Thursday: its teacher can rate until Sunday.
	e.exec(`UPDATE schedule_items SET end_date = '2027-01-07' WHERE id = 3`)
	e.tick(at("2027-01-10", "10:00"))
	if r := e.save(4, 8, at("2027-01-10", "10:00"), all5(12, 5)); r.Results[0].Status != SaveSaved {
		t.Fatalf("a group that has ended: %+v", r)
	}
}

// The month takes one value a week from the switch on; before it nothing changes.
func TestTheMonthByWeeks(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	rate := func(d string, group int32, v int) {
		e.exec(`INSERT INTO lesson_ratings (group_id, student_client_id, lesson_date, teacher_id, homework, progress, activity, attendance, behavior) VALUES ($1, 11, $2::date, 3, $3, $3, $3, $3, $3)`, group, d, v*2)
	}
	e.exec(`UPDATE rating_settings SET weekly_from = NULL`)
	// December, by lesson: 6, then 10: 0.4 * 10 + 0.6 * 6 = 7.6.
	rate("2026-12-02", 7, 6)
	rate("2026-12-04", 7, 10)
	// The week of 28 December ends in January.
	rate("2026-12-28", 7, 4)
	rate("2026-12-30", 7, 8)
	mine := func(month string) Mine {
		t.Helper()
		e.svc.forget()
		m, err := e.svc.Mine(ctx, 11, day(month+"-01"), day("2027-01-20"))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	// (7.6 * 0.6 + 4 * 0.4) = 6.16, * 0.6 + 8 * 0.4 = 6.9.
	before := mine("2026-12")
	if *before.Mine.Rating != 6.9 || before.Mine.Ratings != 4 || len(before.Weeks) != 1 || before.Weeks[0].Grade != 4 || before.Weeks[0].From != "lessons" || before.Weeks[0].TeacherName != nil {
		t.Fatalf("December by lesson: %+v %+v", before.Mine, before.Weeks)
	}
	// On from 4 January: December is exactly as it was.
	e.exec(`UPDATE rating_settings SET weekly_from = '2027-01-04'`)
	if after := mine("2026-12"); fmt.Sprintf("%+v", *after.Mine.Rating) != fmt.Sprintf("%+v", *before.Mine.Rating) || after.Mine.Ratings != 4 || len(after.History) != 4 {
		t.Fatalf("December changed: %+v", after.Mine)
	}
	// The first week: two lessons (6 and 9) are one value, 7.5; the second week the weekly rating (4 of 5: 8) goes before its lesson's.
	rate("2027-01-04", 7, 6)
	rate("2027-01-08", 7, 9)
	rate("2027-01-11", 7, 2)
	if _, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-11"), at("2027-01-13", "10:00"), nil, []WeekInput{all5(11, 4)}); err != nil {
		t.Fatal(err)
	}
	jan := mine("2027-01")
	// 0.4 * 8 + 0.6 * 7.5 = 7.7.
	if *jan.Mine.Rating != 7.7 || jan.Mine.Ratings != 2 || jan.Mine.Criteria.Homework != 7.75 {
		t.Fatalf("January by week: %+v", jan.Mine)
	}
	// The weeks that end in January, also the one before the switch: 4 of 5, 3.8, and 3 (the mean of 4 and 8, halved).
	if len(jan.Weeks) != 3 || jan.Weeks[0].Grade != 4 || jan.Weeks[0].From != "week" || *jan.Weeks[0].TeacherName != "Sarvar Karimov" || jan.Weeks[1].Grade != 3.8 || jan.Weeks[2].Week != "2026-12-28" || jan.Weeks[2].Grade != 3 {
		t.Fatalf("January's weeks: %+v", jan.Weeks)
	}
	// The history has the weekly one with its week and the day it was given, out of 10 as the others.
	if len(jan.History) != 4 || jan.History[0].Week == nil || *jan.History[0].Week != "2027-01-11" || *jan.History[0].Until != "2027-01-17" || jan.History[0].Date != "2027-01-13" || jan.History[0].Homework != 8 || jan.History[1].Week != nil {
		t.Fatalf("January's history: %+v", jan.History)
	}
	ids := map[int64]bool{}
	for _, h := range append(jan.History, before.History...) {
		if ids[h.ID] {
			t.Fatalf("two with id %d", h.ID)
		}
		ids[h.ID] = true
	}
	if len(jan.Months) != 2 || jan.Months[0] != "2027-01" {
		t.Fatalf("months: %v", jan.Months)
	}
}

// fakeApp is the homework done in the app's courses.
type fakeApp struct {
	from, day time.Time
	out       *foundation.CheckHomework
}

func (f *fakeApp) GroupHomework(_ context.Context, _ int32, from *time.Time, day time.Time, _ []foundation.CheckStudent) (*foundation.CheckHomework, error) {
	f.from, f.day = *from, day
	return f.out, nil
}

func TestSuggestions(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	app := &fakeApp{}
	e.svc.WithApp(app)
	now := at("2027-01-08", "13:00")
	sheet := func() map[int32]Suggestions {
		t.Helper()
		sh, err := e.svc.WeekSheet(ctx, 3, 7, day("2027-01-08"), now)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int32]Suggestions{}
		for _, s := range sh.Students {
			out[s.ClientID] = s.WeekSuggestion
		}
		return out
	}
	is := func(what string, s *Suggestion, score int, reason string) {
		t.Helper()
		if s == nil || s.Score != score || s.Reason != reason {
			t.Errorf("%s: %+v, want %d %q", what, s, score, reason)
		}
	}
	// Nothing is known: nothing is suggested.
	if s := sheet(); s[11] != (Suggestions{}) || s[12] != (Suggestions{}) {
		t.Fatalf("out of nothing: %+v", s)
	}

	// Attendance, of the lessons it is known of.
	e.attend(7, "2027-01-04", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "late/scan"})
	is("one lesson", sheet()[11].Attendance, 5, "Came to the lesson")
	is("one lesson, late", sheet()[13].Attendance, 4, "Came to the lesson, late")
	e.attend(7, "2027-01-06", "teacher", map[int32]string{11: "present/scan", 12: "late/scan", 13: "absent"})
	e.attend(7, "2027-01-08", "teacher", map[int32]string{11: "present/scan", 12: "present/scan", 13: "absent"})
	s := sheet()
	is("all", s[11].Attendance, 5, "Came to all 3 lessons")
	is("late once", s[12].Attendance, 4, "Came to all 3 lessons, late once")
	is("one of three, late", s[13].Attendance, 1, "Came to 1 of 3 lessons, late once")
	if s[13].Homework != nil || s[13].Progress != nil || s[13].Activity != nil || s[13].Behavior != nil {
		t.Fatalf("not known: %+v", s[13])
	}

	// Homework in the app: only of lessons somebody has begun; the ones given with a deadline too.
	hw := func(lesson string, final, total int, done bool) foundation.StudentHomework {
		return foundation.StudentHomework{Lesson: lesson, Homework: foundation.HomeworkProgress{Final: final, Total: total, DoneInApp: done}}
	}
	app.out = &foundation.CheckHomework{Students: map[int32][]foundation.StudentHomework{
		11: {hw("a", 20, 20, true), hw("paper", 0, 20, false)}, 12: {hw("a", 20, 20, false), hw("paper", 0, 20, false)}, 13: {hw("a", 0, 20, false), hw("paper", 0, 20, false)}}}
	s = sheet()
	is("done in the app", s[11].Homework, 5, "Homework done in the app")
	is("answered", s[12].Homework, 4, "20 of 20 homework exercises answered in the app")
	is("not begun", s[13].Homework, 0, "0 of 20 homework exercises answered in the app")
	if !app.from.Equal(day("2027-01-01")) || !app.day.Equal(day("2027-01-08")) {
		t.Fatalf("asked for %s to %s", app.from, app.day)
	}
	e.exec(`INSERT INTO assignments (id, group_id, teacher_id, kind, title, subject, question_ids, opens_at, due_at)
		VALUES ('00000000-0000-0000-0000-0000000000a1', 7, 3, 'homework', 'x', 'math', ARRAY[gen_random_uuid()], '2027-01-02', '2027-01-06 18:00+05'),
		       ('00000000-0000-0000-0000-0000000000a2', 7, 3, 'homework', 'not due yet', 'math', ARRAY[gen_random_uuid()], '2027-01-02', '2027-01-09 18:00+05');
		INSERT INTO roadmap_assessments (student_client_id, kind, question_ids, assignment_id, finished_at, correct, total, percent)
		VALUES (11, 'homework', ARRAY[gen_random_uuid()], '00000000-0000-0000-0000-0000000000a1', '2027-01-05 18:00+05', 7, 10, 70)`)
	s = sheet()
	is("both kinds", s[11].Homework, 5, "2 of 2 homeworks done in the app")
	is("one of two not", s[12].Homework, 2, "0 of 2 homeworks done in the app")
	is("answers", s[11].Progress, 4, "Homework answers right: 70%")

	// The support teacher's check goes first.
	e.exec(`INSERT INTO homework_checks (id, group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at) VALUES
			('00000000-0000-0000-0000-0000000000b1', 7, '2027-01-06', 5, '{3}', '2027-01-06', '2027-01-06'), ('00000000-0000-0000-0000-0000000000b2', 7, '2027-01-08', 5, '{3}', '2027-01-08', '2027-01-08');
		INSERT INTO homework_marks (check_id, student_client_id, done, marked_by) VALUES
			('00000000-0000-0000-0000-0000000000b1', 11, false, 5), ('00000000-0000-0000-0000-0000000000b2', 11, true, 5), ('00000000-0000-0000-0000-0000000000b2', 13, true, 5)`)
	s = sheet()
	is("checks", s[11].Homework, 3, "1 of 2 homework checks done")
	is("a check", s[13].Homework, 5, "Homework check: done")

	// A level check goes before the answers.
	e.exec(`INSERT INTO roadmap_assessments (student_client_id, kind, question_ids, assignment_id, finished_at, correct, total, percent)
		VALUES (11, 'level_check', ARRAY[gen_random_uuid()], '00000000-0000-0000-0000-0000000000a2', '2027-01-07 18:00+05', 9, 10, 82)`)
	is("a level check", sheet()[11].Progress, 4, "Level check: 82%")

	// Activity and behavior: the teacher's own latest, not another's.
	e.exec(`UPDATE rating_settings SET weekly_from = '2026-12-07';
		INSERT INTO week_ratings (group_id, student_client_id, week, teacher_id, homework, progress, activity, attendance, behavior, given_at) VALUES
		(7, 11, '2026-12-28', 3, 20, 20, 16, 20, 20, now()), (7, 12, '2026-12-28', 5, 20, 20, 16, 20, 20, now()), (7, 13, '2026-12-14', 3, 20, 20, 12, 20, 8, now()), (7, 13, '2026-12-28', 5, 20, 20, 20, 20, 20, now())`)
	s = sheet()
	is("activity", s[11].Activity, 4, "You gave 4 last week")
	is("behavior", s[13].Behavior, 2, "You gave 2 in the week of 14 December")
	if s[12].Activity != nil {
		t.Errorf("another teacher's: %+v", s[12].Activity)
	}
	sh, _ := e.svc.WeekSheet(ctx, 3, 7, day("2027-01-08"), now)
	for _, st := range sh.Students {
		if st.LastWeek == nil || st.LastWeek.Week != "2026-12-28" || st.LastWeek.Mine != (st.ClientID == 11) {
			t.Errorf("last week of %d: %+v", st.ClientID, st.LastWeek)
		}
	}
	if n := e.count(`SELECT count(*) FROM week_ratings WHERE week = '2027-01-04'`); n != 0 {
		t.Fatal("a suggestion was saved")
	}
}

func TestScoreOf(t *testing.T) {
	for share, want := range map[float64]int{0: 0, 0.01: 1, 0.5: 3, 0.7: 4, 0.9: 4, 0.99: 4, 1: 5, 0.35: 2} {
		if got := scoreOf(share); got != want {
			t.Errorf("scoreOf(%v) = %d, want %d", share, got, want)
		}
	}
}

// Extra days: two weeks are open at once, and the last evening's reminder is
// on the last of them.
func TestExtraDays(t *testing.T) {
	e := newWeek(t)
	ctx := t.Context()
	e.exec(`UPDATE rating_settings SET edit_days = 3`)
	e.tick(at("2027-01-08", "10:00"))
	tue := at("2027-01-12", "10:00")
	e.tick(tue)
	tw, err := e.svc.TeacherWeek(ctx, 3, day("2027-01-12"), tue)
	if err != nil || len(tw.OpenWeeks) != 2 || tw.OpenWeeks[1].Week != "2027-01-04" || tw.OpenWeeks[1].ClosesOn != "2027-01-13" || tw.OpenWeeks[1].Missing != 5 {
		t.Fatalf("open weeks: %+v %v", tw.OpenWeeks, err)
	}
	if r, err := e.svc.SaveWeek(ctx, 3, 7, day("2027-01-04"), tue, nil, []WeekInput{all5(11, 4)}); err != nil || r.Results[0].Status != SaveSaved {
		t.Fatalf("on an extra day: %+v %v", r, err)
	}
	if n, _ := e.svc.RemindWeeks(ctx, at("2027-01-10", "21:00")); n != 0 {
		t.Fatalf("Sunday isn't the last day: %d", n)
	}
	if n, _ := e.svc.RemindWeeks(ctx, at("2027-01-13", "21:00")); n != 2 {
		t.Fatalf("the last day: %d", n)
	}
	e.tick(at("2027-01-13", "21:30"))
	if n := e.tick(at("2027-01-14", "11:00")); n != 0 {
		t.Fatalf("too early: %d", n)
	}
	if n := e.tick(at("2027-01-14", "12:00")); n != 4 {
		t.Fatalf("fines: %d", n)
	}
}

// The answers over HTTP that a client acts on.
func TestWeekErrors(t *testing.T) {
	e := newWeek(t)
	pass := func(next http.HandlerFunc) http.HandlerFunc { return next }
	h := NewHandler(e.svc, tashkent, pass, pass)
	h.SetClock(func() time.Time { return at("2027-01-06", "10:00") })
	for name, c := range map[string]struct {
		week, body string
		status     int
		code       string
	}{
		"no such day":         {"2027-13-01", `{"ratings":[{"client_id":11}]}`, 422, CodeInvalidDate},
		"not JSON":            {"2027-01-04", `x`, 400, "bad_request"},
		"nothing":             {"2027-01-04", `{"ratings":[]}`, 422, CodeInvalidRating},
		"before the switch":   {"2026-12-28", `{"ratings":[{"client_id":11}]}`, 409, CodeWeeklyOff},
		"one wrong is no 4xx": {"2027-01-04", `{"ratings":[{"client_id":11}]}`, 200, "invalid_rating"},
	} {
		r := httptest.NewRequestWithContext(t.Context(), "PUT", "/", strings.NewReader(c.body))
		r.SetPathValue("id", "7")
		r.SetPathValue("week", c.week)
		w := httptest.NewRecorder()
		h.saveWeek(w, r, 3)
		if w.Code != c.status || !strings.Contains(w.Body.String(), `"`+c.code+`"`) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body.String())
		}
	}
}

// An account merged into another brings its weekly ratings and what was due,
// where the other has none.
func TestMergingBringsTheWeeks(t *testing.T) {
	e := newWeek(t)
	mon := at("2027-01-04", "13:00")
	e.exec(`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids, source) VALUES (-1000005, -1000005, 'Ali', 'V', '', '{}', 'self');
		INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (7, -1000005, 0)`)
	e.tick(mon)
	e.save(3, 7, mon, all5(-1000005, 4))
	if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error { return people.MergeSelfStudent(t.Context(), tx, -1000005, 11) }); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM week_ratings WHERE student_client_id = 11 AND homework = 16`); n != 1 {
		t.Fatalf("the rating stayed behind: %d", n)
	}
	if d := e.due("2027-01-04"); d != "7/11 7/12 7/13 8/11 8/12" {
		t.Fatalf("due: %s", d)
	}
}
