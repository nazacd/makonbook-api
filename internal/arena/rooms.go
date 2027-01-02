package arena

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
)

// Rooms (spec 32.6): Play a friend. A host opens a room with the match's
// settings; it is joined with its code, or listed among the open rooms, or
// addressed to one player (a challenge, which their "who can challenge you"
// allows or not). Joining starts a friendly match at once. Rooms live in
// the engine's memory like the queue: a restart closes them.

const (
	roomLife     = 30 * time.Minute
	roomHostGone = time.Minute // a room whose host has had no stream this long closes
	codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
)

// ErrNoRoom: no room by that code, or not one the reader may join.
var ErrNoRoom = errors.New("arena: no such room")

// RoomInput is a room to open: a match's settings, whether it's listed, and
// whom it challenges (none: anyone with the code).
type RoomInput struct {
	Subject   string   `json:"subject"`
	Format    string   `json:"format"`
	Questions int      `json:"questions"`
	Seconds   int      `json:"seconds"`
	BestOf    int      `json:"best_of"`
	Topics    []string `json:"topics"`
	Open      bool     `json:"open"`
	Invite    *int64   `json:"invite"`
}

type room struct {
	id, code string
	host     int64
	invited  int64
	spec     MatchSpec
	open     bool
	demo     bool // a demo account's: only the others see it or come in
	created  time.Time
}

