package push

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

var tashkent = time.FixedZone("Asia/Tashkent", 5*3600)

// Monday 7 December 2026, 15:00 in Tashkent: the tests' "now", outside the
// quiet hours.
var afternoon = time.Date(2026, 12, 7, 15, 0, 0, 0, tashkent)

func TestQuietHours(t *testing.T) {
	q, err := ParseQuietHours("22:00-07:00")
	if err != nil || !q.On {
		t.Fatalf("parse: %v %+v", err, q)
	}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 7, h, m, 0, 0, tashkent) }
	cases := []struct {
		now   time.Time
		quiet bool
		until time.Time
	}{
		{at(21, 59), false, time.Time{}},
		{at(22, 0), true, time.Date(2026, 12, 8, 7, 0, 0, 0, tashkent)},
		{at(23, 30), true, time.Date(2026, 12, 8, 7, 0, 0, 0, tashkent)},
		{at(3, 0), true, at(7, 0)},
		{at(6, 59), true, at(7, 0)},
		{at(7, 0), false, time.Time{}},
		{at(15, 0), false, time.Time{}},
	}
	for _, c := range cases {
		// Asked in UTC: the school's zone decides, not the time's own.
		until, quiet := q.Until(c.now.UTC(), tashkent)
		if quiet != c.quiet || (quiet && !until.Equal(c.until)) {
			t.Errorf("%s: quiet %v until %s, want %v until %s", c.now.Format("15:04"), quiet, until, c.quiet, c.until)
		}
	}

	day, _ := ParseQuietHours("13:00-14:30")
	if until, quiet := day.Until(at(13, 10), tashkent); !quiet || !until.Equal(at(14, 30)) {
		t.Errorf("a daytime window: %v %s", quiet, until)
	}
	if _, quiet := day.Until(at(14, 30), tashkent); quiet {
		t.Error("the window's end is outside it")
	}
	for _, off := range []string{"", "off", "OFF"} {
		if q, err := ParseQuietHours(off); err != nil || q.On {
			t.Errorf("%q should be no quiet hours: %v %+v", off, err, q)
		}
	}
	for _, bad := range []string{"22:00", "22-7", "25:00-07:00", "07:00-07:00"} {
		if _, err := ParseQuietHours(bad); err == nil {
			t.Errorf("%q should be refused", bad)
		}
	}
}

func TestCategoryOf(t *testing.T) {
	cases := []struct{ person, kind, own, want string }{
		{KindStudent, "assignment", "", CatHomework},
		{KindStudent, "exam", "", CatExams},
		{KindStudent, "support", "", CatSupport},
		{KindStudent, "rating", "", CatRating},
		{KindStudent, "arena", "", CatArena},
		{KindStudent, "arena", CatArenaChat, CatArenaChat},
		{KindStudent, "reminder", "", CatReminders},
		{KindStudent, "reminder", CatClasses, CatClasses},
		{KindStudent, "practice", "", CatNews},
		{KindStudent, "competition", "", CatNews},
		{KindStudent, "assignment", "no-such", CatHomework}, // an unknown category falls back to the kind's
		{KindTeacher, "rating", "", CatTeaching},
		{KindTeacher, "exam", "", CatTeaching},
		{KindTeacher, "support", "", CatTeaching},
		{KindTeacher, "arena", "", CatArena},
		{KindTeacher, "arena", CatArenaChat, CatArenaChat},
		{KindParent, "attendance", "", CatAttendance},
		{KindParent, "rating", "", CatRating},
		{KindParent, "exam", "", CatExams},
		{KindParent, "office", "", CatOffice},
	}
	for _, c := range cases {
		if got := CategoryOf(c.person, c.kind, c.own); got != c.want {
			t.Errorf("CategoryOf(%s, %s, %q) = %s, want %s", c.person, c.kind, c.own, got, c.want)
		}
	}
	// Every category a kind can come out as is one the person can switch off.
	for _, c := range cases {
		if !slices.Contains(Categories(c.person), c.want) {
			t.Errorf("%s can't switch off %s", c.person, c.want)
		}
	}
}

