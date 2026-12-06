package arena

import (
	"slices"
	"time"
)

// LiveMatch is a match being played that may be watched (spec 32.8): its
// players allow their duels on the Live list (cup matches always show).
type LiveMatch struct {
	ID         string     `json:"id"`
	Subject    string     `json:"subject"`
	Format     string     `json:"format"`
	Kind       string     `json:"kind"`
	BestOf     int        `json:"best_of"`
	Seats      []SeatView `json:"seats"`
	Game       int        `json:"game"`
	Index      int        `json:"index"`
	Count      int        `json:"count"`
	Spectators int        `json:"spectators"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Live lists the public matches being played, most watched first, then newest.
func (e *Engine) Live(blocked map[int64]bool) []LiveMatch {
	e.mu.Lock()
	list := make([]*live, 0, len(e.playing))
	for id := range e.playing {
		if m := e.matches[id]; m != nil {
			list = append(list, m)
		}
	}
	e.mu.Unlock()
	out := make([]LiveMatch, 0, len(list))
	for _, l := range list {
		l.mu.Lock()
		hidden := !l.public || l.status != statusPlaying
		for _, s := range l.seats {
			if s.player != 0 && blocked[s.player] {
				hidden = true
			}
		}
		if !hidden {
			v := l.view(0)
			out = append(out, LiveMatch{ID: l.id, Subject: l.subject, Format: l.format, Kind: l.kind, BestOf: l.bestOf, Seats: v.Seats, Game: l.game, Index: l.index,
				Count: v.Count, Spectators: v.Spectators, CreatedAt: l.createdAt})
		}
		l.mu.Unlock()
	}
	slices.SortFunc(out, func(a, b LiveMatch) int {
		if a.Spectators != b.Spectators {
			return b.Spectators - a.Spectators
		}
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return out
}
