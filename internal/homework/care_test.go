package homework

import (
	"strings"
	"testing"
	"time"
)

// absences is a world whose worker tells absences by SMS from 13:00 on, with
// parents' numbers for students 1, 2 and 3, all in group 100.
func absences(t *testing.T) (*world, *fakeSMS) {
	t.Helper()
	w, sms := newWorld(t), &fakeSMS{}
	w.exec(`INSERT INTO enrollments (group_id, student_client_id, weekdays) VALUES (100, 3, 127)`)
	w.exec(`INSERT INTO parent_contacts (student_client_id, phone, position) VALUES (2, '+998933000002', 1), (3, '+998933000003', 1)`)
	w.svc.WithChannels(Channels{AbsenceSMS: true}).WithSMS(KindAbsence, sms, "", LangUz)
	w.at(13, 0)
	w.pass()
	return w, sms
}

const heldRows = `SELECT count(*) FROM homework_alerts WHERE kind = 'absence' AND status = 'skipped' AND channel = 'app' AND error LIKE '%may not have been taken%'`

// A teacher filling in an attendance they forgot: nobody is told until 10
// minutes after the last mark, and then only of those absent still (T1).
func TestForgottenAttendance(t *testing.T) {
	w, sms := absences(t)
	w.session(100, 10, "14:00", "15:30", "15:46", "auto", map[int32]string{1: "auto", 2: "auto", 3: "auto"})
	for _, m := range []int{56, 57} {
		w.at(15, m)
		if told, sent := w.pass(); told != 0 || sent != 0 || w.count(heldRows) != 3 {
			t.Fatalf("nobody taken: told %d, sent %d, %d lines", told, sent, w.count(heldRows))
		}
	}
	w.at(19, 0)
	w.correct(1, "present")
	if told, _ := w.pass(); told != 0 {
		t.Fatal("told while the marks are being set")
	}
	w.at(19, 8)
	w.correct(2, "present")
	w.at(19, 17) // 17 minutes after the first mark, 9 after the last
	if told, _ := w.pass(); told != 0 {
		t.Fatal("told 9 minutes after the last mark")
	}
	w.at(19, 18)
	if told, sent := w.pass(); told != 1 || sent != 1 || !strings.HasPrefix(sms.sent[0], "+998933000003|") || w.count(heldRows) != 0 {
		t.Errorf("told %d, sent %v, %d lines held", told, sms.sent, w.count(heldRows))
	}
	w.correct(1, StateAbsent)
	w.at(20, 0)
	if told, _ := w.pass(); told != 0 || len(sms.sent) != 1 {
		t.Errorf("told twice of one lesson: %v", sms.sent)
	}
}

// Messages waiting for the morning don't go while the marks are being
// corrected (T1).
func TestCorrectedInTheMorning(t *testing.T) {
	w, sms := absences(t)
	w.session(100, 10, "20:00", "21:50", "21:50", "teacher", map[int32]string{1: StateAbsent, 2: StateAbsent, 3: "present"})
	w.at(22, 5)
	if told, sent := w.pass(); told != 2 || sent != 0 {
		t.Fatalf("at night: told %d, sent %d", told, sent)
	}
	w.now = w.now.AddDate(0, 0, 1)
	w.at(7, 59)
	w.correct(1, "present")
	w.at(8, 1)
	if _, sent := w.pass(); sent != 0 {
		t.Fatalf("sent while the marks are being corrected: %v", sms.sent)
	}
	w.correct(2, "late")
	w.at(8, 11)
	if _, sent := w.pass(); sent != 0 || len(sms.sent) != 0 {
		t.Errorf("sent of students who were there: %v", sms.sent)
	}
}

