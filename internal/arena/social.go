package arena

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
)

// Friends, blocks, search and reports (spec 32.6).

// Errors of the social side.
var (
	ErrSelf         = errors.New("arena: that's you")
	ErrBlocked      = errors.New("arena: one of you blocked the other")
	ErrNotFriends   = errors.New("arena: direct messages are between friends")
	ErrNotAccepting = errors.New("arena: they don't take challenges from you")
)

// Friend is a friend as the friends list shows them.
type Friend struct {
	Player  Card           `json:"player"`
	Ratings map[string]int `json:"ratings"` // by subject
	Online  bool           `json:"online"`
	Playing *string        `json:"playing"` // a match they're in that may be watched
}

// FriendList is GET /v1/arena/friends.
type FriendList struct {
	Friends  []Friend `json:"friends"`
	Incoming []Card   `json:"incoming"` // asked to be the reader's friend
	Outgoing []Card   `json:"outgoing"` // the reader asked
	Blocked  []Card   `json:"blocked"`
}

func (e *Engine) online(player int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.conns[player]) > 0
}

// Friends is a player's friends, requests both ways and whom they blocked.
func (e *Engine) Friends(ctx context.Context, player int64) (FriendList, error) {
	q := arenadb.New(e.pool)
	rows, err := q.FriendRows(ctx, player)
	if err != nil {
		return FriendList{}, err
	}
	blocked, err := q.Blocked(ctx, player)
	if err != nil {
		return FriendList{}, err
	}
	var ids []int64
	for _, r := range rows {
		ids = append(ids, r.Requester, r.Addressee)
	}
	ids = append(ids, blocked...)
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return FriendList{}, err
	}
	out := FriendList{Friends: []Friend{}, Incoming: []Card{}, Outgoing: []Card{}, Blocked: []Card{}}
	var friendIDs []int64
	for _, r := range rows {
		other := r.Requester
		if other == player {
			other = r.Addressee
		}
		c := cards[other]
		if c == nil {
			continue
		}
		switch {
		case r.AcceptedAt.Valid:
			friendIDs = append(friendIDs, other)
		case r.Requester == player:
			out.Outgoing = append(out.Outgoing, *c)
		default:
			out.Incoming = append(out.Incoming, *c)
		}
	}
	ratings, err := q.Ratings(ctx, friendIDs)
	if err != nil {
		return FriendList{}, err
	}
	for _, id := range friendIDs {
		f := Friend{Player: *cards[id], Ratings: map[string]int{"math": StartRating, "english": StartRating}, Online: e.online(id)}
		for _, r := range ratings {
			if r.PlayerID == id {
				f.Ratings[r.Subject] = int(r.Rating)
			}
		}
		if m := e.matchOf(id); m != "" {
			f.Playing = &m
		}
		out.Friends = append(out.Friends, f)
	}
	slices.SortFunc(out.Friends, func(a, b Friend) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Player.Name, b.Player.Name)
	})
	for _, id := range blocked {
		if c := cards[id]; c != nil {
			out.Blocked = append(out.Blocked, *c)
		}
	}
	return out, nil
}

// friendIDs are a player's accepted friends.
func (e *Engine) friendIDs(ctx context.Context, player int64) ([]int64, error) {
	ids, err := arenadb.New(e.pool).FriendIDs(ctx, player)
	if ids == nil {
		ids = []int64{}
	}
	return ids, err
}

// blockedEitherWay is everyone between whom and the player there is a block.
func (e *Engine) blockedEitherWay(ctx context.Context, player int64) (map[int64]bool, error) {
	ids, err := arenadb.New(e.pool).BlockedEitherWay(ctx, player)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// exists checks that a player is someone (and still here).
func (e *Engine) exists(ctx context.Context, player int64) error {
	cards, err := e.cards(ctx, []int64{player})
	if err != nil {
		return err
	}
	if cards[player] == nil {
		return ErrNoPlayer
	}
	return nil
}

// Befriend asks other to be friends, or accepts their request. The answer
// says where the two stand now: requested or friends.
func (e *Engine) Befriend(ctx context.Context, player, other int64) (string, error) {
	if player == other {
		return "", ErrSelf
	}
	if err := e.exists(ctx, other); err != nil {
		return "", err
	}
	blocked, err := e.blockedEitherWay(ctx, player)
	if err != nil {
		return "", err
	}
	if blocked[other] {
		return "", ErrBlocked
	}
	if apart, err := e.apart(ctx, player, other); err != nil {
		return "", err
	} else if apart {
		return "", ErrDemo
	}
	q := arenadb.New(e.pool)
	n, err := q.AcceptFriend(ctx, arenadb.AcceptFriendParams{Requester: other, Addressee: player})
	if err != nil {
		return "", err
	}
	if n > 0 {
		e.toPlayer(other, event("friends", map[string]any{}))
		e.awayFriend(ctx, player, other, true)
		return "friends", nil
	}
	if _, err := q.RequestFriend(ctx, arenadb.RequestFriendParams{Requester: player, Addressee: other}); err != nil {
		return "", err
	}
	if ok, err := q.AreFriends(ctx, arenadb.AreFriendsParams{A: player, B: other}); err == nil && ok {
		return "friends", nil
	}
	e.toPlayer(other, event("friends", map[string]any{}))
	e.awayFriend(ctx, player, other, false)
	return "requested", nil
}

// Unfriend ends a friendship, a request either way.
func (e *Engine) Unfriend(ctx context.Context, player, other int64) error {
	n, err := arenadb.New(e.pool).RemoveFriend(ctx, arenadb.RemoveFriendParams{A: player, B: other})
	if err == nil && n > 0 {
		e.toPlayer(other, event("friends", map[string]any{}))
	}
	return err
}

// Block stops other reaching the player: the friendship and requests end,
// and their invitations go.
func (e *Engine) Block(ctx context.Context, player, other int64) error {
	if player == other {
		return ErrSelf
	}
	if err := e.exists(ctx, other); err != nil {
		return err
	}
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		if err := q.Block(ctx, arenadb.BlockParams{PlayerID: player, BlockedID: other}); err != nil {
			return err
		}
		_, err := q.RemoveFriend(ctx, arenadb.RemoveFriendParams{A: player, B: other})
		return err
	})
	if err != nil {
		return err
	}
	e.dropInvites(player, other)
	e.toPlayer(other, event("friends", map[string]any{}))
	return nil
}

