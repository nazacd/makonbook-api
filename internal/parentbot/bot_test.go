package parentbot

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/parentbot/parentbotdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// fakeTelegram gives the bot updates and keeps what it says. No network.
type fakeTelegram struct {
	mu      sync.Mutex
	updates []telegram.Update
	said    []string
	markups []any
}

func (f *fakeTelegram) Updates(_ context.Context, offset int64, _ time.Duration) ([]telegram.Update, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []telegram.Update
	for _, u := range f.updates {
		if u.UpdateID >= offset {
			out = append(out, u)
		}
	}
	return out, nil
}

func (f *fakeTelegram) SendText(_ context.Context, _ int64, text string, markup any) (telegram.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.said = append(f.said, text)
	f.markups = append(f.markups, markup)
	return telegram.Message{}, nil
}

func (f *fakeTelegram) send(id int64, m telegram.Message) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m.Chat = telegram.Chat{ID: 55, Type: "private"}
	m.From = &telegram.User{ID: 900}
	f.updates = append(f.updates, telegram.Update{UpdateID: id, Message: &m})
}

func (f *fakeTelegram) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.said[len(f.said)-1]
}

// A parent links by sharing their own contact; another's contact, or a
// number of no child, isn't linked; Russian on request; /stop unlinks.
// Invented numbers and names.
func TestBot(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	tx, _ := pool.Begin(ctx)
	if _, err := people.Apply(ctx, tx, people.Snapshot{Today: time.Now(), StudentsComplete: true,
		Students: []people.Student{
			{ClientID: 1, FirstName: "SARDOR", LastName: "ONE", PhoneRaw: "+998902000001", StatusID: people.StatusStudying,
				Parents: []people.Parent{{WhoIs: "Onasi", Mobile: "+998933000001"}}},
			{ClientID: 2, FirstName: "Malika", LastName: "One", PhoneRaw: "+998902000002", StatusID: people.StatusStudying,
				Parents: []people.Parent{{WhoIs: "Onasi", Mobile: "933000001"}}},
		}}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tg := &fakeTelegram{}
	bot := New(pool, tg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	poll := func() {
		t.Helper()
		if err := bot.Poll(ctx, 0); err != nil {
			t.Fatal(err)
		}
	}
	tg.send(1, telegram.Message{Text: "/start"})
	poll()
	if kb, ok := tg.markups[0].(telegram.ReplyKeyboard); !ok || !kb.Keyboard[0][0].RequestContact || !strings.HasPrefix(tg.last(), "Assalomu alaykum") {
		t.Fatalf("start: %q %v", tg.last(), tg.markups[0])
	}
	tg.send(2, telegram.Message{Text: "Русский язык"})
	poll()
	if !strings.HasPrefix(tg.last(), "Здравствуйте") {
		t.Errorf("Russian: %q", tg.last())
	}
	tg.send(3, telegram.Message{Contact: &telegram.Contact{PhoneNumber: "998933000001", UserID: 777}}) // someone else's
	poll()
	if !strings.Contains(tg.last(), "свой номер") {
		t.Errorf("another's contact: %q", tg.last())
	}
	tg.send(4, telegram.Message{Contact: &telegram.Contact{PhoneNumber: "998933000009", UserID: 900}}) // no child
	poll()
	if !strings.Contains(tg.last(), "не найден") {
		t.Errorf("no child: %q", tg.last())
	}
	tg.send(5, telegram.Message{Contact: &telegram.Contact{PhoneNumber: "998933000001", UserID: 900}})
	poll()
	if !strings.Contains(tg.last(), "Malika One, Sardor One") {
		t.Errorf("linked: %q", tg.last())
	}
	var phone, lang string
	if err := pool.QueryRow(ctx, `SELECT phone, lang FROM parent_bot_chats WHERE chat_id = 55 AND linked_at IS NOT NULL`).Scan(&phone, &lang); err != nil ||
		phone != "+998933000001" || lang != "ru" {
		t.Errorf("the chat: %q %q %v", phone, lang, err)
	}
	// A number on many students is nobody's parent's (review L7).
	if kids, err := parentbotdb.New(pool).Children(ctx, parentbotdb.ChildrenParams{Phone: "+998933000001", MaxStudents: 1}); err != nil || len(kids) != 0 {
		t.Errorf("a shared number links: %v %v", kids, err)
	}
	poll() // the offset is kept: nothing is answered twice
	if len(tg.said) != 5 {
		t.Errorf("answered again: %d", len(tg.said))
	}
	tg.send(6, telegram.Message{Text: "/stop"})
	poll()
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM parent_bot_chats`).Scan(&n)
	if n != 0 || !strings.Contains(tg.last(), "/start") {
		t.Errorf("stop: %d %q", n, tg.last())
	}
}
