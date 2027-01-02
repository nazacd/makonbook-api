package arena

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/people"
)

// Cups (spec 32.12): tournaments any player can make, played live. Players
// join until the start; then they are seeded by rating and play round by
// round, every tie of a round at once. Twelve players or more play groups
// of three or four first (a round robin: a win 3 points, a draw 1, the top
// two through), then a knockout; fewer go straight to the knockout, the top
// seeds with byes. A knockout tie that ends level goes to the higher seed.
// Whoever isn't there when a round starts (no stream open, or in another
// match) has CupGrace to turn up; then the tie is theirs to lose. The places
// are the final's two and the better of the semi-finals' losers; a cup of
// four players or more gives its podium XP. Cups live in the database: the
// engine's loop (cupLoop) moves them on, so a restart picks up where it was.

const (
	CupRegistration = "registration"
	CupGroups       = "groups"
	CupKnockout     = "knockout"
	CupFinished     = "finished"
	CupCancelled    = "cancelled"

	stageGroup    = "group"
	stageKnockout = "knockout"
	tieWaiting    = "waiting"
	tiePlaying    = "playing"
	tieDone       = "done"

	cupGroupsFrom = 12 // players from which a cup plays groups first
	cupMaxOpen    = 3  // cups a player may have waiting to start
	cupMinPodium  = 4  // players a cup needs for its podium to earn XP
	cupNameMax    = 60
	cupHorizon    = 14 * 24 * time.Hour
	cupKeep       = 7 * 24 * time.Hour // finished cups stay in the list this long
)

const groupNames = "ABCDEFGH" // 32 players make 8 groups at most

// CupSizes: how many players a cup may take.
var CupSizes = []int{4, 8, 16, 32}

// Errors of cups.
var (
	ErrNoCup         = errors.New("arena: no such cup")
	ErrCupFull       = errors.New("arena: the cup is full")
	ErrCupStarted    = errors.New("arena: the cup has started")
	ErrWrongPassword = errors.New("arena: wrong password")
	ErrNotCreator    = errors.New("arena: not the cup's creator")
	ErrTooFewPlayers = errors.New("arena: too few players")
	ErrTooManyCups   = errors.New("arena: too many cups waiting to start")
)

// CupInput is a cup to make.
type CupInput struct {
	Name     string    `json:"name"`
	Public   bool      `json:"public"`
	Password string    `json:"password"`
	Subject  string    `json:"subject"`
	Format   string    `json:"format"`
	BestOf   int       `json:"best_of"`
	Size     int       `json:"size"`
	StartsAt time.Time `json:"starts_at"`
	Join     bool      `json:"join"` // the maker plays too
}

func (in *CupInput) check(now time.Time) error {
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > cupNameMax {
		return &InvalidError{fmt.Sprintf("a name of 1 to %d characters", cupNameMax)}
	}
	if !slices.Contains(Subjects, in.Subject) {
		return &InvalidError{"subject is math or english"}
	}
	if _, ok := FormatOf(in.Format); !ok {
		return &InvalidError{"format is bullet, blitz or rapid"}
	}
	if in.BestOf != 1 && in.BestOf != 3 {
		return &InvalidError{"best of 1 or 3"}
	}
	if !slices.Contains(CupSizes, in.Size) {
		return &InvalidError{"size is 4, 8, 16 or 32"}
	}
	if in.Password != "" && (utf8.RuneCountInString(in.Password) < 4 || len(in.Password) > 64) {
		return &InvalidError{"a password of 4 to 64 characters"}
	}
	switch {
	case in.StartsAt.IsZero() || in.StartsAt.Before(now.Add(-time.Minute)):
		return &InvalidError{"a start in the future"}
	case in.StartsAt.After(now.Add(cupHorizon)):
		return &InvalidError{"a start within two weeks"}
	case in.StartsAt.Before(now.Add(time.Minute)):
		in.StartsAt = now.Add(time.Minute)
	}
	return nil
}

// CupSummary is a cup as the list shows it.
type CupSummary struct {
	ID          string     `json:"id"`
	Code        *string    `json:"code"` // for listed cups, and for its maker and players
	Name        string     `json:"name"`
	Official    bool       `json:"official"` // made by a teacher
	Public      bool       `json:"public"`
	HasPassword bool       `json:"has_password"`
	Subject     string     `json:"subject"`
	Format      string     `json:"format"`
	BestOf      int        `json:"best_of"`
	Size        int        `json:"size"`
	Players     int        `json:"players"`
	Creator     *Card      `json:"creator"`
	StartsAt    time.Time  `json:"starts_at"`
	Status      string     `json:"status"`
	Round       int        `json:"round"`
	RoundAt     *time.Time `json:"round_at"`
	Joined      bool       `json:"joined"`
	Mine        bool       `json:"mine"`
	Winner      *Card      `json:"winner"`
	CreatedAt   time.Time  `json:"created_at"`
	FinishedAt  *time.Time `json:"finished_at"`
}

// Cup is a cup's page: its players, groups and ties.
type Cup struct {
	CupSummary
	KnockoutFrom *int         `json:"knockout_from"` // the first knockout round, once known
	Rounds       int          `json:"rounds"`        // how many rounds in all, once started
	Entrants     []CupEntrant `json:"entrants"`
	Groups       []CupGroup   `json:"groups"`
	Ties         []CupTie     `json:"ties"`
	ServerTime   time.Time    `json:"server_time"`
}

// CupEntrant is a player in a cup.
type CupEntrant struct {
	Player *Card   `json:"player"`
	Rating int     `json:"rating"`
	Seed   *int    `json:"seed"`
	Group  *string `json:"group"`
	Place  *int    `json:"place"`
	Out    bool    `json:"out"` // knocked out, or not through the groups
}

// CupGroup is a group's table.
type CupGroup struct {
	Name string     `json:"name"`
	Rows []GroupRow `json:"rows"`
}

// GroupRow is a player's line in a group's table.
type GroupRow struct {
	Player  *Card `json:"player"`
	Played  int   `json:"played"`
	Won     int   `json:"won"`
	Drawn   int   `json:"drawn"`
	Lost    int   `json:"lost"`
	Points  int   `json:"points"`
	For     int   `json:"for"`
	Against int   `json:"against"`
	Through bool  `json:"through"` // top two (once the groups are over)

	id, seed int64
}

