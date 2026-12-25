package homework

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/homework/homeworkdb"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// The words the owner approved, by kind and language: the subject instead of
// the group in an SMS, both in the bot and in the app.
func TestTexts(t *testing.T) {
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	math := Lesson{Group: "Math 1", Subject: satresults.Math, Day: day}
	english := Lesson{Group: "Eng <2>", Subject: satresults.English, Day: day}
	other := Lesson{Group: "IELTS 3", Day: day}
	for _, c := range []struct{ got, want string }{
		{SMSText(KindHomework, LangUz, "ALI", math), "SAT MAKON: Ali 24-dekabr kungi matematika darsiga uy vazifasini bajarmagan. Iltimos, nazorat qiling."},
		{SMSText(KindHomework, LangUz, "Ali", english), "SAT MAKON: Ali 24-dekabr kungi ingliz tili darsiga uy vazifasini bajarmagan. Iltimos, nazorat qiling."},
		{SMSText(KindHomework, LangUz, "Ali", other), "SAT MAKON: Ali 24-dekabr kungi IELTS 3 darsiga uy vazifasini bajarmagan. Iltimos, nazorat qiling."},
		{SMSText(KindAbsence, LangUz, "Ali", math), "SAT MAKON: Ali 24-dekabr kuni matematika darsiga kelmadi. Iltimos, nazorat qiling."},
		{SMSText(KindHomework, LangRu, "Али", math), "SAT MAKON: Али не сделал(а) домашнее задание к уроку математики 24 декабря. Пожалуйста, проконтролируйте."},
		{SMSText(KindAbsence, LangRu, "Ali", english), "SAT MAKON: Ali не был(а) на уроке английского языка 24 декабря. Пожалуйста, проконтролируйте."},
		{TelegramText(KindHomework, LangUz, "Ali", english), "<b>Uy vazifasi bajarilmagan</b>\nAli 24-dekabr kungi <b>ingliz tili</b> darsiga (Eng &lt;2&gt; guruhi) uy vazifasini bajarmagan. Iltimos, nazorat qiling.\n\nSAT MAKON"},
		{TelegramText(KindAbsence, LangUz, "Ali", other), "<b>Darsga kelmadi</b>\nAli 24-dekabr kuni <b>IELTS 3</b> darsiga kelmadi. Iltimos, nazorat qiling.\n\nSAT MAKON"},
		{TelegramText(KindAbsence, LangRu, "Ali", math), "<b>Пропуск урока</b>\nAli не был(а) на уроке <b>математики</b> (группа Math 1) 24 декабря. Пожалуйста, проконтролируйте.\n\nSAT MAKON"},
	} {
		if c.got != c.want {
			t.Errorf("got  %s\nwant %s", c.got, c.want)
		}
	}
	uz, ru, en := AppTexts(KindAbsence, "Ali", english)
	if uz.Title != "Ali darsga kelmadi" || uz.Body != "Ingliz tili (Eng <2>), 24-dekabr" || ru.Body != "Английский язык (Eng <2>), 24 декабря" || en.Title != "Ali missed a class" {
		t.Errorf("the app: %+v %+v %+v", uz, ru, en)
	}
	if v := SMSVars(LangUz, "Ali", math); len(v) != 3 || v["name"] != "Ali" || v["subject"] != "matematika" || v["date"] != "24-dekabr" {
		t.Errorf("the template's variables: %v", v)
	}
}

// Every Uzbek SMS is one GSM-7 message: 160 characters of the plain ones,
// whatever the child's and the group's names.
func TestSMSFits(t *testing.T) {
	names := map[string]string{ // as HolliHop has it: as the SMS says it
		"Ali": "Ali",
		"Muhammadyusufbek-Abdurahmonjon Sayfiddinxo‘ja": "Muhammadyusufbek-Abdurahmonjon",
		"G‘ulom": "G'ulom", "Gʻulom": "G'ulom", "Гулноз": "Gulnoz", "ЎКТАМ": "O'ktam", "Шаҳзод": "Shahzod", "Özil": "Ozil",
		"李": "Farzandingiz", "": "Farzandingiz",
	}
	for month := time.January; month <= time.December; month++ {
		day := time.Date(2026, month, 28, 0, 0, 0, 0, time.UTC)
		for name, said := range names {
			for _, l := range []Lesson{{Group: "G", Subject: satresults.Math, Day: day}, {Group: "G", Subject: satresults.English, Day: day},
				{Group: "Группа [12] ~ " + strings.Repeat("Very Long Name ", 10), Day: day}} {
				for _, kind := range []string{KindHomework, KindAbsence} {
					text := SMSText(kind, LangUz, name, l)
					bad := strings.IndexFunc(text, func(r rune) bool { return r < ' ' || r > '~' || strings.ContainsRune("[]^`{|}~\\", r) })
					if len(text) > 160 || bad >= 0 || !strings.HasPrefix(text, "SAT MAKON: "+said+" ") {
						t.Errorf("%q (%s): %d characters: %s", name, kind, len(text), text)
					}
				}
			}
		}
	}
}

