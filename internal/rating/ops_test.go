package rating

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/rating/ratingdb"
)

// notes collects what the admins were told.
type notes []string

func (n *notes) Notify(_ context.Context, msg string) error { *n = append(*n, msg); return nil }

func TestCalendar(t *testing.T) {
	// Monday to Friday, with Tuesday cancelled and a Saturday added.
	c := calendar{changes: map[string]string{"2026-12-08": "cancelled", "2026-12-12": "added"}}
	c.slots = append(c.slots, testSlot(1|2|4|8|16, 3), testSlot(32, 4))
	for d, want := range map[string]bool{"2026-12-07": true, "2026-12-08": false, "2026-12-09": true, "2026-12-12": true, "2026-12-13": false} {
		if got := c.lesson(day(d)); got != want {
			t.Errorf("lesson(%s) = %v", d, got)
		}
	}
	// The first three lessons of the week must be rated: Mon, Wed, Thu (Tue is cancelled); Fri and Sat needn't.
	for d, want := range map[string]bool{"2026-12-07": true, "2026-12-08": false, "2026-12-09": true, "2026-12-10": true, "2026-12-11": false, "2026-12-12": false} {
		if got := c.mandatory(day(d), 3); got != want {
			t.Errorf("mandatory(%s) = %v", d, got)
		}
	}
	// A weekday's teacher; the Saturday slot has its own.
	if ts := c.teachers(day("2026-12-09")); len(ts) != 1 || ts[0] != 3 {
		t.Errorf("Wednesday's teachers: %v", ts)
	}
	if ts := c.teachers(day("2026-12-12")); len(ts) != 1 || ts[0] != 4 {
		t.Errorf("Saturday's teachers: %v", ts)
	}
	// An added Sunday has no slot: everyone on the schedule.
	if ts := c.teachers(day("2026-12-13")); len(ts) != 2 {
		t.Errorf("an added day's teachers: %v", ts)
	}
	if monday(day("2026-12-13")) != day("2026-12-07") || monday(day("2026-12-07")) != day("2026-12-07") {
		t.Error("monday")
	}
}

