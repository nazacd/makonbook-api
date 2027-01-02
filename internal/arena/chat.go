package arena

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
)

// Chat (spec 32.7): the global chat, a direct chat between two friends, and a
// match's chat (its players and spectators). Channels are named for the
// reader: "global", "dm-<their id>", "match-<match id>". A spectator's message
// reaches the players only between questions, never while they answer.

// ErrTooFast: more than five messages in ten seconds.
var ErrTooFast = errors.New("arena: slow down")

const (
	chatPage  = 50
	paceCount = 5
	paceSpan  = 10 * time.Second
)

// Message is a chat message as a reader sees it.
type Message struct {
	ID        int64           `json:"id"`
	Channel   string          `json:"channel"`
	Player    *Card           `json:"player"` // null: a system card (data)
	Body      string          `json:"body"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
	EditedAt  *time.Time      `json:"edited_at"`
	Deleted   bool            `json:"deleted"`
	Mine      bool            `json:"mine"`
	// Pending: the reader's own message, still being checked; nobody else
	// sees it until it passes (spec 33).
	Pending bool `json:"pending"`
	// Removed: the reader's own message taken down, and why (a category of
	// the check); others no longer see it.
	Removed *string `json:"removed"`
}

// visible says whether others may read a message.
func visible(m arenadb.ArenaMessage) bool { return m.Review == "none" || m.Review == "ok" }

// channel is a channel as stored, and what it is.
type channel struct {
	key   string // global, dm:<lo>:<hi>, match:<uuid>
	kind  string // global, dm, match
	other int64  // dm: the other player
	match string // match: its id
}

// nameFor is a channel's name for one reader.
func (c channel) nameFor(reader int64) string {
	switch c.kind {
	case "dm":
		lo, hi := dmPair(c.key)
		if lo == reader {
			return fmt.Sprintf("dm-%d", hi)
		}
		return fmt.Sprintf("dm-%d", lo)
	case "match":
		return "match-" + c.match
	}
	return "global"
}

func dmKey(a, b int64) string {
	if a > b {
		a, b = b, a
	}
	return fmt.Sprintf("dm:%d:%d", a, b)
}

func dmPair(key string) (int64, int64) {
	parts := strings.Split(key, ":")
	if len(parts) != 3 {
		return 0, 0
	}
	a, _ := strconv.ParseInt(parts[1], 10, 64)
	b, _ := strconv.ParseInt(parts[2], 10, 64)
	return a, b
}

// resolve turns a reader's channel name into the channel, checking they may
// use it: a direct chat only between friends neither of whom blocked the
// other, a match's chat for a match that exists.
func (e *Engine) resolve(ctx context.Context, reader int64, name string) (channel, error) {
	switch {
	case name == "global":
		return channel{key: "global", kind: "global"}, nil
	case strings.HasPrefix(name, "dm-"):
		other, err := strconv.ParseInt(strings.TrimPrefix(name, "dm-"), 10, 64)
		if err != nil || other == reader || other <= 0 {
			return channel{}, ErrNotFound
		}
		ok, err := arenadb.New(e.pool).AreFriends(ctx, arenadb.AreFriendsParams{A: reader, B: other})
		if err != nil {
			return channel{}, err
		}
		blocked, err := e.blockedEitherWay(ctx, reader)
		if err != nil {
			return channel{}, err
		}
		if !ok || blocked[other] {
			return channel{}, ErrNotFriends
		}
		return channel{key: dmKey(reader, other), kind: "dm", other: other}, nil
	case strings.HasPrefix(name, "match-"):
		id := strings.TrimPrefix(name, "match-")
		uid, ok := parseUUID(id)
		if !ok {
			return channel{}, ErrNotFound
		}
		if e.get(id) == nil {
			if _, err := arenadb.New(e.pool).GetMatch(ctx, uid); errors.Is(err, pgx.ErrNoRows) {
				return channel{}, ErrNotFound
			} else if err != nil {
				return channel{}, err
			}
		}
		return channel{key: "match:" + id, kind: "match", match: id}, nil
	}
	return channel{}, ErrNotFound
}

func (e *Engine) messageOut(ctx context.Context, m arenadb.ArenaMessage, c channel, reader int64, cards map[int64]*Card) (Message, error) {
	if cards == nil {
		var err error
		if cards, err = e.cards(ctx, []int64{m.PlayerID.Int64}); err != nil {
			return Message{}, err
		}
	}
	out := Message{ID: m.ID, Channel: c.nameFor(reader), Body: m.Body, CreatedAt: m.CreatedAt.Time, Deleted: m.DeletedAt.Valid, Mine: m.PlayerID.Valid && m.PlayerID.Int64 == reader}
	switch {
	case visible(m):
	case !out.Mine:
		out.Deleted = true // gone for everyone but its writer
	case m.Review == "pending":
		out.Pending = true
	default:
		why := m.ReviewCategory.String
		if why == "" {
			why = "other"
		}
		out.Removed = &why
	}
	if m.PlayerID.Valid {
		out.Player = cards[m.PlayerID.Int64]
	}
	if len(m.Data) > 0 {
		out.Data = m.Data
	}
	if m.EditedAt.Valid {
		t := m.EditedAt.Time
		out.EditedAt = &t
	}
	if out.Deleted {
		out.Body = ""
	}
	return out, nil
}

// Messages are a channel's messages before an id (0: the newest), oldest
// first, 50 at a time; a blocked person's are left out.
func (e *Engine) Messages(ctx context.Context, reader int64, name string, before int64) ([]Message, error) {
	c, err := e.resolve(ctx, reader, name)
	if err != nil {
		return nil, err
	}
	if before <= 0 {
		before = 1 << 62
	}
	rows, err := arenadb.New(e.pool).Messages(ctx, arenadb.MessagesParams{Channel: c.key, Before: before, Reader: reader, Lim: chatPage})
	if err != nil {
		return nil, err
	}
	blocked, err := e.blockedEitherWay(ctx, reader)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, r := range rows {
		if r.PlayerID.Valid {
			ids = append(ids, r.PlayerID.Int64)
		}
	}
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.PlayerID.Valid && blocked[r.PlayerID.Int64] {
			continue
		}
		m, err := e.messageOut(ctx, r, c, reader, cards)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// Send writes a message and delivers it; with the check on, its writer sees
// it at once and everyone else once it has passed (spec 33).
func (e *Engine) Send(ctx context.Context, sender int64, name, body string) (Message, error) {
	body = strings.TrimSpace(body)
	if body == "" || len([]rune(body)) > 500 {
		return Message{}, &InvalidError{"a message of 1 to 500 characters"}
	}
	c, err := e.resolve(ctx, sender, name)
	if err != nil {
		return Message{}, err
	}
	if err := e.mayWrite(ctx, sender); err != nil {
		return Message{}, err
	}
	if err := e.demoMayWrite(ctx, sender, c); err != nil {
		return Message{}, err
	}
	q := arenadb.New(e.pool)
	n, err := q.MessagesSince(ctx, arenadb.MessagesSinceParams{PlayerID: int8Of(sender), Since: ts(e.now().Add(-paceSpan))})
	if err != nil {
		return Message{}, err
	}
	if n >= paceCount {
		return Message{}, ErrTooFast
	}
	row, err := q.InsertMessage(ctx, arenadb.InsertMessageParams{Channel: c.key, PlayerID: int8Of(sender), Body: body, Review: e.newReview()})
	if err != nil {
		return Message{}, err
	}
	if err := e.deliver(ctx, row, c); err != nil {
		return Message{}, err
	}
	e.awayMessage(ctx, row, c) // with the check on it is told once it has passed (checkLater)
	e.checkLater(row, c, false)
	return e.messageOut(ctx, row, c, sender, nil)
}

// newReview is a new or edited message's state: pending while the check is
// on, none when it is off.
func (e *Engine) newReview() string {
	if e.mod.On() {
		return "pending"
	}
	return "none"
}

// SystemMessage writes a card (no player) to the global chat: a cup's news.
func (e *Engine) SystemMessage(ctx context.Context, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	row, err := arenadb.New(e.pool).InsertMessage(ctx, arenadb.InsertMessageParams{Channel: "global", Data: b, Review: "none"})
	if err != nil {
		return err
	}
	return e.deliver(ctx, row, channel{key: "global", kind: "global"})
}

// deliver sends a message (new, edited or deleted) to whoever reads its
// channel now, except those between whom and the sender there is a block. A
// message others may not read (still checked, or taken down before they saw
// it) goes to its writer alone.
func (e *Engine) deliver(ctx context.Context, row arenadb.ArenaMessage, c channel) error {
	if !visible(row) && row.PlayerID.Valid {
		m, err := e.messageOut(ctx, row, c, row.PlayerID.Int64, nil)
		if err != nil {
			return err
		}
		e.toPlayer(row.PlayerID.Int64, event("chat", m))
		return nil
	}
	return e.deliverAll(ctx, row, c)
}

// deliverAll sends a message to everyone who reads its channel now (a
// message taken down after others saw it reaches them as deleted).
func (e *Engine) deliverAll(ctx context.Context, row arenadb.ArenaMessage, c channel) error {
	blocked := map[int64]bool{}
	cards := map[int64]*Card{}
	if row.PlayerID.Valid {
		var err error
		if blocked, err = e.blockedEitherWay(ctx, row.PlayerID.Int64); err != nil {
			return err
		}
		if cards, err = e.cards(ctx, []int64{row.PlayerID.Int64}); err != nil {
			return err
		}
	}
	sendTo := func(cn *conn) {
		if blocked[cn.player] {
			return
		}
		m, err := e.messageOut(ctx, row, c, cn.player, cards)
		if err == nil {
			cn.send(event("chat", m))
		}
	}
	switch c.kind {
	case "global":
		e.mu.Lock()
		for _, set := range e.conns {
			for cn := range set {
				sendTo(cn)
			}
		}
		e.mu.Unlock()
	case "dm":
		lo, hi := dmPair(c.key)
		e.mu.Lock()
		for _, p := range []int64{lo, hi} {
			for cn := range e.conns[p] {
				sendTo(cn)
			}
		}
		e.mu.Unlock()
	case "match":
		l := e.get(c.match)
		var players []int64
		hold := false
		if l != nil {
			l.mu.Lock()
			for _, s := range l.seats {
				if s.player != 0 {
					players = append(players, s.player)
				}
			}
			// A spectator's message waits while the players answer.
			sender := row.PlayerID.Int64
			hold = l.status == statusPlaying && l.phase == phaseQuestion && sender != l.seats[0].player && sender != l.seats[1].player
			if hold {
				l.held = append(l.held, heldMessage{row: row, c: c})
			}
			l.mu.Unlock()
		}
		e.mu.Lock()
		seen := map[*conn]bool{}
		for cn := range e.watch[c.match] {
			seen[cn] = true
			sendTo(cn)
		}
		if !hold {
			for _, p := range players {
				for cn := range e.conns[p] {
					if !seen[cn] {
						sendTo(cn)
					}
				}
			}
		}
		e.mu.Unlock()
	}
	return nil
}

type heldMessage struct {
	row arenadb.ArenaMessage
	c   channel
}

// flushHeld sends the players the spectators' messages held while they
// answered (called under the match's lock when a question closes).
func (l *live) flushHeld() {
	if len(l.held) == 0 {
		return
	}
	held := l.held
	l.held = nil
	var players []int64
	for _, s := range l.seats {
		if s.player != 0 {
			players = append(players, s.player)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(l.e.ctx), 10*time.Second)
		defer cancel()
		for _, h := range held {
			blocked, err := l.e.blockedEitherWay(ctx, h.row.PlayerID.Int64)
			if err != nil {
				continue
			}
			cards, err := l.e.cards(ctx, []int64{h.row.PlayerID.Int64})
			if err != nil {
				continue
			}
			for _, p := range players {
				if blocked[p] {
					continue
				}
				m, err := l.e.messageOut(ctx, h.row, h.c, p, cards)
				if err == nil {
					l.e.toPlayer(p, event("chat", m))
				}
			}
		}
	}()
}

// Edit changes the sender's own message (one taken down can't be); with the
// check on, the new text reaches others once it has passed.
func (e *Engine) Edit(ctx context.Context, player, id int64, body string) (Message, error) {
	body = strings.TrimSpace(body)
	if body == "" || len([]rune(body)) > 500 {
		return Message{}, &InvalidError{"a message of 1 to 500 characters"}
	}
	if err := e.mayWrite(ctx, player); err != nil {
		return Message{}, err
	}
	old, err := arenadb.New(e.pool).GetMessage(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, err
	}
	if err := e.demoMayWrite(ctx, player, channelOf(old.Channel)); err != nil {
		return Message{}, err
	}
	row, err := arenadb.New(e.pool).EditMessage(ctx, arenadb.EditMessageParams{ID: id, PlayerID: int8Of(player), Body: body, Review: e.newReview()})
	if errors.Is(err, pgx.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	if err != nil {
		return Message{}, err
	}
	c := channelOf(row.Channel)
	if err := e.deliver(ctx, row, c); err != nil {
		return Message{}, err
	}
	e.checkLater(row, c, row.Review == "pending")
	return e.messageOut(ctx, row, c, player, nil)
}

// Delete takes the sender's own message away.
func (e *Engine) Delete(ctx context.Context, player, id int64) error {
	row, err := arenadb.New(e.pool).DeleteMessage(ctx, arenadb.DeleteMessageParams{ID: id, PlayerID: int8Of(player)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return e.deliver(ctx, row, channelOf(row.Channel))
}

func channelOf(key string) channel {
	switch {
	case strings.HasPrefix(key, "dm:"):
		return channel{key: key, kind: "dm"}
	case strings.HasPrefix(key, "match:"):
		return channel{key: key, kind: "match", match: strings.TrimPrefix(key, "match:")}
	}
	return channel{key: "global", kind: "global"}
}

// ChatEntry is a channel in the reader's list: the global one, then each
// friend's (with the last message and what is unread).
type ChatEntry struct {
	Channel string   `json:"channel"`
	Player  *Card    `json:"player"` // dm: the friend
	Online  bool     `json:"online"`
	Last    *Message `json:"last"`
	Unread  int      `json:"unread"`
}

// Chats lists the global chat and a direct chat per friend.
func (e *Engine) Chats(ctx context.Context, reader int64) ([]ChatEntry, error) {
	q := arenadb.New(e.pool)
	friends, err := e.friendIDs(ctx, reader)
	if err != nil {
		return nil, err
	}
	cards, err := e.cards(ctx, friends)
	if err != nil {
		return nil, err
	}
	keys := []string{"global"}
	for _, f := range friends {
		keys = append(keys, dmKey(reader, f))
	}
	unread, err := q.Unread(ctx, arenadb.UnreadParams{PlayerID: reader, Channels: keys})
	if err != nil {
		return nil, err
	}
	un := map[string]int{}
	for _, u := range unread {
		un[u.Channel] = int(u.N)
	}
	last := map[string]arenadb.DirectChannelsRow{}
	rows, err := q.DirectChannels(ctx, arenadb.DirectChannelsParams{Who: strconv.FormatInt(reader, 10), WhoID: reader})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		last[r.Channel] = r
	}
	out := []ChatEntry{{Channel: "global"}}
	if g, err := q.LastMessage(ctx, "global"); err == nil {
		m, err := e.messageOut(ctx, g, channel{key: "global", kind: "global"}, reader, nil)
		if err == nil {
			out[0].Last = &m
		}
	}
	var dms []ChatEntry
	for _, f := range friends {
		key := dmKey(reader, f)
		ce := ChatEntry{Channel: fmt.Sprintf("dm-%d", f), Player: cards[f], Online: e.online(f), Unread: un[key]}
		if r, ok := last[key]; ok {
			m := Message{ID: r.ID, Channel: ce.Channel, Body: r.Body, CreatedAt: r.CreatedAt.Time, Mine: r.PlayerID.Int64 == reader}
			ce.Last = &m
		}
		if ce.Player != nil {
			dms = append(dms, ce)
		}
	}
	// Newest conversation first, then friends with none by name.
	sortChats(dms)
	return append(out, dms...), nil
}

func sortChats(list []ChatEntry) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && chatBefore(list[j], list[j-1]); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func chatBefore(a, b ChatEntry) bool {
	switch {
	case a.Last != nil && b.Last != nil:
		return a.Last.ID > b.Last.ID
	case a.Last != nil:
		return true
	case b.Last != nil:
		return false
	}
	return a.Player.Name < b.Player.Name
}

// MarkRead records how far the reader read a channel.
func (e *Engine) MarkRead(ctx context.Context, reader int64, name string, last int64) error {
	c, err := e.resolve(ctx, reader, name)
	if err != nil {
		return err
	}
	return arenadb.New(e.pool).MarkRead(ctx, arenadb.MarkReadParams{PlayerID: reader, Channel: c.key, LastID: last})
}
