package arena

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/practice"
)

const (
	statusPlaying  = "playing"
	statusFinished = "finished"
	statusAborted  = "aborted"

	phaseCountdown = "countdown"
	phaseQuestion  = "question"
	phaseReveal    = "reveal"
	phaseBreak     = "break"
	phaseFinished  = "finished"
)

// Errors a player's move can meet.
var (
	ErrNotFound      = errors.New("arena: no such match")
	ErrNotYours      = errors.New("arena: not a player of this match")
	ErrFinished      = errors.New("arena: the match is over")
	ErrNotNow        = errors.New("arena: that question isn't open")
	ErrAnswered      = errors.New("arena: already answered")
	ErrInvalidChoice = errors.New("arena: not one of the choices")
	ErrNoQuestions   = errors.New("arena: no questions to draw")
)

// SeatSpec is who sits in a seat: a player or a bot.
type SeatSpec struct {
	Player int64
	Bot    *Bot
}

// MatchSpec is a match to start. Questions and Seconds are read for the
// custom format only.
type MatchSpec struct {
	Subject   string
	Format    string
	Questions int
	Seconds   int
	BestOf    int
	Kind      string
	Topics    []string
	Public    bool
	Seats     [2]SeatSpec
}

// InvalidError is a match spec or move the rules refuse.
type InvalidError struct{ Reason string }

func (e *InvalidError) Error() string { return e.Reason }

func (s *MatchSpec) check() error {
	if !slices.Contains(Subjects, s.Subject) {
		return &InvalidError{"subject is math or english"}
	}
	if f, ok := FormatOf(s.Format); ok {
		s.Questions, s.Seconds = f.Questions, f.Seconds
	} else if s.Format == FormatCustom {
		if s.Questions < MinQuestions || s.Questions > MaxQuestions {
			return &InvalidError{fmt.Sprintf("%d to %d questions", MinQuestions, MaxQuestions)}
		}
		if s.Seconds < MinSeconds || s.Seconds > MaxSeconds {
			return &InvalidError{fmt.Sprintf("%d to %d seconds a question", MinSeconds, MaxSeconds)}
		}
	} else {
		return &InvalidError{"format is bullet, blitz, rapid or custom"}
	}
	if s.BestOf != 1 && s.BestOf != 3 {
		return &InvalidError{"best of 1 or 3"}
	}
	if len(s.Topics) > 40 {
		return &InvalidError{"at most 40 topics"}
	}
	return nil
}

type seat struct {
	player   int64 // 0: a bot
	bot      *Bot
	card     *Card
	rating   int  // before the match
	games    int  // ranked matches before it (the K factor)
	after    *int // after a ranked match
	total    int  // points over the games finished
	won      int  // games won
	resigned bool
}

type liveGame struct {
	ids    []string
	points [2]int
	done   bool
}

type answer struct {
	choice  *string
	correct bool
	ms      int
	points  int
}

// live is a match being played (and, for a while, one just finished). Its
// mutex guards everything below; the engine's mutex is only ever taken
// inside it, never the other way round.
type live struct {
	e  *Engine
	mu sync.Mutex

	id, subject, format, kind  string
	uid                        pgtype.UUID
	questions, seconds, bestOf int
	topics                     []string
	public                     bool
	createdAt                  time.Time

	seats   [2]*seat
	games   []*liveGame
	game    int // 1-based
	index   int // 0-based, within the game
	phase   string
	endsAt  time.Time
	qStart  time.Time
	seq     int
	answers map[[3]int]answer // game, index, seat (1 or 2)
	content map[string]practice.PackageQuestion
	links   map[string]practice.ImageLink

	status     string
	result     int // the winning seat, 0 a draw (once finished)
	finishedAt time.Time
	held       []heldMessage // spectators' messages waiting for the question to close
}

// seatOf is a player's seat (1 or 2), 0 for anyone else.
func (l *live) seatOf(player int64) int {
	for i, s := range l.seats {
		if player != 0 && s.player == player {
			return i + 1
		}
	}
	return 0
}

func (l *live) limitMs() int { return l.seconds * 1000 }

func (l *live) cur() *liveGame { return l.games[l.game-1] }