// The subject is what the group's name says, else the course its teachers
// follow in the app, else none: never HolliHop's discipline (review T3).
func TestSubject(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	q := homeworkdb.New(w.pool)
	is := func(name string, want satresults.Subject) {
		t.Helper()
		if got, err := w.svc.subject(ctx, q, 100, name); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", name, got, err, want)
		}
	}
	w.exec(`UPDATE groups SET name = 'B12', discipline = 'ADV MATH' WHERE id = 100`)
	is("Foundation Math 1", satresults.Math)
	is("English 3", satresults.English)
	is("Math + English", "")
	is("B12", "")
	action := func(sql string) {
		w.exec(`INSERT INTO foundation_group_flows (group_id, course) VALUES (100, 'math-foundation-v2'), (100, 'english-pre-sat-v2') ON CONFLICT DO NOTHING`)
		w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, by_migration, undoes) VALUES ` + sql)
	}
	action(`(100, 'math-foundation-v2', 'start', 'l-1', true, NULL)`) // carried over by the discipline
	is("B12", "")
	action(`(100, 'english-pre-sat-v2', 'start', 'l-1', false, NULL)`)
	is("B12", satresults.English)
	is("Math + English", "")
	w.exec(`INSERT INTO foundation_flow_actions (group_id, course, action, place, undoes) SELECT 100, course, 'undo', place, id FROM foundation_flow_actions WHERE course = 'english-pre-sat-v2'`)
	is("B12", "")

	sms := &fakeSMS{}
	w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
	w.finished(id)
	if _, err := w.svc.Deliver(ctx); err != nil || len(sms.sent) != 1 || !strings.Contains(sms.sent[0], " kungi B12 darsiga ") {
		t.Errorf("the text: %v %v", sms.sent, err)
	}
}

// session writes the attendance of a group's lesson today, 14:00 to 15:30
// (or as said), finished at finished ("" for not yet).
func (w *world) session(group int32, teacher int32, from, to, finished, by string, states map[int32]string) string {
	w.t.Helper()
	day := w.svc.today().Format(time.DateOnly)
	at := func(clock string) *time.Time {
		if clock == "" {
			return nil
		}
		v, err := time.ParseInLocation("2006-01-02 15:04", day+" "+clock, w.tz)
		if err != nil {
			w.t.Fatal(err)
		}
		return &v
	}
	var id string
	var finishedBy *string
	if finished != "" {
		finishedBy = &by
	}
	if err := w.pool.QueryRow(w.t.Context(), `INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at, finished_at, finished_by)
		VALUES ($1, $2, $3, '\x00', $4, $5, $6, $7) RETURNING id::text`, group, day, teacher, at(from), at(to), at(finished), finishedBy).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	changed := at(from)
	if finished != "" {
		changed = at(finished)
	}
	for student, state := range states {
		source := "teacher"
		if state == "auto" {
			state, source = StateAbsent, "auto"
		}
		if _, err := w.pool.Exec(w.t.Context(), `INSERT INTO attendance_marks (session_id, student_client_id, state, source, updated_at) VALUES ($1, $2, $3, $4, $5)`, id, student, state, source, changed); err != nil {
			w.t.Fatal(err)
		}
	}
	return id
}

// correct is a teacher's correction of a mark, now.
func (w *world) correct(student int32, state string) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), `UPDATE attendance_marks SET state = $2, source = 'teacher', updated_at = $3 WHERE student_client_id = $1`, student, state, w.now); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) at(h, m int) {
	w.now = time.Date(w.now.Year(), w.now.Month(), w.now.Day(), h, m, 0, 0, w.tz)
}

// pass is one pass of the worker: the absences, then the sending.
func (w *world) pass() (told, sent int) {
	w.t.Helper()
	told, err := w.svc.Absences(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	sent, err = w.svc.Deliver(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	return told, sent
}

func (w *world) count(sql string) (n int) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.t.Context(), sql).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// An absence (spec 43.4) is told 10 minutes after the lesson's end, once its
// attendance is finished, in any group, by SMS, bot and app, once.
func TestAbsence(t *testing.T) {
	w := newWorld(t) // no support teacher: group 100's teacher has none
	sms, tg := &fakeSMS{}, &fakeTelegram{sent: map[int64]string{}}
	w.svc.WithChannels(Channels{AbsenceSMS: true, Telegram: true}).WithSMS(KindAbsence, sms, "", LangUz).WithTelegram(tg)
	w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'uz', now())`)
	w.exec(`INSERT INTO parent_sessions (token_hash, student_client_id, device_id, expires_at) VALUES ('\x01', 1, 'p1', now() + interval '1 day')`)
	w.at(13, 0)
	w.pass() // the channels are on from here
	id := w.session(100, 10, "14:00", "15:30", "14:10", "teacher", map[int32]string{1: StateAbsent, 2: "late"})
	for _, clock := range [][2]int{{14, 20}, {15, 20}, {15, 39}} { // closed early: not while the lesson runs, nor at once after it
		w.at(clock[0], clock[1])
		if told, sent := w.pass(); told != 0 || sent != 0 {
			t.Fatalf("told at %v: %d, sent %d", clock, told, sent)
		}
	}
	w.at(15, 40)
	if told, sent := w.pass(); told != 1 || sent != 2 {
		t.Fatalf("after the lesson: told %d, sent %d", told, sent)
	}
	if len(sms.sent) != 1 || !strings.HasSuffix(sms.sent[0], "|SAT MAKON: Sardor "+DayUz(w.now)+" kuni matematika darsiga kelmadi. Iltimos, nazorat qiling.") {
		t.Errorf("the SMS: %v", sms.sent)
	}
	if !strings.Contains(tg.sent[701], "(Foundation Math 1 guruhi) kelmadi") {
		t.Errorf("the bot: %q", tg.sent[701])
	}
	notice := fmt.Sprintf(`SELECT count(*) FROM notifications WHERE person_kind = 'parent' AND person_id = 1 AND kind = 'attendance' AND title = 'Sardor darsga kelmadi'
		AND body LIKE 'Matematika (Foundation Math 1), %%' AND link = '/parent/attendance/100?day=%s' AND dedup_key = 'att:%s:1:absent'`, w.svc.today().Format(time.DateOnly), id)
	if n := w.count(notice); n != 1 {
		t.Errorf("the app's notice: %d", n)
	}
	// Set right, then wrong again; and 2 made absent: nothing more is told.
	w.exec(`UPDATE attendance_marks SET state = 'present'`)
	w.at(16, 0)
	w.pass()
	w.exec(`UPDATE attendance_marks SET state = 'absent'`)
	w.at(16, 30)
	if told, sent := w.pass(); told != 0 || sent != 0 || len(sms.sent) != 1 || w.count(`SELECT count(*) FROM notifications WHERE person_kind = 'parent'`) != 1 {
		t.Errorf("told again: %d %d %v", told, sent, sms.sent)
	}
	rows, err := w.svc.Alerts(t.Context(), all, time.Time{}, nil)
	if err != nil || len(rows) != 4 { // the SMS, the foreign number, the bot, the app
		t.Fatalf("the log: %+v %v", rows, err)
	}
	for _, r := range rows {
		if r.Kind != KindAbsence || r.CheckID != "" || r.SessionID == nil || *r.SessionID != id || r.Group.ID != 100 || r.Student.ID != 1 {
			t.Errorf("a row: %+v", r)
		}
	}
}

