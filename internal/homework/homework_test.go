package homework

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/foundation"
	"github.com/nazacd/makonbook-api/internal/lessons"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/delivery"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/sms"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// Fakes: no network in tests. Every number and name here is invented.

type fakeSMS struct {
	mu   sync.Mutex
	sent []string // "phone|id|text"
	fail int      // refuse this many sends first
	err  error    // else: every send ends so
	hook func()   // called in a send
}

func (f *fakeSMS) Send(ctx context.Context, phone string, m sms.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail > 0 {
		f.fail--
		return delivery.NotSent(errors.New("playmobile: status 503: try later"))
	}
	if f.hook != nil {
		f.hook()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, phone+"|"+m.ID+"|"+m.Text)
	return nil
}

type fakeTelegram struct {
	mu      sync.Mutex
	sent    map[int64]string
	blocked map[int64]bool
}

func (f *fakeTelegram) SendMessage(_ context.Context, chat int64, text string, _ int64, _ telegram.Keyboard) (telegram.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.blocked[chat] {
		return telegram.Message{}, delivery.NotSent(&telegram.Error{Code: 403, Description: "Forbidden: bot was blocked by the user"})
	}
	f.sent[chat] = text
	return telegram.Message{}, nil
}

type fakeNotifier struct {
	mu   sync.Mutex
	got  []string
	fail bool
}

func (f *fakeNotifier) Notify(_ context.Context, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errors.New("telegram: unreachable")
	}
	f.got = append(f.got, msg)
	return nil
}

// fakeApp says student 1 did the app homework of lesson 3, student 2 didn't.
type fakeApp struct{}

func (fakeApp) GroupHomework(_ context.Context, group int32, _ *time.Time, _ time.Time, students []foundation.CheckStudent) (*foundation.CheckHomework, error) {
	if group != 100 {
		return nil, nil
	}
	out := &foundation.CheckHomework{Course: "math-foundation-v2", Lessons: []foundation.CheckLesson{{ID: "l-3", Number: 3, Title: "Ratios"}},
		Students: map[int32][]foundation.StudentHomework{}}
	for _, st := range students {
		id := st.ID
		out.Students[id] = []foundation.StudentHomework{{Lesson: "l-3", Homework: foundation.HomeworkProgress{Final: 5, Total: 5, DoneInApp: id == 1}}}
	}
	return out, nil
}

type world struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *Service
	srv  *httptest.Server
	now  time.Time
	tz   *time.Location
}

func (w *world) do(method, path, token, body string) (int, map[string]any, string) {
	w.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequestWithContext(w.t.Context(), method, w.srv.URL+path, rd)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := w.srv.Client().Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out, string(b)
}

func (w *world) login(phone, last4 string) string {
	w.t.Helper()
	_, body, raw := w.do(http.MethodPost, "/v1/auth/login", "", `{"login":"`+phone+`","password":"`+last4+`","device_id":"d"}`)
	token, _ := body["token"].(string)
	if token == "" {
		w.t.Fatalf("login %s: %s", phone, raw)
	}
	if s, _, raw := w.do(http.MethodPost, "/v1/auth/password", token, `{"current_password":"`+last4+`","new_password":"a-good-password"}`); s != http.StatusNoContent {
		w.t.Fatalf("password %s: %d %s", phone, s, raw)
	}
	return token
}

func (w *world) exec(sql string) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
}

func code(body map[string]any) string {
	e, _ := body["error"].(map[string]any)
	c, _ := e["code"].(string)
	return c
}

// inRoom puts a schedule in a classroom.
func inRoom(room string, items []people.ScheduleItem) []people.ScheduleItem {
	for i := range items {
		items[i].Classroom = room
	}
	return items
}

