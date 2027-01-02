package arena

import (
	"context"
	"errors"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/people"
)

// The stores' reviewers' demo accounts (internal/demo) have a sign-in many
// people know, so they never reach a real player: they play bots and each
// other, write only to each other, and read everything. It holds both ways.

// ErrDemo: one of the two is a demo account and the other isn't.
var ErrDemo = errors.New("arena: demo accounts play bots and each other only")

func isDemo(p arenadb.ArenaPlayer) bool { return people.IsDemo(p.PersonID) }

// apart says whether exactly one of two players is a demo account.
func (e *Engine) apart(ctx context.Context, a, b int64) (bool, error) {
	q := arenadb.New(e.pool)
	pa, err := q.GetPlayer(ctx, a)
	if err != nil {
		return false, err
	}
	pb, err := q.GetPlayer(ctx, b)
	if err != nil {
		return false, err
	}
	return isDemo(pa) != isDemo(pb), nil
}

// demoMayWrite refuses a demo account's message where a real player could
// read it: everywhere but another demo account's direct chat and the chat of
// a match they play themselves (their matches are never public).
func (e *Engine) demoMayWrite(ctx context.Context, player int64, c channel) error {
	p, err := arenadb.New(e.pool).GetPlayer(ctx, player)
	if err != nil || !isDemo(p) {
		return err
	}
	switch c.kind {
	case "dm":
		a, b := dmPair(c.key)
		apart, err := e.apart(ctx, a, b)
		if err != nil {
			return err
		}
		if !apart {
			return nil
		}
	case "match":
		if e.matchOf(player) == c.match {
			return nil
		}
	}
	return ErrDemo
}