// When an absence is told: 10 minutes after the later of the lesson's end
// (15:30) and the moment its attendance was finished, by every channel; a
// correction before that means nobody is told; never a day after the lesson.
func TestAbsenceWhen(t *testing.T) {
	for _, c := range []struct {
		name, finished string
		due            [2]int
	}{
		{"during the lesson", "14:20", [2]int{15, 40}},
		{"5 minutes after it", "15:35", [2]int{15, 45}},
		{"an hour after it", "16:30", [2]int{16, 40}},
	} {
		for _, corrected := range []bool{false, true} {
			w := newWorld(t)
			sms, tg := &fakeSMS{}, &fakeTelegram{sent: map[int64]string{}}
			w.svc.WithChannels(Channels{AbsenceSMS: true, Telegram: true}).WithSMS(KindAbsence, sms, "", LangUz).WithTelegram(tg)
			w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'uz', now())`)
			w.at(13, 0)
			w.pass()
			w.session(100, 10, "14:00", "15:30", c.finished, "teacher", map[int32]string{1: StateAbsent, 2: "present"})
			w.at(c.due[0], c.due[1])
			w.now = w.now.Add(-time.Second)
			if told, sent := w.pass(); told != 0 || sent != 0 || w.count(`SELECT count(*) FROM homework_alerts`) != 0 {
				t.Fatalf("%s: told too early", c.name)
			}
			want := 1
			if corrected {
				w.exec(`UPDATE attendance_marks SET state = 'late' WHERE student_client_id = 1`)
				want = 0
			}
			w.now = w.now.Add(time.Second)
			if told, _ := w.pass(); told != want || len(sms.sent) != want || len(tg.sent) != want ||
				w.count(`SELECT count(*) FROM homework_alerts WHERE channel = 'app'`) != want {
				t.Errorf("%s (corrected %v): told %d, SMS %v, bot %v", c.name, corrected, told, sms.sent, tg.sent)
			}
		}
	}

	// Finished the next day, 10 minutes before the lesson is a day old: too late.
	w, sms := newWorld(t), &fakeSMS{}
	w.svc.WithChannels(Channels{AbsenceSMS: true}).WithSMS(KindAbsence, sms, "", LangUz)
	w.at(13, 0)
	w.pass()
	w.session(100, 10, "14:00", "15:30", "15:30", "teacher", map[int32]string{1: StateAbsent, 2: "present"})
	w.exec(`UPDATE attendance_sessions SET finished_at = ends_at + interval '23 hours 50 minutes'`)
	w.at(15, 30)
	w.now = w.now.Add(24 * time.Hour)
	if told, _ := w.pass(); told != 0 || len(sms.sent) != 0 {
		t.Errorf("told a day after the lesson: %v", sms.sent)
	}
}

// What isn't told, or no longer: attendance not finished, a mark set right
// before the message goes, attendance opened and never taken, a lesson that
// ended before the channel was turned on.
func TestAbsenceNotTold(t *testing.T) {
	setup := func() (*world, *fakeSMS) {
		w, sms := newWorld(t), &fakeSMS{}
		w.svc.WithChannels(Channels{AbsenceSMS: true}).WithSMS(KindAbsence, sms, "", LangUz)
		w.at(13, 0)
		w.pass()
		return w, sms
	}
	absent := map[int32]string{1: StateAbsent, 2: "present"}

	w, _ := setup() // not finished; then finished by itself
	w.session(100, 10, "14:00", "15:30", "", "", map[int32]string{1: "pending", 2: "present"})
	w.at(15, 42)
	if told, _ := w.pass(); told != 0 {
		t.Errorf("told before the attendance was finished")
	}
	w.exec(`UPDATE attendance_sessions SET finished_at = ends_at + interval '15 minutes', finished_by = 'auto'`)
	w.exec(`UPDATE attendance_marks SET state = 'absent', source = 'auto' WHERE state = 'pending'`)
	w.at(15, 55)
	if told, sent := w.pass(); told != 1 || sent != 1 {
		t.Errorf("finished by itself: told %d, sent %d", told, sent)
	}

	w, sms := setup() // the lesson ends at 21:55, the message waits for the morning, the teacher sets it right
	w.session(100, 10, "20:00", "21:55", "21:55", "teacher", absent)
	w.at(22, 5)
	if told, sent := w.pass(); told != 1 || sent != 0 {
		t.Fatalf("at night: told %d, sent %d", told, sent)
	}
	w.exec(`UPDATE attendance_marks SET state = 'late'`)
	w.now = w.now.Add(10 * time.Hour)
	if _, sent := w.pass(); sent != 0 || len(sms.sent) != 0 {
		t.Errorf("sent after the correction: %v", sms.sent)
	}
	if status, why := w.alert(ChannelSMS); status != AlertSkipped || !strings.Contains(why, "no longer says absent") {
		t.Errorf("after the correction: %s %q", status, why)
	}

	w, _ = setup() // nobody scanned, nobody marked: the teacher forgot
	w.session(100, 10, "14:00", "15:30", "15:45", "auto", map[int32]string{1: "auto", 2: "auto"})
	w.at(16, 5)
	if told, _ := w.pass(); told != 0 || w.count(`SELECT count(*) FROM homework_alerts WHERE status <> 'skipped'`) != 0 {
		t.Errorf("a lesson without attendance was told")
	}

	w, sms = setup() // off, then on after the lesson
	w.svc.WithChannels(Channels{})
	w.at(14, 0)
	w.pass()
	w.session(100, 10, "14:00", "15:30", "15:30", "teacher", absent)
	w.session(300, 12, "14:00", "15:50", "15:50", "teacher", map[int32]string{3: StateAbsent, 2: "present"})
	w.exec(`INSERT INTO parent_contacts (student_client_id, phone, position) VALUES (3, '+998933000003', 1)`)
	w.svc.WithChannels(Channels{AbsenceSMS: true})
	w.at(15, 35) // turned on between the two lessons' ends
	w.pass()
	w.at(16, 5)
	w.pass()
	if len(sms.sent) != 1 || !strings.HasPrefix(sms.sent[0], "+998933000003|") || !strings.Contains(sms.sent[0], "ingliz tili") {
		t.Errorf("turned on after a lesson: %v", sms.sent)
	}
}

// A student the attendance marks absent (spec 43.3): the card says so, Finish
// doesn't wait for their mark, and their parents get no homework alert, not
// even one written before the attendance said so.
func TestAbsentHomework(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	sms := &fakeSMS{}
	w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
	session := w.session(100, 10, "14:00", "15:30", "", "", map[int32]string{1: "pending", 2: "present"})
	cards := func() (one, two *string) {
		c, err := w.svc.Check(ctx, 20, id)
		if err != nil || len(c.Cards) != 2 {
			t.Fatalf("%+v %v", c, err)
		}
		i := slices.IndexFunc(c.Cards, func(c Card) bool { return c.ClientID == 1 })
		return c.Cards[i].Attendance, c.Cards[1-i].Attendance
	}
	if one, two := cards(); one != nil || two == nil || *two != "present" {
		t.Errorf("the cards: %v %v", one, two)
	}
	w.mark(20, id, 2, true)
	var unmarked *UnmarkedError
	if _, err := w.svc.Finish(ctx, 20, id, false); !errors.As(err, &unmarked) || unmarked.Unmarked != 1 {
		t.Fatalf("a student not marked: %v", err)
	}
	w.exec(`UPDATE attendance_marks SET state = 'absent' WHERE student_client_id = 1`)
	if one, _ := cards(); one == nil || *one != StateAbsent {
		t.Errorf("the absent student's card: %v", one)
	}
	gc, err := w.svc.GroupChecks(ctx, 10, 100) // the group's teachers see it too
	if err != nil || len(gc) != 1 || len(gc[0].Students) != 2 {
		t.Fatalf("the group's: %+v %v", gc, err)
	}
	for _, st := range gc[0].Students {
		if want := map[int32]string{1: StateAbsent, 2: "present"}[st.ClientID]; st.Attendance == nil || *st.Attendance != want {
			t.Errorf("student %d to the group's teachers: %v, want %s", st.ClientID, st.Attendance, want)
		}
	}
	if _, err := w.svc.Finish(ctx, 20, id, false); err != nil {
		t.Fatalf("an absent student needs no mark: %v", err)
	}

	w.exec(`UPDATE attendance_sessions SET finished_at = ends_at, finished_by = 'teacher'`)
	w.at(15, 41)
	again := func(marked string) string { // a new check, 1 marked not done with attendance marked
		w.exec(`DELETE FROM homework_alerts`)
		w.exec(`DELETE FROM homework_marks`)
		w.exec(`UPDATE homework_checks SET status = 'open', finished_at = NULL`)
		w.exec(`UPDATE attendance_marks SET state = '` + marked + `' WHERE student_client_id = 1 AND session_id = '` + session + `'`)
		w.mark(20, id, 1, false)
		w.mark(20, id, 2, true)
		if _, err := w.svc.Finish(ctx, 20, id, false); err != nil {
			t.Fatal(err)
		}
		status := ""
		if w.count(`SELECT count(*) FROM homework_alerts WHERE channel = 'sms'`) > 0 {
			status, _ = w.alert(ChannelSMS)
		}
		return status
	}
	if got := again("absent"); got != "" || w.count(`SELECT count(*) FROM homework_alerts WHERE status = 'skipped' AND error LIKE '%absent%'`) != 1 {
		t.Errorf("not done and absent at the finish: %q", got)
	}
	if got := again("present"); got != AlertPending {
		t.Fatalf("not done: %q", got)
	}
	w.exec(`UPDATE attendance_marks SET state = 'absent' WHERE student_client_id = 1`)
	if _, err := w.svc.Deliver(ctx); err != nil || len(sms.sent) != 0 {
		t.Errorf("sent for an absent student: %v %v", sms.sent, err)
	}
	if status, why := w.alert(ChannelSMS); status != AlertSkipped || why != whyAbsent {
		t.Errorf("absent before the sending: %s %q", status, why)
	}
}

// The admins' chat is told of alerts that failed, once an hour at most, with
// counts and the reason and nobody's number or name (review N4).
func TestReport(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	notes := &fakeNotifier{}
	sms := &fakeSMS{err: errors.New("playmobile: no answer for +998933000001")}
	w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz).WithNotifier(notes, "https://admin.example")
	report := func() {
		t.Helper()
		if err := w.svc.Report(ctx); err != nil && !notes.fail {
			t.Fatal(err)
		}
	}
	w.finished(id)
	if report(); len(notes.got) != 0 {
		t.Fatalf("nothing failed yet: %v", notes.got)
	}
	if _, err := w.svc.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	notes.fail = true
	report() // the chat can't be told: next time
	notes.fail = false
	report()
	report()
	if len(notes.got) != 1 || !strings.Contains(notes.got[0], "1 homework by SMS, unclear") || !strings.Contains(notes.got[0], "no answer") ||
		strings.Contains(notes.got[0], "33000001") || strings.Contains(strings.ToLower(notes.got[0]), "sardor") {
		t.Fatalf("told: %q", notes.got)
	}
	w.exec(`UPDATE homework_alerts SET status = 'failed', to_report = true, error = 'refused' WHERE channel = 'sms' AND target LIKE '+998%'`)
	w.now = w.now.Add(59 * time.Minute)
	if report(); len(notes.got) != 1 {
		t.Errorf("told again within the hour: %v", notes.got)
	}
	w.now = w.now.Add(time.Minute)
	if report(); len(notes.got) != 2 || !strings.Contains(notes.got[1], "refused") {
		t.Errorf("an hour later: %v", notes.got)
	}
	// Refused all day long: failed when it expires, and told; one never tried is only skipped.
	w.exec(`UPDATE homework_alerts SET status = 'pending', next_at = now() + interval '3 days', tries = 0, to_report = false, error = '' WHERE channel = 'sms' AND target LIKE '+998%'`)
	w.now = w.now.Add(25 * time.Hour)
	if _, err := w.svc.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := w.alert(ChannelSMS); status != AlertSkipped {
		t.Errorf("never tried, expired: %s", status)
	}
	w.exec(`UPDATE homework_alerts SET status = 'pending', tries = 9, error = 'status 503' WHERE channel = 'sms' AND target LIKE '+998%'`)
	if _, err := w.svc.Deliver(ctx); err != nil {
		t.Fatal(err)
	}
	if report(); len(notes.got) != 3 || !strings.Contains(notes.got[2], "1 homework by SMS, not sent") || !strings.Contains(notes.got[2], "status 503") {
		t.Errorf("refused until it expired: %v", notes.got)
	}
}
