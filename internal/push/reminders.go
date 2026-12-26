package push

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/push/pushdb"
)

// Reminders are what is told on a clock (spec 39.8), not when something
// happens: work that is due soon, a class or a support lesson about to begin,
// a streak about to break, a competition about to start. Each pass asks who
// should be told now and has not been (the notification's dedup key), and
// writes the notifications; the pusher sends them.
//
// The features' own tables are only read here.
type Reminders struct {
	Pool     *pgxpool.Pool
	Location *time.Location
	Log      *slog.Logger
	Now      func() time.Time // for tests; defaults to time.Now
}

const (
	dueDay        = 24 * time.Hour   // "due tomorrow": a day before the deadline…
	dueDayNotLast = 3 * time.Hour    // …but not in its last hours, which have their own
	dueDayMade    = 12 * time.Hour   // …and not for work given less than this ago (it was just announced)
	dueSoon       = 2 * time.Hour    // "due at 18:00": two hours before
	dueSoonMade   = time.Hour        //
	openedWithin  = 12 * time.Hour   // a scheduled assignment that opened this long ago at most is still news
	classBefore   = 30 * time.Minute // a class is told this long before it begins
	supportBefore = time.Hour        // a support lesson this long before
	compBefore    = 30 * time.Minute // a competition this long before
	// A window is this wide, so a reminder is told once however the passes
	// fall (the pass runs more often than this).
	window = 15 * time.Minute
	// A parent is told that a child was late this long after the lesson was closed, and not of lessons closed longer ago than this.
	attendanceAfter, attendanceWithin = 10 * time.Minute, 6 * time.Hour
	// News (a new test, a competition) is told for this long after it was published, to those who used the platform in the last weeks.
	newsWithin, activeWithin = 24 * time.Hour, 45 * 24 * time.Hour
	// New tests are told once none has been published for this long, so that a
	// batch loaded one test after another is one notice, not one each.
	testsSettle = 15 * time.Minute
	// A term exam is told once it is more than a day away (the exams' own reminders take the last day).
	examAhead = 24 * time.Hour
	// The streak is told in the evening, before the quiet hours.
	streakFrom, streakTo = 19, 22
)

var kindWord = map[string]string{"homework": "Homework", "level_check": "Level check", "exam": "Exam"}

var kindLink = map[string]string{"homework": "/homework", "level_check": "/level-checks", "exam": "/exams"}

func (r *Reminders) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Reminders) loc() *time.Location {
	if r.Location != nil {
		return r.Location
	}
	return time.UTC
}

// RunOnce writes the reminders that are due and says how many. One kind
// failing does not stop the others.
func (r *Reminders) RunOnce(ctx context.Context) (int, error) {
	now := r.now()
	total := 0
	var errs []error
	for _, step := range []struct {
		name string
		run  func(context.Context, time.Time) (int, error)
	}{
		{"assignments due", r.assignmentsDue},
		{"assignments opened", r.assignmentsOpened},
		{"classes", r.classes},
		{"support lessons", r.support},
		{"streaks", r.streaks},
		{"competitions", r.competitions},
		{"parents: late", r.parentsLate},
		{"exams scheduled", r.examsScheduled},
		{"new tests", r.newTests},
		{"competitions announced", r.competitionsAnnounced},
	} {
		n, err := step.run(ctx, now)
		total += n
		if err != nil {
			errs = append(errs, fmt.Errorf("reminders: %s: %w", step.name, err))
		}
	}
	return total, errors.Join(errs...)
}

