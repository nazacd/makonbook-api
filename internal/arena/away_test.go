package arena

import (
	"context"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
)

// What a player who isn't in the Arena is told (spec 39.9): a friend request,
// a challenge, a direct message, a cup about to start; nothing while they
// have a stream open.
func TestAway(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	ida, a := w.student(t, "Aziz", "Karimov", "+998931110001")
	idb, b := w.student(t, "Bonu", "Aliyeva", "+998931110002")
	told := func(person int32, where string) int {
		t.Helper()
		return w.count(t, `SELECT count(*) FROM notifications WHERE person_kind = 'student' AND person_id = $1 AND kind = 'arena' AND `+where, person)
	}

	// A friend request: in the list, to the one asked; accepted: pushed only, to the one who asked.
	if _, err := w.e.Befriend(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if n := told(idb, `inbox AND link = '/arena/friends' AND title = 'Friend request' AND body LIKE 'Aziz%'`); n != 1 {
		t.Errorf("a friend request told %d times", n)
	}
	if err := w.e.Unfriend(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Befriend(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if n := told(idb, `title = 'Friend request'`); n != 1 {
		t.Errorf("asking again told again: %d", n)
	}
	if st, err := w.e.Befriend(ctx, b, a); err != nil || st != "friends" {
		t.Fatal(st, err)
	}
	if n := told(ida, `NOT inbox AND title = 'You’re friends now' AND body LIKE 'Bonu%'`); n != 1 {
		t.Errorf("an acceptance told %d times", n)
	}

	// A challenge: pushed only, for as long as the room lives.
	one := b
	room, err := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "blitz", BestOf: 3, Invite: &one})
	if err != nil {
		t.Fatal(err)
	}
	if n := told(idb, `NOT inbox AND link = '/arena/rooms' AND title LIKE 'Aziz% challenges you' AND body LIKE 'Math Blitz, best of 3.%' AND expires_at > now() + interval '20 minutes' AND category IS NULL`); n != 1 {
		t.Errorf("a challenge told %d times", n)
	}
	if err := w.e.CloseRoom(a, room.ID); err != nil {
		t.Fatal(err)
	}

	// A direct message: pushed only, under the chat's own category, once per pace.
	if _, err := w.e.Send(ctx, a, "dm-"+itoa(b), "Good   game!\nAgain tomorrow?"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Send(ctx, a, "dm-"+itoa(b), "Hello?"); err != nil {
		t.Fatal(err)
	}
	if n := told(idb, `NOT inbox AND category = 'arena_chat' AND body = 'Good game! Again tomorrow?' AND link = '/arena/chat/dm-`+itoa(a)+`'`); n != 1 {
		t.Errorf("a message told %d times", n)
	}
	if n := told(idb, `category = 'arena_chat'`); n != 1 {
		t.Errorf("two messages at once told %d times", n)
	}
	// The global chat tells nobody.
	before := told(idb, `true`) + told(ida, `true`)
	if _, err := w.e.Send(ctx, a, "global", "Hi all"); err != nil {
		t.Fatal(err)
	}
	if n := told(idb, `true`) + told(ida, `true`); n != before {
		t.Errorf("the global chat told someone: %d → %d", before, n)
	}

	// With a stream open, nothing: they see it there.
	cb := w.e.connect(b, "")
	w.e.now = func() time.Time { return time.Now().Add(time.Minute) } // past the pace
	if _, err := w.e.Send(ctx, a, "dm-"+itoa(b), "Are you there?"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "bullet", Invite: &one}); err != nil {
		t.Fatal(err)
	}
	if n := told(idb, `true`); n != 3 {
		t.Errorf("told while in the Arena: %d rows", n)
	}
	w.e.disconnect(cb)
	w.e.now = time.Now
}

// With the check on, a direct message is told once it has passed, and never
// when it is taken down.
func TestAwayChecked(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, a := w.student(t, "Aziz", "Karimov", "+998931110001")
	idb, b := w.student(t, "Bonu", "Aliyeva", "+998931110002")
	if _, err := w.e.Befriend(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Befriend(ctx, b, a); err != nil {
		t.Fatal(err)
	}
	w.moderate(&flagger{})
	bad, err := w.e.Send(ctx, a, "dm-"+itoa(b), "you BAD idiot")
	if err != nil {
		t.Fatal(err)
	}
	if st := w.settled(t, bad.ID); st != "removed" {
		t.Fatalf("a rude message: %s", st)
	}
	good, err := w.e.Send(ctx, a, "dm-"+itoa(b), "sorry about that")
	if err != nil {
		t.Fatal(err)
	}
	if st := w.settled(t, good.ID); st != "ok" {
		t.Fatalf("a kind message: %s", st)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && w.count(t, `SELECT count(*) FROM notifications WHERE person_id = $1 AND category = 'arena_chat'`, idb) == 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if n := w.count(t, `SELECT count(*) FROM notifications WHERE person_id = $1 AND category = 'arena_chat' AND body = 'sorry about that'`, idb); n != 1 {
		t.Errorf("a checked message told %d times", n)
	}
	if n := w.count(t, `SELECT count(*) FROM notifications WHERE person_id = $1 AND body LIKE '%BAD%'`, idb); n != 0 {
		t.Errorf("a message taken down was told")
	}
}

// A cup about to start is told to its players who are away, once; and a
// player whose match waits is told that.
func TestAwayCup(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	ids := make([]int32, 4)
	ps := make([]int64, 4)
	for i := range ps {
		ids[i], ps[i] = w.student(t, []string{"Aziz", "Bonu", "Dilnoza", "Erkin"}[i], "Karimov", "+99893111000"+itoa(int64(i)))
		w.rate(t, ps[i], 1500-10*i)
	}
	maker, err := arenadb.New(w.pool).GetPlayer(ctx, ps[0])
	if err != nil {
		t.Fatal(err)
	}
	cup, err := w.e.MakeCup(ctx, maker, CupInput{Name: "Evening Cup", Subject: "math", Format: "bullet", BestOf: 1, Size: 4, StartsAt: time.Now().Add(time.Hour), Join: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps[1:] {
		if _, err := w.e.JoinCup(ctx, p, cup.ID, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	soon := func() int {
		return w.count(t, `SELECT count(*) FROM notifications WHERE kind = 'arena' AND inbox AND title LIKE 'Evening Cup starts at %' AND link = $1`, "/arena/cups/"+cup.ID)
	}
	time.Sleep(50 * time.Millisecond)
	if n := soon(); n != 0 {
		t.Fatalf("told an hour before: %d", n)
	}
	// Nine minutes before: everyone but the one in the Arena.
	c0 := w.e.connect(ps[0], "")
	defer w.e.disconnect(c0)
	w.e.now = func() time.Time { return time.Now().Add(51 * time.Minute) }
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && soon() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := soon(); n != 3 {
		t.Fatalf("a cup starting soon told %d players", n)
	}
	if n := w.count(t, `SELECT count(*) FROM notifications WHERE person_id = $1 AND kind = 'arena'`, ids[0]); n != 0 {
		t.Errorf("told the player who is in the Arena")
	}
	// It starts: the three who are away are told their match waits.
	w.e.now = func() time.Time { return time.Now().Add(61 * time.Minute) }
	waiting := func() int {
		return w.count(t, `SELECT count(*) FROM notifications WHERE kind = 'arena' AND NOT inbox AND title = 'Your cup match is starting' AND body LIKE 'Evening Cup: you play %'`)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && waiting() < 3 {
		time.Sleep(10 * time.Millisecond)
	}
	if n := waiting(); n != 3 {
		t.Errorf("a waiting cup match told %d players", n)
	}
}
