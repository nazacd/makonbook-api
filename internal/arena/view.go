package arena

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// MatchView is a match as one person sees it: a player (You is their seat)
// or a spectator (You 0). Nobody sees the key or the other seat's choice
// before the reveal.
type MatchView struct {
	ID         string        `json:"id"`
	Subject    string        `json:"subject"`
	Format     string        `json:"format"`
	Questions  int           `json:"questions"`
	Seconds    int           `json:"seconds"`
	BestOf     int           `json:"best_of"`
	Kind       string        `json:"kind"`
	Topics     []string      `json:"topics"`
	Public     bool          `json:"public"`
	Status     string        `json:"status"` // playing, finished, aborted
	Phase      string        `json:"phase"`  // countdown, question, reveal, break, finished
	Game       int           `json:"game"`
	Index      int           `json:"index"` // the question within the game, from 0
	Count      int           `json:"count"` // questions in this game
	EndsAt     *time.Time    `json:"phase_ends_at"`
	ServerTime time.Time     `json:"server_time"`
	Seats      []SeatView    `json:"seats"`
	You        int           `json:"you"`
	Spectators int           `json:"spectators"`
	Question   *QuestionView `json:"question"`
	Reveal     *Reveal       `json:"reveal"`
	Games      []GameView    `json:"games"`
	Result     *int          `json:"result"` // the winning seat, 0 a draw; null while playing
	CreatedAt  time.Time     `json:"created_at"`
	FinishedAt *time.Time    `json:"finished_at"`
}

// SeatView is a seat: a player or a bot, their rating and points.
type SeatView struct {
	Seat        int     `json:"seat"`
	Player      *Card   `json:"player"`
	Bot         *Bot    `json:"bot"`
	Rating      int     `json:"rating"`       // before the match
	RatingAfter *int    `json:"rating_after"` // ranked, once finished
	Points      int     `json:"points"`       // in the game being played
	Total       int     `json:"total"`        // every game's together
	GamesWon    int     `json:"games_won"`
	Answered    bool    `json:"answered"` // the open question
	Choice      *string `json:"choice"`   // the viewer's own, or anyone's after the reveal
	Resigned    bool    `json:"resigned"`
}

// QuestionView is the open question without its key.
type QuestionView struct {
	ID         string                        `json:"id"`
	Passage    *string                       `json:"passage"`
	Stem       string                        `json:"stem"`
	Choices    map[string]string             `json:"choices"`
	Figures    []practice.Figure             `json:"figures"`
	Images     map[string]practice.ImageLink `json:"images"`
	Domain     string                        `json:"domain"`
	Skill      string                        `json:"skill"`
	Difficulty *string                       `json:"difficulty"`
}

// Reveal is the answer to the question just closed and how each seat did.
type Reveal struct {
	Correct string       `json:"correct"`
	Answers []SeatAnswer `json:"answers"`
}

// SeatAnswer is one seat's answer to a question.
type SeatAnswer struct {
	Seat    int     `json:"seat"`
	Choice  *string `json:"choice"`
	Correct bool    `json:"correct"`
	Points  int     `json:"points"`
	Ms      int     `json:"ms"`
}

// GameView is a game's score.
type GameView struct {
	Game   int    `json:"game"`
	Points [2]int `json:"points"`
	Done   bool   `json:"done"`
}

func (l *live) questionView(id string) *QuestionView {
	q, ok := l.content[id]
	if !ok {
		return nil
	}
	v := &QuestionView{ID: q.ID, Passage: q.Passage, Stem: q.Stem, Choices: q.Choices, Figures: q.Figures, Images: map[string]practice.ImageLink{},
		Domain: q.Domain, Skill: q.Skill, Difficulty: q.Difficulty}
	if v.Figures == nil {
		v.Figures = []practice.Figure{}
	}
	for _, f := range q.Figures {
		if link, ok := l.links[f.Key]; ok {
			v.Images[f.Key] = link
		}
	}
	return v
}