// Start begins a match: the seats, the first game's questions, a countdown.
func (e *Engine) Start(ctx context.Context, spec MatchSpec) (*live, error) {
	if err := spec.check(); err != nil {
		return nil, err
	}
	// Not before the matches that were playing are taken up again: recover
	// would take this one for one of them, delete its answers and call it off.
	select {
	case <-e.resumed:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	l := &live{
		e: e, subject: spec.Subject, format: spec.Format, kind: spec.Kind, questions: spec.Questions, seconds: spec.Seconds,
		bestOf: spec.BestOf, topics: spec.Topics, public: spec.Public, createdAt: e.now(),
		answers: map[[3]int]answer{}, content: map[string]practice.PackageQuestion{}, links: map[string]practice.ImageLink{},
		status: statusPlaying, game: 1,
	}
	if l.topics == nil {
		l.topics = []string{}
	}
	var players []int64
	for i, ss := range spec.Seats {
		s := &seat{player: ss.Player, bot: ss.Bot}
		if ss.Bot != nil {
			s.rating = ss.Bot.RatingIn(spec.Subject)
		} else {
			if ss.Player == 0 {
				return nil, &InvalidError{"a seat needs a player or a bot"}
			}
			r, err := e.rating(ctx, ss.Player, spec.Subject)
			if err != nil {
				return nil, err
			}
			s.rating, s.games = int(r.Rating), int(r.Games)
			players = append(players, ss.Player)
		}
		l.seats[i] = s
	}
	if len(players) == 2 && players[0] == players[1] {
		return nil, &InvalidError{"a player can't play themselves"}
	}
	for _, p := range players {
		if m := e.matchOf(p); m != "" {
			return nil, &InMatchError{MatchID: m}
		}
	}
	cards, err := e.cards(ctx, players)
	if err != nil {
		return nil, err
	}
	for _, s := range l.seats {
		if s.player != 0 {
			s.card = cards[s.player]
		}
	}
	ids, err := e.draw(ctx, spec.Subject, spec.Topics, spec.Questions, mixFor(spec.Format, spec.Questions), players, nil)
	if err != nil {
		return nil, err
	}
	if err := l.load(ctx, ids); err != nil {
		return nil, err
	}
	l.games = []*liveGame{{ids: ids}}
	l.phase, l.endsAt = phaseCountdown, e.now().Add(e.t.Countdown)
	err = pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		row, err := q.InsertMatch(ctx, arenadb.InsertMatchParams{
			Subject: l.subject, Format: l.format, Questions: int16(l.questions), Seconds: int16(l.seconds), BestOf: int16(l.bestOf), //nolint:gosec // checked
			Kind: l.kind, Topics: l.topics, Public: l.public, State: l.state(),
		})
		if err != nil {
			return err
		}
		l.uid, l.id, l.createdAt = row.ID, uuidString(row.ID), row.CreatedAt.Time
		for i, s := range l.seats {
			p := arenadb.InsertMatchPlayerParams{MatchID: l.uid, Seat: int16(i + 1), RatingBefore: int32(s.rating)} //nolint:gosec // small
			if s.bot != nil {
				p.Bot = pgtype.Text{String: s.bot.Code, Valid: true}
			} else {
				p.PlayerID = pgtype.Int8{Int64: s.player, Valid: true}
			}
			if err := q.InsertMatchPlayer(ctx, p); err != nil {
				return err
			}
		}
		return q.InsertGame(ctx, arenadb.InsertGameParams{MatchID: l.uid, Game: 1, QuestionIds: uuids(ids), StartedAt: ts(e.now())})
	})
	if err != nil {
		return nil, err
	}
	if !e.claim(l, players) {
		// Someone joined another match meanwhile: this one never starts.
		_ = arenadb.New(e.pool).AbortMatch(ctx, l.uid)
		return nil, &InMatchError{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	token := l.setPhase(phaseCountdown, l.e.t.Countdown)
	l.afterPhase(token, l.e.t.Countdown, l.openQuestion)
	l.publish()
	return l, nil
}

// load fetches the questions' content and their figures' links.
func (l *live) load(ctx context.Context, ids []string) error {
	qs, err := l.e.bank.BankQuestions(ctx, ids)
	if err != nil {
		return err
	}
	var keys []string
	for _, id := range ids {
		q, ok := qs[id]
		if !ok {
			return fmt.Errorf("arena: question %s is gone", id)
		}
		l.content[id] = q
		for _, f := range q.Figures {
			keys = append(keys, f.Key)
		}
	}
	links, err := l.e.bank.FigureLinks(ctx, keys)
	if err != nil {
		return err
	}
	for k, v := range links {
		l.links[k] = v
	}
	return nil
}

// Phases ----------------------------------------------------------------------

// setPhase moves to a phase lasting d and returns its token: a timer set for
// an earlier phase finds the token changed and does nothing.
func (l *live) setPhase(phase string, d time.Duration) int {
	l.seq++
	l.phase = phase
	l.endsAt = l.e.now().Add(d)
	l.saveState()
	if phase != phaseQuestion {
		l.flushHeld()
	}
	return l.seq
}

// afterPhase runs fn (under the match's lock) after d, if the phase is still
// the one token names.
func (l *live) afterPhase(token int, d time.Duration, fn func()) {
	time.AfterFunc(d, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.seq != token || l.status != statusPlaying {
			return
		}
		fn()
	})
}