// CupTie is a tie: two players in a round (a null side: a bye, or not known
// yet).
type CupTie struct {
	ID      int64   `json:"id"`
	Stage   string  `json:"stage"`
	Round   int     `json:"round"`
	Group   *string `json:"group"`
	Slot    int     `json:"slot"`
	P1      *Card   `json:"p1"`
	P2      *Card   `json:"p2"`
	MatchID *string `json:"match_id"`
	Status  string  `json:"status"`
	Winner  *int64  `json:"winner"`
	Score1  int     `json:"score1"`
	Score2  int     `json:"score2"`
	Forfeit bool    `json:"forfeit"`
	Bye     bool    `json:"bye"`
}

// CupEvent is the stream's `cup` event: something changed in a cup the
// reader plays in; with a match id, their tie has started.
type CupEvent struct {
	CupID   string     `json:"cup_id"`
	Status  string     `json:"status"`
	Round   int        `json:"round"`
	RoundAt *time.Time `json:"round_at"`
	MatchID *string    `json:"match_id"`
}

// CupBrief is the cup a player is still in, for the lobby.
type CupBrief struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	Round  int       `json:"round"`
	At     time.Time `json:"at"` // its start, or its next round's
}

// Making, joining, leaving --------------------------------------------------

// MakeCup makes a cup; a teacher's is official. The maker joins it if asked.
func (e *Engine) MakeCup(ctx context.Context, p arenadb.ArenaPlayer, in CupInput) (Cup, error) {
	if isDemo(p) {
		return Cup{}, ErrDemo
	}
	if err := in.check(e.now()); err != nil {
		return Cup{}, err
	}
	waits, err := e.checkCupName(ctx, p, in.Name)
	if err != nil {
		return Cup{}, err
	}
	var hash pgtype.Text
	if in.Password != "" {
		h, err := e.hasher.Hash(in.Password)
		if err != nil {
			return Cup{}, err
		}
		hash = pgtype.Text{String: h, Valid: true}
	}
	var c arenadb.ArenaCup
	err = pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		n, err := q.OpenCupsBy(ctx, pgtype.Int8{Int64: p.ID, Valid: true})
		if err != nil {
			return err
		}
		if n >= cupMaxOpen {
			return ErrTooManyCups
		}
		for try := 0; ; try++ {
			code, name := newCode(), in.Name
			if waits {
				name = "Cup " + code
			}
			c, err = q.InsertCup(ctx, arenadb.InsertCupParams{
				Code: code, Name: name, Official: p.PersonKind == people.KindTeacher, Public: in.Public,
				Subject: in.Subject, Format: in.Format, BestOf: int16(in.BestOf), Size: int16(in.Size), //nolint:gosec // checked
				PasswordHash: hash, Creator: pgtype.Int8{Int64: p.ID, Valid: true}, StartsAt: ts(in.StartsAt),
			})
			var pgErr *pgconn.PgError
			if err != nil && errors.As(err, &pgErr) && pgErr.Code == "23505" && try < 3 {
				continue // the code was taken
			}
			if err != nil {
				return err
			}
			break
		}
		if waits {
			if err := moderation.Wait(ctx, tx, moderation.Waiting{Kind: moderation.WaitCupName, Subject: uuidString(c.ID),
				PersonKind: p.PersonKind, PersonID: p.PersonID, Text: in.Name}); err != nil {
				return err
			}
		}
		if in.Join {
			_, err = q.JoinCup(ctx, arenadb.JoinCupParams{CupID: c.ID, PlayerID: p.ID})
		}
		return err
	})
	if err != nil {
		return Cup{}, err
	}
	if c.Public {
		e.announceCup(ctx, c)
	}
	return e.Cup(ctx, p.ID, uuidString(c.ID))
}

// announceCup puts a listed cup's card in the global chat.
func (e *Engine) announceCup(ctx context.Context, c arenadb.ArenaCup) {
	kind := "New cup"
	if c.Official {
		kind = "Official cup"
	}
	f, _ := FormatOf(c.Format)
	meta := fmt.Sprintf("%s %s, up to %d players", subjectName(c.Subject), f.Name, c.Size)
	if c.BestOf == 3 {
		meta += ", best of 3"
	}
	card := map[string]any{
		"kind": kind, "title": c.Name, "meta": meta,
		"status": "starts " + e.local(c.StartsAt.Time).Format("Mon 2 Jan, 15:04"),
		"link":   "/arena/cups/" + uuidString(c.ID),
	}
	if err := e.SystemMessage(ctx, card); err != nil {
		e.log.Error("arena: announce a cup", "err", err)
	}
}

func subjectName(s string) string {
	if s == "english" {
		return "English"
	}
	return "Math"
}

func (e *Engine) local(t time.Time) time.Time {
	if e.loc == nil {
		return t
	}
	return t.In(e.loc)
}

func (e *Engine) cupOf(ctx context.Context, q *arenadb.Queries, id string, lock bool) (arenadb.ArenaCup, error) {
	uid, ok := parseUUID(id)
	if !ok {
		return arenadb.ArenaCup{}, ErrNoCup
	}
	var c arenadb.ArenaCup
	var err error
	if lock {
		c, err = q.LockCup(ctx, uid)
	} else {
		c, err = q.GetCup(ctx, uid)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNoCup
	}
	return c, err
}

// JoinCup puts a player in a cup that hasn't started (by its id, or by its
// code when id is "").
func (e *Engine) JoinCup(ctx context.Context, player int64, id, code, password string) (Cup, error) {
	if id == "" {
		c, err := arenadb.New(e.pool).CupByCode(ctx, strings.ToUpper(strings.TrimSpace(code)))
		if errors.Is(err, pgx.ErrNoRows) {
			return Cup{}, ErrNoCup
		}
		if err != nil {
			return Cup{}, err
		}
		id = uuidString(c.ID)
	}
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		if p, err := q.GetPlayer(ctx, player); err != nil {
			return err
		} else if isDemo(p) {
			return ErrDemo
		}
		c, err := e.cupOf(ctx, q, id, true)
		if err != nil {
			return err
		}
		if c.Status != CupRegistration {
			return ErrCupStarted
		}
		if c.PasswordHash.Valid && !e.hasher.Verify(c.PasswordHash.String, password) {
			return ErrWrongPassword
		}
		if c.Creator.Valid && c.Creator.Int64 != player {
			blocked, err := e.blockedEitherWay(ctx, player)
			if err != nil {
				return err
			}
			if blocked[c.Creator.Int64] {
				return ErrBlocked
			}
		}
		n, err := q.CupPlayerCount(ctx, c.ID)
		if err != nil {
			return err
		}
		if int(n) >= int(c.Size) {
			return ErrCupFull
		}
		_, err = q.JoinCup(ctx, arenadb.JoinCupParams{CupID: c.ID, PlayerID: player})
		return err
	})
	if err != nil {
		return Cup{}, err
	}
	return e.Cup(ctx, player, id)
}