func TestExpoSender(t *testing.T) {
	var gotAuth string
	var gotSend []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/--/api/v2/push/send":
			_ = json.Unmarshal(body, &gotSend)
			_, _ = w.Write([]byte(`{"data":[{"status":"ok","id":"ticket-1"},
				{"status":"error","message":"\"ExponentPushToken[gone]\" is not a registered push notification recipient","details":{"error":"DeviceNotRegistered"}}]}`))
		case "/--/api/v2/push/getReceipts":
			_, _ = w.Write([]byte(`{"data":{"ticket-1":{"status":"ok"},
				"ticket-2":{"status":"error","message":"bad key","details":{"error":"InvalidCredentials"}},
				"ticket-3":{"status":"error","message":"gone","details":{"error":"DeviceNotRegistered"}}}}`))
		case "/--/api/v2/push/refused":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errors":[{"code":"TOO_MANY_REQUESTS","message":"slow down"}]}`))
		}
	}))
	defer srv.Close()
	e := &Expo{AccessToken: "secret", BaseURL: srv.URL}
	badge := 3
	tickets, err := e.Send(t.Context(), []Message{
		{To: "ExponentPushToken[a]", Title: "New homework", Body: "Math A", Badge: &badge, ChannelID: "homework", Sound: "default",
			CollapseID: "n1", Tag: "n1", ThreadID: "homework", Priority: "high", TTL: 600, Data: map[string]any{"link": "/homework"}},
		{To: "ExponentPushToken[gone]", Title: "x", Body: "y"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("Authorization %q", gotAuth)
	}
	if len(tickets) != 2 || tickets[0].ID != "ticket-1" || tickets[0].Err != "" || !tickets[1].Gone || !strings.HasPrefix(tickets[1].Err, "DeviceNotRegistered") {
		t.Errorf("tickets %+v", tickets)
	}
	first := gotSend[0]
	for k, want := range map[string]any{"to": "ExponentPushToken[a]", "title": "New homework", "body": "Math A", "badge": float64(3),
		"channelId": "homework", "sound": "default", "collapseId": "n1", "tag": "n1", "threadId": "homework", "priority": "high", "ttl": float64(600)} {
		if first[k] != want {
			t.Errorf("sent %s = %v, want %v", k, first[k], want)
		}
	}
	if _, has := gotSend[1]["badge"]; has {
		t.Error("no badge was given: none should be sent")
	}

	receipts, err := e.Receipts(t.Context(), []string{"ticket-1", "ticket-2", "ticket-3", "ticket-4"})
	if err != nil {
		t.Fatal(err)
	}
	if len(receipts) != 3 || receipts["ticket-1"].Err != "" || !receipts["ticket-2"].Credentials || !receipts["ticket-3"].Gone {
		t.Errorf("receipts %+v", receipts)
	}

	var out struct{}
	if err := e.post(t.Context(), "/--/api/v2/push/refused", []int{}, &out); err == nil || !strings.Contains(err.Error(), "TOO_MANY_REQUESTS") {
		t.Errorf("a refused request should say why: %v", err)
	}
	if _, err := e.Send(t.Context(), make([]Message, MaxBatch+1)); err == nil {
		t.Error("more than a batch should be refused before it is sent")
	}
}

// fakeSender records what it was asked to send.
type fakeSender struct {
	sent     []Message
	fail     error           // the whole request fails
	gone     map[string]bool // tokens Expo says are gone
	receipts map[string]Receipt
	n        int
}

func (f *fakeSender) Send(_ context.Context, msgs []Message) ([]Ticket, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	out := make([]Ticket, len(msgs))
	for i, m := range msgs {
		if f.gone[m.To] {
			out[i] = Ticket{Err: "DeviceNotRegistered", Gone: true}
			continue
		}
		f.n++
		out[i] = Ticket{ID: "t" + string(rune('0'+f.n))}
		f.sent = append(f.sent, m)
	}
	return out, nil
}

func (f *fakeSender) Receipts(_ context.Context, ids []string) (map[string]Receipt, error) {
	out := map[string]Receipt{}
	for _, id := range ids {
		if r, ok := f.receipts[id]; ok {
			out[id] = r
		}
	}
	return out, nil
}

func (f *fakeSender) take() []Message {
	out := f.sent
	f.sent = nil
	return out
}

// Students 11 and 12, teacher 3. Sessions: 1 student 11 (phone A), 2 student
// 11 (phone B), 3 student 12, 4 teacher 3. Parent sessions for child 11: 1 on
// phone P1, 2 on phone P2; for child 12: 3 on phone P1.
const fixtures = `
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (3, 'Sarvar', 'Karimov', '', false);
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES
  (11, 1, 'Ali', 'Valiyev', '', '{}'), (12, 2, 'Bek', 'Aliyev', '', '{}');
INSERT INTO auth_sessions (id, token_hash, person_kind, person_id, device_id, expires_at) VALUES
  (1, '\x01', 'student', 11, 'A', now() + interval '30 days'), (2, '\x02', 'student', 11, 'B', now() + interval '30 days'),
  (3, '\x03', 'student', 12, 'C', now() + interval '30 days'), (4, '\x04', 'teacher', 3, 'D', now() + interval '30 days');
INSERT INTO parent_sessions (id, token_hash, student_client_id, device_id, expires_at) VALUES
  (1, '\x11', 11, 'P1', now() + interval '180 days'), (2, '\x12', 11, 'P2', now() + interval '180 days'),
  (3, '\x13', 12, 'P1', now() + interval '180 days');
`

type rig struct {
	t      *testing.T
	pool   *pgxpool.Pool
	svc    *Service
	sender *fakeSender
	pusher *Pusher
	now    time.Time
	alerts []string
}

func setup(t *testing.T) *rig {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), fixtures); err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, pool: pool, svc: NewService(pool), sender: &fakeSender{gone: map[string]bool{}, receipts: map[string]Receipt{}}, now: afternoon}
	quiet, _ := ParseQuietHours("22:00-07:00")
	r.pusher = &Pusher{Pool: pool, Sender: r.sender, Location: tashkent, Quiet: quiet,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:   func() time.Time { return r.now },
		Alert: func(_ context.Context, msg string) { r.alerts = append(r.alerts, msg) }}
	return r
}

