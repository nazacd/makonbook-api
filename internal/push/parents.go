package push

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/push/pushdb"
)

// What parents are told (spec 39.6), and its words. A parent uses the app in
// Uzbek or Russian: every notice is written in Uzbek, with Russian and
// English beside it, and each phone gets its own language. Every notice names
// the child: a phone may hold several.
//
// A parent's wording is here, in one place, for whoever reads Uzbek and
// Russian to check; the homework's and an absence's, told by SMS too, is in
// internal/homework/texts.go.

var monthsUz = [...]string{"yanvar", "fevral", "mart", "aprel", "may", "iyun", "iyul", "avgust", "sentabr", "oktabr", "noyabr", "dekabr"}
var monthsRu = [...]string{"января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}

// Where a parent's notice opens, in the phone's own paths, and the news on the
// parents' home page alike (internal/parentpages): the page, and which line of
// it. Phones from before the lines leave out what follows the "?".

// LinkLesson is a child's lesson: they were absent or late.
func LinkLesson(group int32, day string) string {
	return fmt.Sprintf("/parent/attendance/%d?day=%s", group, day)
}

// LinkHomework is the homework checked at a lesson.
func LinkHomework(group int32, day string) string {
	return fmt.Sprintf("/parent/homework?day=%s&group=%d", day, group)
}

// LinkWeek is a weekly grade; week is its Monday.
func LinkWeek(group int32, week string) string {
	return fmt.Sprintf("/parent/rating?week=%s&group=%d", week, group)
}

// LinkRating is a grade of one lesson.
func LinkRating(group int32, day string) string {
	return fmt.Sprintf("/parent/rating?day=%s&group=%d", day, group)
}

// LinkExam is an exam's result; exam is "" for one entered by hand.
func LinkExam(group int32, exam string) string {
	if exam == "" {
		return fmt.Sprintf("/parent/rating?group=%d", group)
	}
	return fmt.Sprintf("/parent/rating?exam=%s&group=%d", exam, group)
}

// dayIn is a date as each language says it: "7-dekabr", "7 декабря", "7 December".
func dayIn(d time.Time) (uz, ru, en string) {
	n := strconv.Itoa(d.Day())
	return n + "-" + monthsUz[d.Month()-1], n + " " + monthsRu[d.Month()-1], d.Format("2 January")
}

// tellParents writes a notice for the phones that hold the child's code, if
// any does. words gets the child's first name.
func tellParents(ctx context.Context, db pushdb.DBTX, now time.Time, student int32, n Notice, words func(name string) (uz, ru, en Text)) (bool, error) {
	name, err := pushdb.New(db).WatchedChild(ctx, pushdb.WatchedChildParams{Student: student, Now: ts(now)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // nobody watches this child
	}
	if err != nil {
		return false, err
	}
	uz, ru, en := words(properName(name))
	n.PersonKind, n.PersonID = KindParent, student
	n.Title, n.Body = uz.Title, uz.Body
	n.Texts = map[string]Text{"ru": ru, "en": en}
	return Notify(ctx, db, n)
}

// TellParents writes a notice for the phones that hold a child's code, if
// any does (spec 39.6): words gets the child's first name and gives the
// Uzbek, Russian and English texts. Another feature's parent notices (the
// homework check's, spec 43.4) keep their words with them.
func TellParents(ctx context.Context, db pushdb.DBTX, now time.Time, student int32, n Notice, words func(name string) (uz, ru, en Text)) (bool, error) {
	return tellParents(ctx, db, now, student, n, words)
}

// ProperName is a first name as it is written (the school's records keep
// some in capitals).
func ProperName(s string) string { return properName(s) }

// properName is a first name as it is written: the school's records keep
// some in capitals.
func properName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s != strings.ToUpper(s) {
		return s
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(r) + strings.ToLower(s[size:])
}

// parentsLate tells parents that a child was late for a lesson: a little
// after the lesson was closed, so that a mark the teacher sets right at once
// is not told wrong. (An absence is told after the lesson's end, by SMS and
// the parents' bot too: internal/homework, spec 43.4.)
func (r *Reminders) parentsLate(ctx context.Context, now time.Time) (int, error) {
	rows, err := pushdb.New(r.Pool).LateToTell(ctx, pushdb.LateToTellParams{
		FinishedAfter: ts(now.Add(-attendanceWithin)), FinishedBefore: ts(now.Add(-attendanceAfter)), Now: ts(now)})
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range rows {
		uzDay, ruDay, enDay := dayIn(a.Date.Time)
		wrote, err := tellParents(ctx, r.Pool, now, a.Student, Notice{Kind: "attendance",
			Link:  LinkLesson(a.GroupID, a.Date.Time.Format(time.DateOnly)),
			Dedup: "att:" + uuidText(a.ID) + ":" + strconv.Itoa(int(a.Student)) + ":late",
		}, func(name string) (uz, ru, en Text) {
			return Text{Title: name + " darsga kechikdi", Body: a.GroupName + ", " + uzDay},
				Text{Title: name + ": опоздание на урок", Body: a.GroupName + ", " + ruDay},
				Text{Title: name + " was late for class", Body: a.GroupName + ", " + enDay}
		})
		if err != nil {
			return n, err
		}
		if wrote {
			n++
		}
	}
	return n, nil
}

// TellParentsRating tells a child's parents that a teacher rated a lesson
// (spec 29): beside the student's own notification, in its transaction.
func TellParentsRating(ctx context.Context, db pushdb.DBTX, student, groupID int32, group string, lesson time.Time, mean string) error {
	uzDay, ruDay, enDay := dayIn(lesson)
	_, err := tellParents(ctx, db, time.Now(), student, Notice{Kind: "rating", Link: LinkRating(groupID, lesson.Format(time.DateOnly))}, func(name string) (uz, ru, en Text) {
		return Text{Title: "Yangi baho: " + group, Body: fmt.Sprintf("%s: %s kungi dars uchun 10 dan %s.", name, uzDay, mean)},
			Text{Title: "Новая оценка: " + group, Body: fmt.Sprintf("%s: урок %s, %s из 10.", name, ruDay, mean)},
			Text{Title: "New rating: " + group, Body: fmt.Sprintf("%s: the lesson of %s, %s of 10.", name, enDay, mean)}
	})
	return err
}

// weekIn is a week as each language says it: "21–27-dekabr", "28 декабря – 3
// января", "21 to 27 December".
func weekIn(week time.Time) (uz, ru, en string) {
	until := week.AddDate(0, 0, 6)
	uzTo, ruTo, enTo := dayIn(until)
	if week.Month() == until.Month() {
		n := strconv.Itoa(week.Day())
		return n + "–" + uzTo, n + "–" + ruTo, n + " to " + enTo
	}
	uzFrom, ruFrom, enFrom := dayIn(week)
	return uzFrom + " – " + uzTo, ruFrom + " – " + ruTo, enFrom + " to " + enTo
}

// TellParentsWeekRating tells a child's parents that a teacher rated a week
// (spec 29.12), once per group and week. Without the grade: the teacher may
// still change it, and the page shows it as it is.
func TellParentsWeekRating(ctx context.Context, db pushdb.DBTX, student, groupID int32, group string, week time.Time) error {
	uzWeek, ruWeek, enWeek := weekIn(week)
	_, err := tellParents(ctx, db, time.Now(), student, Notice{Kind: "rating", Link: LinkWeek(groupID, week.Format(time.DateOnly)),
		Dedup: fmt.Sprintf("week-rating:parent:%d:%d:%s", student, groupID, week.Format(time.DateOnly))}, func(name string) (uz, ru, en Text) {
		return Text{Title: "Haftalik baho: " + group, Body: fmt.Sprintf("%s: %s haftasi uchun baho qo‘yildi.", name, uzWeek)},
			Text{Title: "Оценка за неделю: " + group, Body: fmt.Sprintf("%s: есть оценка за неделю %s.", name, ruWeek)},
			Text{Title: "Weekly rating: " + group, Body: fmt.Sprintf("%s has a rating for the week of %s.", name, enWeek)}
	})
	return err
}

// TellParentsExam tells a child's parents a term exam's result (spec 35),
// when the results are published. exam is its id.
func TellParentsExam(ctx context.Context, db pushdb.DBTX, student, groupID int32, exam, label string, correct, total, percent int) error {
	_, err := tellParents(ctx, db, time.Now(), student, Notice{Kind: "exam", Link: LinkExam(groupID, exam)}, func(name string) (uz, ru, en Text) {
		return Text{Title: "Imtihon natijasi: " + label, Body: fmt.Sprintf("%s: %d tadan %d ta to‘g‘ri (%d%%).", name, total, correct, percent)},
			Text{Title: "Результат экзамена: " + label, Body: fmt.Sprintf("%s: %d из %d (%d%%).", name, correct, total, percent)},
			Text{Title: "Exam result: " + label, Body: fmt.Sprintf("%s: %d of %d (%d%%).", name, correct, total, percent)}
	})
	return err
}

// TellParentReportAnswered tells the phone that wrote a report that the
// office has answered it (spec 12): that phone alone.
func TellParentReportAnswered(ctx context.Context, db pushdb.DBTX, reportID int64) error {
	rep, err := pushdb.New(db).HandledReport(ctx, reportID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	answer := clipRunes(rep.Reply, 140)
	_, err = tellParents(ctx, db, time.Now(), rep.StudentClientID, Notice{Kind: "office", Link: "/parent/report", DeviceID: rep.DeviceID,
		Dedup: "report:" + strconv.FormatInt(reportID, 10)}, func(name string) (uz, ru, en Text) {
		if answer == "" {
			return Text{Title: "Ofis xabaringizni ko‘rib chiqdi", Body: name + " haqidagi xabaringiz ko‘rib chiqildi."},
				Text{Title: "Офис рассмотрел ваше сообщение", Body: "Ваше сообщение о " + name + " рассмотрено."},
				Text{Title: "The office has seen your message", Body: "Your message about " + name + " was handled."}
		}
		return Text{Title: "Ofis javob berdi", Body: answer}, Text{Title: "Офис ответил", Body: answer}, Text{Title: "The office answered", Body: answer}
	})
	return err
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}