// view is the match for a seat (0: a spectator). Called under the lock.
func (l *live) view(you int) MatchView {
	v := MatchView{
		ID: l.id, Subject: l.subject, Format: l.format, Questions: l.questions, Seconds: l.seconds, BestOf: l.bestOf, Kind: l.kind,
		Topics: l.topics, Public: l.public, Status: l.status, Phase: l.phase, Game: l.game, Index: l.index, ServerTime: l.e.now(),
		You: you, Spectators: l.e.spectators(l.id), CreatedAt: l.createdAt, Games: []GameView{},
	}
	if l.game >= 1 && l.game <= len(l.games) {
		v.Count = len(l.cur().ids)
	}
	if l.status == statusPlaying {
		e := l.endsAt
		v.EndsAt = &e
	} else {
		r, f := l.result, l.finishedAt
		v.Result, v.FinishedAt = &r, &f
	}
	points := l.gamePoints(l.game)
	for i, s := range l.seats {
		sv := SeatView{Seat: i + 1, Player: s.card, Bot: s.bot, Rating: s.rating, RatingAfter: s.after, Total: s.total, GamesWon: s.won, Resigned: s.resigned}
		if !l.cur().done {
			sv.Points = points[i]
		} else {
			sv.Points = l.cur().points[i]
		}
		if a, ok := l.answers[[3]int{l.game, l.index, i + 1}]; ok {
			sv.Answered = true
			if you == i+1 || l.phase != phaseQuestion {
				sv.Choice = a.choice
			}
		}
		v.Seats = append(v.Seats, sv)
	}
	if l.status == statusPlaying && (l.phase == phaseQuestion || l.phase == phaseReveal) {
		v.Question = l.questionView(l.cur().ids[l.index])
	}
	if l.phase == phaseReveal {
		q := l.content[l.cur().ids[l.index]]
		rv := &Reveal{}
		if q.Key != nil {
			rv.Correct = *q.Key
		}
		for s := 1; s <= 2; s++ {
			a := l.answers[[3]int{l.game, l.index, s}]
			rv.Answers = append(rv.Answers, SeatAnswer{Seat: s, Choice: a.choice, Correct: a.correct, Points: a.points, Ms: a.ms})
		}
		v.Reveal = rv
	}
	for i, g := range l.games {
		gv := GameView{Game: i + 1, Done: g.done, Points: g.points}
		if !g.done {
			gv.Points = l.gamePoints(i + 1)
		}
		v.Games = append(v.Games, gv)
	}
	return v
}

// Match is a match as viewer sees it: live from the engine, or as stored
// once it's over.
func (e *Engine) Match(ctx context.Context, viewer int64, id string) (MatchView, error) {
	if l := e.get(id); l != nil {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.view(l.seatOf(viewer)), nil
	}
	uid, ok := parseUUID(id)
	if !ok {
		return MatchView{}, ErrNotFound
	}
	q := arenadb.New(e.pool)
	m, err := q.GetMatch(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return MatchView{}, ErrNotFound
	}
	if err != nil {
		return MatchView{}, err
	}
	seats, err := e.seatViews(ctx, q, []pgtype.UUID{uid})
	if err != nil {
		return MatchView{}, err
	}
	games, err := q.MatchGames(ctx, uid)
	if err != nil {
		return MatchView{}, err
	}
	v := MatchView{
		ID: id, Subject: m.Subject, Format: m.Format, Questions: int(m.Questions), Seconds: int(m.Seconds), BestOf: int(m.BestOf), Kind: m.Kind,
		Topics: m.Topics, Public: m.Public, Status: m.Status, Phase: phaseFinished, ServerTime: e.now(), Seats: seats[id], CreatedAt: m.CreatedAt.Time,
		Games: []GameView{},
	}
	if v.Topics == nil {
		v.Topics = []string{}
	}
	for _, s := range v.Seats {
		if s.Player != nil && s.Player.ID == viewer {
			v.You = s.Seat
		}
	}
	for _, g := range games {
		v.Games = append(v.Games, GameView{Game: int(g.Game), Points: [2]int{int(g.Points1), int(g.Points2)}, Done: g.FinishedAt.Valid})
	}
	if len(games) > 0 {
		last := games[len(games)-1]
		v.Game, v.Count = int(last.Game), len(last.QuestionIds)
		for i := range v.Seats {
			if i < 2 {
				v.Seats[i].Points = v.Games[len(v.Games)-1].Points[i]
			}
		}
	}
	if m.Result.Valid {
		r := int(m.Result.Int16)
		v.Result = &r
	}
	if m.FinishedAt.Valid {
		f := m.FinishedAt.Time
		v.FinishedAt = &f
	}
	if m.Status == statusPlaying {
		// Not in this engine's memory: the server is starting again.
		v.Phase = phaseCountdown
	}
	return v, nil
}