// LeaveCup takes a player out of a cup that hasn't started.
func (e *Engine) LeaveCup(ctx context.Context, player int64, id string) (Cup, error) {
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		c, err := e.cupOf(ctx, q, id, true)
		if err != nil {
			return err
		}
		if c.Status != CupRegistration {
			return ErrCupStarted
		}
		_, err = q.LeaveCup(ctx, arenadb.LeaveCupParams{CupID: c.ID, PlayerID: player})
		return err
	})
	if err != nil {
		return Cup{}, err
	}
	return e.Cup(ctx, player, id)
}

// CancelCup: its maker calls off a cup that hasn't started.
func (e *Engine) CancelCup(ctx context.Context, player int64, id string) error {
	var players []int64
	var c arenadb.ArenaCup
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		var err error
		if c, err = e.cupOf(ctx, q, id, true); err != nil {
			return err
		}
		if !c.Creator.Valid || c.Creator.Int64 != player {
			return ErrNotCreator
		}
		if c.Status != CupRegistration {
			return ErrCupStarted
		}
		rows, err := q.CupPlayers(ctx, c.ID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			players = append(players, r.PlayerID)
		}
		return q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupCancelled, ID: c.ID})
	})
	if err != nil {
		return err
	}
	e.cupNotify(players, CupEvent{CupID: id, Status: CupCancelled})
	return nil
}

// StartCupNow: its maker starts a cup before its time, with two players or more.
func (e *Engine) StartCupNow(ctx context.Context, player int64, id string) (Cup, error) {
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		c, err := e.cupOf(ctx, q, id, true)
		if err != nil {
			return err
		}
		if !c.Creator.Valid || c.Creator.Int64 != player {
			return ErrNotCreator
		}
		if c.Status != CupRegistration {
			return ErrCupStarted
		}
		n, err := q.CupPlayerCount(ctx, c.ID)
		if err != nil {
			return err
		}
		if n < 2 {
			return ErrTooFewPlayers
		}
		return q.StartCupNow(ctx, arenadb.StartCupNowParams{Now: ts(e.now()), ID: c.ID})
	})
	if err != nil {
		return Cup{}, err
	}
	if err := e.beginCup(ctx, id); err != nil {
		return Cup{}, err
	}
	e.nudgeCups() // its first ties start at once
	return e.Cup(ctx, player, id)
}

// Reading ------------------------------------------------------------------

// Cups lists the listed cups and the reader's own.
func (e *Engine) Cups(ctx context.Context, player int64) ([]CupSummary, error) {
	rows, err := arenadb.New(e.pool).ListCups(ctx, arenadb.ListCupsParams{Player: player, Since: ts(e.now().Add(-cupKeep))})
	if err != nil {
		return nil, err
	}
	var ids []int64
	for _, r := range rows {
		if r.Creator.Valid {
			ids = append(ids, r.Creator.Int64)
		}
		if r.Winner != 0 {
			ids = append(ids, r.Winner)
		}
	}
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]CupSummary, 0, len(rows))
	for _, r := range rows {
		s := summaryOf(arenadb.ArenaCup{
			ID: r.ID, Code: r.Code, Name: r.Name, Official: r.Official, Public: r.Public, Subject: r.Subject, Format: r.Format, BestOf: r.BestOf,
			Size: r.Size, PasswordHash: r.PasswordHash, Creator: r.Creator, StartsAt: r.StartsAt, Status: r.Status, Round: r.Round,
			RoundAt: r.RoundAt, KnockoutFrom: r.KnockoutFrom, CreatedAt: r.CreatedAt, FinishedAt: r.FinishedAt,
		}, player, r.Joined, cards)
		s.Players = int(r.Players)
		if r.Winner != 0 {
			s.Winner = cards[r.Winner]
		}
		out = append(out, s)
	}
	return out, nil
}

func summaryOf(c arenadb.ArenaCup, reader int64, joined bool, cards map[int64]*Card) CupSummary {
	s := CupSummary{
		ID: uuidString(c.ID), Name: c.Name, Official: c.Official, Public: c.Public, HasPassword: c.PasswordHash.Valid,
		Subject: c.Subject, Format: c.Format, BestOf: int(c.BestOf), Size: int(c.Size), StartsAt: c.StartsAt.Time,
		Status: c.Status, Round: int(c.Round), Joined: joined, CreatedAt: c.CreatedAt.Time,
	}
	if c.Creator.Valid {
		s.Creator = cards[c.Creator.Int64]
		s.Mine = c.Creator.Int64 == reader
	}
	if c.Public || s.Mine || joined {
		code := c.Code
		s.Code = &code
	}
	if c.RoundAt.Valid {
		t := c.RoundAt.Time
		s.RoundAt = &t
	}
	if c.FinishedAt.Valid {
		t := c.FinishedAt.Time
		s.FinishedAt = &t
	}
	return s
}

