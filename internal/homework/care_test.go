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
		{"closed by the teacher, nobody there", "teacher", map[int32]string{1: "auto", 2: "auto", 3: "auto"}, 0},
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
	quiet(w, sms, "marked absent, and that may be set right")
	w.at(15, 40)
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

// Homework is dropped as absent only when the absence itself is settled: not in
// the quiet minutes, nor when the attendance doesn't look taken (U1).
func TestHomeworkOfTheDoubtful(t *testing.T) {
	setup := func(finished, by string, marks map[int32]string) (*world, *fakeSMS) {
		w, id := attached(t) // the lesson ends at 15:30
		sms := &fakeSMS{}
		w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
		w.at(14, 20)
		w.mark(20, id, 1, false)
		w.mark(20, id, 2, true)
		if _, err := w.svc.Finish(t.Context(), 20, id, false); err != nil {
			t.Fatal(err)
		}
		w.session(100, 10, "14:00", "15:30", finished, by, marks)
		return w, sms
	}
	pass := func(w *world, h, m int) {
		t.Helper()
		w.at(h, m)
		if err := w.svc.Waiting(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.pass()
	}

	w, sms := setup("15:45", "auto", map[int32]string{1: "auto", 2: "auto"})
	if pass(w, 15, 59); len(sms.sent) != 0 || w.count(`SELECT count(*) FROM homework_waits`) != 1 {
		t.Errorf("nobody taken, 29 minutes after: %v", sms.sent)
	}
	if pass(w, 16, 0); len(sms.sent) != 1 {
		t.Errorf("nobody taken, 30 minutes after: %v", sms.sent)
	}

	w, sms = setup("15:29", "teacher", map[int32]string{1: "auto", 2: "present"})
	pass(w, 15, 32)
	w.correct(1, "present")
	if pass(w, 15, 33); len(sms.sent) != 1 {
		t.Errorf("set right in the quiet minutes: %v", sms.sent)
	}

	// Waiting for the gateway when a slip marks them absent, then set right.
	w, sms = setup("15:29", "teacher", map[int32]string{1: "present", 2: "present"})
	w.at(15, 31)
	if err := w.svc.Waiting(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.correct(1, StateAbsent)
	pass(w, 15, 32)
	if status, _ := w.alert(ChannelSMS); status != AlertPending || len(sms.sent) != 0 || w.count(`SELECT count(*) FROM homework_alerts WHERE tries <> 0`) != 0 {
		t.Errorf("marked absent before the sending: %s %v", status, sms.sent)
	}
	w.correct(1, "late")
	if pass(w, 15, 34); len(sms.sent) != 1 {
		t.Errorf("set right before the sending: %v", sms.sent)
	}
}

// Students a teacher marked absent are told, whatever the attendance looks
// like; the others of a doubtful one are not, and once it is set right nobody
// is told twice (U4).
func TestMarkedAbsentByHand(t *testing.T) {
	for name, marks := range map[string]map[int32]string{
		"the only student": {1: StateAbsent}, "the whole group": {1: StateAbsent, 2: StateAbsent, 3: StateAbsent}} {
		for _, by := range []string{"teacher", "auto"} {
			w, sms := absences(t)
			w.session(100, 10, "14:00", "15:30", "15:45", by, marks)
			w.at(15, 55)
			if told, _ := w.pass(); told != len(marks) || len(sms.sent) != len(marks) || w.count(heldRows) != 0 {
				t.Errorf("%s, closed by %s: told %d, %v", name, by, told, sms.sent)
			}
		}
	}

	w, sms := absences(t)
	w.session(100, 10, "14:00", "15:30", "15:45", "auto", map[int32]string{1: StateAbsent, 2: "auto", 3: "auto"})
	w.at(15, 55)
	if told, _ := w.pass(); told != 1 || len(sms.sent) != 1 || !strings.HasPrefix(sms.sent[0], "+998933000001|") || w.count(heldRows) != 2 {
		t.Fatalf("one by hand: told %d, %v, %d held", told, sms.sent, w.count(heldRows))
	}
	w.at(17, 0)
	w.correct(2, "present")
	w.at(17, 10)
	if told, _ := w.pass(); told != 0 || len(sms.sent) != 1 || w.count(heldRows) != 1 {
		t.Errorf("still in doubt: told %d, %v, %d held", told, sms.sent, w.count(heldRows))
	}
	w.at(17, 20)
	w.correct(3, StateAbsent)
	w.at(17, 30)
	if told, _ := w.pass(); told != 1 || len(sms.sent) != 2 || !strings.HasPrefix(sms.sent[1], "+998933000003|") || w.count(heldRows) != 0 {
		t.Errorf("set right: told %d, %v, %d held", told, sms.sent, w.count(heldRows))
	}
}

// The parents' list follows the alerts: not a lesson the child was absent
// from, nor before that is decided (U2).
func TestParentListPresence(t *testing.T) {
	w, id := attached(t)
	session := w.session(100, 10, "14:00", "15:30", "", "", map[int32]string{1: "pending", 2: "present"})
	w.at(14, 20)
	w.mark(20, id, 1, false)
	w.mark(20, id, 2, true)
	if _, err := w.svc.Finish(t.Context(), 20, id, false); err != nil {
		t.Fatal(err)
	}
	has := func(when string, student int32, want int) {
		t.Helper()
		if l, err := w.svc.ParentChecks(t.Context(), student); err != nil || len(l) != want {
			t.Errorf("%s: %+v %v", when, l, err)
		}
	}
	has("at the lesson", 2, 1)
	has("not scanned yet", 1, 0)
	w.at(15, 30)
	w.exec(`UPDATE attendance_sessions SET finished_at = ends_at, finished_by = 'teacher'`)
	w.correct(1, StateAbsent)
	has("just marked absent", 1, 0)
	w.at(17, 0)
	has("absent", 1, 0)
	w.correct(2, StateAbsent)
	w.at(17, 10)
	has("absent, homework done", 2, 0)
	w.correct(1, "late")
	has("set right", 1, 1)
	w.exec(`UPDATE attendance_marks SET state = 'absent', source = 'auto', updated_at = '` + w.now.Format(time.RFC3339) + `' WHERE session_id = '` + session + `'`)
	has("nobody there, just now", 1, 0)
	w.at(17, 20)
	has("nobody there", 1, 1)
	w.exec(`DELETE FROM attendance_sessions`)
	w.at(15, 59)
	has("no attendance, 29 minutes after", 1, 0)
	w.at(16, 0)
	has("no attendance, 30 minutes after", 1, 1)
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

	// Renewed overnight, and the sync took the ended row away (U3).
	w, sms = absences(t)
	w.session(100, 10, "20:00", "21:50", "21:50", "teacher", map[int32]string{1: StateAbsent, 2: "present"})
	w.at(22, 5)
	w.pass()
	today := w.svc.today()
	w.exec(`UPDATE enrollments SET begin_date = '` + today.AddDate(0, 0, 1).Format(time.DateOnly) + `', end_date = NULL, joined = '` + today.AddDate(0, -1, 0).Format(time.DateOnly) + `' WHERE student_client_id = 1`)
	w.now = w.now.Add(10 * time.Hour)
	if w.pass(); len(sms.sent) != 1 {
		t.Errorf("renewed overnight: %v", sms.sent)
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
	w.session(100, 10, "14:00", "15:30", "14:01", "teacher", map[int32]string{1: "present", 2: "present"})
	w.finished(id)
	if n := w.count(`SELECT count(*) FROM homework_alerts WHERE status = 'pending'`); n != 2 {
		t.Fatalf("%d alerts to send", n)
	}
	if n := w.count(`SELECT count(*) FROM homework_alerts x LEFT JOIN homework_checks c ON c.id = x.check_id
		WHERE x.status = 'pending' AND (c.id IS NULL OR x.kind <> 'homework' OR x.channel NOT IN ('sms', 'telegram'))`); n != 0 {
		t.Errorf("%d alerts the old worker can't send", n)
	}
}
