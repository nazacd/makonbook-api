package homework

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/platform/delivery"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
)

// attached: a world where support teacher 20 serves teacher 10; it gives the
// id of today's check of group 100.
func attached(t *testing.T) (*world, string) {
	t.Helper()
	w := newWorld(t)
	if _, err := w.svc.Attach(t.Context(), all, "Manager", 20, 10); err != nil {
		t.Fatal(err)
	}
	return w, w.checkOf(100)
}

func (w *world) checkOf(group int32) string {
	w.t.Helper()
	var id string
	if err := w.pool.QueryRow(w.t.Context(), `SELECT id::text FROM homework_checks WHERE group_id = $1 ORDER BY day DESC LIMIT 1`, group).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) mark(support int32, id string, student int32, done bool) {
	w.t.Helper()
	if _, err := w.svc.Mark(w.t.Context(), support, id, student, done); err != nil {
		w.t.Fatal(err)
	}
}

// finished: student 1 not done, student 2 done, both at the lesson, finished
// at now.
func (w *world) finished(id string) {
	w.t.Helper()
	w.there(id)
	w.mark(20, id, 1, false)
	w.mark(20, id, 2, true)
	if _, err := w.svc.Finish(w.t.Context(), 20, id, false); err != nil {
		w.t.Fatal(err)
	}
}

// there has the attendance of a check's lesson, unless it is written, say that
// students 1 and 2 are at it.
func (w *world) there(check string) {
	w.t.Helper()
	w.exec(`INSERT INTO attendance_sessions (group_id, date, teacher_id, secret, starts_at, ends_at)
		SELECT group_id, day, 10, '\\x00', starts_at, ends_at FROM homework_checks WHERE id = '` + check + `' ON CONFLICT DO NOTHING`)
	w.exec(`INSERT INTO attendance_marks (session_id, student_client_id, state, source)
		SELECT s.id, n, 'present', 'scan' FROM attendance_sessions s JOIN homework_checks c ON c.group_id = s.group_id AND c.day = s.date, generate_series(1, 2) n
		WHERE c.id = '` + check + `' ON CONFLICT DO NOTHING`)
}

// alert reads student 1's SMS to their Uzbek number.
func (w *world) alert(channel string) (status, why string) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.t.Context(), `SELECT status, error FROM homework_alerts
		WHERE channel = $1 AND target NOT LIKE '+7%' ORDER BY id LIMIT 1`, channel).Scan(&status, &why); err != nil {
		w.t.Fatal(err)
	}
	return status, why
}

// Only a support teacher attached now, on and working marks, takes back,
// finishes or reads a check; another attached during the day takes an open
// one over with its marks (review M1).
func TestLiveAttachment(t *testing.T) {
	w, id := attached(t)
	ctx := t.Context()
	w.mark(20, id, 1, false)
	refused := func(when string, support int32) {
		t.Helper()
		if _, err := w.svc.Mark(ctx, support, id, 2, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: mark: %v", when, err)
		}
		if _, err := w.svc.TakeBack(ctx, support, id, 1); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: take back: %v", when, err)
		}
		if _, err := w.svc.Finish(ctx, support, id, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: finish: %v", when, err)
		}
		if _, err := w.svc.Check(ctx, support, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: read: %v", when, err)
		}
		if d, err := w.svc.Today(ctx, support, time.Time{}); err != nil || len(d.Checks) != 0 {
			t.Errorf("%s: today: %+v %v", when, d, err)
		}
	}
	w.exec(`UPDATE support_teachers SET active = false WHERE teacher_id = 20`)
	refused("turned off", 20)
	w.exec(`UPDATE support_teachers SET active = true WHERE teacher_id = 20`)
	w.exec(`UPDATE teachers SET fired = true WHERE id = 20`)
	refused("no longer working", 20)
	w.exec(`UPDATE teachers SET fired = false WHERE id = 20`)
	if _, err := w.svc.Detach(ctx, all, "Manager", 20, 10); err != nil {
		t.Fatal(err)
	}
	refused("detached", 20)
	if _, err := w.svc.Attach(ctx, all, "Manager", 21, 10); err != nil {
		t.Fatal(err)
	}
	refused("handed over", 20)
	c, err := w.svc.Check(ctx, 21, id)
	if err != nil || c.Marked != 1 || c.NotDone != 1 {
		t.Fatalf("the new support teacher's check: %+v %v", c, err)
	}
	w.mark(21, id, 2, true)
	if c, err := w.svc.Finish(ctx, 21, id, false); err != nil || c.Status != StatusFinished {
		t.Errorf("finish: %+v %v", c, err)
	}
}