func TestOperations(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	// Two branches. Math (7, branch 1) meets Monday to Friday with teacher 3; English (8, branch 2) on
	// Mondays with teachers 3 and 4. Ali and Bek are in both; Dana joins Math on Wednesday the 9th.
	if _, err := pool.Exec(ctx, `
		INSERT INTO offices (id, name) VALUES (1, 'Novza'), (2, 'Chilonzor');
		INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (7, 'Math', 'SAT', '', 'GROUP', 1), (8, 'English', 'SAT', '', 'GROUP', 2);
		INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (3, 'Sarvar', 'Karimov', '', false), (4, 'Nodira', 'Aliyeva', '', false);
		INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (1, 7, '10:00', '12:00', 31, '', '{3}'), (2, 8, '14:00', '15:00', 1, '', '{3,4}');
		INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
		VALUES (11, 1, 'Ali', 'Valiyev', '', '{1,2}'), (12, 2, 'Bek', 'Aliyev', '', '{1,2}'), (13, 3, 'Dana', 'Karimova', '', '{1}');
		INSERT INTO enrollments (group_id, student_client_id, begin_date, weekdays) VALUES (7, 11, NULL, 31), (7, 12, NULL, 31), (7, 13, '2026-12-09', 31), (8, 11, NULL, 1), (8, 12, NULL, 1);`); err != nil {
		t.Fatal(err)
	}
	svc := NewService(pool)
	all, novza := scope.Offices{All: true}, scope.Offices{IDs: []int32{1}}
	mon, tue, wed, thu, fri := day("2026-12-07"), day("2026-12-08"), day("2026-12-09"), day("2026-12-10"), day("2026-12-11")
	eight := func(id int32) Input { return Input{ClientID: id, Scores: Scores{8, 8, 8, 8, 8}} }
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// The rules are the defaults; only what makes sense is saved.
	cfg, err := svc.GetSettings(ctx)
	if err != nil || cfg.Alpha != 0.4 || cfg.EditDays != 0 || cfg.RequiredPerWeek != 3 || cfg.FineUZS != 5000 || cfg.ReminderHour != 21 || cfg.Top != 30 {
		t.Fatalf("settings: %+v %v", cfg, err)
	}
	var bad *InputError
	for name, change := range map[string]func(*Settings){
		"alpha":   func(c *Settings) { c.Alpha = 0 },
		"ratings": func(c *Settings) { c.MinRatings = 0 },
		"top":     func(c *Settings) { c.Top = 2 },
		"days":    func(c *Settings) { c.EditDays = 15 },
		"week":    func(c *Settings) { c.RequiredPerWeek = 8 },
		"fine":    func(c *Settings) { c.FineUZS = -1 },
		"hour":    func(c *Settings) { c.ReminderHour = 24 },
	} {
		c := cfg
		change(&c)
		if _, err := svc.SaveSettings(ctx, "Admin", c); !errors.As(err, &bad) {
			t.Errorf("settings %s: %v", name, err)
		}
	}

	// A lesson is rated on its own day only: yesterday's is closed, a Monday group has nothing on Tuesday.
	if _, err := svc.Save(ctx, 3, 7, mon, tue, []Input{eight(11)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("yesterday's lesson: %v", err)
	}
	if _, err := svc.Save(ctx, 3, 8, tue, tue, []Input{eight(11)}); !errors.Is(err, ErrNotLesson) {
		t.Fatalf("no lesson that day: %v", err)
	}

	// Nothing is due until an admin switches a group on; a branch's admin switches only their own.
	if n, err := svc.Prepare(ctx, mon); err != nil || n != 0 {
		t.Fatalf("nothing required yet: %d %v", n, err)
	}
	if err := svc.SetRequired(ctx, novza, "Aziz", 8, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch's group: %v", err)
	}
	for _, g := range []int32{7, 8} {
		if err := svc.SetRequired(ctx, all, "Aziz", g, true); err != nil {
			t.Fatal(err)
		}
	}
	groups, err := svc.AdminGroups(ctx, novza, mon)
	if err != nil || len(groups) != 1 || groups[0].Name != "Math" || !groups[0].Required || groups[0].UpdatedBy != "Aziz" || groups[0].Office != "Novza" ||
		len(groups[0].Weekdays) != 5 || groups[0].Teachers[0] != "Sarvar Karimov" || len(groups[0].Week) != 5 || !groups[0].Week[2].Mandatory || groups[0].Week[3].Mandatory {
		t.Fatalf("Novza's groups: %+v %v", groups, err)
	}

	// Monday: Math is due for Ali and Bek (Dana isn't in yet), English for both, with its two teachers.
	if n, err := svc.Prepare(ctx, mon); err != nil || n != 4 {
		t.Fatalf("Monday's due: %d %v", n, err)
	}
	if n, _ := svc.Prepare(ctx, mon); n != 0 {
		t.Fatalf("prepared again: %d", n)
	}
	sh, err := svc.Sheet(ctx, 3, 7, mon, mon)
	// Dana isn't in the group until Wednesday: two students, both due.
	if err != nil || !sh.Required || !sh.Editable || sh.ClosesOn != "2026-12-07" || len(sh.Students) != 2 || !sh.Students[0].Due || !sh.Students[1].Due {
		t.Fatalf("Monday's sheet: %+v %v", sh, err)
	}
	// Math is rated for Ali only; English for nobody.
	if _, err := svc.Save(ctx, 3, 7, mon, mon, []Input{eight(11)}); err != nil {
		t.Fatal(err)
	}

	// 20:00: too early. 21:00: both teachers are told once, with how many are missing.
	at := func(d time.Time, hour int) time.Time {
		return time.Date(d.Year(), d.Month(), d.Day(), hour, 5, 0, 0, time.UTC)
	}
	if n, err := svc.Remind(ctx, at(mon, 20)); err != nil || n != 0 {
		t.Fatalf("before the hour: %d %v", n, err)
	}
	if n, err := svc.Remind(ctx, at(mon, 21)); err != nil || n != 2 {
		t.Fatalf("at the hour: %d %v", n, err)
	}
	if n, _ := svc.Remind(ctx, at(mon, 23)); n != 0 {
		t.Fatalf("reminded again: %d", n)
	}
	// Teacher 3 misses Bek in Math and both in English; teacher 4 the two in English.
	if p := count(`SELECT pending FROM rating_reminders WHERE teacher_id = 3`); p != 3 {
		t.Fatalf("teacher 3 pending: %d", p)
	}
	if n := count(`SELECT count(*) FROM notifications WHERE person_kind = 'teacher' AND kind = 'rating' AND person_id = 4 AND link = '/rating' AND body LIKE '2 ratings are%'`); n != 1 {
		t.Fatalf("teacher 4's reminder: %d", n)
	}

	// The same day nothing is fined and nothing reported: the lessons are still open.
	var told notes
	if n, _ := svc.Settle(ctx, mon); n != 0 {
		t.Fatalf("fined on the day: %d", n)
	}
	if n, _ := svc.Report(ctx, mon, &told, "https://admin.example"); n != 0 || len(told) != 0 {
		t.Fatalf("reported on the day: %d %v", n, told)
	}

	// Tuesday: an admin cancels Wednesday's Math (a holiday) and adds an English lesson on Thursday.
	if err := svc.SetException(ctx, all, "Aziz", 7, mon, tue, "cancelled", ""); !errors.As(err, &bad) {
		t.Fatalf("changing a past day: %v", err)
	}
	if err := svc.SetException(ctx, novza, "Aziz", 8, thu, tue, "added", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch's calendar: %v", err)
	}
	if err := svc.SetException(ctx, all, "Aziz", 7, wed, tue, "holiday", ""); !errors.As(err, &bad) {
		t.Fatalf("an unknown change: %v", err)
	}
	if err := svc.SetException(ctx, all, "Aziz", 7, wed, tue, "cancelled", " Constitution Day "); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetException(ctx, all, "Aziz", 8, thu, tue, "added", "Make-up lesson"); err != nil {
		t.Fatal(err)
	}

	// Tuesday's work: Math is due again (the week's second lesson); Monday closes with three fines; one summary.
	if n, err := svc.Prepare(ctx, tue); err != nil || n != 2 {
		t.Fatalf("Tuesday's due: %d %v", n, err)
	}
	if n, err := svc.Settle(ctx, tue); err != nil || n != 3 {
		t.Fatalf("Monday's fines: %d %v", n, err)
	}
	if n, _ := svc.Settle(ctx, tue); n != 0 {
		t.Fatalf("settled again: %d", n)
	}
	if n, err := svc.Report(ctx, tue, &told, "https://admin.example"); err != nil || n != 1 || len(told) != 1 {
		t.Fatalf("Monday's summary: %d %v %v", n, err, told)
	}
	if want := "Lesson ratings, 7 Dec 2026: 4 due, 1 given, 3 missed (15,000 UZS in fines to review).\nhttps://admin.example/rating/missed?month=2026-12"; told[0] != want {
		t.Fatalf("the summary:\n%s\nwant\n%s", told[0], want)
	}
	if n, _ := svc.Report(ctx, tue, &told, ""); n != 0 {
		t.Fatalf("reported again: %d", n)
	}
	if _, err := svc.Save(ctx, 3, 7, tue, tue, []Input{eight(11), eight(12)}); err != nil {
		t.Fatal(err)
	}

	// Wednesday is cancelled: no lesson, nothing due, nothing to rate. Tuesday closes clean.
	if n, _ := svc.Prepare(ctx, wed); n != 0 {
		t.Fatalf("a cancelled day's due: %d", n)
	}
	if _, err := svc.Save(ctx, 3, 7, wed, wed, []Input{eight(11)}); !errors.Is(err, ErrNotLesson) {
		t.Fatalf("rating a cancelled day: %v", err)
	}
	if n, _ := svc.Settle(ctx, wed); n != 0 {
		t.Fatalf("Tuesday's fines: %d", n)
	}
	if n, _ := svc.Report(ctx, wed, &told, ""); n != 1 || !strings.HasSuffix(told[1], "2 due, 2 given, 0 missed.") {
		t.Fatalf("Tuesday's summary: %v", told)
	}

	// Thursday: Math's third lesson of the week (Mon, Tue, Thu) with Dana now in, and the added English lesson.
	if n, err := svc.Prepare(ctx, thu); err != nil || n != 5 {
		t.Fatalf("Thursday's due: %d %v", n, err)
	}
	if sh, _ := svc.Sheet(ctx, 4, 8, thu, thu); !sh.Lesson || !sh.Required || !sh.Editable {
		t.Fatalf("the added lesson: %+v", sh)
	}
	// Friday is Math's fourth lesson: it can be rated, but isn't due.
	if n, _ := svc.Prepare(ctx, fri); n != 0 {
		t.Fatalf("Friday's due: %d", n)
	}
	if sh, _ := svc.Sheet(ctx, 3, 7, fri, fri); !sh.Lesson || sh.Required || !sh.Editable || sh.Students[0].Due {
		t.Fatalf("Friday's sheet: %+v", sh)
	}
	if n, _ := svc.Settle(ctx, fri); n != 5 {
		t.Fatalf("Thursday's fines: %d", n)
	}

	// The month for the admins: every branch, then Novza alone.
	rep, err := svc.AdminReport(ctx, all, MonthOf(mon))
	if err != nil || rep.Totals.Expected != 11 || rep.Totals.Completed != 3 || rep.Totals.Missed != 8 || rep.Totals.OpenUZS != 40000 || len(rep.Penalties) != 8 || len(rep.Days) != 3 || rep.FineUZS != 5000 {
		t.Fatalf("the month: %+v %v", rep.Totals, err)
	}
	// Teacher 3: Bek's Math on Monday (5,000), three in Math on Thursday (15,000) and half of four English ones (10,000).
	// Teacher 4: half of the four English ones.
	if len(rep.Teachers) != 2 || rep.Teachers[0].Name != "Sarvar Karimov" || rep.Teachers[0].OpenUZS != 30000 || rep.Teachers[0].Fines != 8 || rep.Teachers[1].OpenUZS != 10000 || rep.Teachers[1].Fines != 4 {
		t.Fatalf("by teacher: %+v", rep.Teachers)
	}
	if rep, _ := svc.AdminReport(ctx, novza, MonthOf(mon)); rep.Totals.Expected != 7 || len(rep.Penalties) != 4 || len(rep.Teachers) != 1 {
		t.Fatalf("Novza's month: %+v", rep.Totals)
	}

	// A fine waived with a note, and opened again; another branch's is not theirs.
	var english, math int64
	for _, p := range rep.Penalties {
		if p.GroupName == "English" && english == 0 {
			english = p.ID
			if len(p.Teachers) != 2 || p.Office != "Chilonzor" || p.Status != "open" {
				t.Fatalf("an English fine: %+v", p)
			}
		}
		if p.GroupName == "Math" {
			math = p.ID
		}
	}
	if err := svc.ReviewPenalty(ctx, novza, "Aziz", english, "waived", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch's fine: %v", err)
	}
	if err := svc.ReviewPenalty(ctx, novza, "Aziz", math, "gone", ""); !errors.As(err, &bad) {
		t.Fatalf("an unknown status: %v", err)
	}
	if err := svc.ReviewPenalty(ctx, novza, "Aziz", math, "waived", " The teacher was ill. "); err != nil {
		t.Fatal(err)
	}
	rep, _ = svc.AdminReport(ctx, all, MonthOf(mon))
	if rep.Totals.OpenUZS != 35000 || rep.Totals.WaivedUZS != 5000 || rep.Teachers[0].OpenUZS != 25000 || rep.Teachers[0].Open != 7 {
		t.Fatalf("after waiving: %+v %+v", rep.Totals, rep.Teachers[0])
	}
	for _, p := range rep.Penalties {
		if p.ID == math && (p.Status != "waived" || p.Note != "The teacher was ill." || p.ReviewedBy == nil || *p.ReviewedBy != "Aziz") {
			t.Fatalf("the waived fine: %+v", p)
		}
	}

	// The teachers' own lists: teacher 4 has four halves; teacher 3's waived one shows as waived.
	mine, err := svc.Missed(ctx, 4, MonthOf(mon))
	if err != nil || len(mine.Items) != 4 || mine.OpenUZS != 10000 || mine.Items[0].ShareUZS != 2500 || mine.Items[0].GroupName != "English" || mine.Rules.FineUZS != 5000 {
		t.Fatalf("teacher 4's fines: %+v %v", mine, err)
	}
	if mine, _ := svc.Missed(ctx, 3, MonthOf(mon)); len(mine.Items) != 8 || mine.OpenUZS != 25000 {
		t.Fatalf("teacher 3's fines: %d items, %d", len(mine.Items), mine.OpenUZS)
	}

	// The sheet for a spreadsheet: a line a fine and a line a teacher.
	var sheet bytes.Buffer
	if err := svc.PenaltiesCSV(ctx, all, MonthOf(mon), &sheet); err != nil {
		t.Fatal(err)
	}
	if out := sheet.String(); !strings.HasPrefix(out, "\xef\xbb\xbfDate,Branch,Group,") || strings.Count(out, "\n") != 13 || !strings.Contains(out, `"Sarvar Karimov, Nodira Aliyeva"`) || !strings.Contains(out, "Sarvar Karimov,8,7,25000") {
		t.Fatalf("the sheet:\n%s", out)
	}

	// A week's grace: Thursday's lessons are open again on Friday, and nothing more closes.
	cfg.EditDays, cfg.FineUZS = 7, 8000
	if _, err := svc.SaveSettings(ctx, "Aziz", cfg); err != nil {
		t.Fatal(err)
	}
	if sh, _ := svc.Sheet(ctx, 3, 7, thu, fri); !sh.Editable || sh.ClosesOn != "2026-12-17" || sh.Rules.FineUZS != 8000 {
		t.Fatalf("with a week's grace: %+v", sh)
	}

	// Kept off the board: of their own branches only, found by name.
	found, err := svc.Hidden(ctx, novza, "vali")
	if err != nil || len(found) != 1 || found[0].ClientID != 11 || found[0].Hidden {
		t.Fatalf("found: %+v %v", found, err)
	}
	if err := svc.SetHidden(ctx, scope.Offices{IDs: []int32{9}}, "Aziz", 11, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("hiding another branch's student: %v", err)
	}
	if err := svc.SetHidden(ctx, novza, "Aziz", 11, true); err != nil {
		t.Fatal(err)
	}
	if list, _ := svc.Hidden(ctx, all, ""); len(list) != 1 || !list[0].Hidden || *list[0].HiddenBy != "Aziz" {
		t.Fatalf("the hidden: %+v", list)
	}
	if m, _ := svc.Mine(ctx, 11, MonthOf(mon), fri); !m.Mine.Hidden || m.Mine.Rank != nil || m.Mine.Rating == nil {
		t.Fatalf("a hidden student's month: %+v", m.Mine)
	}
	if err := svc.SetHidden(ctx, novza, "Aziz", 11, false); err != nil {
		t.Fatal(err)
	}
	if m, _ := svc.Mine(ctx, 11, MonthOf(mon), fri); m.Mine.Hidden {
		t.Fatal("still hidden")
	}

	// Term grades: a group of the admin's branches, its students now, out of one maximum.
	if _, err := svc.GradeSheet(ctx, novza, 8, "2026/2027", "midterm", fri); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another branch's grades: %v", err)
	}
	if _, err := svc.GradeSheet(ctx, novza, 7, "2026-27", "midterm", fri); !errors.As(err, &bad) {
		t.Fatalf("a wrong year: %v", err)
	}
	g, err := svc.GradeSheet(ctx, novza, 7, "2026/2027", "midterm", fri)
	if err != nil || len(g.Students) != 3 || g.Students[0].LastName != "Aliyev" || g.Students[0].Score != nil {
		t.Fatalf("an empty grade sheet: %+v %v", g, err)
	}
	score := func(v float64) *float64 { return &v }
	for name, in := range map[string][]GradeInput{"too high": {{ClientID: 11, Score: score(101)}}, "not in": {{ClientID: 99, Score: score(50)}}} {
		if _, err := svc.SaveGrades(ctx, novza, "Aziz", 7, "2026/2027", "midterm", 100, fri, fri, in); !errors.As(err, &bad) {
			t.Errorf("grades %s: %v", name, err)
		}
	}
	if _, err := svc.SaveGrades(ctx, novza, "Aziz", 7, "2026/2027", "midterm", 100, day("2026-12-20"), fri, []GradeInput{{ClientID: 11, Score: score(80)}}); !errors.As(err, &bad) {
		t.Fatalf("a date ahead: %v", err)
	}
	g, err = svc.SaveGrades(ctx, novza, "Aziz", 7, "2026/2027", "midterm", 100, thu, fri, []GradeInput{{ClientID: 11, Score: score(86.5)}, {ClientID: 12, Score: score(72)}})
	if err != nil || g.Students[2].Score == nil || *g.Students[2].Score != 86.5 || *g.Students[2].Maximum != 100 || *g.Students[2].AwardedOn != "2026-12-10" || *g.Students[2].UpdatedBy != "Aziz" || g.Students[1].Score != nil {
		t.Fatalf("grades saved: %+v %v", g.Students, err)
	}
	// Changed, and Bek's taken away.
	g, _ = svc.SaveGrades(ctx, novza, "Aziz", 7, "2026/2027", "midterm", 100, thu, fri, []GradeInput{{ClientID: 11, Score: score(90)}, {ClientID: 12, Score: nil}})
	if *g.Students[2].Score != 90 || g.Students[0].Score != nil {
		t.Fatalf("grades changed: %+v", g.Students)
	}
	m, err := svc.Mine(ctx, 11, MonthOf(mon), fri)
	if err != nil || len(m.TermGrades) != 1 || m.TermGrades[0].Percent != 90 || m.TermGrades[0].GroupName != "Math" || m.TermGrades[0].Term != "midterm" || m.TermGrades[0].AcademicYear != "2026/2027" {
		t.Fatalf("Ali's term grades: %+v %v", m.TermGrades, err)
	}

	// A day the worker never ran leaves nothing due, so nothing to fine: Friday the 4th was never prepared.
	if n := count(`SELECT count(*) FROM rating_obligations WHERE lesson_date < '2026-12-07'`); n != 0 {
		t.Fatalf("backdated: %d", n)
	}
}

// testSlot is a slot on these weekdays (Mon = 1 … Sun = 64) with one teacher.
func testSlot(weekdays int16, teacher int32) ratingdb.SlotsRow {
	return ratingdb.SlotsRow{Weekdays: weekdays, TeacherIds: []int32{teacher}}
}
