package arena

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/push"
)

// Telling a player who isn't in the Arena (spec 39.9). Whoever has a stream
// open sees a friend request, a challenge or a message there and then; the
// rest hear of it on their phone. Each is a row for the pusher (internal/
// push), written only when the player has no stream open, so a web tab with
// the Arena open holds the phone's notification back. In the quiet hours the
// pusher drops what belongs to the moment (the Arena's two categories), and
// a person can switch each category off.

// cupSoon is how long before a cup's start its players are told.
const cupSoon = 10 * time.Minute

// dmPace: one notification per conversation and direction in this long.
const dmPace = 30 * time.Second

// away writes a notice for a player who isn't here. A failure is logged and
// nothing else: the Arena never waits for a notification.
func (e *Engine) away(ctx context.Context, player int64, n push.Notice) {
	if e.online(player) {
		return
	}
	kind, id := e.person(ctx, player)
	if kind == "" {
		return
	}
	n.PersonKind, n.PersonID, n.Kind = kind, id, "arena"
	if _, err := push.Notify(ctx, e.pool, n); err != nil {
		e.log.Error("arena: tell a player who is away", "err", err)
	}
}

// nameOf is a player's name as others see it.
func (e *Engine) nameOf(ctx context.Context, player int64) string {
	cards, err := e.cards(ctx, []int64{player})
	if err != nil || cards[player] == nil {
		return "Someone"
	}
	return cards[player].Name
}

// awayFriend: from asked to to be friends, or (accepted) took their request.
// A request stays in the list; an acceptance is only pushed.
func (e *Engine) awayFriend(ctx context.Context, from, to int64, accepted bool) {
	name := e.nameOf(ctx, from)
	n := push.Notice{
		Title: "Friend request", Body: name + " wants to be friends in the Arena.", Link: "/arena/friends",
		Dedup: fmt.Sprintf("arena-friend:%d:%d", from, to), Collapse: fmt.Sprintf("arena-friend:%d", from), Expires: e.now().Add(7 * 24 * time.Hour),
	}
	if accepted {
		n.Title, n.Body = "You’re friends now", name+" accepted your friend request."
		n.Dedup, n.PushOnly, n.Expires = fmt.Sprintf("arena-friends:%d:%d", from, to), true, e.now().Add(24*time.Hour)
	}
	e.away(ctx, to, n)
}

// awayChallenge: a room opened for one player. Worth knowing while the room
// lives; a new challenge from the same host takes the old one's place.
func (e *Engine) awayChallenge(ctx context.Context, r Room) {
	if r.Invited == nil || r.Host == nil {
		return
	}
	e.away(ctx, r.Invited.ID, push.Notice{
		Title: r.Host.Name + " challenges you", Body: settingsText(r) + ". Open the Arena to answer.", Link: "/arena/rooms",
		PushOnly: true, Collapse: fmt.Sprintf("arena-challenge:%d", r.Host.ID), Dedup: "arena-challenge:" + r.ID, Expires: r.ExpiresAt,
	})
}

// settingsText is a room's settings in words: "Math Blitz, best of 3".
func settingsText(r Room) string {
	what := subjectName(r.Subject) + " " + strings.ToUpper(r.Format[:1]) + r.Format[1:]
	if r.Format == "custom" {
		what = fmt.Sprintf("%s, %d questions of %d s", subjectName(r.Subject), r.Questions, r.Seconds)
	}
	if r.BestOf == 3 {
		what += ", best of 3"
	}
	return what
}

// awayMessage: a direct message others may read now (new, and past the
// check when that is on). Never the global chat or a match's; one per
// conversation and direction in dmPace, the latest replacing the one before
// on the phone.
func (e *Engine) awayMessage(ctx context.Context, row arenadb.ArenaMessage, c channel) {
	if c.kind != "dm" || !row.PlayerID.Valid || !visible(row) || row.DeletedAt.Valid {
		return
	}
	from := row.PlayerID.Int64
	lo, hi := dmPair(c.key)
	to := lo
	if to == from {
		to = hi
	}
	body := []rune(strings.Join(strings.Fields(row.Body), " "))
	if len(body) > 140 {
		body = append(body[:139], '…')
	}
	e.away(ctx, to, push.Notice{
		Title: e.nameOf(ctx, from), Body: string(body), Link: fmt.Sprintf("/arena/chat/dm-%d", from), Category: push.CatArenaChat,
		PushOnly: true, Collapse: fmt.Sprintf("arena-dm:%d", from), Dedup: fmt.Sprintf("arena-dm:%d:%d:%d", from, to, e.now().Unix()/int64(dmPace/time.Second)),
		Expires: e.now().Add(12 * time.Hour),
	})
}

// awayCupsSoon tells the players of each cup that starts within cupSoon,
// once a cup (under cupMu; the dedup key holds across a restart). Kept in
// the list: it says when to be there.
func (e *Engine) awayCupsSoon(ctx context.Context, q *arenadb.Queries) {
	now := e.now()
	cups, err := q.CupsSoon(ctx, arenadb.CupsSoonParams{Now: ts(now), Until: ts(now.Add(cupSoon))})
	if err != nil {
		if ctx.Err() == nil {
			e.log.Error("arena: cups starting soon", "err", err)
		}
		return
	}
	if e.cupTold == nil {
		e.cupTold = map[string]bool{}
	}
	for _, c := range cups {
		id := uuidString(c.ID)
		if e.cupTold[id] {
			continue
		}
		e.cupTold[id] = true
		members, err := q.CupPlayers(ctx, c.ID)
		if err != nil {
			e.log.Error("arena: a cup's players", "cup", id, "err", err)
			continue
		}
		at := e.local(c.StartsAt.Time).Format("15:04")
		for _, m := range members {
			e.away(ctx, m.PlayerID, push.Notice{
				Title: c.Name + " starts at " + at, Body: "Be in the Arena when it starts: a match you miss is lost.", Link: "/arena/cups/" + id,
				Dedup: fmt.Sprintf("arena-cup-soon:%s:%d", id, m.PlayerID), Expires: c.StartsAt.Time.Add(e.t.CupGrace),
			})
		}
	}
}

// awayCupTie: a player's cup match waits for them (they have the grace to
// turn up). Told once a tie.
func (e *Engine) awayCupTie(ctx context.Context, c arenadb.ArenaCup, t *arenadb.ArenaCupTie, player, other int64) {
	key := fmt.Sprintf("tie:%d:%d", t.ID, player)
	if e.cupTold == nil {
		e.cupTold = map[string]bool{}
	}
	if e.cupTold[key] {
		return // asked every tick of the grace (under cupMu)
	}
	e.cupTold[key] = true
	e.away(ctx, player, push.Notice{
		Title: "Your cup match is starting", Body: fmt.Sprintf("%s: you play %s. Open the Arena now, or the match is lost.", c.Name, e.nameOf(ctx, other)),
		Link: "/arena/cups/" + uuidString(c.ID), PushOnly: true, Collapse: "arena-cup:" + uuidString(c.ID),
		Dedup: fmt.Sprintf("arena-cup-tie:%d:%d", t.ID, player), Expires: c.RoundAt.Time.Add(e.t.CupGrace + time.Minute),
	})
}