// A result that isn't clear is never tried again; a refusal is, with growing
// gaps, until the alert expires (review M2, N4).
func TestUnclearIsNotRetried(t *testing.T) {
	ctx := t.Context()
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"a timeout", context.DeadlineExceeded, AlertUnknown},
		{"a proxy's 504", errors.New("playmobile: status 504"), AlertUnknown},
		{"a refusal", delivery.NotSent(errors.New("playmobile: status 400")), AlertFailed},
	} {
		w, id := attached(t)
		sms := &fakeSMS{err: c.err}
		calls := 0
		sms.hook = func() { calls++ }
		w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
		w.finished(id)
		var at []time.Duration
		began := w.now
		for w.now.Sub(began) < 25*time.Hour {
			n := calls
			if _, err := w.svc.Deliver(ctx); err != nil {
				t.Fatal(err)
			}
			if calls > n {
				at = append(at, w.now.Sub(began))
			}
			w.now = w.now.Add(time.Minute)
		}
		status, why := w.alert(ChannelSMS)
		// 14:05 to 21:51 the first day (1, 6, 21 and 51 minutes, then hourly), 08:00 to 14:00 the next.
		want := map[string]int{AlertUnknown: 1, AlertFailed: 5 + 7 + 7}[c.want]
		if c.want == AlertFailed && !slices.Equal(at[:5], []time.Duration{0, time.Minute, 6 * time.Minute, 21 * time.Minute, 51 * time.Minute}) {
			t.Errorf("%s: tried at %v", c.name, at)
		}
		if status != c.want || calls != want || why == "" {
			t.Errorf("%s: %s after %d sends (%s), want %s after %d", c.name, status, calls, why, c.want, want)
		}
	}
}

