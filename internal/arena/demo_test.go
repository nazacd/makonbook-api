package arena

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/people"
)

// demoPlayer is one of the demo's made-up students (internal/demo).
func (w *world) demoPlayer(t *testing.T, id int32, first string) int64 {
	t.Helper()
	if _, err := w.pool.Exec(context.Background(), `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, hh_status_id, office_ids, activated_at)
		VALUES ($1, $1, $2, 'Demo', '', 2, '{}', now())`, id, first); err != nil {
		t.Fatal(err)
	}
	p, err := w.e.Player(context.Background(), people.KindStudent, id)
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

// A demo account's sign-in is known to many: it plays bots and the other
// demo accounts, and no message, request, room or cup of it reaches a real
// player, or the other way round.
func TestDemoAccountsApart(t *testing.T) {
	w := newWorld(t)
	w.e.t.Countdown = time.Hour
	ctx := context.Background()
	_, ali := w.student(t, "Ali", "Valiyev", "+998935553011")
	d1, d2 := w.demoPlayer(t, -1, "One"), w.demoPlayer(t, -2, "Two")

	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, ErrDemo) {
			t.Errorf("%s: %v, want ErrDemo", what, err)
		}
	}
	_, err := w.e.Befriend(ctx, d1, ali)
	refused("a demo account asks a real player", err)
	_, err = w.e.Befriend(ctx, ali, d1)
	refused("a real player asks a demo account", err)
	if _, err := w.e.OpenRoom(ctx, d1, RoomInput{Subject: "math", Format: "blitz", Invite: &ali}); !errors.Is(err, ErrNotAccepting) {
		t.Errorf("a demo account challenges a real player: %v", err)
	}
	if _, err := w.e.OpenRoom(ctx, ali, RoomInput{Subject: "math", Format: "blitz", Invite: &d1}); !errors.Is(err, ErrNotAccepting) {
		t.Errorf("a real player challenges a demo account: %v", err)
	}
	_, err = w.e.Send(ctx, d1, "global", "hello")
	refused("the global chat", err)
	if _, err := w.pool.Exec(ctx, `INSERT INTO arena_messages (channel, player_id, body) VALUES ('global', $1, 'old')`, d1); err != nil {
		t.Fatal(err)
	}
	var old int64
	if err := w.pool.QueryRow(ctx, `SELECT id FROM arena_messages WHERE player_id = $1`, d1).Scan(&old); err != nil {
		t.Fatal(err)
	}
	_, err = w.e.Edit(ctx, d1, old, "changed")
	refused("editing an old message there", err)

	// Rooms: neither sees nor joins the other's.
	room, err := w.e.OpenRoom(ctx, d1, RoomInput{Subject: "math", Format: "blitz", Open: true})
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := w.e.Rooms(ctx, ali); len(r.Open) != 0 {
		t.Error("a real player sees a demo account's room")
	}
	_, err = w.e.JoinRoom(ctx, ali, room.Code)
	refused("a real player joins it by its code", err)
	if r, _ := w.e.Rooms(ctx, d2); len(r.Open) != 1 {
		t.Error("the other demo account doesn't see it")
	}

	// Search and the board.
	if hits, _ := w.e.Search(ctx, ali, "Demo"); len(hits) != 0 {
		t.Error("a real player finds a demo account")
	}
	if hits, _ := w.e.Search(ctx, d1, "Ali"); len(hits) != 0 {
		t.Error("a demo account finds a real player")
	}
	if hits, _ := w.e.Search(ctx, d1, "Two"); len(hits) != 1 {
		t.Error("a demo account doesn't find another")
	}

	// Cups.
	_, err = w.e.MakeCup(ctx, w.player(t, d1), CupInput{Name: "Demo cup", Subject: "math", Format: "blitz", BestOf: 1, Size: 4, StartsAt: w.e.now().Add(time.Hour)})
	refused("a cup", err)

	// The queue: the demo account waits for another one, however long a real
	// player with the same wish waits beside it.
	in := QueueInput{Subject: "math", Format: "bullet", BestOf: 1, Topics: []string{}}
	w.e.joinQueue(ali, in, 1000, nil, true, false)
	w.e.joinQueue(d1, in, 1000, nil, true, true)
	w.e.matchmake()
	if w.e.matchOf(ali) != "" || w.e.matchOf(d1) != "" {
		t.Fatal("the queue paired a demo account with a real player")
	}
	w.e.joinQueue(d2, in, 1000, nil, true, true)
	deadline := time.Now().Add(3 * time.Second)
	for w.e.matchOf(d1) == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	m := w.e.matchOf(d1)
	if m == "" || w.e.matchOf(d2) != m {
		t.Fatal("two demo accounts didn't meet")
	}
	if w.e.get(m).public {
		t.Error("a demo match is on Live")
	}
	// They write in their own match, and to each other once friends.
	if _, err := w.e.Send(ctx, d1, "match-"+m, "good luck"); err != nil {
		t.Errorf("their own match's chat: %v", err)
	}
	if rel, err := w.e.Befriend(ctx, d1, d2); err != nil || rel != "requested" {
		t.Errorf("demo to demo: %q %v", rel, err)
	}
	if rel, err := w.e.Befriend(ctx, d2, d1); err != nil || rel != "friends" {
		t.Errorf("accepted: %q %v", rel, err)
	}
	if _, err := w.e.Send(ctx, d1, "dm-"+itoa(d2), "hi"); err != nil {
		t.Errorf("a direct message between them: %v", err)
	}
}
