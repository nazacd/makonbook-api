package arena

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// drain reads what a stream got until it is quiet for a moment.
func drain(c *conn) []string {
	var out []string
	for {
		select {
		case b := <-c.ch:
			out = append(out, string(b))
		case <-time.After(60 * time.Millisecond):
			return out
		}
	}
}

func has(events []string, kind, text string) bool {
	for _, e := range events {
		if strings.HasPrefix(e, "event: "+kind+"\n") && strings.Contains(e, text) {
			return true
		}
	}
	return false
}

// Friends: a request, its acceptance, the list; a block ends it and stops a
// new request; unblocking allows one again.
func TestFriendsAndBlocks(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, a := w.student(t, "Ali", "Valiyev", "+998935552001")
	_, b := w.student(t, "Bek", "Nazarov", "+998935552002")
	cb := w.e.connect(b, "")
	defer w.e.disconnect(cb)
	if _, err := w.e.Befriend(ctx, a, a); !errors.Is(err, ErrSelf) {
		t.Errorf("befriend yourself: %v", err)
	}
	if rel, err := w.e.Befriend(ctx, a, b); err != nil || rel != "requested" {
		t.Fatalf("request: %s %v", rel, err)
	}
	if !has(drain(cb), "friends", "{}") {
		t.Error("b wasn't told of the request")
	}
	list, _ := w.e.Friends(ctx, b)
	if len(list.Incoming) != 1 || list.Incoming[0].ID != a || len(list.Friends) != 0 {
		t.Errorf("b's list: %+v", list)
	}
	if rel, err := w.e.Befriend(ctx, b, a); err != nil || rel != "friends" {
		t.Fatalf("accept: %s %v", rel, err)
	}
	list, _ = w.e.Friends(ctx, a)
	if len(list.Friends) != 1 || list.Friends[0].Player.ID != b || !list.Friends[0].Online || list.Friends[0].Ratings["math"] != 1000 {
		t.Errorf("a's friends: %+v", list)
	}
	if ids, _ := w.e.friendIDs(ctx, a); len(ids) != 1 || ids[0] != b {
		t.Errorf("friend ids: %v", ids)
	}
	pr, _ := w.e.Profile(ctx, a, b)
	if pr.Relation != "friends" || !pr.CanChallenge || pr.Blocked || !pr.Online {
		t.Errorf("profile relation: %+v", pr)
	}
	if err := w.e.Block(ctx, b, a); err != nil {
		t.Fatal(err)
	}
	if list, _ := w.e.Friends(ctx, a); len(list.Friends) != 0 {
		t.Error("a block left the friendship")
	}
	if _, err := w.e.Befriend(ctx, a, b); !errors.Is(err, ErrBlocked) {
		t.Errorf("a request after a block: %v", err)
	}
	if hits, _ := w.e.Search(ctx, a, "bek"); len(hits) != 0 {
		t.Error("search shows someone who blocked you")
	}
	if pr, _ := w.e.Profile(ctx, b, a); !pr.Blocked || pr.CanChallenge {
		t.Errorf("the blocker's view: %+v", pr)
	}
	if err := w.e.Unblock(ctx, b, a); err != nil {
		t.Fatal(err)
	}
	if hits, _ := w.e.Search(ctx, a, "Naz"); len(hits) != 1 || hits[0].Player.ID != b || hits[0].Relation != "none" {
		t.Errorf("search: %+v", hits)
	}
	if hits, _ := w.e.Search(ctx, a, "b"); len(hits) != 0 {
		t.Error("a one-letter search")
	}
	if err := w.e.Unfriend(ctx, a, b); err != nil {
		t.Fatal(err)
	}
}