// Telegram: a 5xx or a lost connection is unclear, a 429 is tried again when
// it says (review M2).
func TestTelegramRetry(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	w.svc.WithChannels(Channels{Telegram: true})
	w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'uz', now())`)
	tg := &erringTelegram{errs: []error{delivery.NotSent(&telegram.Error{Code: 429, Description: "Too Many Requests", RetryAfter: 10 * time.Minute}),
		&telegram.Error{Code: 502, Description: "Bad Gateway"}}}
	w.svc.WithTelegram(tg)
	w.finished(id)
	deliver := func() string {
		t.Helper()
		if _, err := w.svc.Deliver(ctx); err != nil {
			t.Fatal(err)
		}
		status, _ := w.alert(ChannelTelegram)
		return status
	}
	if got := deliver(); got != AlertPending {
		t.Fatalf("after a 429: %s", got)
	}
	w.now = w.now.Add(9 * time.Minute)
	if deliver(); tg.calls != 1 {
		t.Errorf("tried before Telegram said")
	}
	w.now = w.now.Add(2 * time.Minute)
	if got := deliver(); got != AlertUnknown || tg.calls != 2 {
		t.Errorf("after a 502: %s, %d calls", got, tg.calls)
	}
	w.now = w.now.Add(time.Hour)
	if deliver(); tg.calls != 2 {
		t.Errorf("sent again after a 502")
	}
}

type erringTelegram struct {
	errs  []error
	calls int
}

func (f *erringTelegram) SendMessage(context.Context, int64, string, int64, telegram.Keyboard) (telegram.Message, error) {
	err := f.errs[min(f.calls, len(f.errs)-1)]
	f.calls++
	return telegram.Message{}, err
}

// The worker stopping doesn't cut a send off, and one that was cut off is
// never sent again (review M2).
func TestShutdownWhileSending(t *testing.T) {
	w, id := attached(t)
	ctx, cancel := context.WithCancel(t.Context())
	sms := &fakeSMS{hook: cancel} // the worker is stopped in the middle of the send
	w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
	w.finished(id)
	if n, err := w.svc.Deliver(ctx); err != nil || n != 1 || len(sms.sent) != 1 {
		t.Fatalf("stopped mid-send: %d %v %v", n, err, sms.sent)
	}
	if status, _ := w.alert(ChannelSMS); status != AlertSent {
		t.Errorf("the alert: %s", status)
	}
	// Killed instead: claimed, and never recorded.
	w.exec(`UPDATE homework_alerts SET status = 'sending', sent_at = NULL, next_at = now() - interval '1 day' WHERE channel = 'sms' AND status = 'sent'`)
	if n, err := w.svc.Deliver(t.Context()); err != nil || n != 0 || len(sms.sent) != 1 {
		t.Errorf("a cut-off alert was sent again: %d %v %v", n, err, sms.sent)
	}
	if status, why := w.alert(ChannelSMS); status != AlertUnknown || !strings.Contains(why, "stopped") {
		t.Errorf("a cut-off alert: %s %q", status, why)
	}
}

// The sending hours: a check finished at night is sent at 08:00; an alert
// expires a day after its check (review M3).
func TestSendingHours(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	sms := &fakeSMS{}
	w.svc.WithChannels(Channels{SMS: true}).WithSMS(KindHomework, sms, "", LangUz)
	y, m, d := w.now.Date()
	at := func(day, h, mi int) time.Time { return time.Date(y, m, d+day, h, mi, 0, 0, w.tz) }
	w.mark(20, id, 1, false)
	w.mark(20, id, 2, true)
	w.now = at(0, 22, 30)
	if _, err := w.svc.Finish(ctx, 20, id, false); err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{at(0, 22, 31), at(1, 3, 0), at(1, 7, 59)} {
		w.now = now
		if _, err := w.svc.Deliver(ctx); err != nil || len(sms.sent) != 0 {
			t.Fatalf("sent at %s: %v %v", now.Format("15:04"), sms.sent, err)
		}
	}
	w.now = at(1, 8, 0)
	if n, err := w.svc.Deliver(ctx); err != nil || n != 1 {
		t.Errorf("at 08:00: %d %v", n, err)
	}
	// The worker was away for a day: too late.
	w.exec(`UPDATE homework_alerts SET status = 'pending', tries = 0, sent_at = NULL WHERE channel = 'sms' AND status = 'sent'`)
	w.now = at(1, 22, 30).Add(-31 * time.Minute) // 21:59, in time still
	w.exec(`UPDATE homework_checks SET finished_at = finished_at - interval '1 hour' WHERE status = 'finished'`)
	if n, err := w.svc.Deliver(ctx); err != nil || n != 0 || len(sms.sent) != 1 {
		t.Errorf("a day later: %d %v %v", n, err, sms.sent)
	}
	if status, why := w.alert(ChannelSMS); status != AlertSkipped || !strings.Contains(why, "too late") {
		t.Errorf("a day later: %s %q", status, why)
	}
}

// Before an alert goes, the number must still be the student's and the chat
// still linked with it (review M3).
func TestStillTheParent(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	sms, tg := &fakeSMS{}, &fakeTelegram{sent: map[int64]string{}}
	w.svc.WithChannels(Channels{SMS: true, Telegram: true}).WithSMS(KindHomework, sms, "", LangUz).WithTelegram(tg)
	w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'uz', now())`)
	w.finished(id)
	w.exec(`DELETE FROM parent_contacts WHERE phone = '+998933000001'`) // HolliHop's sync, between
	if n, err := w.svc.Deliver(ctx); err != nil || n != 0 || len(sms.sent) != 0 || len(tg.sent) != 0 {
		t.Fatalf("sent to a number that is gone: %d %v %v %v", n, err, sms.sent, tg.sent)
	}
	for _, ch := range []string{ChannelSMS, ChannelTelegram} {
		if status, why := w.alert(ch); status != AlertSkipped || why == "" {
			t.Errorf("%s: %s %q", ch, status, why)
		}
	}
}