// ReviewItem is a question of a finished match with its key, explanation
// and both answers.
type ReviewItem struct {
	Game        int          `json:"game"`
	Index       int          `json:"index"`
	Question    QuestionView `json:"question"`
	Correct     string       `json:"correct"`
	Explanation string       `json:"explanation"`
	Answers     []SeatAnswer `json:"answers"`
}

// Review is a finished match, question by question.
type Review struct {
	Match MatchView    `json:"match"`
	Items []ReviewItem `json:"items"`
}

// ErrNotOver: a match can be reviewed once it's over.
var ErrNotOver = errors.New("arena: the match isn't over")

func (e *Engine) Review(ctx context.Context, viewer int64, id string) (Review, error) {
	m, err := e.Match(ctx, viewer, id)
	if err != nil {
		return Review{}, err
	}
	if m.Status == statusPlaying {
		return Review{}, ErrNotOver
	}
	uid, _ := parseUUID(id)
	q := arenadb.New(e.pool)
	games, err := q.MatchGames(ctx, uid)
	if err != nil {
		return Review{}, err
	}
	answers, err := q.MatchAnswers(ctx, uid)
	if err != nil {
		return Review{}, err
	}
	var ids, keys []string
	for _, g := range games {
		for _, qid := range g.QuestionIds {
			ids = append(ids, uuidString(qid))
		}
	}
	content, err := e.bank.BankQuestions(ctx, ids)
	if err != nil {
		return Review{}, err
	}
	for _, q := range content {
		for _, f := range q.Figures {
			keys = append(keys, f.Key)
		}
	}
	links, err := e.bank.FigureLinks(ctx, keys)
	if err != nil {
		return Review{}, err
	}
	l := &live{content: content, links: links}
	byKey := map[[3]int]SeatAnswer{}
	for _, a := range answers {
		sa := SeatAnswer{Seat: int(a.Seat), Correct: a.Correct, Points: int(a.Points), Ms: int(a.Ms)}
		if a.Choice.Valid {
			c := a.Choice.String
			sa.Choice = &c
		}
		byKey[[3]int{int(a.Game), int(a.Idx), int(a.Seat)}] = sa
	}
	out := Review{Match: m, Items: []ReviewItem{}}
	for _, g := range games {
		for i, qid := range g.QuestionIds {
			id := uuidString(qid)
			qv := l.questionView(id)
			if qv == nil {
				continue // the question was removed from the bank
			}
			item := ReviewItem{Game: int(g.Game), Index: i, Question: *qv, Explanation: content[id].Explanation}
			if k := content[id].Key; k != nil {
				item.Correct = *k
			}
			any := false
			for s := 1; s <= 2; s++ {
				a, ok := byKey[[3]int{int(g.Game), i, s}]
				if !ok {
					a = SeatAnswer{Seat: s}
				} else {
					any = true
				}
				item.Answers = append(item.Answers, a)
			}
			if any {
				out.Items = append(out.Items, item)
			}
		}
	}
	return out, nil
}