// Rooms: a code joins a friendly match; an open room is listed; a challenge
// follows the other's setting; the host's room closes when they open another.
func TestRooms(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, a := w.student(t, "Ali", "Valiyev", "+998935552011")
	_, b := w.student(t, "Bek", "Nazarov", "+998935552012")
	_, c := w.student(t, "Cho", "Lee", "+998935552013")
	ca := w.e.connect(a, "")
	defer w.e.disconnect(ca)
	cc := w.e.connect(c, "")
	defer w.e.disconnect(cc)
	r1, err := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "custom", Questions: 2, Seconds: 20, Open: true})
	if err != nil || len(r1.Code) != 6 || r1.Host.ID != a {
		t.Fatalf("open: %+v %v", r1, err)
	}
	if rooms, _ := w.e.Rooms(ctx, b); len(rooms.Open) != 1 || rooms.Mine != nil {
		t.Errorf("b sees the open room: %+v", rooms)
	}
	if _, err := w.e.JoinRoom(ctx, a, r1.Code); !errors.Is(err, ErrNoRoom) {
		t.Errorf("the host joins their own room: %v", err)
	}
	if _, err := w.e.JoinRoom(ctx, b, "NOPE00"); !errors.Is(err, ErrNoRoom) {
		t.Errorf("a wrong code: %v", err)
	}
	v, err := w.e.JoinRoom(ctx, b, strings.ToUpper(r1.Code))
	if err != nil || v.Kind != KindFriendly || v.You != 2 || v.Questions != 2 || v.Seconds != 20 {
		t.Fatalf("join: %+v %v", v, err)
	}
	if !has(drain(ca), "room", v.ID) {
		t.Error("the host wasn't told the match began")
	}
	if rooms, _ := w.e.Rooms(ctx, c); len(rooms.Open) != 0 {
		t.Error("a joined room is still listed")
	}
	if _, err := w.e.Resign(a, v.ID); err != nil {
		t.Fatal(err)
	}

	// Challenges.
	if _, err := w.e.SaveSettings(ctx, c, Settings{Challenge: "nobody", ShowLive: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "blitz", Invite: &c}); !errors.Is(err, ErrNotAccepting) {
		t.Errorf("challenging someone who takes none: %v", err)
	}
	if _, err := w.e.SaveSettings(ctx, c, Settings{Challenge: "friends", ShowLive: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "blitz", Invite: &c}); !errors.Is(err, ErrNotAccepting) {
		t.Errorf("challenging a stranger who takes friends only: %v", err)
	}
	_, _ = w.e.Befriend(ctx, a, c)
	_, _ = w.e.Befriend(ctx, c, a)
	ch, err := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "blitz", Invite: &c, Open: true})
	if err != nil || ch.Invited == nil || ch.Invited.ID != c || ch.Open {
		t.Fatalf("a challenge to a friend: %+v %v", ch, err)
	}
	if !has(drain(cc), "challenge", ch.Code) {
		t.Error("the friend wasn't told of the challenge")
	}
	if rooms, _ := w.e.Rooms(ctx, b); len(rooms.Open) != 0 {
		t.Error("a challenge is listed as an open room")
	}
	if _, err := w.e.JoinRoom(ctx, b, ch.Code); !errors.Is(err, ErrNoRoom) {
		t.Error("someone else took a challenge")
	}
	if rooms, _ := w.e.Rooms(ctx, c); len(rooms.Invites) != 1 {
		t.Errorf("c's invites: %+v", rooms)
	}
	if err := w.e.CloseRoom(c, ch.ID); err != nil {
		t.Fatal(err)
	}
	if !has(drain(ca), "room", `"declined":true`) {
		t.Error("the host wasn't told it was declined")
	}
	// A new room replaces the host's last one.
	first, _ := w.e.OpenRoom(ctx, a, RoomInput{Subject: "english", Format: "rapid"})
	second, _ := w.e.OpenRoom(ctx, a, RoomInput{Subject: "math", Format: "rapid"})
	if _, err := w.e.JoinRoom(ctx, b, first.Code); !errors.Is(err, ErrNoRoom) || second.Code == "" {
		t.Error("an old room stayed open")
	}
}