// Cup is a cup's page as the reader sees it.
func (e *Engine) Cup(ctx context.Context, reader int64, id string) (Cup, error) {
	q := arenadb.New(e.pool)
	c, err := e.cupOf(ctx, q, id, false)
	if err != nil {
		return Cup{}, err
	}
	members, err := q.CupPlayers(ctx, c.ID)
	if err != nil {
		return Cup{}, err
	}
	ties, err := q.CupTies(ctx, c.ID)
	if err != nil {
		return Cup{}, err
	}
	ids := make([]int64, 0, len(members)+1)
	joined := false
	for _, m := range members {
		ids = append(ids, m.PlayerID)
		joined = joined || m.PlayerID == reader
	}
	if c.Creator.Valid {
		ids = append(ids, c.Creator.Int64)
	}
	cards, err := e.cards(ctx, ids)
	if err != nil {
		return Cup{}, err
	}
	ratings, err := q.Ratings(ctx, ids)
	if err != nil {
		return Cup{}, err
	}
	rating := map[int64]int{}
	for _, r := range ratings {
		if r.Subject == c.Subject {
			rating[r.PlayerID] = int(r.Rating)
		}
	}
	out := Cup{CupSummary: summaryOf(c, reader, joined, cards), ServerTime: e.now()}
	out.Players = len(members)
	if c.KnockoutFrom.Valid {
		k := int(c.KnockoutFrom.Int16)
		out.KnockoutFrom = &k
	}
	out.Ties = make([]CupTie, 0, len(ties))
	for _, t := range ties {
		out.Rounds = max(out.Rounds, int(t.Round))
		out.Ties = append(out.Ties, tieOf(t, cards))
	}
	out.Groups = groupTables(members, ties, cards, c.Status != CupGroups)
	out.Entrants = make([]CupEntrant, 0, len(members))
	gone := knockedOut(members, ties, c.Status)
	for _, m := range members {
		en := CupEntrant{Player: cards[m.PlayerID], Rating: StartRating, Out: gone[m.PlayerID]}
		if r, ok := rating[m.PlayerID]; ok {
			en.Rating = r
		}
		if m.Seed.Valid {
			s := int(m.Seed.Int16)
			en.Seed = &s
		}
		if m.Grp.Valid {
			g := m.Grp.String
			en.Group = &g
		}
		if m.Place.Valid {
			p := int(m.Place.Int16)
			en.Place = &p
			if p == 1 {
				out.Winner = en.Player
			}
		}
		if en.Player != nil {
			out.Entrants = append(out.Entrants, en)
		}
	}
	return out, nil
}

func tieOf(t arenadb.ArenaCupTie, cards map[int64]*Card) CupTie {
	v := CupTie{ID: t.ID, Stage: t.Stage, Round: int(t.Round), Slot: int(t.Slot), Status: t.Status, Score1: int(t.Score1), Score2: int(t.Score2), Forfeit: t.Forfeit}
	if t.Grp.Valid {
		g := t.Grp.String
		v.Group = &g
	}
	if t.P1.Valid {
		v.P1 = cards[t.P1.Int64]
	}
	if t.P2.Valid {
		v.P2 = cards[t.P2.Int64]
	}
	if t.MatchID.Valid {
		m := uuidString(t.MatchID)
		v.MatchID = &m
	}
	if t.Winner.Valid {
		w := t.Winner.Int64
		v.Winner = &w
	}
	v.Bye = t.Status == tieDone && !t.MatchID.Valid && !t.Forfeit && (t.P1.Valid != t.P2.Valid)
	return v
}

// knockedOut: players who lost a knockout tie, or didn't get through the
// groups.
func knockedOut(members []arenadb.ArenaCupPlayer, ties []arenadb.ArenaCupTie, status string) map[int64]bool {
	out := map[int64]bool{}
	inKnockout := map[int64]bool{}
	for _, t := range ties {
		if t.Stage != stageKnockout {
			continue
		}
		for _, p := range []pgtype.Int8{t.P1, t.P2} {
			if p.Valid {
				inKnockout[p.Int64] = true
				if t.Status == tieDone && (!t.Winner.Valid || t.Winner.Int64 != p.Int64) {
					out[p.Int64] = true
				}
			}
		}
	}
	if status == CupKnockout || status == CupFinished {
		for _, m := range members {
			if m.Grp.Valid && !inKnockout[m.PlayerID] {
				out[m.PlayerID] = true
			}
		}
	}
	return out
}

// groupTables: each group's table, best first. through marks the top two
// (once the groups are over).
func groupTables(members []arenadb.ArenaCupPlayer, ties []arenadb.ArenaCupTie, cards map[int64]*Card, through bool) []CupGroup {
	rows := map[int64]*GroupRow{}
	byGroup := map[string][]*GroupRow{}
	var names []string
	for _, m := range members {
		if !m.Grp.Valid {
			continue
		}
		r := &GroupRow{Player: cards[m.PlayerID], id: m.PlayerID, seed: int64(m.Seed.Int16)}
		rows[m.PlayerID] = r
		if byGroup[m.Grp.String] == nil {
			names = append(names, m.Grp.String)
		}
		byGroup[m.Grp.String] = append(byGroup[m.Grp.String], r)
	}
	for _, t := range ties {
		if t.Stage != stageGroup || t.Status != tieDone || !t.P1.Valid || !t.P2.Valid {
			continue
		}
		a, b := rows[t.P1.Int64], rows[t.P2.Int64]
		if a == nil || b == nil {
			continue
		}
		a.Played++
		b.Played++
		a.For += int(t.Score1)
		a.Against += int(t.Score2)
		b.For += int(t.Score2)
		b.Against += int(t.Score1)
		switch {
		case t.Winner.Valid && t.Winner.Int64 == a.id:
			a.Won++
			a.Points += 3
			b.Lost++
		case t.Winner.Valid && t.Winner.Int64 == b.id:
			b.Won++
			b.Points += 3
			a.Lost++
		case t.Forfeit: // neither came
			a.Lost++
			b.Lost++
		default:
			a.Drawn++
			b.Drawn++
			a.Points++
			b.Points++
		}
	}
	slices.Sort(names)
	out := make([]CupGroup, 0, len(names))
	for _, name := range names {
		g := byGroup[name]
		slices.SortStableFunc(g, compareRows)
		group := CupGroup{Name: name, Rows: make([]GroupRow, 0, len(g))}
		for i, r := range g {
			r.Through = through && i < 2
			group.Rows = append(group.Rows, *r)
		}
		out = append(out, group)
	}
	return out
}

func compareRows(a, b *GroupRow) int {
	return cmp.Or(
		cmp.Compare(b.Points, a.Points),
		cmp.Compare(b.For-b.Against, a.For-a.Against),
		cmp.Compare(b.For, a.For),
		cmp.Compare(a.seed, b.seed),
	)
}