// A student moved out of the group after being marked is no part of the
// check: not counted, not "last", their parents not told (review M4).
func TestLeftTheGroup(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	w.svc.WithChannels(Channels{SMS: true})
	w.mark(20, id, 2, true)
	w.mark(20, id, 1, false)
	w.exec(`DELETE FROM enrollments WHERE group_id = 100 AND student_client_id = 1`)
	c, err := w.svc.Check(ctx, 20, id)
	if err != nil || c.Students != 1 || c.Marked != 1 || c.NotDone != 0 || c.Last == nil || *c.Last != 2 {
		t.Fatalf("the check: %+v %v", c, err)
	}
	if d, _ := w.svc.Today(ctx, 20, time.Time{}); len(d.Checks) != 1 || d.Checks[0].Marked != 1 || d.Checks[0].NotDone != 0 {
		t.Errorf("today: %+v", d)
	}
	if r, err := w.svc.TakeBack(ctx, 20, id, 2); err != nil || r.Last != nil {
		t.Errorf("take back the last on the list: %+v %v", r, err)
	}
	w.mark(20, id, 2, true)
	if _, err := w.svc.Finish(ctx, 20, id, false); err != nil {
		t.Fatal(err)
	}
	if rows, err := w.svc.Alerts(ctx, all, time.Time{}, nil); err != nil || len(rows) != 0 {
		t.Errorf("the parents of a student who left were told: %+v %v", rows, err)
	}
	if gc, err := w.svc.GroupChecks(ctx, 10, 100); err != nil || len(gc) != 1 || gc[0].NotDone != 0 || gc[0].Marked != 1 {
		t.Errorf("the group's view: %+v %v", gc, err)
	}
}

// Finishing with students unmarked asks first (review L4).
func TestFinishUnmarked(t *testing.T) {
	w, id := attached(t)
	support := w.login("+998901000020", "0020")
	w.mark(20, id, 1, true)
	path := "/v1/teacher/homework-checks/" + id + "/finish"
	for _, body := range []string{"", `{}`, `{"confirm":false}`} {
		s, b, raw := w.do(http.MethodPost, path, support, body)
		if s != http.StatusConflict || code(b) != CodeUnmarked || b["error"].(map[string]any)["unmarked"] != 1.0 {
			t.Fatalf("finish %q: %d %s", body, s, raw)
		}
	}
	if s, b, raw := w.do(http.MethodPost, path, support, `{"confirm":true}`); s != http.StatusOK || b["status"] != StatusFinished {
		t.Errorf("confirmed: %d %s", s, raw)
	}
}

// A new overlap in a clash told before is told too; the same one isn't told
// twice (review L3).
func TestClashWidens(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	n := &fakeNotifier{}
	w.svc.WithNotifier(n, "")
	for _, tch := range []int32{10, 12} {
		if _, err := w.svc.Attach(ctx, all, "Manager", 20, tch); err != nil {
			t.Fatal(err)
		}
	}
	scan := func(sql string, want int, when string) {
		t.Helper()
		w.exec(sql)
		if _, err := w.svc.ScanClashes(ctx); err != nil {
			t.Fatal(err)
		}
		if len(n.got) != want {
			t.Fatalf("%s: %d notices, want %d: %v", when, len(n.got), want, n.got)
		}
	}
	scan(`UPDATE schedule_items SET begin_time = '14:05', weekdays = 1 WHERE id = 3`, 1, "Monday clashes")
	scan(`UPDATE schedule_items SET begin_time = '14:10' WHERE id = 3`, 1, "still Monday, a little later")
	scan(`UPDATE schedule_items SET weekdays = 5 WHERE id = 3`, 2, "Wednesday too")
	scan(`SELECT 1`, 2, "nothing new")
	scan(`UPDATE schedule_items SET weekdays = 1 WHERE id = 3`, 2, "Wednesday gone")
	scan(`UPDATE schedule_items SET weekdays = 5 WHERE id = 3`, 3, "Wednesday back")
}