// Chats: the global one, direct ones between friends only, the pace limit,
// edits and deletes of one's own, a block hiding messages; a match's chat
// holds a spectator's message while the players answer.
func TestChat(t *testing.T) {
	w := newWorld(t)
	w.e.t.Countdown = time.Hour // the match stays in its first phase until moved on
	ctx := context.Background()
	_, a := w.student(t, "Ali", "Valiyev", "+998935552021")
	_, b := w.student(t, "Bek", "Nazarov", "+998935552022")
	_, c := w.student(t, "Cho", "Lee", "+998935552023")
	_, d := w.student(t, "Dil", "Saidova", "+998935552024")
	ca, cb := w.e.connect(a, ""), w.e.connect(b, "")
	defer w.e.disconnect(ca)
	defer w.e.disconnect(cb)
	m, err := w.e.Send(ctx, a, "global", "  hello all  ")
	if err != nil || m.Body != "hello all" || !m.Mine || m.Player.ID != a {
		t.Fatalf("send: %+v %v", m, err)
	}
	if !has(drain(cb), "chat", "hello all") {
		t.Error("b didn't get the global message")
	}
	if _, err := w.e.Send(ctx, a, "global", "   "); err == nil {
		t.Error("an empty message")
	}
	if _, err := w.e.Send(ctx, a, "dm-"+itoa(b), "hi"); !errors.Is(err, ErrNotFriends) {
		t.Errorf("a direct message to a stranger: %v", err)
	}
	_, _ = w.e.Befriend(ctx, a, b)
	_, _ = w.e.Befriend(ctx, b, a)
	dm, err := w.e.Send(ctx, a, "dm-"+itoa(b), "just you")
	if err != nil || dm.Channel != "dm-"+itoa(b) {
		t.Fatalf("dm: %+v %v", dm, err)
	}
	got := drain(cb)
	if !has(got, "chat", `"channel":"dm-`+itoa(a)+`"`) {
		t.Errorf("b got the dm under the wrong name: %v", got)
	}
	chats, err := w.e.Chats(ctx, b)
	if err != nil || len(chats) != 2 || chats[1].Unread != 1 || chats[1].Last == nil || chats[0].Last == nil {
		t.Fatalf("b's chats: %+v %v", chats, err)
	}
	if err := w.e.MarkRead(ctx, b, "dm-"+itoa(a), dm.ID); err != nil {
		t.Fatal(err)
	}
	if chats, _ := w.e.Chats(ctx, b); chats[1].Unread != 0 {
		t.Error("read, but still unread")
	}
	if _, err := w.e.Edit(ctx, b, m.ID, "not mine"); !errors.Is(err, ErrNotFound) {
		t.Error("edited someone else's message")
	}
	if e, err := w.e.Edit(ctx, a, m.ID, "hello everyone"); err != nil || e.EditedAt == nil {
		t.Errorf("edit: %+v %v", e, err)
	}
	if err := w.e.Delete(ctx, a, dm.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := w.e.Messages(ctx, b, "dm-"+itoa(a), 0); len(list) != 0 {
		t.Error("a deleted message is listed")
	}
	// The pace limit: five in ten seconds.
	for range 3 {
		if _, err := w.e.Send(ctx, a, "global", "again"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.e.Send(ctx, a, "global", "too many"); !errors.Is(err, ErrTooFast) {
		t.Errorf("past the pace: %v", err)
	}
	// A block hides a's messages from b.
	if err := w.e.Block(ctx, b, a); err != nil {
		t.Fatal(err)
	}
	if list, _ := w.e.Messages(ctx, b, "global", 0); len(list) != 0 {
		t.Errorf("b sees the blocked one's messages: %d", len(list))
	}
	if list, _ := w.e.Messages(ctx, c, "global", 0); len(list) != 4 {
		t.Errorf("c sees %d global messages, want 4", len(list))
	}

	// A match's chat: b plays c; a spectator's message waits for the reveal.
	_ = w.e.Unblock(ctx, b, a)
	l, err := w.e.Start(ctx, MatchSpec{Subject: "math", Format: "rapid", BestOf: 1, Kind: KindCasual, Public: true, Seats: [2]SeatSpec{{Player: b}, {Player: c}}})
	if err != nil {
		t.Fatal(err)
	}
	watcher := w.e.connect(d, l.id)
	defer w.e.disconnect(watcher)
	drain(cb)
	drain(watcher)
	l.mu.Lock()
	l.openQuestion()
	l.mu.Unlock()
	drain(cb)
	if _, err := w.e.Send(ctx, d, "match-"+l.id, "go B"); err != nil {
		t.Fatal(err)
	}
	if has(drain(cb), "chat", "go B") {
		t.Error("a player got a spectator's message while answering")
	}
	if !has(drain(watcher), "chat", "go B") {
		t.Error("the spectator didn't see their own message")
	}
	if _, err := w.e.Answer(b, l.id, 1, 0, "B"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Answer(c, l.id, 1, 0, "A"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if !has(drain(cb), "chat", "go B") {
		t.Error("the held message didn't come at the reveal")
	}
	if live := w.e.Live(nil); len(live) != 1 || live[0].ID != l.id || live[0].Spectators != 1 {
		t.Errorf("live: %+v", live)
	}
	if live := w.e.Live(map[int64]bool{b: true}); len(live) != 0 {
		t.Error("a blocked player's match is listed")
	}
	if err := w.e.Report(ctx, a, ReportInput{Kind: "message", Target: itoa(m.ID), Reason: "rude"}); err != nil {
		t.Fatal(err)
	}
	if err := w.e.Report(ctx, a, ReportInput{Kind: "message", Target: "1", Reason: "boring"}); err == nil {
		t.Error("a report with no known reason")
	}
	if n := w.count(t, `SELECT count(*) FROM arena_reports`); n != 1 {
		t.Errorf("%d reports", n)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