// MyCup is the cup a player is still in, if any.
func (e *Engine) MyCup(ctx context.Context, player int64) (*CupBrief, error) {
	c, err := arenadb.New(e.pool).MyActiveCup(ctx, player)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b := &CupBrief{ID: uuidString(c.ID), Name: c.Name, Status: c.Status, Round: int(c.Round), At: c.StartsAt.Time}
	if c.Status != CupRegistration && c.RoundAt.Valid {
		b.At = c.RoundAt.Time
	}
	return b, nil
}

// The loop ----------------------------------------------------------------

func (e *Engine) nudgeCups() {
	select {
	case e.cupNudge <- struct{}{}:
	default:
	}
}

func (e *Engine) cupNotify(players []int64, ev CupEvent) {
	b := event("cup", ev)
	for _, p := range players {
		e.toPlayer(p, b)
	}
}

// cupLoop starts the cups whose time has come and moves the running ones on.
func (e *Engine) cupLoop(ctx context.Context) {
	t := time.NewTicker(e.t.CupTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-e.cupNudge:
		}
		e.cupStep(ctx)
	}
}

func (e *Engine) cupStep(ctx context.Context) {
	e.cupMu.Lock()
	defer e.cupMu.Unlock()
	q := arenadb.New(e.pool)
	due, err := q.CupsToStart(ctx, ts(e.now()))
	if err != nil {
		if ctx.Err() == nil {
			e.log.Error("arena: cups to start", "err", err)
		}
		return
	}
	for _, id := range due {
		if err := e.beginCupLocked(ctx, uuidString(id)); err != nil {
			e.log.Error("arena: start a cup", "cup", uuidString(id), "err", err)
		}
	}
	e.awayCupsSoon(ctx, q)
	running, err := q.RunningCups(ctx)
	if err != nil {
		e.log.Error("arena: running cups", "err", err)
		return
	}
	for _, c := range running {
		if err := e.stepCup(ctx, c); err != nil {
			e.log.Error("arena: move a cup on", "cup", uuidString(c.ID), "err", err)
		}
	}
}

// beginCup starts a cup now, if its time has come.
func (e *Engine) beginCup(ctx context.Context, id string) error {
	e.cupMu.Lock()
	defer e.cupMu.Unlock()
	return e.beginCupLocked(ctx, id)
}

type entrant struct {
	id       int64
	rating   int
	joinedAt time.Time
	seed     int
	group    string
}

func (e *Engine) beginCupLocked(ctx context.Context, id string) error {
	var players []int64
	var ev CupEvent
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		c, err := e.cupOf(ctx, q, id, true)
		if err != nil {
			return err
		}
		now := e.now()
		if c.Status != CupRegistration || c.StartsAt.Time.After(now) {
			return nil
		}
		members, err := q.CupPlayers(ctx, c.ID)
		if err != nil {
			return err
		}
		players = players[:0]
		ids := make([]int64, 0, len(members))
		for _, m := range members {
			ids = append(ids, m.PlayerID)
			players = append(players, m.PlayerID)
		}
		ev = CupEvent{CupID: id}
		if len(members) < 2 {
			ev.Status = CupCancelled
			return q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupCancelled, ID: c.ID})
		}
		ratings, err := q.Ratings(ctx, ids)
		if err != nil {
			return err
		}
		es := make([]*entrant, 0, len(members))
		for _, m := range members {
			en := &entrant{id: m.PlayerID, rating: StartRating, joinedAt: m.JoinedAt.Time}
			for _, r := range ratings {
				if r.PlayerID == m.PlayerID && r.Subject == c.Subject {
					en.rating = int(r.Rating)
				}
			}
			es = append(es, en)
		}
		slices.SortStableFunc(es, func(a, b *entrant) int {
			return cmp.Or(cmp.Compare(b.rating, a.rating), a.joinedAt.Compare(b.joinedAt), cmp.Compare(a.id, b.id))
		})
		for i, en := range es {
			en.seed = i + 1
		}
		at := ts(now)
		if len(es) >= cupGroupsFrom {
			rounds, err := e.drawGroups(ctx, q, c, es)
			if err != nil {
				return err
			}
			ev.Status, ev.Round = CupGroups, 1
			return q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupGroups, Round: 1, RoundAt: at, KnockoutFrom: pgtype.Int2{Int16: int16(rounds + 1), Valid: true}, ID: c.ID}) //nolint:gosec // small
		}
		for _, en := range es {
			if err := q.SeedCupPlayer(ctx, arenadb.SeedCupPlayerParams{Seed: pgtype.Int2{Int16: int16(en.seed), Valid: true}, CupID: c.ID, PlayerID: en.id}); err != nil { //nolint:gosec // ≤ 32
				return err
			}
		}
		if err := e.drawBracket(ctx, q, c, 1, es); err != nil {
			return err
		}
		ev.Status, ev.Round = CupKnockout, 1
		return q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupKnockout, Round: 1, RoundAt: at, KnockoutFrom: pgtype.Int2{Int16: 1, Valid: true}, ID: c.ID})
	})
	if err != nil || ev.Status == "" {
		return err
	}
	e.cupNotify(players, ev)
	return nil
}

// drawGroups splits the entrants into groups of three or four by snake
// seeding and makes every group tie; it returns how many rounds they take.
func (e *Engine) drawGroups(ctx context.Context, q *arenadb.Queries, c arenadb.ArenaCup, es []*entrant) (int, error) {
	g := (len(es) + 3) / 4
	groups := make([][]*entrant, g)
	for i, en := range es {
		row, pos := i/g, i%g
		if row%2 == 1 {
			pos = g - 1 - pos
		}
		en.group = groupNames[pos : pos+1]
		groups[pos] = append(groups[pos], en)
		if err := q.SeedCupPlayer(ctx, arenadb.SeedCupPlayerParams{
			Seed: pgtype.Int2{Int16: int16(en.seed), Valid: true}, Grp: pgtype.Text{String: en.group, Valid: true}, CupID: c.ID, PlayerID: en.id, //nolint:gosec // ≤ 32
		}); err != nil {
			return 0, err
		}
	}
	rounds := 0
	slot := map[int]int{}
	for _, members := range groups {
		for r, pairs := range roundRobin(len(members)) {
			rounds = max(rounds, r+1)
			for _, pr := range pairs {
				a, b := members[pr[0]], members[pr[1]]
				if _, err := q.InsertTie(ctx, arenadb.InsertTieParams{
					CupID: c.ID, Stage: stageGroup, Round: int16(r + 1), Grp: pgtype.Text{String: a.group, Valid: true}, Slot: int16(slot[r]), //nolint:gosec // small
					P1: pgtype.Int8{Int64: a.id, Valid: true}, P2: pgtype.Int8{Int64: b.id, Valid: true}, Status: tieWaiting,
				}); err != nil {
					return 0, err
				}
				slot[r]++
			}
		}
	}
	return rounds, nil
}