// newWorld: groups 100 (teacher 10, 14:00, students 1 and 2), 200 (teacher
// 11, 14:10: clashes with 10), 300 (teacher 12, 16:00) and 400 (teacher 13,
// online), every day; support teachers 20 and 21 of branch 3. Student 1's
// parents have an Uzbek number, a foreign one and a fixed line.
func newWorld(t *testing.T) *world {
	t.Helper()
	pool := testdb.New(t)
	ctx := t.Context()
	tz, _ := time.LoadLocation("Asia/Tashkent")
	n := time.Now().In(tz)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
	item := func(id int32, at time.Duration, teacher int32) []people.ScheduleItem {
		return []people.ScheduleItem{{ID: id, BeginTime: at, EndTime: at + 90*time.Minute, Weekdays: 127, TeacherIDs: []int32{teacher}}}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := people.Apply(ctx, tx, people.Snapshot{
		Today: today, StudentsComplete: true, Offices: []people.Office{{ID: 3, Name: "NOVZA"}, {ID: 4, Name: "ONLINE"}},
		Groups: []people.Group{
			{ID: 100, Name: "Foundation Math 1", Discipline: "FOUNDATION MATH", LearningType: "GROUP", OfficeID: 3, Schedule: inRoom("4", item(1, 14*time.Hour, 10))},
			{ID: 200, Name: "Pre SAT Math 2", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 3, Schedule: item(2, 14*time.Hour+10*time.Minute, 11)},
			{ID: 300, Name: "English 3", Discipline: "PRE SAT ENG", LearningType: "GROUP", OfficeID: 3, Schedule: item(3, 16*time.Hour, 12)},
			{ID: 400, Name: "Online 4", Discipline: "PRE SAT ENG", LearningType: "ONLINE", OfficeID: 4, Schedule: item(4, 14*time.Hour, 13)},
			// An individual lesson of teacher 12 (one to one): it has no check (spec 43.3).
			{ID: 700, Name: "IV NODIR", Discipline: "PRE SAT ENG", LearningType: "IV OFFLINE", OfficeID: 3, Schedule: item(7, 18*time.Hour, 12)},
			// The support teachers' own groups (teachers are stored while they teach).
			{ID: 500, Name: "Own 5", Discipline: "PRE SAT ENG", LearningType: "GROUP", OfficeID: 3, Schedule: item(5, 9*time.Hour, 20)},
			{ID: 600, Name: "Own 6", Discipline: "PRE SAT ENG", LearningType: "GROUP", OfficeID: 3, Schedule: item(6, 9*time.Hour, 21)},
		},
		Teachers: []people.Teacher{
			{ID: 10, FirstName: "Ali", LastName: "Valiyev", PhoneRaw: "+998901000010"},
			{ID: 11, FirstName: "Bek", LastName: "Karimov", PhoneRaw: "+998901000011"},
			{ID: 12, FirstName: "Dilya", LastName: "Saidova", PhoneRaw: "+998901000012"},
			{ID: 13, FirstName: "Erkin", LastName: "Online", PhoneRaw: "+998901000013"},
			{ID: 20, FirstName: "Gulya", LastName: "Support", PhoneRaw: "+998901000020"},
			{ID: 21, FirstName: "Hamid", LastName: "Support", PhoneRaw: "+998901000021"},
		},
		Students: []people.Student{
			{ClientID: 1, FirstName: "SARDOR", LastName: "One", PhoneRaw: "+998902000001", StatusID: people.StatusStudying,
				Parents: []people.Parent{{WhoIs: "Onasi", Mobile: "+998 93 300 00 01", Phone: "+998 71 200 00 00"}, {WhoIs: "Otasi", Mobile: "+7 912 345 67 89"}}},
			{ClientID: 2, FirstName: "Malika", LastName: "Two", PhoneRaw: "+998902000002", StatusID: people.StatusStudying},
			{ClientID: 3, FirstName: "Nodir", LastName: "Three", PhoneRaw: "+998902000003", StatusID: people.StatusStudying},
		},
		Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1, Weekdays: 127}, {GroupID: 100, StudentClientID: 2, Weekdays: 127},
			{GroupID: 300, StudentClientID: 3, Weekdays: 127}, {GroupID: 700, StudentClientID: 3, Weekdays: 127}},
	}); err != nil {
		t.Fatal(err)
	}
	var days []lessons.Day
	for _, g := range []int32{100, 200, 300, 400, 700} {
		for d := -1; d <= 1; d++ {
			days = append(days, lessons.Day{GroupID: g, Date: today.AddDate(0, 0, d), Minutes: 90, ScheduleItemIDs: []int32{g / 100}})
		}
	}
	if err := lessons.ApplyDays(ctx, tx, today.AddDate(0, 0, -7), today.AddDate(0, 0, 14), days); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, pool: pool, tz: tz}
	w.exec(`INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (20, 3, 'test'), (21, 3, 'test')`)
	w.now = time.Date(n.Year(), n.Month(), n.Day(), 14, 5, 0, 0, tz)
	w.svc = NewService(pool, tz, slog.New(slog.NewTextHandler(io.Discard, nil)))
	w.svc.SetClock(func() time.Time { return w.now })
	mux := http.NewServeMux()
	authHandler := auth.NewHandler(auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher()), tz, false)
	authHandler.Register(mux)
	isSupport := func(ctx context.Context, id int32) (bool, error) {
		var ok bool
		err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM support_teachers WHERE teacher_id = $1)`, id).Scan(&ok)
		return ok, err
	}
	NewHandler(w.svc, authHandler.Require, isSupport).Register(mux)
	w.srv = httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(slog.New(slog.NewTextHandler(io.Discard, nil)))))
	t.Cleanup(w.srv.Close)
	return w
}

var all = scope.Offices{All: true}

// Attaching (spec 43.2): one support teacher a teacher; clashes refused;
// a schedule change that makes one is told once and resolved when gone.
func TestAttach(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	if _, err := w.svc.Attach(ctx, all, "Manager", 20, 10); err != nil {
		t.Fatal(err)
	}
	_, err := w.svc.Attach(ctx, all, "Manager", 20, 11) // 14:10 against 14:00
	var clash *ClashError
	if !errors.As(err, &clash) || len(clash.Overlaps) != 1 || clash.Overlaps[0].A.Starts != "14:10" || clash.Overlaps[0].B.Starts != "14:00" {
		t.Fatalf("a clash: %v", err)
	}
	if _, err := w.svc.Attach(ctx, all, "Manager", 20, 13); err != nil { // online: never a clash
		t.Errorf("an online teacher: %v", err)
	}
	got, err := w.svc.Attach(ctx, all, "Manager", 20, 12)
	if err != nil || len(got) != 3 {
		t.Fatalf("attach 12: %v %v", got, err)
	}
	var state *StateError
	if _, err := w.svc.Attach(ctx, all, "Manager", 21, 10); !errors.As(err, &state) || state.Code != CodeAttached {
		t.Errorf("a second support teacher: %v", err)
	}
	if _, err := w.svc.Attach(ctx, scope.Offices{IDs: []int32{9}}, "Admin", 20, 11); !errors.Is(err, ErrNotFound) {
		t.Errorf("another branch's support teacher: %v", err)
	}
	// HolliHop moves 12's lesson to 14:05: the managers are told once.
	notifier := &fakeNotifier{}
	w.svc.WithNotifier(notifier, "https://admin.example")
	w.exec(`UPDATE schedule_items SET begin_time = '14:05' WHERE id = 3`)
	if n, err := w.svc.ScanClashes(ctx); err != nil || n != 1 || len(notifier.got) != 1 || !strings.Contains(notifier.got[0], "Dilya Saidova") {
		t.Fatalf("the clash after the change: %d %v %v", n, err, notifier.got)
	}
	if n, _ := w.svc.ScanClashes(ctx); n != 0 || len(notifier.got) != 1 {
		t.Errorf("told again: %v", notifier.got)
	}
	cs, err := w.svc.Clashes(ctx, all)
	if err != nil || len(cs) != 1 || cs[0].ResolvedAt != nil || len(cs[0].Overlaps) != 1 {
		t.Fatalf("the panel's clashes: %+v %v", cs, err)
	}
	w.exec(`UPDATE schedule_items SET begin_time = '16:00' WHERE id = 3`)
	if _, err := w.svc.ScanClashes(ctx); err != nil {
		t.Fatal(err)
	}
	if cs, _ := w.svc.Clashes(ctx, all); len(cs) != 1 || cs[0].ResolvedAt == nil {
		t.Errorf("resolved: %+v", cs)
	}
	if got, err := w.svc.Detach(ctx, all, "Manager", 20, 12); err != nil || len(got) != 2 {
		t.Errorf("detach: %v %v", got, err)
	}
}

// The check (spec 43.3) and the alerts (43.4).
// A support teacher's day has the group lessons of the teachers they serve,
// with the check of each; never an individual or online lesson, nor anybody
// else's.
func TestAttachedLessons(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	w.exec(`INSERT INTO photos (id, content_type, data) VALUES ('p12', 'image/jpeg', '\x01')`)
	w.exec(`INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES (12, 'p12')`)
	for _, tch := range []int32{10, 12, 13} {
		if _, err := w.svc.Attach(ctx, all, "Manager", 20, tch); err != nil {
			t.Fatal(err)
		}
	}
	today := w.svc.today()
	got, err := w.svc.AttachedLessons(ctx, 20, today)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].GroupID != 100 || got[1].GroupID != 300 { // not 400 (online) or 700 (individual)
		t.Fatalf("the day: %+v", got)
	}
	l := got[0]
	if l.BeginTime != "14:00" || l.Classroom != "4" || l.Students != 2 || len(l.Teachers) != 1 || l.Teachers[0].Name != "Ali Valiyev" || l.Teachers[0].PhotoURL != nil {
		t.Errorf("the first lesson: %+v", l)
	}
	if l.Check == nil || l.Check.Status != StatusOpen || !l.Check.CanMarkNow || l.Check.Students != 2 || l.Check.Marked != 0 {
		t.Errorf("its check: %+v", l.Check)
	}
	if u := got[1].Teachers[0].PhotoURL; u == nil || *u != "/v1/photos/p12" {
		t.Errorf("the teacher's photo: %v", u)
	}
	if got[1].Check == nil || got[1].Check.CanMarkNow {
		t.Errorf("the 16:00 lesson's check at 14:05: %+v", got[1].Check)
	}
	// Tomorrow's lessons are there, with no check yet; another support teacher has none.
	tomorrow, err := w.svc.AttachedLessons(ctx, 20, today.AddDate(0, 0, 1))
	if err != nil || len(tomorrow) != 2 || tomorrow[0].Check != nil {
		t.Errorf("tomorrow: %+v %v", tomorrow, err)
	}
	if other, err := w.svc.AttachedLessons(ctx, 21, today); err != nil || other == nil || len(other) != 0 {
		t.Errorf("another support teacher: %+v %v", other, err)
	}
}

func TestCheckAndAlerts(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	w.svc.WithApp(fakeApp{}).WithChannels(Channels{SMS: true, Telegram: true})
	smsFake := &fakeSMS{fail: 1}
	tg := &fakeTelegram{sent: map[int64]string{}, blocked: map[int64]bool{702: true}}
	w.svc.WithSMS(KindHomework, smsFake, "", LangUz).WithTelegram(tg)
	for _, tch := range []int32{10, 12, 13} {
		if _, err := w.svc.Attach(ctx, all, "Manager", 20, tch); err != nil {
			t.Fatal(err)
		}
	}
	// Two bot chats with the mother's number (one blocked the bot), one
	// phone holding student 1's parent code.
	w.exec(`INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (701, '+998933000001', 'ru', now()), (702, '+998933000001', 'uz', now())`)
	w.exec(`INSERT INTO parent_sessions (token_hash, student_client_id, device_id, expires_at) VALUES ('\x01', 1, 'p1', now() + interval '1 day')`)
	support := w.login("+998901000020", "0020")
	teacher := w.login("+998901000010", "0010")
	student := w.login("+998902000001", "0001")
	const get, put, post = http.MethodGet, http.MethodPut, http.MethodPost

	if s, _, _ := w.do(get, "/v1/teacher/homework-checks", teacher, ""); s != http.StatusForbidden {
		t.Errorf("a teacher who isn't a support teacher: %d", s)
	}
	_, body, raw := w.do(get, "/v1/teacher/homework-checks", support, "")
	checks, _ := body["checks"].([]any)
	if len(checks) != 2 { // 100 and 300; the online group and the individual lesson have none
		t.Fatalf("today's checks: %s", raw)
	}
	first := checks[0].(map[string]any)
	id := first["id"].(string)
	if first["group"].(map[string]any)["id"] != 100.0 || first["can_mark_now"] != true || first["students"] != 2.0 {
		t.Errorf("the first check: %v", first)
	}
	_, body, raw = w.do(get, "/v1/teacher/homework-checks/"+id, support, "")
	cards, _ := body["cards"].([]any)
	if len(cards) != 2 || body["course"] != "math-foundation-v2" {
		t.Fatalf("the cards: %s", raw)
	}
	c1 := cards[0].(map[string]any)
	if c1["first_name"] != "SARDOR" || c1["app"].(map[string]any)["done_in_app"] != true || c1["mark"] != nil {
		t.Errorf("card 1: %v", c1)
	}
	// Before the lesson nothing can be marked.
	w.now = w.now.Add(-2 * time.Hour)
	if s, b, _ := w.do(put, "/v1/teacher/homework-checks/"+id+"/marks/1", support, `{"done":false}`); s != http.StatusConflict || code(b) != CodeNotOpen {
		t.Errorf("before the lesson: %d %v", s, b)
	}
	w.now = w.now.Add(2 * time.Hour)
	if s, _, raw := w.do(put, "/v1/teacher/homework-checks/"+id+"/marks/1", support, `{"done":false}`); s != http.StatusOK {
		t.Fatalf("mark 1: %d %s", s, raw)
	}
	_, body, _ = w.do(put, "/v1/teacher/homework-checks/"+id+"/marks/2", support, `{"done":true}`)
	if body["last"] != 2.0 || body["marked"] != 2.0 || body["not_done"] != 1.0 {
		t.Errorf("after two marks: %v", body)
	}
	if s, b, _ := w.do(post, "/v1/teacher/homework-checks/"+id+"/take-back", support, `{"client_id":1}`); s != http.StatusConflict || code(b) != CodeMarkChanged {
		t.Errorf("take back the wrong one: %d %v", s, b)
	}
	if _, b, _ := w.do(post, "/v1/teacher/homework-checks/"+id+"/take-back", support, `{"client_id":2}`); b["mark"] != nil || b["last"] != 1.0 {
		t.Errorf("take back: %v", b)
	}
	if s, _, _ := w.do(put, "/v1/teacher/homework-checks/"+id+"/marks/3", support, `{"done":true}`); s != http.StatusNotFound {
		t.Errorf("a student of another group: %d", s)
	}
	w.do(put, "/v1/teacher/homework-checks/"+id+"/marks/2", support, `{"done":true}`)
	// Finish: student 1, at the lesson, has their parents told.
	w.there(id)
	s, body, raw := w.do(post, "/v1/teacher/homework-checks/"+id+"/finish", support, "")
	if s != http.StatusOK || body["status"] != StatusFinished {
		t.Fatalf("finish: %d %s", s, raw)
	}
	if s, b, _ := w.do(put, "/v1/teacher/homework-checks/"+id+"/marks/2", support, `{"done":false}`); s != http.StatusConflict || code(b) != CodeClosed {
		t.Errorf("a mark after finishing: %d %v", s, b)
	}
	if s, b, _ := w.do(post, "/v1/teacher/homework-checks/"+id+"/finish", support, ""); s != http.StatusConflict || code(b) != CodeClosed {
		t.Errorf("finished twice: %d %v", s, b)
	}
	rows, err := w.svc.Alerts(ctx, all, time.Time{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[string]AlertView{}
	for _, a := range rows {
		byKey[a.Channel+":"+a.Target] = a
	}
	if len(rows) != 5 || byKey["sms:+998 •• ••• •• 01"].Status != AlertPending || byKey["sms:+791 •• ••• •• 89"].Status != AlertSkipped ||
		byKey["app:app"].Status != AlertSent || rows[0].Student.ID != 1 {
		t.Fatalf("the alerts: %+v", rows)
	}
	var notices int
	if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE person_kind = 'parent' AND person_id = 1 AND kind = 'homework' AND title LIKE 'Sardor:%'`).Scan(&notices); err != nil || notices != 1 {
		t.Errorf("the app's notice: %d %v", notices, err)
	}
	// Delivery: the SMS fails once and goes on the second try, with the same id.
	if n, err := w.svc.Deliver(ctx); err != nil || n != 1 { // the Russian chat
		t.Fatalf("deliver: %d %v", n, err)
	}
	if !strings.Contains(tg.sent[701], "Sardor не сделал(а) домашнее задание к уроку <b>математики</b> (группа Foundation Math 1)") {
		t.Errorf("the bot's message: %q", tg.sent[701])
	}
	var linked int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM parent_bot_chats WHERE chat_id = 702`).Scan(&linked)
	if linked != 0 {
		t.Errorf("the chat that blocked the bot stays linked")
	}
	w.now = w.now.Add(2 * time.Minute)
	if n, err := w.svc.Deliver(ctx); err != nil || n != 1 || len(smsFake.sent) != 1 {
		t.Fatalf("the SMS again: %d %v %v", n, err, smsFake.sent)
	}
	want := "+998933000001|hw" + strings.Repeat("0", 17)
	if got := smsFake.sent[0]; !strings.HasPrefix(got, want[:len(want)-1]) || !strings.Contains(got, "SAT MAKON: Sardor "+DayUz(w.now)+" kungi matematika darsiga uy vazifasini bajarmagan. Iltimos, nazorat qiling.") {
		t.Errorf("the SMS: %q", got)
	}
	w.now = w.now.Add(10 * time.Minute)
	if n, _ := w.svc.Deliver(ctx); n != 0 || len(smsFake.sent) != 1 {
		t.Errorf("sent again: %v", smsFake.sent)
	}
	rows, _ = w.svc.Alerts(ctx, all, time.Time{}, nil)
	for _, a := range rows {
		if a.Channel == ChannelTelegram && a.Status != map[bool]string{true: AlertSent, false: AlertFailed}[a.Error == ""] {
			t.Errorf("a telegram alert: %+v", a)
		}
	}
	// The group's teachers and the student see the result.
	_, body, raw = w.do(get, "/v1/teacher/groups/100/homework-checks", teacher, "")
	gc, _ := body["checks"].([]any)
	if len(gc) != 1 || gc[0].(map[string]any)["not_done"] != 1.0 {
		t.Errorf("the teacher's view: %s", raw)
	}
	if s, _, _ := w.do(get, "/v1/teacher/groups/300/homework-checks", teacher, ""); s != http.StatusForbidden {
		t.Errorf("another teacher's group: %d", s)
	}
	_, body, raw = w.do(get, "/v1/me/homework-checks", student, "")
	marks, _ := body["marks"].([]any)
	if len(marks) != 1 || marks[0].(map[string]any)["done"] != false || marks[0].(map[string]any)["by"] != "Gulya Support" {
		t.Errorf("the student's view: %s", raw)
	}
	// The next day: the check of group 300 nobody finished is closed, without alerts.
	w.now = w.now.Add(24 * time.Hour)
	if err := w.svc.Plan(ctx); err != nil {
		t.Fatal(err)
	}
	var closed, alerts int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM homework_checks WHERE group_id = 300 AND status = 'closed'`).Scan(&closed)
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM homework_alerts a JOIN homework_checks c ON c.id = a.check_id WHERE c.group_id = 300`).Scan(&alerts)
	if closed != 1 || alerts != 0 {
		t.Errorf("closed: %d, alerts: %d", closed, alerts)
	}
	// Today's check of group 100 covers what came after yesterday's.
	var covers time.Time
	if err := w.pool.QueryRow(ctx, `SELECT covers_from FROM homework_checks WHERE group_id = 100 AND status = 'open'`).Scan(&covers); err != nil {
		t.Errorf("the next check: %v", err)
	}
}
