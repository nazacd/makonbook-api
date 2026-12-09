package resultsbot

import (
	"context"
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
}

func (f *fakeTG) Me(context.Context) (telegram.User, error) {
	return telegram.User{Username: "results_bot"}, nil
}
func (f *fakeTG) Updates(context.Context, int64, time.Duration) ([]telegram.Update, error) {
	return nil, nil
}
func (f *fakeTG) File(_ context.Context, id string, _ int64) ([]byte, error) { return f.files[id], nil }
func (f *fakeTG) Reply(_ context.Context, _, thread, replyTo int64, text string) (telegram.Message, error) {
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
}

func (f *fakeResults) Ingest(_ context.Context, c satresults.Certificate) (satresults.Ingested, error) {
	f.got = append(f.got, c)
	return f.answer[string(c.Data)], nil
}
func (f *fakeResults) UpdateOffset(context.Context) (int64, error)   { return 0, nil }
func (f *fakeResults) SaveUpdateOffset(context.Context, int64) error { return nil }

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
	res := &fakeResults{answer: map[string]satresults.Ingested{
		"good":   {Post: satresults.PostNew, Status: satresults.StatusCounted, Counts: map[satresults.Subject]satresults.Credit{satresults.Math: {TeacherID: 1}}},
		"plain":  {Post: satresults.PostNew, Status: satresults.StatusCounted, Counts: map[satresults.Subject]satresults.Credit{}},
		"junk":   {Post: satresults.PostUnreadable},
		"late":   {Post: satresults.PostNew, Status: satresults.StatusNotOurs, Match: satresults.Later, Report: &satresults.Report{Name: "Ali <Valiyev>"}},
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
	if strings.Join(tg.reacts, ",") != "10 🏆,11 👍" {
		t.Errorf("reactions: %v", tg.reacts)
	}
	want := []string{
		"0/12: This PDF isn't an SAT score report",
		"0/13: Ali &lt;Valiyev&gt;: not counted: the student joined SAT Makon after this test.",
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
