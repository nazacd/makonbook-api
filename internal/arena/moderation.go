package arena

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// The automatic check in the Arena (spec 33): a chat message reaches others
// once it has passed; a cup's name is checked before the cup is made; each
// report is looked at as soon as it comes, and what is clearly wrong is taken
// down at once. A player whose messages keep being taken down can't write for
// a while. Whatever the check does, the office can undo.

// ErrNameNotAllowed: the check found a cup's name unfit to list.
var ErrNameNotAllowed = errors.New("arena: name not allowed")

// MutedError: the player can't write until Until.
type MutedError struct{ Until time.Time }

func (e *MutedError) Error() string { return "arena: muted until " + e.Until.Format(time.RFC3339) }

// Strikes: messages taken down in a day before a player is muted, and for
// how long.
const (
	strikeSpan   = 24 * time.Hour
	strikesShort = 3 // muted for an hour
	strikesLong  = 5 // muted for a day
	contextLines = 6
)

// mayWrite says whether a player may write in the chats: not while muted, and
// not at all when they don't let the AI read what they write (spec 44.1:
// permissions.ErrAIRefused), whether or not the check is on just now.
func (e *Engine) mayWrite(ctx context.Context, player int64) error {
	p, err := arenadb.New(e.pool).GetPlayer(ctx, player)
	if err != nil {
		return err
	}
	if refused, err := permissions.AIRefused(ctx, e.pool, p.PersonKind, p.PersonID); err != nil {
		return err
	} else if refused {
		return permissions.ErrAIRefused
	}
	if p.MutedUntil.Valid && p.MutedUntil.Time.After(e.now()) {
		return &MutedError{Until: p.MutedUntil.Time}
	}
	return nil
}

// mutedUntil is when a player may write again, if they are muted now.
func (e *Engine) mutedUntil(p arenadb.ArenaPlayer) *time.Time {
	if p.MutedUntil.Valid && p.MutedUntil.Time.After(e.now()) {
		t := p.MutedUntil.Time
		return &t
	}
	return nil
}

// where says who reads a channel, for the check.
func where(c channel) string {
	switch c.kind {
	case "dm":
		return moderation.WhereDirect
	case "match":
		return moderation.WhereMatch
	}
	return moderation.WhereGlobal
}

// chatContext is what came before a message (the last few others could
// read), oldest first, each line by "writer" (the message's own) or a letter.
// What those wrote who don't let the AI read it is left out.
func (e *Engine) chatContext(ctx context.Context, row arenadb.ArenaMessage) []string {
	rows, err := arenadb.New(e.pool).MessagesBefore(ctx, arenadb.MessagesBeforeParams{Channel: row.Channel, Before: row.ID, Lim: contextLines})
	if err != nil {
		return nil
	}
	letters := map[int64]string{}
	out := make([]string, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		who := "writer"
		if r.PlayerID.Int64 != row.PlayerID.Int64 {
			if letters[r.PlayerID.Int64] == "" {
				letters[r.PlayerID.Int64] = string(rune('A' + len(letters)%26))
			}
			who = letters[r.PlayerID.Int64]
		}
		out = append(out, who+": "+r.Body)
	}
	return out
}

// person is who a player is, for the check's record.
func (e *Engine) person(ctx context.Context, player int64) (string, int32) {
	p, err := arenadb.New(e.pool).GetPlayer(ctx, player)
	if err != nil {
		return "", 0
	}
	return p.PersonKind, p.PersonID
}

// checkLater checks a message still pending, then lets everyone read it or
// takes it down (and counts it against its writer). shown: others had read
// an earlier text of it (an edit), so a removal reaches them too.
func (e *Engine) checkLater(row arenadb.ArenaMessage, c channel, shown bool) {
	if row.Review != "pending" || !row.PlayerID.Valid {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(e.ctx), time.Minute)
		defer cancel()
		kind, id := e.person(ctx, row.PlayerID.Int64)
		v := e.mod.Check(ctx, moderation.Input{
			Kind: moderation.KindChat, Text: row.Body, Where: where(c), Context: e.chatContext(ctx, row),
			Subject: fmt.Sprintf("arena_message:%d", row.ID), PersonKind: kind, PersonID: id,
		})
		if v.Withheld { // they said no to the AI a moment ago: nobody read it, so nobody gets it
			out, err := arenadb.New(e.pool).DeleteMessage(ctx, arenadb.DeleteMessageParams{ID: row.ID, PlayerID: row.PlayerID})
			if err == nil {
				err = e.deliverAll(ctx, out, c)
			}
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				e.log.Error("arena: take back a message not checked", "err", err)
			}
			return
		}
		p := arenadb.SetReviewParams{ID: row.ID, Body: row.Body, Review: "ok"}
		if !v.Allowed {
			p.Review = "removed"
			p.Category, p.Reason, p.RemovedBy = text(v.Category), text(v.Reason), text("ai")
		}
		out, err := arenadb.New(e.pool).SetReview(ctx, p)
		if errors.Is(err, pgx.ErrNoRows) {
			return // edited again, or deleted, meanwhile
		}
		if err != nil {
			e.log.Error("arena: save a check", "err", err)
			return
		}
		if !v.Allowed {
			e.strike(ctx, row.PlayerID.Int64) // before the writer hears of it
		}
		deliver := e.deliver
		if shown {
			deliver = e.deliverAll
		}
		if err := deliver(ctx, out, c); err != nil {
			e.log.Error("arena: deliver a checked message", "err", err)
		}
		if !shown {
			e.awayMessage(ctx, out, c)
		}
	}()
}

