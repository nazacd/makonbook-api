package parents

import (
	"net/netip"
	"sync"
	"time"
)

// Guessing (spec 12.2). A code has 5 digits, so somebody can find one by
// trying. Wrong codes are counted, right ones aren't: by network, by phone
// and for the whole school, each over several stretches of time, so that a
// parent who mistypes waits for minutes and somebody who goes on trying for
// hours. While one of them is used up no code is looked at, the right one
// neither; phones that are signed in don't notice.

// limit is how many wrong codes are taken in any stretch of time.
type limit struct {
	wrong int
	in    time.Duration
}

var (
	phoneLimits   = []limit{{5, 5 * time.Minute}, {10, time.Hour}, {20, 24 * time.Hour}}
	networkLimits = []limit{{10, 10 * time.Minute}, {20, time.Hour}, {40, 24 * time.Hour}}
	schoolLimits  = []limit{{30, 15 * time.Minute}, {60, time.Hour}}
)

const (
	// Each child whose parent signed in from a network in the last day, or
	// at the school in the last hour, gives it more wrong codes: a class of
	// parents on one Wi-Fi mistypes as a class. (Somebody who guesses finds a
	// child in 140 tries or so: that gives them nothing.)
	networkMore = 2
	schoolMore  = 1

	guardKeeps = 24 * time.Hour // the longest stretch
)

// tally is what one network, phone or the school has tried.
type tally struct {
	wrong    []*time.Time        // oldest first; a code being looked at counts as wrong
	children map[int32]time.Time // who signed in, and when last
}

// guard counts wrong codes, in memory: one API instance (as ratelimit).
type guard struct {
	mu        sync.Mutex
	networks  map[string]*tally
	phones    map[string]*tally
	school    tally
	nextClean time.Time
}

func newGuard() *guard {
	return &guard{networks: map[string]*tally{}, phones: map[string]*tally{}}
}

// try is a code being looked at.
type try struct {
	g    *guard
	at   *time.Time
	in   []*tally // the network, the school and the phone
	kids []*tally // the network and the school
}

// begin takes a try, or says how long until the next one. It counts as a
// wrong code until right or undo is called, so that many at once have no more
// than one after another.
func (g *guard) begin(network, phone string, now time.Time) (*try, time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clean(now)
	of := func(m map[string]*tally, key string) *tally {
		if m[key] == nil {
			m[key] = &tally{}
		}
		return m[key]
	}
	n, p := of(g.networks, network), of(g.phones, phone)
	wait := max(p.wait(phoneLimits, 0, now), n.wait(networkLimits, networkMore*n.signedIn(now.Add(-24*time.Hour)), now),
		g.school.wait(schoolLimits, schoolMore*g.school.signedIn(now.Add(-time.Hour)), now))
	if wait > 0 {
		return nil, wait
	}
	t := &try{g: g, at: &now, in: []*tally{n, p, &g.school}, kids: []*tally{n, &g.school}}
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

// wait is how long until one more wrong code fits every limit; 0: now.
func (t *tally) wait(limits []limit, more int, now time.Time) (wait time.Duration) {
	for _, l := range limits {
		// The one that has to be old enough before another fits.
		if i := len(t.wrong) - l.wrong - more; i >= 0 {
			wait = max(wait, t.wrong[i].Add(l.in).Sub(now))
		}
	}
	return wait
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
	trim(&g.school)
}

// network is what a network's tries are counted by: an IPv4 address, or the
// /64 an IPv6 one is in, which one subscriber has whole.
func network(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Unmap().Is4() {
		return ip
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}
