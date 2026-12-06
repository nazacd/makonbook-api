package arena

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/people"
)

// Card is a player as others see them: the username if they set one, else
// "Madina K."; teachers are marked.
type Card struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Username *string `json:"username"`
	Teacher  bool    `json:"teacher"`
	PhotoURL *string `json:"photo_url"`

	kind     string
	personID int32
}

func ts(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// Player is the Arena's record of a signed-in person, made on first use.
func (e *Engine) Player(ctx context.Context, kind string, id int32) (arenadb.ArenaPlayer, error) {
	return arenadb.New(e.pool).EnsurePlayer(ctx, arenadb.EnsurePlayerParams{PersonKind: kind, PersonID: id})
}

// cards are players' cards by id; a player whose account is gone is left out.
func (e *Engine) cards(ctx context.Context, ids []int64) (map[int64]*Card, error) {
	out := map[int64]*Card{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := arenadb.New(e.pool).PlayerCards(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !r.Present {
			continue
		}
		c := &Card{ID: r.ID, Name: shortName(r.FirstName, r.LastName), Teacher: r.PersonKind == people.KindTeacher, kind: r.PersonKind, personID: r.PersonID}
		if r.Username.Valid && r.Username.String != "" {
			u := r.Username.String
			c.Username, c.Name = &u, u
		}
		if r.PhotoID.Valid {
			u := "/v1/photos/" + r.PhotoID.String
			c.PhotoURL = &u
		}
		out[r.ID] = c
	}
	return out, nil
}

// rating is a player's rating row in a subject, made at 1000 on first use.
func (e *Engine) rating(ctx context.Context, player int64, subject string) (arenadb.ArenaRating, error) {
	q := arenadb.New(e.pool)
	if err := q.EnsureRating(ctx, arenadb.EnsureRatingParams{PlayerID: player, Subject: subject}); err != nil {
		return arenadb.ArenaRating{}, err
	}
	rows, err := q.Ratings(ctx, []int64{player})
	if err != nil {
		return arenadb.ArenaRating{}, err
	}
	for _, r := range rows {
		if r.Subject == subject {
			return r, nil
		}
	}
	return arenadb.ArenaRating{}, errors.New("arena: rating not found")
}

// SubjectRating is a player's standing in a subject.
type SubjectRating struct {
	Subject string `json:"subject"`
	Rating  int    `json:"rating"`
	Best    int    `json:"best"`
	Tier    string `json:"tier"`
	Games   int    `json:"games"` // ranked
	Wins    int    `json:"wins"`
	Losses  int    `json:"losses"`
	Draws   int    `json:"draws"`
	Rank    *int   `json:"rank"`  // after a first ranked match
	Total   int    `json:"total"` // ranked players in the subject
}

func (e *Engine) standings(ctx context.Context, player int64) ([]SubjectRating, error) {
	q := arenadb.New(e.pool)
	rows, err := q.Ratings(ctx, []int64{player})
	if err != nil {
		return nil, err
	}
	out := make([]SubjectRating, 0, len(Subjects))
	for _, subject := range Subjects {
		sr := SubjectRating{Subject: subject, Rating: StartRating, Best: StartRating}
		for _, r := range rows {
			if r.Subject == subject {
				sr = SubjectRating{Subject: subject, Rating: int(r.Rating), Best: int(r.Best), Games: int(r.Games), Wins: int(r.Wins), Losses: int(r.Losses), Draws: int(r.Draws)}
			}
		}
		sr.Tier = Tier(sr.Rating)
		rk, err := q.Rank(ctx, arenadb.RankParams{Rating: int32(sr.Rating), Games: int32(sr.Games), PlayerID: player, Subject: subject}) //nolint:gosec // small
		if err != nil {
			return nil, err
		}
		sr.Total = int(rk.Total)
		if sr.Games > 0 {
			r := int(rk.Rank)
			sr.Rank = &r
		}
		out = append(out, sr)
	}
	return out, nil
}

// Record is a player's finished matches: wins, losses, draws, and runs of wins.
type Record struct {
	Matches    int `json:"matches"`
	Wins       int `json:"wins"`
	Losses     int `json:"losses"`
	Draws      int `json:"draws"`
	Streak     int `json:"streak"`      // wins in a row, up to now
	BestStreak int `json:"best_streak"` // the longest ever
}

func (e *Engine) record(ctx context.Context, player int64) (Record, error) {
	rows, err := arenadb.New(e.pool).Outcomes(ctx, pgtype.Int8{Int64: player, Valid: true})
	if err != nil {
		return Record{}, err
	}
	var r Record
	run, current := 0, true
	for _, o := range rows { // newest first
		r.Matches++
		switch o.Result.Int16 {
		case 0:
			r.Draws++
		case o.Seat:
			r.Wins++
		default:
			r.Losses++
		}
		if o.Result.Int16 != 0 && o.Result.Int16 == o.Seat {
			run++
		} else {
			if current {
				r.Streak, current = run, false
			}
			r.BestStreak = max(r.BestStreak, run)
			run = 0
		}
	}
	if current {
		r.Streak = run
	}
	r.BestStreak = max(r.BestStreak, run)
	return r, nil
}

// Settings are a player's own choices.
type Settings struct {
	Challenge string `json:"challenge"` // everyone, friends, nobody
	ShowLive  bool   `json:"show_live"`
}

// Me is GET /v1/arena/me.
type Me struct {
	Card     Card            `json:"player"`
	Settings Settings        `json:"settings"`
	Ratings  []SubjectRating `json:"ratings"`
	Record   Record          `json:"record"`
	Queue    QueueStatus     `json:"queue"`
	Playing  *string         `json:"playing"` // the match they're in, if any
	Online   int             `json:"online"`
	Live     int             `json:"live"`
	Formats  []Format        `json:"formats"`
	Cup      *CupBrief       `json:"cup"` // a cup they're still in
	// MutedUntil: they can't write in the chats until then (spec 33).
	MutedUntil *time.Time `json:"muted_until"`
}

func (e *Engine) Me(ctx context.Context, p arenadb.ArenaPlayer) (Me, error) {
	cards, err := e.cards(ctx, []int64{p.ID})
	if err != nil {
		return Me{}, err
	}
	c := cards[p.ID]
	if c == nil {
		return Me{}, ErrNotFound
	}
	st, err := e.standings(ctx, p.ID)
	if err != nil {
		return Me{}, err
	}
	rec, err := e.record(ctx, p.ID)
	if err != nil {
		return Me{}, err
	}
	online, live := e.Online()
	out := Me{Card: *c, Settings: Settings{Challenge: p.Challenge, ShowLive: p.ShowLive}, Ratings: st, Record: rec,
		Queue: e.queueStatus(p.ID), Online: online, Live: live, Formats: Formats, MutedUntil: e.mutedUntil(p)}
	if m := e.matchOf(p.ID); m != "" {
		out.Playing = &m
	}
	if out.Cup, err = e.MyCup(ctx, p.ID); err != nil {
		return Me{}, err
	}
	return out, nil
}

// SaveSettings changes a player's choices.
func (e *Engine) SaveSettings(ctx context.Context, player int64, s Settings) (Settings, error) {
	if !slices.Contains([]string{"everyone", "friends", "nobody"}, s.Challenge) {
		return Settings{}, &InvalidError{"challenge is everyone, friends or nobody"}
	}
	row, err := arenadb.New(e.pool).UpdateSettings(ctx, arenadb.UpdateSettingsParams{ID: player, Challenge: s.Challenge, ShowLive: s.ShowLive})
	if err != nil {
		return Settings{}, err
	}
	return Settings{Challenge: row.Challenge, ShowLive: row.ShowLive}, nil
}

// HistoryPoint is a rating after a ranked match.
type HistoryPoint struct {
	At     time.Time `json:"at"`
	Rating int       `json:"rating"`
}

// ActivityDay is how many matches were finished on a school day.
type ActivityDay struct {
	Day     string `json:"day"`
	Matches int    `json:"matches"`
}

// Profile is a player's page.
type Profile struct {
	Card     Card                      `json:"player"`
	Ratings  []SubjectRating           `json:"ratings"`
	Record   Record                    `json:"record"`
	History  map[string][]HistoryPoint `json:"history"`  // by subject
	Activity []ActivityDay             `json:"activity"` // the last 26 weeks with any
	Since    string                    `json:"since"`    // the first day of those 26 weeks
	Me       bool                      `json:"me"`
	Playing  *string                   `json:"playing"`  // a match they're in, if anyone may watch it
	Settings *Settings                 `json:"settings"` // their own page only
	// Where the reader stands with them: none, requested, incoming, friends;
	// whether the reader blocked them, and may challenge them.
	Relation     string `json:"relation"`
	Blocked      bool   `json:"blocked"`
	CanChallenge bool   `json:"can_challenge"`
	Online       bool   `json:"online"`
}

// ErrNoPlayer: no such player (or their account is gone).
var ErrNoPlayer = errors.New("arena: no such player")

func (e *Engine) Profile(ctx context.Context, viewer, player int64) (Profile, error) {
	q := arenadb.New(e.pool)
	p, err := q.GetPlayer(ctx, player)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, ErrNoPlayer
	}
	if err != nil {
		return Profile{}, err
	}
	cards, err := e.cards(ctx, []int64{player})
	if err != nil {
		return Profile{}, err
	}
	c := cards[player]
	if c == nil {
		return Profile{}, ErrNoPlayer
	}
	out := Profile{Card: *c, Me: viewer == player, History: map[string][]HistoryPoint{}}
	if out.Ratings, err = e.standings(ctx, player); err != nil {
		return Profile{}, err
	}
	if out.Record, err = e.record(ctx, player); err != nil {
		return Profile{}, err
	}
	hist, err := q.RatingHistory(ctx, pgtype.Int8{Int64: player, Valid: true})
	if err != nil {
		return Profile{}, err
	}
	for _, s := range Subjects {
		out.History[s] = []HistoryPoint{}
	}
	for _, h := range hist {
		out.History[h.Subject] = append(out.History[h.Subject], HistoryPoint{At: h.FinishedAt.Time, Rating: int(h.Rating)})
	}
	// 26 weeks back to a Monday, in school time.
	y, m, d := e.now().In(e.loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, e.loc)
	start := today.AddDate(0, 0, -7*25-((int(today.Weekday())+6)%7))
	out.Since = start.Format(time.DateOnly)
	days, err := q.Activity(ctx, arenadb.ActivityParams{Tz: e.loc.String(), PlayerID: pgtype.Int8{Int64: player, Valid: true}, Since: ts(start)})
	if err != nil {
		return Profile{}, err
	}
	out.Activity = make([]ActivityDay, 0, len(days))
	for _, d := range days {
		out.Activity = append(out.Activity, ActivityDay{Day: d.Day.Time.Format(time.DateOnly), Matches: int(d.N)})
	}
	if out.Me {
		out.Settings = &Settings{Challenge: p.Challenge, ShowLive: p.ShowLive}
	}
	if m := e.matchOf(player); m != "" && (out.Me || p.ShowLive) {
		out.Playing = &m
	}
	out.Online = e.online(player)
	out.Relation = "none"
	if !out.Me {
		if out.Relation, err = e.relation(ctx, viewer, player); err != nil {
			return Profile{}, err
		}
		blocked, err := arenadb.New(e.pool).Blocked(ctx, viewer)
		if err != nil {
			return Profile{}, err
		}
		out.Blocked = slices.Contains(blocked, player)
		if out.CanChallenge, err = e.mayChallenge(ctx, viewer, player); err != nil {
			return Profile{}, err
		}
	}
	return out, nil
}

// MatchSummary is a line of match history.
type MatchSummary struct {
	ID         string     `json:"id"`
	Subject    string     `json:"subject"`
	Format     string     `json:"format"`
	Kind       string     `json:"kind"`
	BestOf     int        `json:"best_of"`
	FinishedAt time.Time  `json:"finished_at"`
	Outcome    string     `json:"outcome"` // win, loss, draw (for the player whose history it is)
	Seats      []SeatView `json:"seats"`
	You        int        `json:"you"` // the player's seat
}

// Matches is a player's history, newest first, 20 at a time before a moment.
func (e *Engine) Matches(ctx context.Context, player int64, before time.Time) ([]MatchSummary, error) {
	q := arenadb.New(e.pool)
	rows, err := q.PlayerMatches(ctx, arenadb.PlayerMatchesParams{PlayerID: pgtype.Int8{Int64: player, Valid: true}, Before: ts(before), Lim: 20})
	if err != nil {
		return nil, err
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	seats, err := e.seatViews(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	out := make([]MatchSummary, 0, len(rows))
	for _, r := range rows {
		s := MatchSummary{ID: uuidString(r.ID), Subject: r.Subject, Format: r.Format, Kind: r.Kind, BestOf: int(r.BestOf), FinishedAt: r.FinishedAt.Time, Seats: seats[uuidString(r.ID)], You: int(r.Seat)}
		switch r.Result.Int16 {
		case 0:
			s.Outcome = "draw"
		case r.Seat:
			s.Outcome = "win"
		default:
			s.Outcome = "loss"
		}
		out = append(out, s)
	}
	return out, nil
}

// seatViews are finished matches' seats by match id, with the players' cards.
func (e *Engine) seatViews(ctx context.Context, q *arenadb.Queries, ids []pgtype.UUID) (map[string][]SeatView, error) {
	out := map[string][]SeatView{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.MatchSeats(ctx, ids)
	if err != nil {
		return nil, err
	}
	var players []int64
	for _, r := range rows {
		if r.PlayerID.Valid {
			players = append(players, r.PlayerID.Int64)
		}
	}
	cards, err := e.cards(ctx, players)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		v := SeatView{Seat: int(r.Seat), Rating: int(r.RatingBefore), Total: int(r.Points), GamesWon: int(r.GamesWon), Resigned: r.Resigned}
		if r.RatingAfter.Valid {
			a := int(r.RatingAfter.Int32)
			v.RatingAfter = &a
		}
		if r.PlayerID.Valid {
			v.Player = cards[r.PlayerID.Int64]
		}
		if r.Bot.Valid {
			if b, ok := BotByCode(r.Bot.String); ok {
				v.Bot = &b
			}
		}
		out[uuidString(r.MatchID)] = append(out[uuidString(r.MatchID)], v)
	}
	return out, nil
}

// BoardRow is a line of the leaderboard.
type BoardRow struct {
	Rank   int    `json:"rank"`
	Player *Card  `json:"player"`
	Rating int    `json:"rating"`
	Tier   string `json:"tier"`
	Games  int    `json:"games"`
	Wins   int    `json:"wins"`
	Losses int    `json:"losses"`
	Draws  int    `json:"draws"`
}

// Board is the leaderboard of a subject, 50 rows a page.
type Board struct {
	Subject string         `json:"subject"`
	Rows    []BoardRow     `json:"rows"`
	Total   int            `json:"total"` // ranked players (in the scope)
	Me      *SubjectRating `json:"me"`
	Offset  int            `json:"offset"`
}

// BoardQuery is what the leaderboard is asked for. Only (friends) limits it
// to those players.
type BoardQuery struct {
	Subject string
	Search  string
	Offset  int
	Only    []int64
}

func (e *Engine) Board(ctx context.Context, viewer int64, bq BoardQuery) (Board, error) {
	if !slices.Contains(Subjects, bq.Subject) {
		return Board{}, &InvalidError{"subject is math or english"}
	}
	q := arenadb.New(e.pool)
	pattern := ""
	if s := strings.TrimSpace(bq.Search); s != "" {
		pattern = "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
	}
	only := bq.Only
	if only == nil {
		only = []int64{}
	}
	rows, err := q.Board(ctx, arenadb.BoardParams{Subject: bq.Subject, OnlyIds: only, Q: pattern, Off: int32(max(0, bq.Offset)), Lim: 50}) //nolint:gosec // small
	if err != nil {
		return Board{}, err
	}
	total, err := q.BoardCount(ctx, arenadb.BoardCountParams{Subject: bq.Subject, OnlyIds: only})
	if err != nil {
		return Board{}, err
	}
	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.PlayerID
	}
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return Board{}, err
	}
	out := Board{Subject: bq.Subject, Rows: make([]BoardRow, 0, len(rows)), Total: int(total), Offset: max(0, bq.Offset)}
	for _, r := range rows {
		out.Rows = append(out.Rows, BoardRow{Rank: int(r.Rank), Player: cards[r.PlayerID], Rating: int(r.Rating), Tier: Tier(int(r.Rating)),
			Games: int(r.Games), Wins: int(r.Wins), Losses: int(r.Losses), Draws: int(r.Draws)})
	}
	st, err := e.standings(ctx, viewer)
	if err != nil {
		return Board{}, err
	}
	for _, s := range st {
		if s.Subject == bq.Subject {
			s := s
			out.Me = &s
		}
	}
	return out, nil
}
