package parents

import (
	"net/netip"
	"sync"
	"time"
)

// Guessing (spec 12.2). A code has 5 digits, so somebody can find one by
// trying. Wrong codes are counted, right ones aren't: by network and by phone,
// each over several stretches of time, so that a parent who mistypes waits for
// minutes and somebody who goes on trying for hours. While one of them is used
// up no code of theirs is looked at, the right one neither. There is no limit
// for everybody together: it would let anyone who types wrong codes keep every
// other parent out. Against somebody with very many networks there are the
// alert and the office's switch (KnownOnly).

// limit is how many wrong codes are taken in any stretch of time.
type limit struct {
	wrong int
	in    time.Duration
}

var (
	phoneLimits   = []limit{{5, 5 * time.Minute}, {10, time.Hour}, {20, 24 * time.Hour}}
	networkLimits = []limit{{10, 10 * time.Minute}, {20, time.Hour}, {40, 24 * time.Hour}}
)

const (
	// Each child whose parent signed in from a network in the last day gives it
	// more wrong codes: a class of parents on one Wi-Fi mistypes as a class.
	// (Somebody who guesses finds a child in 140 tries or so: that gives them
	// nothing.)
	networkMore = 2
	// blockTimes: what an IPv6 /48, which one customer of a hosting company
	// has whole and many of a phone company share, may do more than a /64.
	blockTimes = 3

	guardKeeps = 24 * time.Hour // the longest stretch
)

// tally is what one network or phone has tried.
type tally struct {
	wrong    []*time.Time        // oldest first; a code being looked at counts as wrong
	children map[int32]time.Time // who signed in, and when last
}

// guard counts wrong codes, in memory: one API instance (as ratelimit).
type guard struct {
	mu        sync.Mutex
	networks  map[string]*tally
	phones    map[string]*tally
	nextClean time.Time
}

func newGuard() *guard {
	return &guard{networks: map[string]*tally{}, phones: map[string]*tally{}}
}

// try is a code being looked at.
type try struct {
	g    *guard
	at   *time.Time
	in   []*tally // the networks and the phone
	kids []*tally // the networks
}

// begin takes a try, or says how long until the next one. It counts as a
// wrong code until right or undo is called, so that many at once have no more
// than one after another.
func (g *guard) begin(from []source, phone string, now time.Time) (*try, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clean(now)
	of := func(m map[string]*tally, key string) *tally {
		if m[key] == nil {
			m[key] = &tally{}
		}
		return m[key]
	}
	p := of(g.phones, phone)
	t := &try{g: g, at: &now, in: []*tally{p}}
	wait := p.wait(phoneLimits, 1, 0, now)
	for _, f := range from {
		n := of(g.networks, f.key)
		t.in, t.kids = append(t.in, n), append(t.kids, n)
		wait = max(wait, n.wait(networkLimits, f.times, networkMore*n.signedIn(now.Add(-24*time.Hour)), now))
	}
	if wait > 0 {
		return nil, wait
	}
	for _, x := range t.in {
		x.wrong = append(x.wrong, t.at)
	}
	return t, 0
}

// right: the code was this child's; it isn't a wrong one.
func (t *try) right(child int32) {
	t.undo()
	t.g.mu.Lock()
	defer t.g.mu.Unlock()
	for _, x := range t.kids {
		if x.children == nil {
			x.children = map[int32]time.Time{}
		}
		x.children[child] = *t.at
	}
}

// undo: it was neither (the database didn't answer).
func (t *try) undo() {
	t.g.mu.Lock()
	defer t.g.mu.Unlock()
	for _, x := range t.in {
		for i, at := range x.wrong {
			if at == t.at {
				x.wrong = append(x.wrong[:i:i], x.wrong[i+1:]...)
				break
			}
		}
	}
}

func (t *tally) signedIn(since time.Time) (n int) {
	for _, at := range t.children {
		if at.After(since) {
			n++
		}
	}
	return n
}

// wait is how long until one more wrong code fits every limit, times over and
// with some more; 0: now.
func (t *tally) wait(limits []limit, times, more int, now time.Time) (wait time.Duration) {
	for _, l := range limits {
		// The one that has to be old enough before another fits.
		if i := len(t.wrong) - l.wrong*times - more; i >= 0 {
			wait = max(wait, t.wrong[i].Add(l.in).Sub(now))
		}
	}
	return wait
}

// wrongToday is how many wrong codes a network typed in the last day.
func (g *guard) wrongToday(network string, now time.Time) (n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if t := g.networks[network]; t != nil {
		for _, at := range t.wrong {
			if at.After(now.Add(-24*time.Hour)) && !at.Equal(now) { // not the one being looked at
				n++
			}
		}
	}
	return n
}

// clean forgets what no limit looks at any more, now and then.
func (g *guard) clean(now time.Time) {
	if now.Before(g.nextClean) {
		return
	}
	g.nextClean = now.Add(10 * time.Minute)
	old := now.Add(-guardKeeps)
	trim := func(t *tally) (empty bool) {
		for len(t.wrong) > 0 && !t.wrong[0].After(old) {
			t.wrong = t.wrong[1:]
		}
		for id, at := range t.children {
			if !at.After(old) {
				delete(t.children, id)
			}
		}
		return len(t.wrong) == 0 && len(t.children) == 0
	}
	for _, m := range []map[string]*tally{g.networks, g.phones} {
		for k, t := range m {
			if trim(t) {
				delete(m, k)
			}
		}
	}
}

// source is a network a try comes from: its key, and how many times the limits
// it may have.
type source struct {
	key   string
	times int
}

// sources are what a network's tries are counted by, the nearest first: an
// IPv4 address; or the /64 an IPv6 one is in, which one subscriber has whole,
// and its /48.
func sources(ip string) []source {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Unmap().Is4() {
		return []source{{ip, 1}}
	}
	a = a.WithZone("")
	near, _ := a.Prefix(64)
	block, _ := a.Prefix(48)
	return []source{{near.String(), 1}, {block.String(), blockTimes}}
}