// An attendance that doesn't look taken tells nobody: nobody there, however it
// was closed, or closed by itself with most absent (T2).
func TestDoubtfulAttendance(t *testing.T) {
	for _, c := range []struct {
		name, by string
		marks    map[int32]string
		told     int
	}{
		{"closed by the teacher, nobody there", "teacher", map[int32]string{1: StateAbsent, 2: StateAbsent, 3: StateAbsent}, 0},
		{"closed by itself, one of three there", "auto", map[int32]string{1: "auto", 2: "auto", 3: "present"}, 0},
		{"closed by the teacher, one of three there", "teacher", map[int32]string{1: StateAbsent, 2: StateAbsent, 3: "present"}, 2},
		{"closed by itself, two of three there", "auto", map[int32]string{1: "auto", 2: "late", 3: "present"}, 1},
		{"closed by itself, half there", "auto", map[int32]string{1: "auto", 2: "late"}, 1},
	} {
		w, sms := absences(t)
		w.session(100, 10, "14:00", "15:30", "15:45", c.by, c.marks)
		w.at(15, 55)
		if told, _ := w.pass(); told != c.told || len(sms.sent) != c.told {
			t.Errorf("%s: told %d, sent %v, want %d", c.name, told, sms.sent, c.told)
		}
		if c.told > 0 {
			continue
		}
		rows, err := w.svc.Alerts(t.Context(), all, time.Time{}, nil)
		if err != nil || len(rows) == 0 || rows[0].Status != AlertSkipped || !strings.Contains(rows[0].Error, "may not have been taken") {
			t.Errorf("%s: the log %+v %v", c.name, rows, err)
		}
		// Set right: the rules apply to the marks as they are then.
		w.at(17, 0)
		w.correct(2, "present")
		w.correct(3, "present")
		w.at(17, 10)
		if told, _ := w.pass(); told != 1 || len(sms.sent) != 1 || !strings.HasPrefix(sms.sent[0], "+998933000001|") {
			t.Errorf("%s, set right: told %d, sent %v", c.name, told, sms.sent)
		}
	}
}

