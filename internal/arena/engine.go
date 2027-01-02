package arena

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// Bank is the question bank as the Arena reads it (the practice service).
type Bank interface {
	BankQuestions(ctx context.Context, ids []string) (map[string]practice.PackageQuestion, error)
	FigureLinks(ctx context.Context, keys []string) (map[string]practice.ImageLink, error)
}

// Timing is how long the engine's phases last (spec 32.4).
type Timing struct {
	Countdown    time.Duration // before a match's first question, and after a restart
	Reveal       time.Duration // the answer shown before the next question
	Break        time.Duration // between the games of a best of three
	BotFill      time.Duration // a queued player with bots on meets a bot after this
	QueueTick    time.Duration
	KeepFinished time.Duration // a finished match stays in memory for its last readers
	BotSpeed     float64       // a bot's time to answer, scaled
	BotSkip      float64       // how often a bot lets the time run out
	CupTick      time.Duration // how often the cups are moved on
	CupGrace     time.Duration // how long a round waits for a player who isn't there
	CupBreak     time.Duration // between a cup's rounds
}

// DefaultTiming is the Arena's.
var DefaultTiming = Timing{
	Countdown: 3 * time.Second, Reveal: 2500 * time.Millisecond, Break: 5 * time.Second, BotFill: 12 * time.Second,
	QueueTick: 500 * time.Millisecond, KeepFinished: 2 * time.Minute, BotSpeed: 1, BotSkip: 0.04,
	CupTick: time.Second, CupGrace: 30 * time.Second, CupBreak: 20 * time.Second,
}

const (
	staleAfter = 3 * time.Hour    // a match still playing after this is aborted on restart
	goneAfter  = 20 * time.Second // a queued player with no stream this long leaves the queue
	heartbeat  = 15 * time.Second
	connBuffer = 64
	seenFor    = 30 * 24 * time.Hour // questions met in the Arena this recently are drawn last
)

// Engine plays the live matches, keeps the queue and streams events to the
// people connected. One engine per API process; its state is written through
// to the database and read back when the process starts again.
type Engine struct {
	pool   *pgxpool.Pool
	bank   Bank
	log    *slog.Logger
	loc    *time.Location
	xp     func(context.Context, gamification.Event)
	now    func() time.Time
	t      Timing
	hasher *auth.Hasher        // cups' passwords
	mod    *moderation.Service // the automatic check of chat, cup names and reports; nil: off

	cupMu    sync.Mutex // one change to the cups at a time; taken before mu and a match's
	cupNudge chan struct{}
	cupTold  map[string]bool // cups whose players were told it starts soon (under cupMu)

	ctx     context.Context // the process's; set by Run
	resumed chan struct{}   // closed once Run has taken up the matches that were playing
	done    chan struct{}

	mu      sync.Mutex
	matches map[string]*live
	conns   map[int64]map[*conn]struct{}  // by player
	watch   map[string]map[*conn]struct{} // by match: spectators' streams
	gone    map[int64]time.Time           // players whose last stream closed
	queue   map[int64]*ticket
	inMatch map[int64]string // players in a match being played
	playing map[string]bool  // matches being played
	rooms   map[string]*room // open rooms and challenges, by id
}

// NewEngine makes an engine; Run starts it.
func NewEngine(pool *pgxpool.Pool, bank Bank, loc *time.Location, log *slog.Logger) *Engine {
	if log == nil {
		log = slog.Default()
	}
	return &Engine{
		pool: pool, bank: bank, log: log, loc: loc, now: time.Now, t: DefaultTiming, hasher: auth.NewHasher(),
		ctx: context.Background(), resumed: make(chan struct{}), done: make(chan struct{}), cupNudge: make(chan struct{}, 1),
		matches: map[string]*live{}, conns: map[int64]map[*conn]struct{}{}, watch: map[string]map[*conn]struct{}{},
		gone: map[int64]time.Time{}, queue: map[int64]*ticket{}, inMatch: map[int64]string{}, playing: map[string]bool{},
		rooms: map[string]*room{},
	}
}

// WithXP awards XP for matches played (spec 27).
func (e *Engine) WithXP(hook func(context.Context, gamification.Event)) *Engine {
	e.xp = hook
	return e
}

// WithModeration checks what players write (spec 33): chat messages before
// others read them, cup names, and what is reported.
func (e *Engine) WithModeration(m *moderation.Service) *Engine {
	e.mod = m
	return e
}

