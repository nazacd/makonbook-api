package arena

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// recover takes up the matches that were playing when the server stopped:
// the question that was open is asked again (after a countdown) and the games
// before it stand. A match left far too long is called off.
func (e *Engine) recover(ctx context.Context) error {
	q := arenadb.New(e.pool)
	rows, err := q.PlayingMatches(ctx)
	if err != nil {
		return err
	}
	for _, m := range rows {
		if e.now().Sub(m.CreatedAt.Time) > staleAfter {
			if err := q.AbortMatch(ctx, m.ID); err != nil {
				return err
			}
			continue
		}
		if err := e.resume(ctx, m); err != nil {
			e.log.Error("arena: resume a match", "match", uuidString(m.ID), "err", err)
			if err := q.AbortMatch(ctx, m.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) resume(ctx context.Context, m arenadb.ArenaMatch) error {
	q := arenadb.New(e.pool)
	var st state
	_ = json.Unmarshal(m.State, &st)
	l := &live{
		e: e, id: uuidString(m.ID), uid: m.ID, subject: m.Subject, format: m.Format, kind: m.Kind, questions: int(m.Questions), seconds: int(m.Seconds),
		bestOf: int(m.BestOf), topics: m.Topics, public: m.Public, createdAt: m.CreatedAt.Time, status: statusPlaying,
		answers: map[[3]int]answer{}, content: map[string]practice.PackageQuestion{}, links: map[string]practice.ImageLink{},
	}
	if l.topics == nil {
		l.topics = []string{}
	}
	seats, err := q.MatchSeats(ctx, []pgtype.UUID{m.ID})
	if err != nil {
		return err
	}
	var players []int64
	for _, s := range seats {
		ls := &seat{rating: int(s.RatingBefore)}
		if s.Bot.Valid {
			b, ok := BotByCode(s.Bot.String)
			if !ok {
				return &InvalidError{"unknown bot " + s.Bot.String}
			}
			ls.bot = &b
		} else if s.PlayerID.Valid {
			ls.player = s.PlayerID.Int64
			players = append(players, ls.player)
			if r, err := e.rating(ctx, ls.player, l.subject); err == nil {
				ls.games = int(r.Games)
			}
		} else {
			return &InvalidError{"a seat's player is gone"}
		}
		if s.Seat >= 1 && s.Seat <= 2 {
			l.seats[s.Seat-1] = ls
		}
	}
	if l.seats[0] == nil || l.seats[1] == nil {
		return &InvalidError{"a seat is missing"}
	}
	cards, err := e.cards(ctx, players)
	if err != nil {
		return err
	}
	for _, s := range l.seats {
		if s.player != 0 {
			s.card = cards[s.player]
		}
	}
	games, err := q.MatchGames(ctx, m.ID)
	if err != nil || len(games) == 0 {
		return &InvalidError{"no games"}
	}
	var ids []string
	for _, g := range games {
		lg := &liveGame{done: g.FinishedAt.Valid, points: [2]int{int(g.Points1), int(g.Points2)}}
		for _, id := range g.QuestionIds {
			lg.ids = append(lg.ids, uuidString(id))
		}
		ids = append(ids, lg.ids...)
		l.games = append(l.games, lg)
		if lg.done {
			l.seats[0].total += lg.points[0]
			l.seats[1].total += lg.points[1]
			switch {
			case lg.points[0] > lg.points[1]:
				l.seats[0].won++
			case lg.points[1] > lg.points[0]:
				l.seats[1].won++
			}
		}
	}
	if err := l.load(ctx, ids); err != nil {
		return err
	}
	l.game = len(l.games)
	cur := l.games[l.game-1]
	l.index = 0
	if !cur.done && st.Game == l.game {
		l.index = min(max(0, st.Index), len(cur.ids)-1)
	}
	if err := q.DeleteAnswers(ctx, arenadb.DeleteAnswersParams{MatchID: m.ID, Game: int16(l.game), Idx: int16(l.index)}); err != nil { //nolint:gosec // small
		return err
	}
	answers, err := q.MatchAnswers(ctx, m.ID)
	if err != nil {
		return err
	}
	for _, a := range answers {
		an := answer{correct: a.Correct, ms: int(a.Ms), points: int(a.Points)}
		if a.Choice.Valid {
			c := a.Choice.String
			an.choice = &c
		}
		l.answers[[3]int{int(a.Game), int(a.Idx), int(a.Seat)}] = an
	}
	if !e.claim(l, players) {
		return &InvalidError{"a player is in another match"}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if cur.done {
		// Between two games: the next one starts after the break.
		token := l.setPhase(phaseBreak, l.e.t.Break)
		l.afterPhase(token, l.e.t.Break, l.nextGame)
	} else {
		token := l.setPhase(phaseCountdown, l.e.t.Countdown)
		l.afterPhase(token, l.e.t.Countdown, l.openQuestion)
	}
	l.publish()
	return nil
}