func (l *live) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(l.e.ctx), 10*time.Second)
}

type state struct {
	Game   int       `json:"game"`
	Index  int       `json:"index"`
	Phase  string    `json:"phase"`
	EndsAt time.Time `json:"ends_at"`
}

func (l *live) state() []byte {
	b, _ := json.Marshal(state{Game: l.game, Index: l.index, Phase: l.phase, EndsAt: l.endsAt})
	return b
}

func (l *live) saveState() {
	if !l.uid.Valid {
		return // not stored yet (Start stores it with its first state)
	}
	ctx, cancel := l.ctx()
	defer cancel()
	if err := arenadb.New(l.e.pool).SaveState(ctx, arenadb.SaveStateParams{ID: l.uid, State: l.state()}); err != nil {
		l.e.log.Error("arena: save state", "match", l.id, "err", err)
	}
}

// openQuestion shows the current question to both seats and starts its clock.
func (l *live) openQuestion() {
	d := time.Duration(l.seconds) * time.Second
	token := l.setPhase(phaseQuestion, d)
	l.qStart = l.e.now()
	l.afterPhase(token, d, l.timeUp)
	for i, s := range l.seats {
		if s.bot != nil {
			l.scheduleBot(token, i+1, *s.bot)
		}
	}
	l.publish()
}

// scheduleBot makes a bot answer the open question: right as often as its
// rating says against the question's difficulty, after a while that depends
// on both; now and then not at all.
func (l *live) scheduleBot(token, seatNo int, b Bot) {
	q := l.content[l.cur().ids[l.index]]
	diff := ""
	if q.Difficulty != nil {
		diff = *q.Difficulty
	}
	if rand.Float64() < l.e.t.BotSkip { //nolint:gosec // a bot's whim
		return // lets the time run out
	}
	right := rand.Float64() < botChance(b.RatingIn(l.subject), diff) //nolint:gosec // a bot's whim
	choice := ""
	if q.Key != nil {
		choice = *q.Key
	}
	if !right {
		var wrong []string
		for k := range q.Choices {
			if q.Key == nil || k != *q.Key {
				wrong = append(wrong, k)
			}
		}
		slices.Sort(wrong)
		if len(wrong) > 0 {
			choice = wrong[rand.IntN(len(wrong))] //nolint:gosec // a bot's whim
		}
	}
	pace := botPace(b.RatingIn(l.subject), diff, rand.Float64()) //nolint:gosec // a bot's whim
	delay := time.Duration(pace * l.e.t.BotSpeed * float64(time.Duration(l.seconds)*time.Second))
	game, index := l.game, l.index
	l.afterPhase(token, delay, func() {
		if l.game == game && l.index == index && l.phase == phaseQuestion {
			_ = l.record(seatNo, &choice)
		}
	})
}