// Run resumes the matches that were playing, then pairs the queue and moves
// the cups on until ctx ends; streams close when it does.
func (e *Engine) Run(ctx context.Context) {
	e.ctx = ctx
	if err := e.recover(ctx); err != nil && ctx.Err() == nil {
		e.log.Error("arena: resume matches", "err", err)
	}
	close(e.resumed)
	go e.cupLoop(ctx)
	t := time.NewTicker(e.t.QueueTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			close(e.done)
			return
		case <-t.C:
			e.matchmake()
			e.expireRooms()
		}
	}
}

// Connections -----------------------------------------------------------------

// conn is one open stream: a browser tab.
type conn struct {
	player int64
	watch  string // a match it spectates, or ""
	ch     chan []byte
	closed chan struct{}
	once   sync.Once
}

func (c *conn) close() { c.once.Do(func() { close(c.closed) }) }

// send queues an event without waiting; a stream that can't keep up is
// closed (the browser reconnects and reads the state again).
func (c *conn) send(b []byte) {
	select {
	case <-c.closed:
	case c.ch <- b:
	default:
		c.close()
	}
}

// event is one server-sent event, encoded.
func event(kind string, data any) []byte {
	b, err := json.Marshal(data)
	if err != nil {
		b = []byte("{}")
	}
	return []byte("event: " + kind + "\ndata: " + string(b) + "\n\n")
}

func (e *Engine) connect(player int64, watch string) *conn {
	c := &conn{player: player, watch: watch, ch: make(chan []byte, connBuffer), closed: make(chan struct{})}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.conns[player] == nil {
		e.conns[player] = map[*conn]struct{}{}
	}
	e.conns[player][c] = struct{}{}
	delete(e.gone, player)
	if watch != "" {
		if e.watch[watch] == nil {
			e.watch[watch] = map[*conn]struct{}{}
		}
		e.watch[watch][c] = struct{}{}
	}
	return c
}

func (e *Engine) disconnect(c *conn) {
	c.close()
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.conns[c.player], c)
	if len(e.conns[c.player]) == 0 {
		delete(e.conns, c.player)
		e.gone[c.player] = e.now()
	}
	if c.watch != "" {
		delete(e.watch[c.watch], c)
		if len(e.watch[c.watch]) == 0 {
			delete(e.watch, c.watch)
		}
	}
}

// toPlayer sends to every stream of a player.
func (e *Engine) toPlayer(player int64, b []byte) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for c := range e.conns[player] {
		c.send(b)
	}
}

// Online is how many players have a stream open, and how many matches are
// being played.
func (e *Engine) Online() (players, playing int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.conns), len(e.playing)
}

func (e *Engine) spectators(match string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.watch[match])
}

// The queue -------------------------------------------------------------------

// QueueInput is what a player asks the queue for.
type QueueInput struct {
	Subject string   `json:"subject"`
	Format  string   `json:"format"`
	BestOf  int      `json:"best_of"`
	Ranked  bool     `json:"ranked"`
	Topics  []string `json:"topics"`
	Bots    bool     `json:"bots"` // a bot if no one is found
}

type ticket struct {
	player   int64
	in       QueueInput
	key      string // what two tickets must share to meet
	rating   int
	since    time.Time
	blocked  map[int64]bool // never paired with these (a block either way)
	showLive bool
}

// QueueStatus is the player's place in the queue.
type QueueStatus struct {
	Searching bool        `json:"searching"`
	Since     *time.Time  `json:"since"`
	Range     int         `json:"range"` // the rating range searched now; 0: anyone
	Input     *QueueInput `json:"input"`
	MatchID   *string     `json:"match_id"` // when the search ended in a match
}

// window is how far apart two ratings may be after waiting: ±100, widening
// by 50 every three seconds; after 45 seconds anyone (0).
func window(waited time.Duration) int {
	if waited >= 45*time.Second {
		return 0
	}
	return min(800, 100+50*int(waited/(3*time.Second)))
}

func (e *Engine) queueStatus(player int64) QueueStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.queue[player]
	if t == nil {
		return QueueStatus{}
	}
	since := t.since
	in := t.in
	return QueueStatus{Searching: true, Since: &since, Range: window(e.now().Sub(t.since)), Input: &in}
}

func (e *Engine) leaveQueue(player int64) bool {
	e.mu.Lock()
	_, ok := e.queue[player]
	delete(e.queue, player)
	e.mu.Unlock()
	if ok {
		e.toPlayer(player, event("queue", QueueStatus{}))
	}
	return ok
}