// roundRobin pairs n players so each meets every other once: the circle
// method, a bye (left out) when n is odd. Pairs are indexes.
func roundRobin(n int) [][][2]int {
	idx := make([]int, n, n+1)
	for i := range idx {
		idx[i] = i
	}
	if n%2 == 1 {
		idx = append(idx, -1)
	}
	m := len(idx)
	rounds := make([][][2]int, 0, m-1)
	for range m - 1 {
		var pairs [][2]int
		for i := range m / 2 {
			if a, b := idx[i], idx[m-1-i]; a >= 0 && b >= 0 {
				pairs = append(pairs, [2]int{a, b})
			}
		}
		rounds = append(rounds, pairs)
		last := idx[m-1]
		copy(idx[2:], idx[1:m-1])
		idx[1] = last
	}
	return rounds
}

// bracketOrder is where seeds 1..b stand in a bracket of b, so that the top
// two meet only in the final: 1 v 8, 4 v 5, 2 v 7, 3 v 6 for eight.
func bracketOrder(b int) []int {
	order := []int{1}
	for n := 1; n < b; n *= 2 {
		next := make([]int, 0, 2*n)
		for _, s := range order {
			next = append(next, s, 2*n+1-s)
		}
		order = next
	}
	return order
}

func nextPow2(n int) int {
	b := 1
	for b < n {
		b *= 2
	}
	return b
}

// drawBracket makes the knockout's ties, every round of it, from round
// `from`: the first round from the entrants in seed order (byes for the top
// seeds when they don't fill the bracket), the later ones empty until their
// players are known. Players from the same group are kept apart in the
// first round where a swap allows.
func (e *Engine) drawBracket(ctx context.Context, q *arenadb.Queries, c arenadb.ArenaCup, from int, es []*entrant) error {
	b := nextPow2(len(es))
	order := bracketOrder(b)
	pairs := make([][2]*entrant, b/2)
	for i := range pairs {
		for k := range 2 {
			if s := order[2*i+k]; s <= len(es) {
				pairs[i][k] = es[s-1]
			}
		}
	}
	apart(pairs)
	for i, pr := range pairs {
		p := arenadb.InsertTieParams{CupID: c.ID, Stage: stageKnockout, Round: int16(from), Slot: int16(i), Status: tieWaiting} //nolint:gosec // small
		if pr[0] != nil {
			p.P1 = pgtype.Int8{Int64: pr[0].id, Valid: true}
		}
		if pr[1] != nil {
			p.P2 = pgtype.Int8{Int64: pr[1].id, Valid: true}
		}
		if p.P1.Valid != p.P2.Valid { // a bye
			p.Status = tieDone
			p.Winner = p.P1
			if !p.P1.Valid {
				p.Winner = p.P2
			}
		}
		if _, err := q.InsertTie(ctx, p); err != nil {
			return err
		}
	}
	round := from
	for n := b / 4; n >= 1; n /= 2 {
		round++
		for i := range n {
			if _, err := q.InsertTie(ctx, arenadb.InsertTieParams{CupID: c.ID, Stage: stageKnockout, Round: int16(round), Slot: int16(i), Status: tieWaiting}); err != nil { //nolint:gosec // small
				return err
			}
		}
	}
	// The byes' winners go straight on.
	for i, pr := range pairs {
		if (pr[0] == nil) != (pr[1] == nil) && b > 2 {
			w := pr[0]
			if w == nil {
				w = pr[1]
			}
			if err := q.TieSeat(ctx, arenadb.TieSeatParams{First: i%2 == 0, Player: pgtype.Int8{Int64: w.id, Valid: true}, CupID: c.ID, Round: int16(from + 1), Slot: int16(i / 2)}); err != nil { //nolint:gosec // small
				return err
			}
		}
	}
	return nil
}

// apart swaps the second players of first-round ties so that no tie is
// between two players of the same group, where it can.
func apart(pairs [][2]*entrant) {
	same := func(p [2]*entrant) bool {
		return p[0] != nil && p[1] != nil && p[0].group != "" && p[0].group == p[1].group
	}
	for i := range pairs {
		if !same(pairs[i]) {
			continue
		}
		for j := range pairs {
			if j == i || pairs[j][0] == nil || pairs[j][1] == nil {
				continue
			}
			a := [2]*entrant{pairs[i][0], pairs[j][1]}
			b := [2]*entrant{pairs[j][0], pairs[i][1]}
			if !same(a) && !same(b) {
				pairs[i][1], pairs[j][1] = pairs[j][1], pairs[i][1]
				break
			}
		}
	}
}

// stepCup moves a running cup on: ties whose match ended are decided, the
// round's ties start once their players are there (or are forfeited after
// the grace), and a finished round leads to the next.
func (e *Engine) stepCup(ctx context.Context, c arenadb.ArenaCup) error {
	q := arenadb.New(e.pool)
	ties, err := q.CupTies(ctx, c.ID)
	if err != nil {
		return err
	}
	members, err := q.CupPlayers(ctx, c.ID)
	if err != nil {
		return err
	}
	seed := map[int64]int{}
	for _, m := range members {
		seed[m.PlayerID] = int(m.Seed.Int16)
	}
	now := e.now()
	started := c.RoundAt.Valid && !c.RoundAt.Time.After(now)
	allDone := true
	for i := range ties {
		t := &ties[i]
		if int(t.Round) != int(c.Round) {
			continue
		}
		switch t.Status {
		case tiePlaying:
			if err := e.tieOver(ctx, c, t, seed); err != nil {
				return err
			}
		case tieWaiting:
			if started {
				if err := e.startTie(ctx, c, t, seed, now); err != nil {
					return err
				}
			}
		}
		if t.Status != tieDone {
			allDone = false
		}
	}
	if !allDone || !started {
		return nil
	}
	return e.nextRound(ctx, c, ties, members)
}