func (e *Engine) Unblock(ctx context.Context, player, other int64) error {
	_, err := arenadb.New(e.pool).Unblock(ctx, arenadb.UnblockParams{PlayerID: player, BlockedID: other})
	return err
}

// Relation is where the reader stands with a player: none, requested (the
// reader asked), incoming (they asked), friends.
func (e *Engine) relation(ctx context.Context, player, other int64) (string, error) {
	rows, err := arenadb.New(e.pool).FriendRows(ctx, player)
	if err != nil {
		return "", err
	}
	for _, r := range rows {
		if r.Requester != other && r.Addressee != other {
			continue
		}
		switch {
		case r.AcceptedAt.Valid:
			return "friends", nil
		case r.Requester == player:
			return "requested", nil
		default:
			return "incoming", nil
		}
	}
	return "none", nil
}

// mayChallenge says whether player may challenge other, by other's setting.
func (e *Engine) mayChallenge(ctx context.Context, player, other int64) (bool, error) {
	if player == other {
		return false, nil
	}
	blocked, err := e.blockedEitherWay(ctx, player)
	if err != nil || blocked[other] {
		return false, err
	}
	if apart, err := e.apart(ctx, player, other); err != nil || apart {
		return false, err
	}
	p, err := arenadb.New(e.pool).GetPlayer(ctx, other)
	if err != nil {
		return false, err
	}
	switch p.Challenge {
	case "everyone":
		return true, nil
	case "friends":
		return arenadb.New(e.pool).AreFriends(ctx, arenadb.AreFriendsParams{A: player, B: other})
	default:
		return false, nil
	}
}

// Hit is a player found by search.
type Hit struct {
	Player   Card           `json:"player"`
	Ratings  map[string]int `json:"ratings"`
	Relation string         `json:"relation"`
	Online   bool           `json:"online"`
}

// Search finds players by part of a name or username (two letters at least).
func (e *Engine) Search(ctx context.Context, viewer int64, text string) ([]Hit, error) {
	text = strings.TrimSpace(text)
	if len([]rune(text)) < 2 {
		return []Hit{}, nil
	}
	pattern := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(text) + "%"
	q := arenadb.New(e.pool)
	ids, err := q.SearchPlayers(ctx, arenadb.SearchPlayersParams{Viewer: viewer, Q: pattern})
	if err != nil {
		return nil, err
	}
	blocked, err := e.blockedEitherWay(ctx, viewer)
	if err != nil {
		return nil, err
	}
	ids = slices.DeleteFunc(ids, func(id int64) bool { return blocked[id] })
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return nil, err
	}
	ratings, err := q.Ratings(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Hit, 0, len(ids))
	for _, id := range ids {
		c := cards[id]
		if c == nil {
			continue
		}
		h := Hit{Player: *c, Ratings: map[string]int{"math": StartRating, "english": StartRating}, Online: e.online(id)}
		for _, r := range ratings {
			if r.PlayerID == id {
				h.Ratings[r.Subject] = int(r.Rating)
			}
		}
		if h.Relation, err = e.relation(ctx, viewer, id); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// ReportInput is a report to the office.
type ReportInput struct {
	Kind   string `json:"kind"`   // message, player, cup
	Target string `json:"target"` // its id
	Reason string `json:"reason"` // rude, cheating, spam, name, other
	Note   string `json:"note"`
}

// Report stores a report for the office.
func (e *Engine) Report(ctx context.Context, reporter int64, in ReportInput) error {
	if !slices.Contains([]string{"message", "player", "cup"}, in.Kind) {
		return &InvalidError{"kind is message, player or cup"}
	}
	if !slices.Contains([]string{"rude", "cheating", "spam", "name", "other"}, in.Reason) {
		return &InvalidError{"reason is rude, cheating, spam, name or other"}
	}
	in.Target, in.Note = strings.TrimSpace(in.Target), strings.TrimSpace(in.Note)
	if in.Target == "" || len(in.Target) > 64 {
		return &InvalidError{"the report names what it is about"}
	}
	if len([]rune(in.Note)) > 500 {
		return &InvalidError{"a note of at most 500 characters"}
	}
	id, err := arenadb.New(e.pool).InsertReport(ctx, arenadb.InsertReportParams{
		Reporter: int8Of(reporter), Kind: in.Kind, Target: in.Target, Reason: in.Reason, Note: in.Note,
	})
	if err != nil {
		return err
	}
	e.triage(id, reporter, in)
	return nil
}