func tok(name string) string { return "ExponentPushToken[" + name + "]" }

func (r *rig) person(session int64, token string, channels ...string) {
	r.t.Helper()
	if err := r.svc.RegisterPerson(r.t.Context(), session, Device{Token: tok(token), Platform: "android", Channels: channels}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) parent(session int64, token, lang string) {
	r.t.Helper()
	if err := r.svc.RegisterParent(r.t.Context(), session, Device{Token: tok(token), Platform: "ios", Lang: lang}); err != nil {
		r.t.Fatal(err)
	}
}

// plain writes a notification the way the features that exist do: no column
// of this package's.
func (r *rig) plain(personKind string, id int32, kind, title, link string) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(),
		`INSERT INTO notifications (person_kind, person_id, kind, title, body, link, created_at) VALUES ($1, $2, $3, $4, 'body', $5, $6)`,
		personKind, id, kind, title, link, r.now); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) notify(n Notice) bool {
	r.t.Helper()
	if n.Body == "" {
		n.Body = "body"
	}
	wrote, err := Notify(r.t.Context(), r.pool, n)
	if err != nil {
		r.t.Fatal(err)
	}
	// Notify's rows are written at the database's now: move what is not taken yet to the tests' now.
	if _, err := r.pool.Exec(r.t.Context(), `UPDATE notifications SET created_at = $1 WHERE pushed_at IS NULL`, r.now); err != nil {
		r.t.Fatal(err)
	}
	return wrote
}

func (r *rig) run() Result {
	r.t.Helper()
	res, err := r.pusher.RunOnce(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	return res
}

func tos(msgs []Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.To
	}
	slices.Sort(out)
	return out
}