// higherSeed of a tie's two players (the lower seed number).
func higherSeed(t *arenadb.ArenaCupTie, seed map[int64]int) pgtype.Int8 {
	switch {
	case !t.P1.Valid:
		return t.P2
	case !t.P2.Valid:
		return t.P1
	case seed[t.P2.Int64] < seed[t.P1.Int64]:
		return t.P2
	}
	return t.P1
}

// tieOver decides a tie whose match has ended.
func (e *Engine) tieOver(ctx context.Context, c arenadb.ArenaCup, t *arenadb.ArenaCupTie, seed map[int64]int) error {
	if !t.MatchID.Valid {
		return e.decide(ctx, c, t, higherSeedIf(t, seed), 0, 0, true)
	}
	id := uuidString(t.MatchID)
	e.mu.Lock()
	going := e.playing[id]
	e.mu.Unlock()
	if going {
		return nil
	}
	o, err := arenadb.New(e.pool).MatchOutcome(ctx, t.MatchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return e.decide(ctx, c, t, higherSeedIf(t, seed), 0, 0, true)
	}
	if err != nil {
		return err
	}
	switch o.Status {
	case statusFinished:
		var winner pgtype.Int8
		switch o.Result.Int16 {
		case 1:
			winner = t.P1
		case 2:
			winner = t.P2
		default:
			if t.Stage == stageKnockout {
				winner = higherSeed(t, seed)
			}
		}
		return e.decide(ctx, c, t, winner, int(o.Points1), int(o.Points2), false)
	case statusAborted:
		return e.decide(ctx, c, t, higherSeedIf(t, seed), int(o.Points1), int(o.Points2), true)
	}
	return nil // still being resumed
}

// higherSeedIf: the higher seed in a knockout tie; nobody in a group's.
func higherSeedIf(t *arenadb.ArenaCupTie, seed map[int64]int) pgtype.Int8 {
	if t.Stage == stageKnockout {
		return higherSeed(t, seed)
	}
	return pgtype.Int8{}
}

// ready: a player has a stream open and isn't playing another match.
func (e *Engine) ready(player int64) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.conns[player]) > 0 && e.inMatch[player] == ""
}

// startTie starts a tie's match when both players are there; after the grace
// the one who came wins it (neither: the higher seed in a knockout, nobody
// in a group).
func (e *Engine) startTie(ctx context.Context, c arenadb.ArenaCup, t *arenadb.ArenaCupTie, seed map[int64]int, now time.Time) error {
	if !t.P1.Valid || !t.P2.Valid {
		winner := t.P1
		if !winner.Valid {
			winner = t.P2
		}
		return e.decide(ctx, c, t, winner, 0, 0, true)
	}
	r1, r2 := e.ready(t.P1.Int64), e.ready(t.P2.Int64)
	if r1 && r2 {
		m, err := e.Start(ctx, MatchSpec{
			Subject: c.Subject, Format: c.Format, BestOf: int(c.BestOf), Kind: KindCup, Public: true,
			Seats: [2]SeatSpec{{Player: t.P1.Int64}, {Player: t.P2.Int64}},
		})
		var inMatch *InMatchError
		switch {
		case errors.As(err, &inMatch):
			r1, r2 = false, false // one of them just went into another match
		case err != nil:
			return err
		default:
			id := m.id
			uid, _ := parseUUID(id)
			if err := arenadb.New(e.pool).TieStarted(ctx, arenadb.TieStartedParams{MatchID: uid, ID: t.ID}); err != nil {
				return err
			}
			t.Status, t.MatchID = tiePlaying, uid
			rt := c.RoundAt.Time
			e.cupNotify([]int64{t.P1.Int64, t.P2.Int64}, CupEvent{CupID: uuidString(c.ID), Status: c.Status, Round: int(c.Round), RoundAt: &rt, MatchID: &id})
			return nil
		}
	}
	if now.Sub(c.RoundAt.Time) < e.t.CupGrace {
		// Whoever isn't there is told their match waits, once.
		for i, p := range []int64{t.P1.Int64, t.P2.Int64} {
			if ![]bool{r1, r2}[i] {
				e.awayCupTie(ctx, c, t, p, []int64{t.P2.Int64, t.P1.Int64}[i])
			}
		}
		return nil
	}
	var winner pgtype.Int8
	switch {
	case r1 && !r2:
		winner = t.P1
	case r2 && !r1:
		winner = t.P2
	default:
		winner = higherSeedIf(t, seed)
	}
	return e.decide(ctx, c, t, winner, 0, 0, true)
}

// decide closes a tie; in a knockout its winner takes their place in the
// next round.
func (e *Engine) decide(ctx context.Context, c arenadb.ArenaCup, t *arenadb.ArenaCupTie, winner pgtype.Int8, s1, s2 int, forfeit bool) error {
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		n, err := q.TieDone(ctx, arenadb.TieDoneParams{Winner: winner, Score1: int32(s1), Score2: int32(s2), Forfeit: forfeit, ID: t.ID}) //nolint:gosec // points
		if err != nil || n == 0 || t.Stage != stageKnockout || !winner.Valid {
			return err
		}
		return q.TieSeat(ctx, arenadb.TieSeatParams{First: t.Slot%2 == 0, Player: winner, CupID: c.ID, Round: t.Round + 1, Slot: t.Slot / 2})
	})
	if err != nil {
		return err
	}
	t.Status, t.Winner, t.Score1, t.Score2, t.Forfeit = tieDone, winner, int32(s1), int32(s2), forfeit //nolint:gosec // points
	return nil
}