// strike mutes a player whose messages keep being taken down.
func (e *Engine) strike(ctx context.Context, player int64) {
	q := arenadb.New(e.pool)
	n, err := q.RemovedSince(ctx, arenadb.RemovedSinceParams{PlayerID: int8Of(player), Since: ts(e.now().Add(-strikeSpan))})
	if err != nil {
		e.log.Error("arena: count strikes", "err", err)
		return
	}
	var d time.Duration
	switch {
	case n >= strikesLong:
		d = 24 * time.Hour
	case n >= strikesShort:
		d = time.Hour
	default:
		return
	}
	if err := q.MutePlayer(ctx, arenadb.MutePlayerParams{ID: player, Until: ts(e.now().Add(d))}); err != nil {
		e.log.Error("arena: mute", "err", err)
	}
}

// checkCupName checks a cup's name before the cup is made. waits: its maker
// doesn't let the AI read it, so the cup starts as "Cup <code>" and the name
// waits for a person (spec 44.2).
func (e *Engine) checkCupName(ctx context.Context, p arenadb.ArenaPlayer, name string) (waits bool, err error) {
	v := e.mod.Check(ctx, moderation.Input{Kind: moderation.KindCupName, Text: name, Subject: "arena_cup", PersonKind: p.PersonKind, PersonID: p.PersonID})
	if !v.Allowed && !v.Withheld {
		return false, ErrNameNotAllowed
	}
	return v.Withheld, nil
}

// DecideCupName is the office's word on a cup's name that waited
// (moderation.Decider): accepted, the cup and its cards in the chat get it.
func (e *Engine) DecideCupName(ctx context.Context, w moderation.Waiting, accept bool) error {
	if !accept {
		return nil // the cup stays "Cup <code>"
	}
	uid, ok := parseUUID(w.Subject)
	if !ok {
		return moderation.ErrGone
	}
	cup, err := arenadb.New(e.pool).GetCup(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return moderation.ErrGone
	}
	if err != nil {
		return err
	}
	return e.renameCup(ctx, cup, w.Text, cup.Public)
}

// Reports ---------------------------------------------------------------------

// ReportAI is what the check made of a report, and what it did.
type ReportAI struct {
	moderation.Verdict
	// Action: removed (the message), renamed (the cup), already (taken down
	// before), none (left to the office), not_judged (cheating: for a person),
	// withheld (its writer doesn't let the AI read it: for a person).
	Action string `json:"action"`
	// Text is what was judged; Before a cup's name before it was renamed.
	Text   string `json:"text,omitempty"`
	Before string `json:"before,omitempty"`
	Listed *bool  `json:"listed,omitempty"` // the cup was listed before
}

// triage looks at a new report: a message or a cup's name that is clearly
// wrong is taken down at once and the report closed; anything else waits for
// the office with the check's view.
func (e *Engine) triage(id, reporter int64, in ReportInput) {
	if !e.mod.On() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(e.ctx), time.Minute)
		defer cancel()
		ai, closed, err := e.judgeReport(ctx, reporter, in)
		if err != nil {
			if !errors.Is(err, ErrNotFound) {
				e.log.Error("arena: triage a report", "err", err)
			}
			return
		}
		b, _ := json.Marshal(ai)
		p := arenadb.SetReportAIParams{ID: id, Ai: b}
		if closed {
			p.ResolvedBy = text("ai")
		}
		if err := arenadb.New(e.pool).SetReportAI(ctx, p); err != nil {
			e.log.Error("arena: save a triage", "err", err)
		}
	}()
}