func TestPushReachesThePersonsPhones(t *testing.T) {
	r := setup(t)
	r.person(1, "a", "general", "homework")
	r.person(2, "b") // an older build: no channels made
	r.person(3, "c", "general")
	r.plain(KindStudent, 11, "assignment", "New homework: Ratios", "/homework")

	res := r.run()
	msgs := r.sender.take()
	if res.Taken != 1 || res.Deliveries != 2 || res.Sent != 2 || !slices.Equal(tos(msgs), []string{tok("a"), tok("b")}) {
		t.Fatalf("result %+v to %v", res, tos(msgs))
	}
	for _, m := range msgs {
		if m.Title != "New homework: Ratios" || m.Body != "body" || m.Sound != "default" || m.Priority != "high" || m.ThreadID != CatHomework {
			t.Errorf("message %+v", m)
		}
		if m.Data["link"] != "/homework" || m.Data["for"] != "student:11" || m.Data["kind"] != "assignment" || m.Data["cat"] != CatHomework {
			t.Errorf("data %+v", m.Data)
		}
		if m.Badge == nil || *m.Badge != 1 {
			t.Errorf("badge %v, want 1 (the unread list)", m.Badge)
		}
		if m.CollapseID == "" || m.CollapseID != m.Tag {
			t.Errorf("collapse %q tag %q", m.CollapseID, m.Tag)
		}
		if m.TTL < 23*3600 || m.TTL > 24*3600 {
			t.Errorf("ttl %d, want about a day", m.TTL)
		}
		// The category's own channel when the phone made it; none (Expo's default) for a phone that made none.
		if want := map[string]string{tok("a"): "homework", tok("b"): ""}[m.To]; m.ChannelID != want {
			t.Errorf("%s channel %q, want %q", m.To, m.ChannelID, want)
		}
	}
	// A second pass has nothing to do.
	if res := r.run(); res.any() || len(r.sender.take()) != 0 {
		t.Errorf("second pass %+v", res)
	}
	// A teacher's go to the teacher; a phone with only the general channel gets that one.
	r.person(4, "d", "general")
	r.plain(KindTeacher, 3, "rating", "Ratings due today", "/rating")
	r.run()
	if msgs := r.sender.take(); len(msgs) != 1 || msgs[0].To != tok("d") || msgs[0].ChannelID != "general" || msgs[0].Data["for"] != "teacher:3" || msgs[0].ThreadID != CatTeaching {
		t.Errorf("teacher's %+v", msgs)
	}
}