// nextRound: the round is over; on to the next, to the knockout, or the end.
func (e *Engine) nextRound(ctx context.Context, c arenadb.ArenaCup, ties []arenadb.ArenaCupTie, members []arenadb.ArenaCupPlayer) error {
	q := arenadb.New(e.pool)
	next := c.Round + 1
	at := ts(e.now().Add(e.t.CupBreak))
	ev := CupEvent{CupID: uuidString(c.ID), Status: c.Status, Round: int(next), RoundAt: &at.Time}
	players := make([]int64, 0, len(members))
	for _, m := range members {
		players = append(players, m.PlayerID)
	}
	hasNext := false
	for _, t := range ties {
		if t.Round == next {
			hasNext = true
			break
		}
	}
	switch {
	case c.Status == CupGroups && hasNext:
		if err := q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupGroups, Round: next, RoundAt: at, ID: c.ID}); err != nil {
			return err
		}
	case c.Status == CupGroups:
		err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
			q := arenadb.New(tx)
			es := qualifiers(members, ties)
			if err := e.drawBracket(ctx, q, c, int(next), es); err != nil {
				return err
			}
			return q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupKnockout, Round: next, RoundAt: at, ID: c.ID})
		})
		if err != nil {
			return err
		}
		ev.Status = CupKnockout
	case hasNext:
		if err := q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupKnockout, Round: next, RoundAt: at, ID: c.ID}); err != nil {
			return err
		}
	default:
		return e.finishCup(ctx, c, ties, members)
	}
	e.cupNotify(players, ev)
	return nil
}

// qualifiers: the top two of every group, seeded for the knockout: the
// group winners first, then the runners-up, each by points, then the
// difference, then points scored, then the original seed.
func qualifiers(members []arenadb.ArenaCupPlayer, ties []arenadb.ArenaCupTie) []*entrant {
	tables := groupTables(members, ties, map[int64]*Card{}, true)
	var firsts, seconds []*GroupRow
	group := map[int64]string{}
	for _, g := range tables {
		for i := range g.Rows {
			r := &g.Rows[i]
			group[r.id] = g.Name
			switch i {
			case 0:
				firsts = append(firsts, r)
			case 1:
				seconds = append(seconds, r)
			}
		}
	}
	slices.SortStableFunc(firsts, compareRows)
	slices.SortStableFunc(seconds, compareRows)
	out := make([]*entrant, 0, len(firsts)+len(seconds))
	for _, r := range append(firsts, seconds...) {
		out = append(out, &entrant{id: r.id, seed: int(r.seed), group: group[r.id]})
	}
	return out
}

// finishCup: the final's two and the better semi-final loser take the
// places; a cup of four or more gives its podium XP; a listed cup's result
// goes to the global chat.
func (e *Engine) finishCup(ctx context.Context, c arenadb.ArenaCup, ties []arenadb.ArenaCupTie, members []arenadb.ArenaCupPlayer) error {
	seed := map[int64]int{}
	for _, m := range members {
		seed[m.PlayerID] = int(m.Seed.Int16)
	}
	var final *arenadb.ArenaCupTie
	var semis []arenadb.ArenaCupTie
	for i := range ties {
		t := &ties[i]
		if t.Stage != stageKnockout {
			continue
		}
		if t.Round == c.Round {
			final = t
		}
	}
	for _, t := range ties {
		if t.Stage == stageKnockout && t.Round == c.Round-1 && c.KnockoutFrom.Valid && t.Round >= c.KnockoutFrom.Int16 {
			semis = append(semis, t)
		}
	}
	var places []int64
	if final != nil && final.Winner.Valid {
		places = append(places, final.Winner.Int64)
		if l := loserOf(*final); l.Valid {
			places = append(places, l.Int64)
		}
	}
	type third struct {
		id    int64
		score int32
	}
	var thirds []third
	for _, t := range semis {
		if l := loserOf(t); l.Valid && !t.Forfeit {
			score := t.Score1
			if t.P2.Valid && t.P2.Int64 == l.Int64 {
				score = t.Score2
			}
			thirds = append(thirds, third{l.Int64, score})
		}
	}
	slices.SortFunc(thirds, func(a, b third) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(seed[a.id], seed[b.id]))
	})
	if len(places) == 2 && len(thirds) > 0 {
		places = append(places, thirds[0].id)
	}
	err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		q := arenadb.New(tx)
		for i, p := range places {
			if err := q.PlaceCupPlayer(ctx, arenadb.PlaceCupPlayerParams{Place: pgtype.Int2{Int16: int16(i + 1), Valid: true}, CupID: c.ID, PlayerID: p}); err != nil { //nolint:gosec // 1-3
				return err
			}
		}
		return q.SetCupStatus(ctx, arenadb.SetCupStatusParams{Status: CupFinished, Round: c.Round, RoundAt: c.RoundAt, ID: c.ID})
	})
	if err != nil {
		return err
	}
	players := make([]int64, 0, len(members))
	for _, m := range members {
		players = append(players, m.PlayerID)
	}
	e.cupNotify(players, CupEvent{CupID: uuidString(c.ID), Status: CupFinished, Round: int(c.Round)})
	cards, err := e.cards(ctx, places)
	if err != nil {
		return err
	}
	at := e.now()
	if e.xp != nil && len(members) >= cupMinPodium {
		for i, p := range places {
			if card := cards[p]; card != nil && card.kind == people.KindStudent {
				e.xp(context.WithoutCancel(ctx), gamification.Event{
					Student: card.personID, Key: "cup:" + uuidString(c.ID), Kind: "podium", Title: fmt.Sprintf("%s: place %d", c.Name, i+1),
					Amount: gamification.PodiumXP[i], HappenedAt: at, Units: i + 1,
				})
			}
		}
	}
	if c.Public && len(places) > 0 {
		lines := make([]string, 0, len(places))
		for i, p := range places {
			name := "—"
			if card := cards[p]; card != nil {
				name = card.Name
			}
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, name))
		}
		f, _ := FormatOf(c.Format)
		card := map[string]any{
			"kind": "Cup result", "title": c.Name, "meta": fmt.Sprintf("%s %s, %d players", subjectName(c.Subject), f.Name, len(members)),
			"lines": lines, "link": "/arena/cups/" + uuidString(c.ID),
		}
		if err := e.SystemMessage(ctx, card); err != nil {
			e.log.Error("arena: a cup's result", "err", err)
		}
	}
	return nil
}

func loserOf(t arenadb.ArenaCupTie) pgtype.Int8 {
	if !t.Winner.Valid || !t.P1.Valid || !t.P2.Valid {
		return pgtype.Int8{}
	}
	if t.Winner.Int64 == t.P1.Int64 {
		return t.P2
	}
	return t.P1
}