// Room is a room as the API shows it.
type Room struct {
	ID        string    `json:"id"`
	Code      string    `json:"code"`
	Host      *Card     `json:"host"`
	Invited   *Card     `json:"invited"`
	Subject   string    `json:"subject"`
	Format    string    `json:"format"`
	Questions int       `json:"questions"`
	Seconds   int       `json:"seconds"`
	BestOf    int       `json:"best_of"`
	Topics    []string  `json:"topics"`
	Open      bool      `json:"open"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

func newCode() string {
	b := make([]byte, 6)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(codeAlphabet))))
		b[i] = codeAlphabet[n.Int64()]
	}
	return string(b)
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	var u pgtype.UUID
	copy(u.Bytes[:], b)
	u.Bytes[6] = (u.Bytes[6] & 0x0f) | 0x40
	u.Bytes[8] = (u.Bytes[8] & 0x3f) | 0x80
	u.Valid = true
	return uuidString(u)
}

func (e *Engine) roomOut(ctx context.Context, r *room) (Room, error) {
	ids := []int64{r.host}
	if r.invited != 0 {
		ids = append(ids, r.invited)
	}
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return Room{}, err
	}
	s := r.spec
	return Room{
		ID: r.id, Code: r.code, Host: cards[r.host], Invited: cards[r.invited], Subject: s.Subject, Format: s.Format, Questions: s.Questions,
		Seconds: s.Seconds, BestOf: s.BestOf, Topics: s.Topics, Open: r.open, CreatedAt: r.created, ExpiresAt: r.created.Add(roomLife),
	}, nil
}

// OpenRoom opens a room (closing the host's previous one); with Invite it
// is a challenge to that player.
func (e *Engine) OpenRoom(ctx context.Context, host int64, in RoomInput) (Room, error) {
	spec := MatchSpec{Subject: in.Subject, Format: in.Format, Questions: in.Questions, Seconds: in.Seconds, BestOf: in.BestOf, Topics: in.Topics, Kind: KindFriendly}
	if spec.BestOf == 0 {
		spec.BestOf = 1
	}
	if spec.Topics == nil {
		spec.Topics = []string{}
	}
	if err := spec.check(); err != nil {
		return Room{}, err
	}
	if m := e.matchOf(host); m != "" {
		return Room{}, &InMatchError{MatchID: m}
	}
	me, err := arenadb.New(e.pool).GetPlayer(ctx, host)
	if err != nil {
		return Room{}, err
	}
	r := &room{id: newID(), code: newCode(), host: host, spec: spec, open: in.Open && in.Invite == nil, demo: isDemo(me), created: e.now()}
	if in.Invite != nil {
		other := *in.Invite
		if other == host {
			return Room{}, ErrSelf
		}
		if err := e.exists(ctx, other); err != nil {
			return Room{}, err
		}
		ok, err := e.mayChallenge(ctx, host, other)
		if err != nil {
			return Room{}, err
		}
		if !ok {
			return Room{}, ErrNotAccepting
		}
		r.invited = other
	}
	var closed []*room
	e.mu.Lock()
	for id, old := range e.rooms {
		if old.host == host {
			closed = append(closed, old)
			delete(e.rooms, id)
		}
	}
	for e.roomByCode(r.code) != nil {
		r.code = newCode()
	}
	e.rooms[r.id] = r
	e.mu.Unlock()
	for _, old := range closed {
		if old.invited != 0 {
			e.toPlayer(old.invited, event("challenge", map[string]any{"room_id": old.id, "closed": true}))
		}
	}
	out, err := e.roomOut(ctx, r)
	if err != nil {
		return Room{}, err
	}
	if r.invited != 0 {
		e.toPlayer(r.invited, event("challenge", map[string]any{"room": out}))
		e.awayChallenge(ctx, out)
	}
	return out, nil
}

// roomByCode finds a room (under e.mu).
func (e *Engine) roomByCode(code string) *room {
	for _, r := range e.rooms {
		if r.code == code {
			return r
		}
	}
	return nil
}

// Rooms is GET /v1/arena/rooms: the reader's own room, the open ones and the
// challenges addressed to them.
type Rooms struct {
	Mine    *Room  `json:"mine"`
	Open    []Room `json:"open"`
	Invites []Room `json:"invites"`
}

func (e *Engine) Rooms(ctx context.Context, viewer int64) (Rooms, error) {
	blocked, err := e.blockedEitherWay(ctx, viewer)
	if err != nil {
		return Rooms{}, err
	}
	me, err := arenadb.New(e.pool).GetPlayer(ctx, viewer)
	if err != nil {
		return Rooms{}, err
	}
	e.mu.Lock()
	list := make([]*room, 0, len(e.rooms))
	for _, r := range e.rooms {
		list = append(list, r)
	}
	e.mu.Unlock()
	slices.SortFunc(list, func(a, b *room) int { return b.created.Compare(a.created) })
	out := Rooms{Open: []Room{}, Invites: []Room{}}
	for _, r := range list {
		switch {
		case r.host == viewer:
			ro, err := e.roomOut(ctx, r)
			if err != nil {
				return Rooms{}, err
			}
			out.Mine = &ro
		case r.invited == viewer && !blocked[r.host]:
			ro, err := e.roomOut(ctx, r)
			if err != nil {
				return Rooms{}, err
			}
			out.Invites = append(out.Invites, ro)
		case r.open && r.invited == 0 && r.demo == isDemo(me) && !blocked[r.host] && len(out.Open) < 50:
			ro, err := e.roomOut(ctx, r)
			if err != nil {
				return Rooms{}, err
			}
			out.Open = append(out.Open, ro)
		}
	}
	return out, nil
}

// JoinRoom joins a room by its code: a friendly match between the host and
// the reader starts at once.
func (e *Engine) JoinRoom(ctx context.Context, player int64, code string) (MatchView, error) {
	e.mu.Lock()
	r := e.roomByCode(code)
	e.mu.Unlock()
	if r == nil || r.host == player || (r.invited != 0 && r.invited != player) {
		return MatchView{}, ErrNoRoom
	}
	blocked, err := e.blockedEitherWay(ctx, player)
	if err != nil {
		return MatchView{}, err
	}
	if blocked[r.host] {
		return MatchView{}, ErrNoRoom
	}
	q := arenadb.New(e.pool)
	host, err := q.GetPlayer(ctx, r.host)
	if err != nil {
		return MatchView{}, err
	}
	me, err := q.GetPlayer(ctx, player)
	if err != nil {
		return MatchView{}, err
	}
	if isDemo(host) != isDemo(me) {
		return MatchView{}, ErrDemo
	}
	e.mu.Lock()
	if e.rooms[r.id] != r {
		e.mu.Unlock()
		return MatchView{}, ErrNoRoom // taken meanwhile
	}
	delete(e.rooms, r.id)
	e.mu.Unlock()
	spec := r.spec
	spec.Public = host.ShowLive && me.ShowLive && !r.demo
	spec.Seats = [2]SeatSpec{{Player: r.host}, {Player: player}}
	l, err := e.Start(ctx, spec)
	if err != nil {
		var inMatch *InMatchError
		if !errors.As(err, &inMatch) && !errors.Is(err, ErrNoQuestions) {
			return MatchView{}, err
		}
		// The room stays for someone else (or later).
		e.mu.Lock()
		e.rooms[r.id] = r
		e.mu.Unlock()
		return MatchView{}, err
	}
	e.toPlayer(r.host, event("room", map[string]any{"room_id": r.id, "match_id": l.id}))
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.view(2), nil
}

// CloseRoom: the host closes their room, or the one challenged declines.
func (e *Engine) CloseRoom(player int64, id string) error {
	e.mu.Lock()
	r := e.rooms[id]
	if r == nil || (r.host != player && r.invited != player) {
		e.mu.Unlock()
		return ErrNoRoom
	}
	delete(e.rooms, id)
	e.mu.Unlock()
	if player == r.host && r.invited != 0 {
		e.toPlayer(r.invited, event("challenge", map[string]any{"room_id": id, "closed": true}))
	}
	if player == r.invited {
		e.toPlayer(r.host, event("room", map[string]any{"room_id": id, "declined": true}))
	}
	return nil
}

// dropInvites closes the rooms between two players (one blocked the other).
func (e *Engine) dropInvites(a, b int64) {
	e.mu.Lock()
	var closed []*room
	for id, r := range e.rooms {
		if (r.host == a && r.invited == b) || (r.host == b && r.invited == a) {
			closed = append(closed, r)
			delete(e.rooms, id)
		}
	}
	e.mu.Unlock()
	for _, r := range closed {
		e.toPlayer(r.invited, event("challenge", map[string]any{"room_id": r.id, "closed": true}))
	}
}

// expireRooms closes rooms past their life, and those whose host left.
func (e *Engine) expireRooms() {
	now := e.now()
	var closed []*room
	e.mu.Lock()
	for id, r := range e.rooms {
		gone, isGone := e.gone[r.host]
		if now.Sub(r.created) > roomLife || (isGone && now.Sub(gone) > roomHostGone && len(e.conns[r.host]) == 0) {
			closed = append(closed, r)
			delete(e.rooms, id)
		}
	}
	e.mu.Unlock()
	for _, r := range closed {
		e.toPlayer(r.host, event("room", map[string]any{"room_id": r.id, "expired": true}))
		if r.invited != 0 {
			e.toPlayer(r.invited, event("challenge", map[string]any{"room_id": r.id, "closed": true}))
		}
	}
}

func int8Of(n int64) pgtype.Int8 { return pgtype.Int8{Int64: n, Valid: n != 0} }