func TestPushLeavesOutEndedSessionsAndMutedCategories(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	r.person(1, "a")
	r.person(2, "b")
	// Phone B logged out; a revoked session's phone gets nothing.
	if _, err := r.pool.Exec(ctx, `UPDATE auth_sessions SET revoked_at = now() WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	r.plain(KindStudent, 11, "assignment", "one", "/homework")
	r.run()
	if got := tos(r.sender.take()); !slices.Equal(got, []string{tok("a")}) {
		t.Fatalf("sent to %v", got)
	}

	// Homework switched off: nothing is pushed, the list still has it; other categories come.
	if _, err := r.svc.SaveSettings(ctx, KindStudent, 11, "", SettingsChange{Categories: []CategorySetting{{ID: CatHomework, Enabled: false}}}); err != nil {
		t.Fatal(err)
	}
	r.plain(KindStudent, 11, "assignment", "two", "/homework")
	r.plain(KindStudent, 11, "exam", "Results are out", "/term-exams/5")
	r.run()
	msgs := r.sender.take()
	if len(msgs) != 1 || msgs[0].Title != "Results are out" {
		t.Fatalf("with homework off: %+v", msgs)
	}
	var listed int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE person_id = 11 AND inbox`).Scan(&listed); err != nil || listed != 3 {
		t.Errorf("the list has %d, want 3 (%v)", listed, err)
	}

	// A session that ends between the taking and the sending: not sent.
	r.sender.fail = errors.New("network")
	r.plain(KindStudent, 11, "exam", "three", "/term-exams")
	r.run()
	r.sender.fail = nil
	if _, err := r.pool.Exec(ctx, `UPDATE auth_sessions SET revoked_at = now() WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(time.Minute)
	res := r.run()
	if len(r.sender.take()) != 0 || res.Failed != 1 {
		t.Errorf("after the session ended: %+v", res)
	}
}

func TestPushQuietHours(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	r.person(1, "a")
	r.person(3, "c")
	// Student 12 doesn't keep the quiet hours.
	off := false
	if _, err := r.svc.SaveSettings(ctx, KindStudent, 12, "", SettingsChange{QuietHours: &off}); err != nil {
		t.Fatal(err)
	}
	r.now = time.Date(2026, 12, 7, 23, 0, 0, 0, tashkent)
	morning := time.Date(2026, 12, 8, 7, 0, 0, 0, tashkent)

	r.plain(KindStudent, 11, "assignment", "homework at night", "/homework")
	r.plain(KindStudent, 12, "assignment", "homework at night", "/homework")
	r.notify(Notice{PersonKind: KindStudent, PersonID: 11, Kind: "arena", Title: "a challenge", PushOnly: true})
	r.notify(Notice{PersonKind: KindStudent, PersonID: 12, Kind: "arena", Title: "a challenge", PushOnly: true})
	// Too late by the morning: it comes anyway.
	r.notify(Notice{PersonKind: KindStudent, PersonID: 11, Kind: "reminder", Category: CatClasses, Title: "class in 30 minutes", PushOnly: true, Expires: r.now.Add(30 * time.Minute)})

	r.run()
	night := r.sender.take()
	var got []string
	for _, m := range night {
		got = append(got, m.To+" "+m.Title)
	}
	slices.Sort(got)
	want := []string{tok("a") + " class in 30 minutes", tok("c") + " a challenge", tok("c") + " homework at night"}
	if !slices.Equal(got, want) {
		t.Fatalf("at night:\n got %v\nwant %v", got, want)
	}
	// The homework waits for the morning; the challenge was dropped.
	r.now = morning.Add(-time.Minute)
	r.run()
	if n := len(r.sender.take()); n != 0 {
		t.Fatalf("%d sent before the morning", n)
	}
	r.now = morning.Add(time.Second)
	r.run()
	if msgs := r.sender.take(); len(msgs) != 1 || msgs[0].To != tok("a") || msgs[0].Title != "homework at night" {
		t.Fatalf("in the morning: %+v", msgs)
	}
}

func TestPushExpiryRetryAndGonePhones(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	r.person(1, "a")

	// Too old to matter (the pusher was down for more than a day): taken, not sent.
	r.now = afternoon.Add(-25 * time.Hour)
	r.plain(KindStudent, 11, "assignment", "old", "/homework")
	r.now = afternoon
	if res := r.run(); res.Taken != 1 || res.Expired != 1 || res.Deliveries != 0 || len(r.sender.take()) != 0 {
		t.Fatalf("an old one: %+v", res)
	}

	// The push service is down: tried again later, then sent once.
	r.sender.fail = errors.New("expo push: status 503")
	r.plain(KindStudent, 11, "assignment", "retry me", "/homework")
	if res := r.run(); res.Retried != 1 || res.Sent != 0 {
		t.Fatalf("while down: %+v", res)
	}
	r.sender.fail = nil
	r.now = r.now.Add(5 * time.Second)
	if res := r.run(); res.Sent != 0 {
		t.Fatalf("before the retry is due: %+v", res)
	}
	r.now = r.now.Add(15 * time.Second)
	if res := r.run(); res.Sent != 1 || len(r.sender.take()) != 1 {
		t.Fatalf("the retry: %+v", res)
	}
	// Still down when the notification runs out: given up.
	r.sender.fail = errors.New("down")
	r.notify(Notice{PersonKind: KindStudent, PersonID: 11, Kind: "reminder", Title: "short-lived", PushOnly: true, Expires: r.now.Add(time.Minute)})
	r.run()
	r.sender.fail = nil
	r.now = r.now.Add(2 * time.Minute)
	if res := r.run(); res.Expired != 1 || len(r.sender.take()) != 0 {
		t.Fatalf("after it ran out: %+v", res)
	}

	// Expo says the token is gone: the phone stops being sent to until it registers again.
	r.sender.gone[tok("a")] = true
	r.plain(KindStudent, 11, "assignment", "to a gone phone", "/homework")
	if res := r.run(); res.Failed != 1 {
		t.Fatalf("a gone phone: %+v", res)
	}
	delete(r.sender.gone, tok("a"))
	r.plain(KindStudent, 11, "assignment", "after it went", "/homework")
	if res := r.run(); res.Deliveries != 0 {
		t.Fatalf("a disabled phone still got a delivery: %+v", res)
	}
	r.person(1, "a2")
	r.plain(KindStudent, 11, "assignment", "after registering again", "/homework")
	r.run()
	if msgs := r.sender.take(); len(msgs) != 1 || msgs[0].To != tok("a2") {
		t.Fatalf("after registering again: %+v", msgs)
	}
	var disabled int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM push_devices WHERE disabled_at IS NOT NULL`).Scan(&disabled); err != nil || disabled != 0 {
		t.Errorf("%d devices still disabled (%v)", disabled, err)
	}
}

