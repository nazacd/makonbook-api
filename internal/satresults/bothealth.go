package satresults

import (
	"context"
	"time"

	db "github.com/nazacd/makonbook-api/internal/satresults/satresultsdb"
)

// The results bot's health (spec 37.5): the bot runs in its own container,
// so it writes down what it finds and the admin panel's settings show it.

// BotHealth is what the bot found when it last got through to Telegram.
type BotHealth struct {
	Username string // the bot's @username
	Member   string // its place in the group: administrator, member, left…
	ReadsAll bool   // Group Privacy is off
	Problem  string // what stops it reading the group or answering, in words; "" if nothing
	Started  bool   // it has just started
	Report   bool   // it has just read a report
}

// SaveBotHealth keeps what the bot found.
func (s *Service) SaveBotHealth(ctx context.Context, h BotHealth) error {
	return db.New(s.pool).SaveBotHealth(ctx, db.SaveBotHealthParams{BotUsername: h.Username, BotMember: h.Member,
		BotReadsAll: h.ReadsAll, BotProblem: h.Problem, Started: h.Started, Report: h.Report})
}

// How the admin panel sees the bot.
const (
	BotOff     = "off"     // it has never started: no token, or the container doesn't run
	BotStopped = "stopped" // not heard from for a while
	BotTrouble = "trouble" // running, but something stops it (Problem says what)
	BotOK      = "ok"
)

// botQuiet is how long the bot may be silent before it counts as stopped:
// it asks Telegram at least every 25 s and writes down at most every minute.
const botQuiet = 3 * time.Minute

// BotView is the bot's health for the admin panel.
type BotView struct {
	State    string     `json:"state"`
	Username string     `json:"username"`
	Member   string     `json:"member"`
	ReadsAll bool       `json:"reads_all"`
	Problem  string     `json:"problem"`
	Started  *time.Time `json:"started_at"`
	Seen     *time.Time `json:"seen_at"`
	Report   *time.Time `json:"report_at"`
}

func (s *Service) botView(ctx context.Context, q *db.Queries) (BotView, error) {
	h, err := q.BotHealth(ctx)
	if err != nil {
		return BotView{}, err
	}
	v := BotView{Username: h.BotUsername, Member: h.BotMember, ReadsAll: h.BotReadsAll, Problem: h.BotProblem}
	if h.BotStartedAt.Valid {
		v.Started = &h.BotStartedAt.Time
	}
	if h.BotSeenAt.Valid {
		v.Seen = &h.BotSeenAt.Time
	}
	if h.BotReportAt.Valid {
		v.Report = &h.BotReportAt.Time
	}
	switch {
	case v.Seen == nil:
		v.State = BotOff
	case s.now().Sub(*v.Seen) > botQuiet:
		v.State = BotStopped
	case v.Problem != "":
		v.State = BotTrouble
	default:
		v.State = BotOK
	}
	return v, nil
}