// Homework not done of a student the attendance says nothing of yet waits for
// it: absent, no homework alert; there, told; no attendance, told 30 minutes
// after the lesson's end (T4).
func TestHomeworkWaits(t *testing.T) {
	setup := func(state string) (*world, *fakeSMS) {
		w, id := attached(t) // the lesson ends at 15:30
		sms := &fakeSMS{}
		w.exec(`INSERT INTO parent_sessions (token_hash, student_client_id, device_id, expires_at) VALUES ('\x01', 1, 'p1', now() + interval '1 day')`)
		w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
		if state != "" {
			w.session(100, 10, "14:00", "15:30", "", "", map[int32]string{1: state, 2: "present"})
		}
		w.at(14, 20)
		w.mark(20, id, 1, false)
		w.mark(20, id, 2, true)
		if _, err := w.svc.Finish(t.Context(), 20, id, false); err != nil {
			t.Fatal(err)
		}
		return w, sms
	}
	pass := func(w *world) {
		t.Helper()
		if err := w.svc.Waiting(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.pass()
	}
	quiet := func(w *world, sms *fakeSMS, when string) {
		t.Helper()
		if pass(w); len(sms.sent) != 0 || w.count(`SELECT count(*) FROM homework_alerts`) != 0 || w.count(`SELECT count(*) FROM notifications WHERE person_kind = 'parent'`) != 0 {
			t.Fatalf("%s: %v", when, sms.sent)
		}
	}
	sent := func(w *world, sms *fakeSMS, when string) {
		t.Helper()
		pass(w)
		if pass(w); len(sms.sent) != 1 || w.count(`SELECT count(*) FROM notifications WHERE kind = 'homework' AND person_kind = 'parent'`) != 1 || w.count(`SELECT count(*) FROM homework_waits`) != 0 {
			t.Errorf("%s: %v", when, sms.sent)
		}
	}

	w, sms := setup("late")
	sent(w, sms, "at the lesson")

	w, sms = setup("pending")
	quiet(w, sms, "not scanned yet")
	w.at(14, 40)
	w.correct(1, "late")
	sent(w, sms, "scanned after the check")

	w, sms = setup("pending")
	quiet(w, sms, "not scanned yet")
	w.at(15, 20)
	w.correct(1, StateAbsent)
	w.exec(`UPDATE attendance_sessions SET finished_at = ends_at, finished_by = 'teacher'`)
	pass(w)
	if status, why := func() (s, e string) {
		_ = w.pool.QueryRow(t.Context(), `SELECT status, error FROM homework_alerts WHERE kind = 'homework'`).Scan(&s, &e)
		return
	}(); status != AlertSkipped || why != whyAbsent || len(sms.sent) != 0 {
		t.Errorf("absent after all: %s %q %v", status, why, sms.sent)
	}

	w, sms = setup("")
	quiet(w, sms, "no attendance yet")
	w.at(15, 59)
	quiet(w, sms, "29 minutes after the lesson")
	w.at(16, 0)
	sent(w, sms, "30 minutes after the lesson, no attendance")
}

// A student who left the group before the message goes is not told of (T5).
func TestLeftBeforeSending(t *testing.T) {
	leave := func(w *world) {
		w.exec(`UPDATE enrollments SET end_date = '` + w.svc.today().AddDate(0, 0, -1).Format(time.DateOnly) + `' WHERE student_client_id = 1`)
	}
	w, sms := absences(t)
	w.session(100, 10, "14:00", "15:30", "15:30", "teacher", map[int32]string{1: StateAbsent, 2: "present"})
	leave(w)
	w.at(15, 40)
	if told, sent := w.pass(); told != 0 || sent != 0 {
		t.Errorf("left before it was told: %v", sms.sent)
	}

	w, sms = absences(t)
	w.session(100, 10, "20:00", "21:50", "21:50", "teacher", map[int32]string{1: StateAbsent, 2: "present"})
	w.at(22, 5)
	w.pass()
	leave(w)
	w.now = w.now.Add(10 * time.Hour)
	w.pass()
	if status, why := w.alert(ChannelSMS); status != AlertSkipped || why != errLeft.Error() || len(sms.sent) != 0 {
		t.Errorf("left before it was sent: %s %q %v", status, why, sms.sent)
	}

	w, id := attached(t)
	sms = &fakeSMS{}
	w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
	w.finished(id)
	leave(w)
	if _, err := w.svc.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status, why := w.alert(ChannelSMS); status != AlertSkipped || why != errLeft.Error() {
		t.Errorf("homework of one who left: %s %q", status, why)
	}

	// Renewed from next week on: still in the group.
	w, sms = absences(t)
	w.session(100, 10, "20:00", "21:50", "21:50", "teacher", map[int32]string{1: StateAbsent, 2: "present"})
	w.exec(`UPDATE enrollments SET end_date = '` + w.svc.today().Format(time.DateOnly) + `' WHERE student_client_id = 1`)
	w.exec(`INSERT INTO enrollments (group_id, student_client_id, weekdays, begin_date) VALUES (100, 1, 127, '` + w.svc.today().AddDate(0, 0, 5).Format(time.DateOnly) + `')`)
	w.at(22, 5)
	w.pass()
	w.now = w.now.Add(10 * time.Hour)
	if w.pass(); len(sms.sent) != 1 {
		t.Errorf("renewed: %v", sms.sent)
	}
}

// The app was told already (by the worker before a deploy): the log doesn't
// blame the parent's phone (T6).
func TestAlreadyTold(t *testing.T) {
	w, _ := absences(t)
	w.exec(`INSERT INTO parent_sessions (token_hash, student_client_id, device_id, expires_at) VALUES ('\x01', 1, 'p1', now() + interval '1 day')`)
	id := w.session(100, 10, "14:00", "15:30", "15:30", "teacher", map[int32]string{1: StateAbsent, 2: "present"})
	w.exec(`INSERT INTO notifications (person_kind, person_id, kind, title, body, dedup_key) VALUES ('parent', 1, 'attendance', 'x', 'y', 'att:` + id + `:1:absent')`)
	w.at(15, 40)
	w.pass()
	if w.count(`SELECT count(*) FROM homework_alerts WHERE channel = 'app' AND error LIKE 'already told, or no phone%'`) != 1 {
		t.Error("the log's reason")
	}
}

// What the new API writes, the worker before it can send: it is replaced a
// moment later. It joined each alert to a check, and stopped at a row without
// one (T8). Only the new worker writes absences.
func TestOldWorkerBesideNewAPI(t *testing.T) {
	w, id := attached(t)
	w.svc.WithChannels(Channels{SMS: true, AbsenceSMS: true, Telegram: true})
	w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'uz', now())`)
	w.session(100, 10, "14:00", "15:30", "14:01", "teacher", map[int32]string{1: "pending", 2: "present"})
	w.finished(id)
	if n := w.count(`SELECT count(*) FROM homework_alerts WHERE status = 'pending'`); n != 2 {
		t.Fatalf("%d alerts to send", n)
	}
	if n := w.count(`SELECT count(*) FROM homework_alerts x LEFT JOIN homework_checks c ON c.id = x.check_id
		WHERE x.status = 'pending' AND (c.id IS NULL OR x.kind <> 'homework' OR x.channel NOT IN ('sms', 'telegram'))`); n != 0 {
		t.Errorf("%d alerts the old worker can't send", n)
	}
}