func TestPushReceipts(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	r.person(1, "a")
	r.person(3, "c")
	r.person(4, "d")
	r.plain(KindStudent, 11, "assignment", "one", "/homework") // ticket t1
	r.plain(KindStudent, 12, "assignment", "two", "/homework") // ticket t2
	r.plain(KindTeacher, 3, "rating", "three", "/rating")      // ticket t3
	r.run()
	r.sender.receipts = map[string]Receipt{"t1": {}, "t2": {Err: "DeviceNotRegistered", Gone: true}, "t3": {Err: "InvalidCredentials", Credentials: true}}

	// Too early: Expo may not have the receipts yet.
	if n, err := r.pusher.CheckReceipts(ctx); err != nil || n != 0 {
		t.Fatalf("early: %d %v", n, err)
	}
	r.now = r.now.Add(16 * time.Minute)
	if n, err := r.pusher.CheckReceipts(ctx); err != nil || n != 3 {
		t.Fatalf("receipts: %d %v", n, err)
	}
	statuses := map[string]string{}
	rows, err := r.pool.Query(ctx, `SELECT n.title, o.status FROM push_deliveries o JOIN notifications n ON n.id = o.notification_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var title, status string
		if err := rows.Scan(&title, &status); err != nil {
			t.Fatal(err)
		}
		statuses[title] = status
	}
	if statuses["one"] != StatusDelivered || statuses["two"] != StatusFailed || statuses["three"] != StatusFailed {
		t.Errorf("statuses %v", statuses)
	}
	var disabled []string
	if err := r.pool.QueryRow(ctx, `SELECT array_agg(token ORDER BY token) FROM push_devices WHERE disabled_at IS NOT NULL`).Scan(&disabled); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(disabled, []string{tok("c")}) {
		t.Errorf("disabled %v, want the gone phone only", disabled)
	}
	if len(r.alerts) != 1 || !strings.Contains(r.alerts[0], "InvalidCredentials") {
		t.Errorf("alerts %v", r.alerts)
	}
	// Read once: nothing left to ask for.
	if n, err := r.pusher.CheckReceipts(ctx); err != nil || n != 0 {
		t.Errorf("again: %d %v", n, err)
	}
}

func TestAPhoneNotifiesForWhatItShows(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	count := func(where string) int {
		var n int
		if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM push_devices WHERE `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// A parent's phone with two children.
	r.parent(1, "phone", "uz")
	r.parent(3, "phone", "uz")
	if n := count(`token = '` + tok("phone") + `'`); n != 2 {
		t.Fatalf("%d rows for the parent's phone, want one per child", n)
	}
	// The student signs in on it: the parents' registrations go.
	r.person(1, "phone")
	if count(`parent_session_id IS NOT NULL`) != 0 || count(`auth_session_id = 1`) != 1 {
		t.Fatal("signing in should take the phone from the parent's children")
	}
	// Another account signs in on the same phone: the first one's goes.
	r.person(3, "phone")
	if count(`auth_session_id = 1`) != 0 || count(`auth_session_id = 3`) != 1 {
		t.Fatal("the phone should belong to the last account signed in")
	}
	// Back to the parent: the account's goes, both children come back.
	r.parent(1, "phone", "ru")
	r.parent(3, "phone", "ru")
	if count(`auth_session_id IS NOT NULL`) != 0 || count(`parent_session_id IS NOT NULL`) != 2 {
		t.Fatal("the parent's registration should take the phone back")
	}
	// The same session registering again (a new token) keeps one row.
	r.parent(1, "phone2", "ru")
	if count(`parent_session_id = 1`) != 1 || count(`token = '`+tok("phone2")+`'`) != 1 {
		t.Fatal("a session has one device")
	}
	// Logging out removes it.
	if err := r.svc.UnregisterParent(ctx, 1); err != nil || count(`parent_session_id = 1`) != 0 {
		t.Fatalf("unregister: %v", err)
	}
	// What isn't a push token is refused.
	for _, bad := range []Device{{Token: "abc", Platform: "ios"}, {Token: tok("x"), Platform: "web"}, {Token: tok("x"), Platform: "ios", Lang: "de"},
		{Token: tok("x"), Platform: "ios", Channels: []string{"Bad Channel"}}} {
		if err := r.svc.RegisterPerson(ctx, 1, bad); err == nil {
			t.Errorf("%+v should be refused", bad)
		}
	}
	if err := r.svc.RegisterPerson(ctx, 1, Device{Token: "abc", Platform: "ios"}); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("a bad token: %v", err)
	}
}

