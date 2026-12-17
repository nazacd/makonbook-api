package resultsbot

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

type fakeTG struct {
	replies []string // "thread/replyTo: text"
	reacts  []string // "message emoji"
	files   map[string][]byte
	// The bot's place in the group, whether it sees every message, and
	// what getUpdates answers.
	member   string
	readsAll bool
	updates  []telegram.Update
	pollErr  error
	replyErr error
}

func (f *fakeTG) Me(context.Context) (telegram.User, error) {
	return telegram.User{ID: 99, Username: "results_bot", CanReadAllGroupMessages: f.readsAll}, nil
}
func (f *fakeTG) ChatMember(context.Context, int64, int64) (string, error) {
	if f.member == "" {
		return "administrator", nil
	}
	return f.member, nil
}
func (f *fakeTG) Updates(context.Context, int64, time.Duration) ([]telegram.Update, error) {
	u := f.updates
	f.updates = nil
	return u, f.pollErr
}
func (f *fakeTG) File(_ context.Context, id string, _ int64) ([]byte, error) { return f.files[id], nil }
func (f *fakeTG) Reply(_ context.Context, _, thread, replyTo int64, text string) (telegram.Message, error) {
	if f.replyErr != nil {
		return telegram.Message{}, f.replyErr
	}
	f.replies = append(f.replies, strings.Join([]string{itoa(thread), itoa(replyTo)}, "/")+": "+text)
	return telegram.Message{}, nil
}
func (f *fakeTG) React(_ context.Context, _, message int64, emoji string) error {
	f.reacts = append(f.reacts, itoa(message)+" "+emoji)
	return nil
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

type fakeResults struct {
	got    []satresults.Certificate
	answer map[string]satresults.Ingested // by the file's bytes
	fail   int                            // Ingest fails this many times first
	offset int64
	health []satresults.BotHealth
}

func (f *fakeResults) Ingest(_ context.Context, c satresults.Certificate) (satresults.Ingested, error) {
	if f.fail > 0 {
		f.fail--
		return satresults.Ingested{}, errors.New("database down")
	}
	f.got = append(f.got, c)
	return f.answer[string(c.Data)], nil
}
func (f *fakeResults) UpdateOffset(context.Context) (int64, error) { return f.offset, nil }
func (f *fakeResults) SaveUpdateOffset(_ context.Context, o int64) error {
	f.offset = o
	return nil
}
func (f *fakeResults) SaveBotHealth(_ context.Context, h satresults.BotHealth) error {
	f.health = append(f.health, h)
	return nil
}

const group = -1002603006385

func msg(id int64, thread int64, m telegram.Message) telegram.Update {
	m.MessageID, m.Chat = id, telegram.Chat{ID: group, Type: "supergroup"}
	if thread != 0 {
		m.MessageThreadID, m.IsTopicMessage = thread, true
	}
	if m.From == nil {
		m.From = &telegram.User{ID: 42, FirstName: "Sanjar"}
	}
	m.Date = 1765000000
	return telegram.Update{Message: &m}
}

func pdf(id string) *telegram.Document {
	return &telegram.Document{FileID: id, FileName: id + ".pdf", MimeType: "application/pdf", FileSize: 60_000}
}

func TestHandle(t *testing.T) {
	tg := &fakeTG{files: map[string][]byte{"good": []byte("good"), "junk": []byte("junk"), "late": []byte("late"),
		"plain": []byte("plain"), "edited": []byte("edited"), "dtm": []byte("dtm")}}
	th := satresults.Thresholds{Math: 770, English: 700}
	math := satresults.Credit{TeacherID: 1, TeacherName: "ZAFAR OLIMOV"}
	res := &fakeResults{answer: map[string]satresults.Ingested{
		"good": {Post: satresults.PostNew, Status: satresults.StatusCounted, Thresholds: th,
			Points:  map[satresults.Subject]float64{satresults.Math: 2},
			Report:  &satresults.Report{Name: "Aziza Karimova", Total: 1480, ReadingWriting: 690, Math: 790, TestDate: time.Date(2026, 10, 4, 0, 0, 0, 0, time.UTC)},
			Counts:  map[satresults.Subject]satresults.Credit{satresults.Math: math},
			Credits: map[satresults.Subject]satresults.Credit{satresults.Math: math, satresults.English: {TeacherID: 2, TeacherName: "Dilshod Rahimov"}}},
		"plain": {Post: satresults.PostNew, Status: satresults.StatusCounted, Thresholds: th,
			Report:  &satresults.Report{Name: "Ali Valiyev", Total: 1200, ReadingWriting: 600, Math: 600},
			Counts:  map[satresults.Subject]satresults.Credit{},
			Credits: map[satresults.Subject]satresults.Credit{satresults.Math: math}},
		"junk": {Post: satresults.PostUnreadable},
		"late": {Post: satresults.PostNew, Status: satresults.StatusNotOurs, Match: satresults.Later, Report: &satresults.Report{Name: "Ali <Valiyev>"}},

		"edited": {Post: satresults.PostNew, Status: satresults.StatusRejected, Note: "edited: the total isn't the sum of the sections"},
	}}
	b := New(tg, res, group, []int64{987}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx := t.Context()
	handle := func(u telegram.Update) {
		t.Helper()
		if err := b.Handle(ctx, u); err != nil {
			t.Fatal(err)
		}
	}

	// A topic's name comes with the messages in it.
	handle(msg(10, 243, telegram.Message{Document: pdf("good"), Caption: "780!",
		ReplyToMessage: &telegram.Message{MessageID: 243, ForumTopicCreated: &telegram.ForumTopic{Name: "Guliston Results"}}}))
	handle(msg(11, 0, telegram.Message{Document: pdf("plain")}))
	handle(msg(12, 0, telegram.Message{Document: pdf("junk")}))
	handle(msg(13, 0, telegram.Message{Document: pdf("late")}))
	handle(msg(14, 243, telegram.Message{Document: pdf("edited")}))
	handle(msg(15, 987, telegram.Message{Document: pdf("dtm")})) // the DTM topic: left alone
	// Pictures: one answer per album, and one an hour per account.
	handle(msg(20, 0, telegram.Message{Photo: []telegram.PhotoSize{{FileID: "p1"}}, MediaGroupID: "a"}))
	handle(msg(21, 0, telegram.Message{Photo: []telegram.PhotoSize{{FileID: "p2"}}, MediaGroupID: "a"}))
	handle(msg(22, 0, telegram.Message{Photo: []telegram.PhotoSize{{FileID: "p3"}}}))
	handle(msg(23, 0, telegram.Message{Photo: []telegram.PhotoSize{{FileID: "p4"}}, From: &telegram.User{ID: 7, FirstName: "Laziz"}}))
	// Other chats: nothing.
	other := msg(30, 0, telegram.Message{Document: pdf("good")})
	other.Message.Chat.ID = -100999
	handle(other)

	if len(res.got) != 5 {
		t.Fatalf("taken: %d", len(res.got))
	}
	if c := res.got[0]; c.Topic != "Guliston Results" || c.Caption != "780!" || c.SenderID != 42 || c.Source != satresults.SourceTelegram ||
		c.ChatID != group || c.MessageID != 10 || c.Name != "good.pdf" || !c.PostedAt.Equal(time.Unix(1765000000, 0)) {
		t.Errorf("first: %+v", c)
	}
	if res.got[1].Topic != "General" || res.got[4].Topic != "Guliston Results" {
		t.Errorf("topics: %q %q", res.got[1].Topic, res.got[4].Topic)
	}
	if strings.Join(tg.reacts, ",") != "10 🏆" {
		t.Errorf("reactions: %v", tg.reacts)
	}
	want := []string{
		"243/10: 🏆 <b>Counted</b>: Aziza Karimova, 1480 (R&amp;W 690, Math 790), October 2026.\n" +
			"R&amp;W 690: Dilshod Rahimov, below 700, so no points.\nMath 790, 2 points: Zafar Olimov.",
		"0/11: <b>Saved</b>: Ali Valiyev, 1200 (R&amp;W 600, Math 600).\n" +
			"R&amp;W 600: no teacher (no R&amp;W group in HolliHop before the test).\nMath 600: Zafar Olimov, below 770",
		"0/12: This PDF isn't an SAT score report",
		"0/13: Ali &lt;Valiyev&gt;: not counted: the office marked this result as not our student's.",
		"243/14: not counted: this file isn't College Board's original report (the total isn't the sum of the sections)",
		"0/20: Pictures of results aren't counted",
		"0/23: Pictures of results aren't counted",
	}
	if len(tg.replies) != len(want) {
		t.Fatalf("replies: %q", tg.replies)
	}
	for i, w := range want {
		if !strings.HasPrefix(tg.replies[i], w) {
			t.Errorf("reply %d: %q, want %q…", i, tg.replies[i], w)
		}
	}
}

func TestPrivate(t *testing.T) {
	tg := &fakeTG{}
	res := &fakeResults{}
	b := New(tg, res, group, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	u := telegram.Update{Message: &telegram.Message{MessageID: 5, Chat: telegram.Chat{ID: 42, Type: "private"}, Document: pdf("good")}}
	if err := b.Handle(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	if len(res.got) != 0 || len(tg.replies) != 1 || !strings.Contains(tg.replies[0], "results group") {
		t.Fatalf("private: %v %q", res.got, tg.replies)
	}
}

func TestAnswer(t *testing.T) {
	th := satresults.Thresholds{Math: 770, English: 700}
	rep := &satresults.Report{Name: "Kamola Yusupova", Total: 1500, ReadingWriting: 710, Math: 790}
	c := satresults.Credit{TeacherID: 5, TeacherName: "TOSHPULATOV BEKZOD"}
	dept := satresults.Credit{OfficeName: "Online"}
	pts := map[satresults.Subject]float64{satresults.English: 1.5, satresults.Math: 2}
	online := satresults.Ingested{Post: satresults.PostNew, Status: satresults.StatusCounted, Match: satresults.Online, Thresholds: th, Report: rep,
		Points: pts, Counts: map[satresults.Subject]satresults.Credit{satresults.English: c, satresults.Math: dept},
		Credits: map[satresults.Subject]satresults.Credit{satresults.English: c, satresults.Math: dept}}
	if got := answer(online); got != "🏆 <b>Counted</b>: Kamola Yusupova, 1500 (R&amp;W 710, Math 790).\n"+
		"Not in a HolliHop group before the test: counted for the Online department.\n"+
		"R&amp;W 710, 1.5 points: Toshpulatov Bekzod.\nMath 790, 2 points: the Online department, no teacher." {
		t.Errorf("online: %q", got)
	}
	again := online
	again.Post, again.Match = satresults.PostAgain, satresults.Matched
	again.Credits = map[satresults.Subject]satresults.Credit{satresults.English: c}
	if got := answer(again); !strings.HasPrefix(got, "🏆 <b>Already counted</b>: Kamola") ||
		!strings.HasSuffix(got, "Math 790: no teacher (no Math group in HolliHop before the test).") {
		t.Errorf("again: %q", got)
	}
	one := online
	one.Points = map[satresults.Subject]float64{satresults.English: 1}
	if got := answer(one); !strings.Contains(got, "R&amp;W 710, 1 point: Toshpulatov") || !strings.HasSuffix(got, "Math 790: the Online department, no teacher, below 770, so no points.") {
		t.Errorf("one point: %q", got)
	}
	marked := satresults.Ingested{Post: satresults.PostAgain, Status: satresults.StatusNotOurs, Match: satresults.Unknown, Report: rep}
	if got := answer(marked); !strings.Contains(got, "the office marked this result") {
		t.Errorf("not ours: %q", got)
	}
	review := satresults.Ingested{Post: satresults.PostNew, Status: satresults.StatusReview, Note: "several students with this name", Report: rep}
	if got := answer(review); got != "<b>Saved</b>: Kamola Yusupova, 1500 (R&amp;W 710, Math 790). The office will check it: several students with this name." {
		t.Errorf("review: %q", got)
	}
	if properName("ERGASHEV ULUGBEK") != "Ergashev Ulugbek" || properName("Nodira Aliyeva") != "Nodira Aliyeva" {
		t.Error(properName("ERGASHEV ULUGBEK"))
	}
}

func TestHealth(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	cases := []struct {
		member   string
		readsAll bool
		want     string // the start of the problem, "" for none
	}{
		{"administrator", false, ""},
		{"member", true, ""},
		{"member", false, "The bot can't see the teachers' messages"},
		{"left", true, "The bot isn't in the results group"},
	}
	for _, c := range cases {
		tg := &fakeTG{member: c.member, readsAll: c.readsAll}
		res := &fakeResults{}
		b := New(tg, res, group, nil, quiet)
		if err := b.check(t.Context()); err != nil {
			t.Fatal(err)
		}
		b.health.Started = true
		b.save(t.Context(), true)
		h := res.health[len(res.health)-1]
		if !strings.HasPrefix(h.Problem, c.want) || (c.want == "") != (h.Problem == "") || h.Username != "results_bot" || h.Member != c.member || !h.Started {
			t.Errorf("%s %v: %+v", c.member, c.readsAll, h)
		}
	}

	// Two programs reading one token: the admin panel says so.
	tg := &fakeTG{pollErr: &telegram.Error{Code: 409, Description: "Conflict: terminated by other getUpdates request"}}
	res := &fakeResults{}
	b := New(tg, res, group, nil, quiet)
	if _, err := b.poll(t.Context()); err == nil || !strings.Contains(b.problem(), "TELEGRAM_REVIEW_TOKEN") {
		t.Errorf("conflict: %v %q", err, b.problem())
	}
	tg.pollErr = nil
	if _, err := b.poll(t.Context()); err != nil || b.problem() != "" {
		t.Errorf("after: %v %q", err, b.problem())
	}

	// /status answers in the group, even when the bot sees nothing else.
	tg = &fakeTG{member: "member"}
	b = New(tg, &fakeResults{}, group, nil, quiet)
	if err := b.Handle(t.Context(), msg(40, 0, telegram.Message{Text: "/status@results_bot"})); err != nil {
		t.Fatal(err)
	}
	if len(tg.replies) != 1 || !strings.Contains(tg.replies[0], "make it an admin") {
		t.Errorf("status: %q", tg.replies)
	}
}

func TestRetry(t *testing.T) {
	tg := &fakeTG{files: map[string][]byte{"good": []byte("good")}}
	res := &fakeResults{fail: 2, offset: 7, answer: map[string]satresults.Ingested{"good": {Post: satresults.PostNew, Status: satresults.StatusReview}}}
	b := New(tg, res, group, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	u := msg(50, 0, telegram.Message{Document: pdf("good")})
	u.UpdateID = 7
	// The database is down twice: the update stays unread, and is read again.
	for i, wait := range []time.Duration{5 * time.Second, 10 * time.Second} {
		tg.updates = []telegram.Update{u}
		got, err := b.poll(t.Context())
		if err == nil || got != wait || res.offset != 7 || !strings.HasPrefix(b.problem(), "A report couldn't be taken") {
			t.Fatalf("try %d: %v %v %d %q", i, got, err, res.offset, b.problem())
		}
	}
	tg.updates = []telegram.Update{u}
	if _, err := b.poll(t.Context()); err != nil || res.offset != 8 || len(res.got) != 1 || b.problem() != "" {
		t.Fatalf("taken: %v %d %d %q", err, res.offset, len(res.got), b.problem())
	}

	// A reply Telegram refuses doesn't hold the report back.
	tg.replyErr = &telegram.Error{Code: 400, Description: "Bad Request: not enough rights to send text messages to the chat"}
	u2 := msg(51, 0, telegram.Message{Document: pdf("good")})
	u2.UpdateID = 8
	tg.updates = []telegram.Update{u2}
	if _, err := b.poll(t.Context()); err != nil || res.offset != 9 || !strings.HasPrefix(b.problem(), "The bot can't answer") {
		t.Fatalf("refused: %v %d %q", err, res.offset, b.problem())
	}
}