// A number on many students isn't a parent's: nothing goes to it (L7).
func TestSharedNumber(t *testing.T) {
	ctx := t.Context()
	w, id := attached(t)
	sms := &fakeSMS{}
	w.svc.WithChannels(Channels{SMS: true, Telegram: true}).WithSMS(KindHomework, sms, "", LangUz)
	w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'uz', now())`)
	w.exec(`INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) SELECT n, n, 'S', 'S', '', '{3}' FROM generate_series(50, 54) n`)
	w.exec(`INSERT INTO parent_contacts (student_client_id, phone, position) SELECT n, '+998933000001', 1 FROM generate_series(50, 54) n`)
	w.finished(id)
	if _, err := w.svc.Deliver(ctx); err != nil || len(sms.sent) != 0 {
		t.Errorf("sent to a number on 6 students: %v %v", sms.sent, err)
	}
	if status, why := w.alert(ChannelSMS); status != AlertSkipped || !strings.Contains(why, "6 students") {
		t.Errorf("the alert: %s %q", status, why)
	}
	var chats int
	if _ = w.pool.QueryRow(ctx, `SELECT count(*) FROM homework_alerts WHERE channel = 'telegram'`).Scan(&chats); chats != 0 {
		t.Errorf("the chat of a shared number is told")
	}
}

// The check asks for the homework from the last check's day until its own,
// each student since they joined (review H2).
func TestWhatTheCheckAsks(t *testing.T) {
	w, id := attached(t)
	app := &recordingApp{}
	w.svc.WithApp(app)
	today := w.svc.today()
	renewed := today.AddDate(0, 0, -1) // the enrollment began today, a renewal of one from yesterday on
	w.exec(`UPDATE enrollments SET begin_date = '` + today.Format(time.DateOnly) + `', joined = '` + renewed.Format(time.DateOnly) + `' WHERE student_client_id = 2 AND group_id = 100`)
	c, err := w.svc.Check(t.Context(), 20, id)
	if err != nil || c.CoversFrom != nil || app.from != nil || !app.day.Equal(today) {
		t.Fatalf("the first check: %+v %v, asked %v %v", c, err, app.from, app.day)
	}
	i := slices.IndexFunc(app.students, func(s foundation.CheckStudent) bool { return s.ID == 2 })
	if len(app.students) != 2 || app.students[i].Joined == nil || !app.students[i].Joined.Equal(renewed) || app.students[1-i].Joined != nil {
		t.Errorf("the students: %+v", app.students)
	}
	w.finished(id)
	w.now = w.now.AddDate(0, 0, 1)
	if err := w.svc.Plan(t.Context()); err != nil {
		t.Fatal(err)
	}
	c, err = w.svc.Check(t.Context(), 20, w.checkOf(100))
	if err != nil || c.CoversFrom == nil || *c.CoversFrom != today.Format(time.DateOnly) || app.from == nil || !app.from.Equal(today) {
		t.Errorf("the next check: %+v %v, asked from %v", c, err, app.from)
	}
}

type recordingApp struct {
	from     *time.Time
	day      time.Time
	students []foundation.CheckStudent
}

func (a *recordingApp) GroupHomework(_ context.Context, _ int32, from *time.Time, day time.Time, students []foundation.CheckStudent) (*foundation.CheckHomework, error) {
	a.from, a.day, a.students = from, day, students
	return nil, nil
}