func TestParentsPushAndList(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	r.parent(1, "p1", "ru") // child 11 on phone P1
	r.parent(2, "p2", "uz") // child 11 on phone P2
	r.parent(3, "p1", "ru") // child 12 on phone P1
	texts := map[string]Text{"ru": {Title: "Али не пришёл на урок", Body: "Math A, 7 декабря"}}

	if !r.notify(Notice{PersonKind: KindParent, PersonID: 11, Kind: "attendance", Title: "Ali darsga kelmadi", Body: "Math A, 7-dekabr",
		Texts: texts, Link: "/parent/attendance/7", Dedup: "att:5:11:absent"}) {
		t.Fatal("not written")
	}
	// The same event is told once.
	if r.notify(Notice{PersonKind: KindParent, PersonID: 11, Kind: "attendance", Title: "again", Dedup: "att:5:11:absent"}) {
		t.Fatal("the same event was written twice")
	}
	r.run()
	msgs := r.sender.take()
	if !slices.Equal(tos(msgs), []string{tok("p1"), tok("p2")}) {
		t.Fatalf("to %v, want both parents of child 11 (and not child 12's row of the same phone)", tos(msgs))
	}
	for _, m := range msgs {
		want := map[string]string{tok("p1"): "Али не пришёл на урок", tok("p2"): "Ali darsga kelmadi"}[m.To]
		if m.Title != want || m.Data["for"] != "parent:11" || m.Data["link"] != "/parent/attendance/7" || m.ThreadID != CatAttendance {
			t.Errorf("%s: %q %+v", m.To, m.Title, m.Data)
		}
	}

	// The office's answer goes to the phone that wrote, alone.
	r.notify(Notice{PersonKind: KindParent, PersonID: 11, Kind: "office", Title: "Javob keldi", DeviceID: "P2", Link: "/parent/report"})
	r.run()
	if got := tos(r.sender.take()); !slices.Equal(got, []string{tok("p2")}) {
		t.Fatalf("the office's answer went to %v", got)
	}
	// A phone that switched attendance off gets none of it; the other parent still does.
	if _, err := r.svc.SaveSettings(ctx, KindParent, 11, "P1", SettingsChange{Categories: []CategorySetting{{ID: CatAttendance, Enabled: false}}}); err != nil {
		t.Fatal(err)
	}
	r.notify(Notice{PersonKind: KindParent, PersonID: 11, Kind: "attendance", Title: "kechikdi"})
	r.run()
	if got := tos(r.sender.take()); !slices.Equal(got, []string{tok("p2")}) {
		t.Fatalf("with attendance off on P1: %v", got)
	}

	// The lists: each phone its own, in its language, read on its own.
	p1, unread1, err := r.svc.ParentNotifications(ctx, 11, "P1", "ru")
	if err != nil {
		t.Fatal(err)
	}
	p2, unread2, _ := r.svc.ParentNotifications(ctx, 11, "P2", "uz")
	if len(p1) != 2 || unread1 != 2 || len(p2) != 3 || unread2 != 3 {
		t.Fatalf("lists: P1 %d (%d unread), P2 %d (%d unread)", len(p1), unread1, len(p2), unread2)
	}
	if p1[1].Title != "Али не пришёл на урок" || p2[2].Title != "Ali darsga kelmadi" || p1[1].Read {
		t.Errorf("first rows: %+v / %+v", p1[1], p2[2])
	}
	if left, err := r.svc.ParentRead(ctx, 11, "P1", p1[1].ID); err != nil || left != 1 {
		t.Fatalf("read the oldest: %d left (%v)", left, err)
	}
	// A number from the future does not hide what comes later.
	if left, err := r.svc.ParentRead(ctx, 11, "P1", 1<<40); err != nil || left != 0 {
		t.Fatalf("read all: %d left (%v)", left, err)
	}
	r.notify(Notice{PersonKind: KindParent, PersonID: 11, Kind: "rating", Title: "Yangi baho"})
	if _, unread, _ := r.svc.ParentNotifications(ctx, 11, "P1", "ru"); unread != 1 {
		t.Errorf("after a new one: %d unread, want 1", unread)
	}
	if _, unread, _ := r.svc.ParentNotifications(ctx, 11, "P2", "uz"); unread != 4 {
		t.Errorf("the other phone: %d unread, want 4", unread)
	}
	if list, _, _ := r.svc.ParentNotifications(ctx, 12, "P1", "ru"); len(list) != 0 {
		t.Errorf("child 12's list has %d of child 11's", len(list))
	}
}