func (e *Engine) judgeReport(ctx context.Context, reporter int64, in ReportInput) (ReportAI, bool, error) {
	q := arenadb.New(e.pool)
	claim := "Reason: " + in.Reason
	if in.Note != "" {
		claim += "\nNote: " + in.Note
	}
	if in.Reason == "cheating" {
		return ReportAI{Action: "not_judged"}, false, nil
	}
	// The reporter's own words don't go to the AI when they don't let them.
	if kind, id := e.person(ctx, reporter); kind != "" {
		refused, err := permissions.AIRefused(ctx, e.pool, kind, id)
		if err != nil {
			return ReportAI{}, false, err
		}
		if refused {
			claim = "Reason: not given"
		}
	}
	switch in.Kind {
	case "message":
		mid, err := strconv.ParseInt(in.Target, 10, 64)
		if err != nil {
			return ReportAI{}, false, ErrNotFound
		}
		row, err := q.GetMessage(ctx, mid)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !row.PlayerID.Valid) {
			return ReportAI{}, false, ErrNotFound
		}
		if err != nil {
			return ReportAI{}, false, err
		}
		if row.Review == "removed" || row.DeletedAt.Valid {
			return ReportAI{Action: "already", Text: row.Body}, true, nil
		}
		kind, pid := e.person(ctx, row.PlayerID.Int64)
		c := channelOf(row.Channel)
		v := e.mod.Check(ctx, moderation.Input{
			Kind: moderation.KindReport, Text: row.Body, Context: e.chatContext(ctx, row), Report: claim + "\nWhere: " + where(c) + " chat",
			Subject: fmt.Sprintf("arena_message:%d", row.ID), PersonKind: kind, PersonID: pid,
		})
		if v.Withheld {
			return withheld(row.Body), false, nil
		}
		ai := ReportAI{Verdict: v, Action: "none", Text: row.Body}
		if v.Allowed || !v.Checked {
			return ai, false, nil
		}
		out, err := q.RemoveMessage(ctx, arenadb.RemoveMessageParams{ID: row.ID, Category: text(v.Category), Reason: text(v.Reason), RemovedBy: text("ai")})
		if errors.Is(err, pgx.ErrNoRows) {
			ai.Action = "already"
			return ai, true, nil
		}
		if err != nil {
			return ReportAI{}, false, err
		}
		ai.Action = "removed"
		if err := e.deliverAll(ctx, out, c); err != nil {
			e.log.Error("arena: deliver a removal", "err", err)
		}
		e.strike(ctx, row.PlayerID.Int64)
		return ai, true, nil
	case "cup":
		uid, ok := parseUUID(in.Target)
		if !ok {
			return ReportAI{}, false, ErrNotFound
		}
		cup, err := q.GetCup(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ReportAI{}, false, ErrNotFound
		}
		if err != nil {
			return ReportAI{}, false, err
		}
		maker, makerID := "", int32(0)
		if cup.Creator.Valid {
			maker, makerID = e.person(ctx, cup.Creator.Int64)
		}
		v := e.mod.Check(ctx, moderation.Input{Kind: moderation.KindReport, Text: "A cup's name: " + cup.Name, Report: claim, Subject: "arena_cup:" + in.Target,
			PersonKind: maker, PersonID: makerID})
		if v.Withheld {
			return withheld(cup.Name), false, nil
		}
		ai := ReportAI{Verdict: v, Action: "none", Text: cup.Name}
		if v.Allowed || !v.Checked {
			return ai, false, nil
		}
		if err := e.renameCup(ctx, cup, "Cup "+cup.Code, false); err != nil {
			return ReportAI{}, false, err
		}
		ai.Action, ai.Before, ai.Listed = "renamed", cup.Name, &cup.Public
		return ai, true, nil
	case "player":
		pid, err := strconv.ParseInt(in.Target, 10, 64)
		if err != nil {
			return ReportAI{}, false, ErrNotFound
		}
		cards, err := e.cards(ctx, []int64{pid})
		if err != nil {
			return ReportAI{}, false, err
		}
		card := cards[pid]
		if card == nil {
			return ReportAI{}, false, ErrNotFound
		}
		// Their name, and what they wrote lately where the reporter could read it.
		recent, err := q.RecentByPlayer(ctx, arenadb.RecentByPlayerParams{PlayerID: int8Of(pid), Direct: dmKey(pid, reporter), Lim: 12})
		if err != nil {
			return ReportAI{}, false, err
		}
		lines := make([]string, 0, len(recent))
		for i := len(recent) - 1; i >= 0; i-- {
			lines = append(lines, "their message: "+recent[i].Body)
		}
		v := e.mod.Check(ctx, moderation.Input{
			Kind: moderation.KindReport, Text: "A player's name as shown: " + card.Name, Context: lines,
			Report: claim + "\nJudge the name and the player's messages in the context.", Subject: "arena_player:" + in.Target,
			PersonKind: card.kind, PersonID: card.personID,
		})
		if v.Withheld {
			return withheld(card.Name), false, nil
		}
		// A person's name is the office's to change: the check only advises.
		return ReportAI{Verdict: v, Action: "none", Text: card.Name}, false, nil
	}
	return ReportAI{}, false, ErrNotFound
}

// withheld is a report nobody but the office looks at: the one it is about
// doesn't let the AI read what they write.
func withheld(about string) ReportAI {
	return ReportAI{Verdict: moderation.Verdict{Category: moderation.CategoryNone, Severity: "none"}, Action: "withheld", Text: about}
}

// renameCup changes a cup's name and listing, with its cards in the chat.
func (e *Engine) renameCup(ctx context.Context, cup arenadb.ArenaCup, name string, public bool) error {
	q := arenadb.New(e.pool)
	if _, err := q.RenameCup(ctx, arenadb.RenameCupParams{ID: cup.ID, Name: name, Public: public}); err != nil {
		return err
	}
	return q.RenameCupCards(ctx, arenadb.RenameCupCardsParams{Title: name, Link: "/arena/cups/" + uuidString(cup.ID)})
}

func text(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