func (e *Engine) joinQueue(player int64, in QueueInput, rating int, blocked map[int64]bool, showLive, demo bool) QueueStatus {
	topics := slices.Clone(in.Topics)
	slices.Sort(topics)
	key := strings.Join([]string{in.Subject, in.Format, strconv.Itoa(in.BestOf), boolKey(in.Ranked), strings.Join(topics, "|")}, "/")
	if demo { // demo accounts meet each other, or a bot
		key, showLive = "demo/"+key, false
	}
	t := &ticket{player: player, in: in, key: key, rating: rating, since: e.now(), blocked: blocked, showLive: showLive}
	e.mu.Lock()
	e.queue[player] = t
	e.mu.Unlock()
	st := e.queueStatus(player)
	e.toPlayer(player, event("queue", st))
	return st
}

func boolKey(b bool) string {
	if b {
		return "r"
	}
	return "c"
}

// pairing is a match the queue made: two tickets, or one and a bot.
type pairing struct {
	a, b *ticket
	bot  *Bot
}

// matchmake pairs the queue: the nearest rating within both windows, oldest
// tickets first; a ticket with bots on that waited long enough meets a bot.
func (e *Engine) matchmake() {
	now := e.now()
	var pairs []pairing
	e.mu.Lock()
	for p := range e.queue {
		if since, ok := e.gone[p]; ok && now.Sub(since) >= goneAfter {
			delete(e.queue, p)
		}
	}
	tickets := make([]*ticket, 0, len(e.queue))
	for _, t := range e.queue {
		tickets = append(tickets, t)
	}
	slices.SortFunc(tickets, func(a, b *ticket) int { return a.since.Compare(b.since) })
	used := map[int64]bool{}
	for i, a := range tickets {
		if used[a.player] {
			continue
		}
		var best *ticket
		for _, b := range tickets[i+1:] {
			if used[b.player] || b.key != a.key || a.blocked[b.player] || b.blocked[a.player] {
				continue
			}
			wa, wb := window(now.Sub(a.since)), window(now.Sub(b.since))
			d := abs(a.rating - b.rating)
			if (wa != 0 && d > wa) || (wb != 0 && d > wb) {
				continue
			}
			if best == nil || d < abs(a.rating-best.rating) {
				best = b
			}
		}
		if best != nil {
			used[a.player], used[best.player] = true, true
			pairs = append(pairs, pairing{a: a, b: best})
			continue
		}
		if a.in.Bots && now.Sub(a.since) >= e.t.BotFill {
			used[a.player] = true
			bot := nearestBot(a.in.Subject, a.rating)
			pairs = append(pairs, pairing{a: a, bot: &bot})
		}
	}
	for p := range used {
		delete(e.queue, p)
	}
	e.mu.Unlock()
	for _, p := range pairs {
		go e.startPairing(p)
	}
}

func (e *Engine) startPairing(p pairing) {
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()
	in := p.a.in
	spec := MatchSpec{Subject: in.Subject, Format: in.Format, BestOf: in.BestOf, Topics: in.Topics, Public: p.a.showLive && (p.b == nil || p.b.showLive)}
	spec.Seats[0] = SeatSpec{Player: p.a.player}
	switch {
	case p.bot != nil:
		spec.Kind = KindBot
		spec.Seats[1] = SeatSpec{Bot: p.bot}
	case in.Ranked:
		spec.Kind = KindRanked
		spec.Seats[1] = SeatSpec{Player: p.b.player}
	default:
		spec.Kind = KindCasual
		spec.Seats[1] = SeatSpec{Player: p.b.player}
	}
	if rand.IntN(2) == 1 && p.bot == nil { //nolint:gosec // who sits left
		spec.Seats[0], spec.Seats[1] = spec.Seats[1], spec.Seats[0]
	}
	m, err := e.Start(ctx, spec)
	if err != nil {
		e.log.Error("arena: start a queued match", "err", err)
		failed := event("queue", QueueStatus{})
		e.toPlayer(p.a.player, failed)
		if p.b != nil {
			e.toPlayer(p.b.player, failed)
		}
		return
	}
	id := m.id
	for _, t := range []*ticket{p.a, p.b} {
		if t != nil {
			e.toPlayer(t.player, event("queue", QueueStatus{MatchID: &id}))
		}
	}
}

// matchOf is the id of the match a player is playing, or "".
func (e *Engine) matchOf(player int64) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.inMatch[player]
}

func (e *Engine) get(id string) *live {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.matches[id]
}

func (e *Engine) forget(id string) {
	e.mu.Lock()
	delete(e.matches, id)
	e.mu.Unlock()
}