func TestSettings(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	got, err := r.svc.Settings(ctx, KindStudent, 11, "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.QuietHours || len(got.Categories) != len(Categories(KindStudent)) {
		t.Fatalf("defaults %+v", got)
	}
	for _, c := range got.Categories {
		if !c.Enabled {
			t.Errorf("%s is off by default", c.ID)
		}
	}
	off := false
	got, err = r.svc.SaveSettings(ctx, KindStudent, 11, "", SettingsChange{Categories: []CategorySetting{{ID: CatArenaChat, Enabled: false}, {ID: CatNews, Enabled: false}}, QuietHours: &off})
	if err != nil {
		t.Fatal(err)
	}
	// What isn't named stays.
	got, err = r.svc.SaveSettings(ctx, KindStudent, 11, "", SettingsChange{Categories: []CategorySetting{{ID: CatNews, Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got.Categories {
		if want := c.ID != CatArenaChat; c.Enabled != want {
			t.Errorf("%s enabled %v", c.ID, c.Enabled)
		}
	}
	if got.QuietHours {
		t.Error("the quiet hours came back on")
	}
	if _, err := r.svc.SaveSettings(ctx, KindTeacher, 3, "", SettingsChange{Categories: []CategorySetting{{ID: CatHomework, Enabled: false}}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a teacher has no homework category: %v", err)
	}
}

func TestPushOnlyAndNoSender(t *testing.T) {
	r := setup(t)
	ctx := t.Context()
	r.person(1, "a")
	r.plain(KindStudent, 11, "assignment", "listed", "/homework")
	r.notify(Notice{PersonKind: KindStudent, PersonID: 11, Kind: "arena", Category: CatArenaChat, Title: "Ali: salom", PushOnly: true, Collapse: "arena-dm:42", Link: "/arena/chat/dm-42"})
	r.run()
	for _, m := range r.sender.take() {
		// The app icon's number counts the list, not what is pushed only.
		if m.Badge == nil || *m.Badge != 1 {
			t.Errorf("%q badge %v, want 1", m.Title, m.Badge)
		}
		if m.Title == "Ali: salom" && (m.CollapseID != "arena-dm:42" || m.ThreadID != CatArenaChat) {
			t.Errorf("chat message %+v", m)
		}
	}
	// Old push-only rows go; what is in the list stays.
	r.now = r.now.Add(3 * 24 * time.Hour)
	if _, err := r.pusher.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	var titles []string
	if err := r.pool.QueryRow(ctx, `SELECT array_agg(title) FROM notifications`).Scan(&titles); err != nil || !slices.Equal(titles, []string{"listed"}) {
		t.Errorf("after pruning: %v (%v)", titles, err)
	}

	// With no sender nothing waits, so switching push on later sends nothing old.
	r.pusher.Sender = nil
	r.plain(KindStudent, 11, "assignment", "while off", "/homework")
	if res := r.run(); res.Skipped != 1 {
		t.Fatalf("with no sender: %+v", res)
	}
	r.pusher.Sender = r.sender
	if res := r.run(); res.any() || len(r.sender.take()) != 0 {
		t.Errorf("after switching on: %+v", res)
	}
}