// Loop runs passes until ctx is done.
func (r *Reminders) Loop(ctx context.Context, every time.Duration) {
	for {
		n, err := r.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Error("push: reminders", "err", err)
		}
		if n > 0 {
			r.Log.Info("push: reminders written", "notifications", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (r *Reminders) today(now time.Time) pgtype.Date {
	l := now.In(r.loc())
	return pgtype.Date{Time: time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
}

// named is a title without its kind in front: "Homework: Ratios" is told as
// "Homework due tomorrow: Ratios", not "…: Homework: Ratios".
func named(kind, title string) string {
	return strings.TrimPrefix(title, kindWord[kind]+": ")
}

func (r *Reminders) due(t time.Time) string { return t.In(r.loc()).Format("2 January at 15:04") }

func (r *Reminders) assignmentsDue(ctx context.Context, now time.Time) (int, error) {
	q := pushdb.New(r.Pool)
	n := 0
	// A day before.
	rows, err := q.AssignmentsDue(ctx, pushdb.AssignmentsDueParams{Now: ts(now), DueAfter: ts(now.Add(dueDayNotLast)), DueBefore: ts(now.Add(dueDay)),
		MadeBefore: ts(now.Add(-dueDayMade)), Today: r.today(now), KeyPrefix: "assign-due:"})
	if err != nil {
		return n, err
	}
	for _, a := range rows {
		when := "tomorrow"
		if a.DueAt.Time.In(r.loc()).YearDay() == now.In(r.loc()).YearDay() {
			when = "today"
		}
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: a.Student, Kind: "assignment",
			Title: kindWord[a.Kind] + " due " + when + ": " + named(a.Kind, a.Title), Body: a.GroupName + ", due " + r.due(a.DueAt.Time),
			Link: kindLink[a.Kind], Dedup: "assign-due:" + uuidText(a.ID) + ":" + strconv.Itoa(int(a.Student)),
			Expires: a.DueAt.Time, Assignment: a.ID})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	// Two hours before: to the phone only, the list has the one above.
	rows, err = q.AssignmentsDue(ctx, pushdb.AssignmentsDueParams{Now: ts(now), DueAfter: ts(now), DueBefore: ts(now.Add(dueSoon)),
		MadeBefore: ts(now.Add(-dueSoonMade)), Today: r.today(now), KeyPrefix: "assign-due2:"})
	if err != nil {
		return n, err
	}
	for _, a := range rows {
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: a.Student, Kind: "assignment",
			Title: "Due at " + a.DueAt.Time.In(r.loc()).Format("15:04") + ": " + named(a.Kind, a.Title), Body: a.GroupName + ". You haven’t handed it in yet.",
			Link: kindLink[a.Kind], PushOnly: true, Dedup: "assign-due2:" + uuidText(a.ID) + ":" + strconv.Itoa(int(a.Student)),
			Collapse: "assign:" + uuidText(a.ID), Expires: a.DueAt.Time, Assignment: a.ID})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func (r *Reminders) assignmentsOpened(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).AssignmentsOpened(ctx, pushdb.AssignmentsOpenedParams{Now: ts(now), OpenedAfter: ts(now.Add(-openedWithin)), Today: r.today(now)})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range rows {
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: a.Student, Kind: "assignment",
			Title: "Now open: " + named(a.Kind, a.Title), Body: a.GroupName + ", due " + r.due(a.DueAt.Time),
			Link: kindLink[a.Kind], Dedup: "assign-open:" + uuidText(a.ID) + ":" + strconv.Itoa(int(a.Student)),
			Expires: a.DueAt.Time, Assignment: a.ID})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func (r *Reminders) classes(ctx context.Context, now time.Time) (int, error) {
	local := now.In(r.loc())
	clock := func(t time.Time) pgtype.Time {
		return pgtype.Time{Microseconds: int64(t.Hour()*3600+t.Minute()*60+t.Second()) * 1_000_000, Valid: true}
	}
	from, to := local.Add(classBefore-window), local.Add(classBefore)
	// A window across midnight has no class in it worth the trouble.
	if from.YearDay() != local.YearDay() || to.YearDay() != local.YearDay() {
		return 0, nil
	}
	today := r.today(now)
	rows, err := pushdb.New(r.Pool).ClassesSoon(ctx, pushdb.ClassesSoonParams{Today: today, BeginsAfter: clock(from), BeginsBefore: clock(to)})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range rows {
		begins := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, r.loc()).Add(time.Duration(c.BeginTime.Microseconds) * time.Microsecond)
		body := "In " + strconv.Itoa(int(begins.Sub(now).Round(5*time.Minute)/time.Minute)) + " minutes."
		if c.Classroom != "" {
			body = "Room " + c.Classroom + ". " + body
		}
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: c.Student, Kind: "reminder", Category: CatClasses,
			Title: c.GroupName + " starts at " + begins.Format("15:04"), Body: body, Link: "/classes", PushOnly: true,
			Dedup:   "class:" + strconv.Itoa(int(c.GroupID)) + ":" + today.Time.Format("2006-01-02") + ":" + strconv.Itoa(int(c.Student)),
			Expires: begins})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func (r *Reminders) support(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).SupportSoon(ctx, pushdb.SupportSoonParams{StartsAfter: ts(now.Add(supportBefore - window)), StartsBefore: ts(now.Add(supportBefore))})
	if err != nil {
		return 0, err
	}
	n := 0
	booked := map[pgtype.UUID]int{}
	for _, s := range rows {
		booked[s.ID]++
	}
	told := map[pgtype.UUID]bool{}
	for _, s := range rows {
		at := s.StartsAt.Time.In(r.loc()).Format("15:04")
		where := ""
		switch {
		case s.Room != "":
			where = ", room " + s.Room
		case s.MeetingLink != "":
			where = ", online"
		}
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: s.Student, Kind: "support",
			Title: "Support lesson at " + at + ": " + s.Topic, Body: "With " + s.Teacher + where + ".", Link: "/support",
			Dedup: "support-soon:" + uuidText(s.ID) + ":s" + strconv.Itoa(int(s.Student)), Expires: s.StartsAt.Time})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
		if told[s.ID] {
			continue
		}
		told[s.ID] = true
		students := strconv.Itoa(booked[s.ID]) + " students booked"
		if booked[s.ID] == 1 {
			students = "1 student booked"
		}
		wrote, err = Notify(ctx, r.Pool, Notice{PersonKind: KindTeacher, PersonID: s.TeacherID, Kind: "support",
			Title: "Support lesson at " + at + ": " + s.Topic, Body: students + where + ".", Link: "/support",
			Dedup: "support-soon:" + uuidText(s.ID) + ":t", Expires: s.StartsAt.Time})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func (r *Reminders) streaks(ctx context.Context, now time.Time) (int, error) {
	local := now.In(r.loc())
	if local.Hour() < streakFrom || local.Hour() >= streakTo {
		return 0, nil
	}
	today := r.today(now)
	day := func(back int) pgtype.Date { return pgtype.Date{Time: today.Time.AddDate(0, 0, -back), Valid: true} }
	q := pushdb.New(r.Pool)
	key := today.Time.Format("2006-01-02")
	students, err := q.StreaksAtRisk(ctx, pushdb.StreaksAtRiskParams{Yesterday: day(1), DayBefore: day(2), Today: today, Now: ts(now), TodayKey: key})
	if err != nil {
		return 0, err
	}
	// The day ends at midnight, the school's time.
	midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, r.loc()).AddDate(0, 0, 1)
	n := 0
	for _, student := range students {
		days, err := q.StudentDaysBack(ctx, pushdb.StudentDaysBackParams{Student: student, Upto: day(1)})
		if err != nil {
			return n, err
		}
		length := 0
		for i, d := range days {
			if !d.Time.Equal(today.Time.AddDate(0, 0, -(i + 1))) {
				break
			}
			length++
		}
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: student, Kind: "reminder",
			Title: "Keep your " + strconv.Itoa(length) + "-day streak", Body: "You haven’t studied today yet. A few minutes will do.",
			Link: "/", PushOnly: true, Dedup: "streak:" + strconv.Itoa(int(student)) + ":" + key, Expires: midnight})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func (r *Reminders) competitions(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).CompetitionsSoon(ctx, pushdb.CompetitionsSoonParams{Now: ts(now), StartsAfter: ts(now.Add(compBefore - window)), StartsBefore: ts(now.Add(compBefore))})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range rows {
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: c.Student, Kind: "competition",
			Title: c.Title + " starts at " + c.StartsAt.Time.In(r.loc()).Format("15:04"), Body: "Open Competitions to take part: one try each.",
			Link: "/competitions/" + uuidText(c.ID), PushOnly: true, Dedup: "comp-soon:" + uuidText(c.ID) + ":" + strconv.Itoa(int(c.Student)),
			Expires: c.StartsAt.Time.Add(time.Hour)})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func uuidText(u pgtype.UUID) string {
	b := u.Bytes
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

var examKind = map[string]string{"midterm": "Mid-term exam", "final": "Final exam"}
var examSubject = map[string]string{"english": "Reading and Writing", "math": "Math"}

// examsScheduled tells a student of a term exam they have a seat in (spec
// 35), once: its day and time, the room, how long. Its last day has the
// exams' own reminders.
func (r *Reminders) examsScheduled(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).ExamSeatsToTell(ctx, ts(now.Add(examAhead)))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range rows {
		label := examKind[e.Kind] + ", " + examSubject[e.Subject]
		if e.Retake {
			label += " retake"
		}
		at := e.StartsAt.Time.In(r.loc())
		body := at.Format("2 January at 15:04")
		if e.Room != "" {
			body += ", " + e.Room
		}
		body += ", " + strconv.Itoa(int(e.Minutes)) + " minutes."
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: e.Student, Kind: "exam",
			Title: label + " on " + at.Format("2 January"), Body: body, Link: "/grades",
			Dedup: "exam-seat:" + strconv.FormatInt(e.Seat, 10), Expires: e.StartsAt.Time})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