// Answer is a player's choice for the open question.
func (e *Engine) Answer(player int64, matchID string, game, index int, choice string) (MatchView, error) {
	l := e.get(matchID)
	if l == nil {
		return MatchView{}, ErrNotFound
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	seatNo := l.seatOf(player)
	if seatNo == 0 {
		return MatchView{}, ErrNotYours
	}
	if l.status != statusPlaying {
		return MatchView{}, ErrFinished
	}
	if l.phase != phaseQuestion || game != l.game || index != l.index {
		return MatchView{}, ErrNotNow
	}
	if err := l.record(seatNo, &choice); err != nil {
		return MatchView{}, err
	}
	return l.view(seatNo), nil
}

// record keeps a seat's answer to the open question (nil: none in time) and
// reveals once both have answered.
func (l *live) record(seatNo int, choice *string) error {
	key := [3]int{l.game, l.index, seatNo}
	if _, ok := l.answers[key]; ok {
		return ErrAnswered
	}
	qid := l.cur().ids[l.index]
	q := l.content[qid]
	a := answer{ms: min(l.limitMs(), int(l.e.now().Sub(l.qStart)/time.Millisecond))}
	if choice != nil {
		if _, ok := q.Choices[*choice]; !ok {
			return ErrInvalidChoice
		}
		a.choice = choice
		a.correct = q.Key != nil && *q.Key == *choice
	} else {
		a.ms = l.limitMs()
	}
	a.points = Points(a.correct, a.ms, l.limitMs())
	ctx, cancel := l.ctx()
	defer cancel()
	uid, _ := parseUUID(qid)
	if _, err := arenadb.New(l.e.pool).InsertAnswer(ctx, arenadb.InsertAnswerParams{
		MatchID: l.uid, Game: int16(l.game), Idx: int16(l.index), Seat: int16(seatNo), QuestionID: uid, //nolint:gosec // small
		Choice: textOf(a.choice), Correct: a.correct, Ms: int32(a.ms), Points: int32(a.points), AnsweredAt: ts(l.e.now()), //nolint:gosec // small
	}); err != nil {
		return err
	}
	l.answers[key] = a
	if l.answered(1) && l.answered(2) {
		l.reveal()
		return nil
	}
	l.publish()
	return nil
}

func (l *live) answered(seatNo int) bool {
	_, ok := l.answers[[3]int{l.game, l.index, seatNo}]
	return ok
}

// timeUp: whoever hasn't answered gets nothing for the question.
func (l *live) timeUp() {
	for s := 1; s <= 2; s++ {
		if !l.answered(s) {
			if err := l.record(s, nil); err != nil && !errors.Is(err, ErrAnswered) {
				l.e.log.Error("arena: time up", "match", l.id, "err", err)
				l.answers[[3]int{l.game, l.index, s}] = answer{ms: l.limitMs()}
			}
		}
	}
	if l.phase == phaseQuestion { // record didn't reveal (it failed)
		l.reveal()
	}
}

func (l *live) reveal() {
	token := l.setPhase(phaseReveal, l.e.t.Reveal)
	l.afterPhase(token, l.e.t.Reveal, l.afterReveal)
	l.publish()
}

func (l *live) afterReveal() {
	if l.index+1 < len(l.cur().ids) {
		l.index++
		l.openQuestion()
		return
	}
	l.endGame()
}

// gamePoints is a game's points per seat from its answers.
func (l *live) gamePoints(game int) [2]int {
	var p [2]int
	for k, a := range l.answers {
		if k[0] == game {
			p[k[2]-1] += a.points
		}
	}
	return p
}

func (l *live) endGame() {
	g := l.cur()
	g.points, g.done = l.gamePoints(l.game), true
	switch {
	case g.points[0] > g.points[1]:
		l.seats[0].won++
	case g.points[1] > g.points[0]:
		l.seats[1].won++
	}
	l.seats[0].total += g.points[0]
	l.seats[1].total += g.points[1]
	ctx, cancel := l.ctx()
	defer cancel()
	if err := arenadb.New(l.e.pool).FinishGame(ctx, arenadb.FinishGameParams{
		MatchID: l.uid, Game: int16(l.game), Points1: int32(g.points[0]), Points2: int32(g.points[1]), FinishedAt: ts(l.e.now()), //nolint:gosec // small
	}); err != nil {
		l.e.log.Error("arena: finish a game", "match", l.id, "err", err)
	}
	if l.bestOf == 1 || l.seats[0].won >= 2 || l.seats[1].won >= 2 || l.game >= l.bestOf {
		l.finish(0)
		return
	}
	token := l.setPhase(phaseBreak, l.e.t.Break)
	l.afterPhase(token, l.e.t.Break, l.nextGame)
	l.publish()
}

// nextGame draws the next game's questions, none of this match's again.
func (l *live) nextGame() {
	ctx, cancel := l.ctx()
	defer cancel()
	var players []int64
	used := map[string]bool{}
	for _, s := range l.seats {
		if s.player != 0 {
			players = append(players, s.player)
		}
	}
	for _, g := range l.games {
		for _, id := range g.ids {
			used[id] = true
		}
	}
	ids, err := l.e.draw(ctx, l.subject, l.topics, l.questions, mixFor(l.format, l.questions), players, used)
	if err == nil {
		err = l.load(ctx, ids)
	}
	if err == nil {
		err = arenadb.New(l.e.pool).InsertGame(ctx, arenadb.InsertGameParams{MatchID: l.uid, Game: int16(l.game + 1), QuestionIds: uuids(ids), StartedAt: ts(l.e.now())}) //nolint:gosec // small
	}
	if err != nil {
		l.e.log.Error("arena: next game", "match", l.id, "err", err)
		l.finish(0) // decided on what was played
		return
	}
	l.games = append(l.games, &liveGame{ids: ids})
	l.game++
	l.index = 0
	l.openQuestion()
}

// Resign ends the match for the player's seat: the other one wins.
func (e *Engine) Resign(player int64, matchID string) (MatchView, error) {
	l := e.get(matchID)
	if l == nil {
		return MatchView{}, ErrNotFound
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	seatNo := l.seatOf(player)
	if seatNo == 0 {
		return MatchView{}, ErrNotYours
	}
	if l.status != statusPlaying {
		return MatchView{}, ErrFinished
	}
	l.seats[seatNo-1].resigned = true
	if l.phase == phaseQuestion || l.phase == phaseReveal {
		// The game being played counts as far as it went.
		g := l.cur()
		g.points = l.gamePoints(l.game)
		l.seats[0].total += g.points[0]
		l.seats[1].total += g.points[1]
	}
	l.finish(seatNo)
	return l.view(seatNo), nil
}

// finish decides the match (resigned: the seat that gave up, else 0), stores
// it with the ratings' changes, awards XP and tells everyone.
func (l *live) finish(resigned int) {
	switch {
	case resigned > 0:
		l.result = 3 - resigned
	case l.bestOf == 3 && l.seats[0].won != l.seats[1].won:
		l.result = 1
		if l.seats[1].won > l.seats[0].won {
			l.result = 2
		}
	case l.seats[0].total > l.seats[1].total:
		l.result = 1
	case l.seats[1].total > l.seats[0].total:
		l.result = 2
	default:
		l.result = 0
	}
	l.seq++
	l.status, l.phase, l.finishedAt = statusFinished, phaseFinished, l.e.now()
	ctx, cancel := l.ctx()
	defer cancel()
	err := pgx.BeginFunc(ctx, l.e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		if l.kind == KindRanked && l.seats[0].player != 0 && l.seats[1].player != 0 {
			if err := l.rate(ctx, q); err != nil {
				return err
			}
		}
		for i, s := range l.seats {
			var after pgtype.Int4
			if s.after != nil {
				after = pgtype.Int4{Int32: int32(*s.after), Valid: true} //nolint:gosec // a rating
			}
			if err := q.SaveSeat(ctx, arenadb.SaveSeatParams{
				MatchID: l.uid, Seat: int16(i + 1), Points: int32(s.total), GamesWon: int16(s.won), RatingAfter: after, Resigned: s.resigned, //nolint:gosec // small
			}); err != nil {
				return err
			}
		}
		_, err := q.FinishMatch(ctx, arenadb.FinishMatchParams{ID: l.uid, Result: pgtype.Int2{Int16: int16(l.result), Valid: true}, FinishedAt: ts(l.finishedAt), State: l.state()}) //nolint:gosec // 0-2
		return err
	})
	if err != nil {
		l.e.log.Error("arena: finish a match", "match", l.id, "err", err)
	}
	l.e.release(l)
	l.flushHeld()
	l.publish()
	if l.kind == KindCup {
		l.e.nudgeCups()
	}
	go l.award()
	id := l.id
	time.AfterFunc(l.e.t.KeepFinished, func() { l.e.forget(id) })
}

// rate moves both ratings (inside finish's transaction).
func (l *live) rate(ctx context.Context, q *arenadb.Queries) error {
	var rows [2]arenadb.ArenaRating
	for i, s := range l.seats {
		r, err := q.LockRating(ctx, arenadb.LockRatingParams{PlayerID: s.player, Subject: l.subject})
		if err != nil {
			return err
		}
		rows[i] = r
	}
	score := [2]float64{0.5, 0.5}
	switch l.result {
	case 1:
		score = [2]float64{1, 0}
	case 2:
		score = [2]float64{0, 1}
	}
	for i, s := range l.seats {
		me, other := rows[i], rows[1-i]
		after := int(me.Rating) + EloDelta(int(me.Rating), int(other.Rating), score[i], int(me.Games))
		after = max(100, after)
		s.after = &after
		var win, loss, draw int32
		switch score[i] {
		case 1:
			win = 1
		case 0:
			loss = 1
		default:
			draw = 1
		}
		if err := q.SaveRating(ctx, arenadb.SaveRatingParams{Rating: int32(after), Win: win, Loss: loss, Draw: draw, PlayerID: s.player, Subject: l.subject}); err != nil { //nolint:gosec // a rating
			return err
		}
	}
	return nil
}

// award gives XP to the students who played: 10 a match, 2 a right answer, 10
// more for a win, up to 150 a day.
func (l *live) award() {
	if l.e.xp == nil {
		return
	}
	l.mu.Lock()
	type grant struct {
		student int32
		right   int
		won     bool
	}
	var grants []grant
	total := 0
	for _, g := range l.games {
		total += len(g.ids)
	}
	for i, s := range l.seats {
		if s.card == nil || s.card.kind != people.KindStudent {
			continue
		}
		right := 0
		for k, a := range l.answers {
			if k[2] == i+1 && a.correct {
				right++
			}
		}
		grants = append(grants, grant{student: s.card.personID, right: right, won: l.result == i+1})
	}
	at := l.finishedAt
	l.mu.Unlock()
	day := at.In(l.e.loc).Format("2006-01-02")
	for _, g := range grants {
		amount := 10 + 2*g.right
		if g.won {
			amount += 10
		}
		l.e.xp(context.WithoutCancel(l.e.ctx), gamification.Event{
			Student: g.student, Key: "arena:" + day, Kind: "arena", Title: "Arena duels", Amount: int32(amount), Cap: 150, //nolint:gosec // small
			HappenedAt: at, Right: int32(g.right), Units: 1, Questions: total, //nolint:gosec // small
		})
	}
}

// publish sends the match as each one sees it: the two players, and the
// spectators.
func (l *live) publish() {
	for i, s := range l.seats {
		if s.player != 0 {
			l.e.toPlayer(s.player, event("match", l.view(i+1)))
		}
	}
	if !l.uid.Valid {
		return
	}
	b := event("match", l.view(0))
	l.e.mu.Lock()
	for c := range l.e.watch[l.id] {
		c.send(b)
	}
	l.e.mu.Unlock()
}

// claim registers a new match and its players as playing, unless one of them
// already is.
func (e *Engine) claim(l *live, players []int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range players {
		if e.inMatch[p] != "" {
			return false
		}
	}
	for _, p := range players {
		e.inMatch[p] = l.id
		delete(e.queue, p)
	}
	e.matches[l.id] = l
	e.playing[l.id] = true
	return true
}

// release marks a match's players free.
func (e *Engine) release(l *live) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range l.seats {
		if s.player != 0 && e.inMatch[s.player] == l.id {
			delete(e.inMatch, s.player)
		}
	}
	delete(e.playing, l.id)
}

// InMatchError: the player is in a match being played.
type InMatchError struct{ MatchID string }

func (e *InMatchError) Error() string { return "arena: already in a match" }