// testName is a test's title as people read it: "DAY11" is "Day 11".
func testName(title string) string {
	t := strings.TrimSpace(title)
	if len(t) > 3 && strings.EqualFold(t[:3], "day") {
		if n, err := strconv.Atoi(strings.TrimSpace(t[3:])); err == nil {
			return "Day " + strconv.Itoa(n)
		}
	}
	return t
}

// newTests tells each student of the mock tests new to them in one notice: a
// single test by its name, several by their number.
func (r *Reminders) newTests(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).NewTestsToTell(ctx, pushdb.NewTestsToTellParams{SeenAfter: ts(now.Add(-activeWithin)), PublishedAfter: ts(now.Add(-newsWithin)),
		SettledBefore: ts(now.Add(-testsSettle)), Now: ts(now)})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range rows {
		who := strconv.Itoa(int(t.Student))
		notice := Notice{PersonKind: KindStudent, PersonID: t.Student, Kind: "practice", Expires: now.Add(newsWithin),
			Title: "New mock test: " + testName(t.Title), Body: "A new full Digital SAT is open in Practice.",
			Link: "/practice/test/" + t.Code, Dedup: "test:" + t.Code + ":" + who}
		if t.Tests > 1 {
			notice.Title = strconv.Itoa(int(t.Tests)) + " new mock tests"
			notice.Body = "New full Digital SATs are open in Practice."
			notice.Link = "/practice"
			// NewTestsToTell reads the time at the end of this key.
			notice.Dedup = "tests:" + who + ":" + strconv.FormatInt(t.Newest, 10)
		}
		wrote, err := Notify(ctx, r.Pool, notice)
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

func (r *Reminders) competitionsAnnounced(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).CompetitionsToTell(ctx, pushdb.CompetitionsToTellParams{SeenAfter: ts(now.Add(-activeWithin)), PublishedAfter: ts(now.Add(-newsWithin)), Now: ts(now)})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range rows {
		when := "Starts " + c.StartsAt.Time.In(r.loc()).Format("2 January at 15:04")
		if !c.StartsAt.Time.After(now) {
			when = "It is on now"
		}
		wrote, err := Notify(ctx, r.Pool, Notice{PersonKind: KindStudent, PersonID: c.Student, Kind: "competition",
			Title: "New competition: " + c.Title, Body: when + ", " + strconv.Itoa(int(c.Minutes)) + " minutes, one try.", Link: "/competitions/" + uuidText(c.ID),
			Dedup: "comp:" + uuidText(c.ID) + ":" + strconv.Itoa(int(c.Student)), Expires: now.Add(newsWithin)})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}
