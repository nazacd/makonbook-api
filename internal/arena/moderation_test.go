package arena

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/moderation"
)

// flagger stands in for Claude: "BAD" is an insult, "HURT" is self-harm,
// the rest is fine. With gate set, each check waits for a value on it.
type flagger struct {
	gate chan struct{}
	seen chan moderation.Input
}

func (f *flagger) Check(ctx context.Context, in moderation.Input) (moderation.Verdict, error) {
	if f.seen != nil {
		f.seen <- in
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return moderation.Verdict{}, ctx.Err()
		}
	}
	switch {
	case strings.Contains(in.Text, "BAD"):
		return moderation.Verdict{Allowed: false, Category: "insult", Severity: "medium", Reason: "An insult."}, nil
	case strings.Contains(in.Text, "HURT"):
		return moderation.Verdict{Allowed: false, Category: "self_harm", Severity: "high", Reason: "May hurt themselves."}, nil
	}
	return moderation.Verdict{Allowed: true, Category: "none", Severity: "none", Reason: "Fine."}, nil
}

func (w *world) moderate(f *flagger) {
	w.e.WithModeration(moderation.New(w.pool, f, "test-model", w.loc, slog.New(slog.NewTextHandler(io.Discard, nil))))
}

// settled waits until a message is no longer being checked.
func (w *world) settled(t *testing.T, id int64) string {
	t.Helper()
	for range 100 {
		var review string
		if err := w.pool.QueryRow(context.Background(), `SELECT review FROM arena_messages WHERE id = $1`, id).Scan(&review); err != nil {
			t.Fatal(err)
		}
		if review != "pending" {
			return review
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("message %d still pending", id)
	return ""
}

func listed(list []Message, id int64) *Message {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// A message reaches others once the check passes it; one it flags stays with
// its writer, marked removed; three removals in a day mute the writer.
func TestChatChecked(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, a := w.student(t, "Ali", "Valiyev", "+998935553001")
	_, b := w.student(t, "Bek", "Nazarov", "+998935553002")
	ca, cb := w.e.connect(a, ""), w.e.connect(b, "")
	defer w.e.disconnect(ca)
	defer w.e.disconnect(cb)
	f := &flagger{gate: make(chan struct{}), seen: make(chan moderation.Input, 8)}
	w.moderate(f)

	m, err := w.e.Send(ctx, a, "global", "good luck everyone")
	if err != nil || !m.Pending || m.Removed != nil {
		t.Fatalf("send: %+v %v", m, err)
	}
	if in := <-f.seen; in.Kind != moderation.KindChat || in.Where != moderation.WhereGlobal || in.PersonKind != "student" {
		t.Errorf("checked as %+v", in)
	}
	if !has(drain(ca), "chat", `"pending":true`) {
		t.Error("the writer didn't see their message at once")
	}
	if has(drain(cb), "chat", "good luck") {
		t.Error("b saw a message still being checked")
	}
	if list, _ := w.e.Messages(ctx, b, "global", 0); listed(list, m.ID) != nil {
		t.Error("a message being checked is listed for others")
	}
	if list, _ := w.e.Messages(ctx, a, "global", 0); listed(list, m.ID) == nil || !listed(list, m.ID).Pending {
		t.Error("the writer's own pending message isn't listed")
	}
	f.gate <- struct{}{}
	if r := w.settled(t, m.ID); r != "ok" {
		t.Fatalf("review %s", r)
	}
	if !has(drain(cb), "chat", "good luck") {
		t.Error("b didn't get the message once it passed")
	}

	// A flagged one: the writer sees it removed, others never see it.
	close(f.gate)
	bad, _ := w.e.Send(ctx, a, "global", "you are BAD")
	if r := w.settled(t, bad.ID); r != "removed" {
		t.Fatalf("review %s", r)
	}
	if !has(drain(ca), "chat", `"removed":"insult"`) {
		t.Error("the writer wasn't told it was removed")
	}
	if has(drain(cb), "chat", "BAD") {
		t.Error("b saw a removed message")
	}
	if list, _ := w.e.Messages(ctx, a, "global", 0); listed(list, bad.ID) == nil || *listed(list, bad.ID).Removed != "insult" {
		t.Error("the writer's removed message isn't listed as removed")
	}
	if chats, _ := w.e.Chats(ctx, b); chats[0].Last == nil || chats[0].Last.ID != m.ID {
		t.Errorf("b's global chat ends with %+v", chats[0].Last)
	}
	if n := w.count(t, `SELECT count(*) FROM moderation_checks WHERE outcome = 'flagged' AND body = 'you are BAD'`); n != 1 {
		t.Errorf("flagged checks kept with their text: %d", n)
	}
	if n := w.count(t, `SELECT count(*) FROM moderation_checks WHERE outcome = 'allowed' AND body IS NULL`); n != 1 {
		t.Errorf("allowed checks kept without their text: %d", n)
	}

	// An edit is checked again.
	e, err := w.e.Edit(ctx, a, m.ID, "good luck, BAD people")
	if err != nil || !e.Pending {
		t.Fatalf("edit: %+v %v", e, err)
	}
	if r := w.settled(t, m.ID); r != "removed" {
		t.Fatalf("edited review %s", r)
	}
	if got := drain(cb); !has(got, "chat", `"deleted":true`) || has(got, "chat", "BAD people") {
		t.Errorf("b, who read the first text, wasn't told it was taken down: %v", got)
	}

	// A third removal in a day mutes the writer for an hour.
	third, _ := w.e.Send(ctx, a, "global", "BAD again")
	w.settled(t, third.ID)
	for range 100 { // the mute follows the removal
		if w.count(t, `SELECT count(*) FROM arena_players WHERE id = $1 AND muted_until > now()`, a) == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, err = w.e.Send(ctx, a, "global", "sorry")
	var muted *MutedError
	if !errors.As(err, &muted) || muted.Until.Before(time.Now().Add(50*time.Minute)) {
		t.Fatalf("after three removals: %v", err)
	}
	me, err := w.e.Me(ctx, w.player(t, a))
	if err != nil || me.MutedUntil == nil {
		t.Errorf("me: %+v %v", me.MutedUntil, err)
	}
	if mutes, _ := w.e.Mutes(ctx); len(mutes) != 1 || mutes[0].Player.PlayerID != a || mutes[0].Player.Name != "Ali Valiyev" {
		t.Errorf("mutes: %+v", mutes)
	}
	if err := w.e.Unmute(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Send(ctx, a, "global", "sorry"); err != nil {
		t.Errorf("after the office lifted the mute: %v", err)
	}

	// The office's list, and putting one back.
	removed, err := w.e.RemovedMessages(ctx, 0)
	if err != nil || len(removed) != 3 || removed[0].RemovedBy == nil || *removed[0].RemovedBy != "ai" || removed[0].Author.Name != "Ali Valiyev" {
		t.Fatalf("removed: %+v %v", removed, err)
	}
	if _, err := w.e.RestoreMessage(ctx, bad.ID); err != nil {
		t.Fatal(err)
	}
	if !has(drain(cb), "chat", "you are BAD") {
		t.Error("b wasn't sent the message put back")
	}
	if list, _ := w.e.Messages(ctx, b, "global", 0); listed(list, bad.ID) == nil {
		t.Error("a message put back isn't listed")
	}
}

// A message about self-harm is held, alerts the admins, and doesn't count
// against its writer.
func TestSelfHarmAlert(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, a := w.student(t, "Ali", "Valiyev", "+998935553011")
	alerts := make(chan string, 1)
	mod := moderation.New(w.pool, &flagger{}, "test-model", w.loc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	mod.Alert = func(_ context.Context, msg string) error { alerts <- msg; return nil }
	mod.AlertLink = "https://admin.example/arena"
	w.e.WithModeration(mod)
	for range 3 {
		m, err := w.e.Send(ctx, a, "global", "I want to HURT myself")
		if err != nil {
			t.Fatal(err)
		}
		w.settled(t, m.ID)
	}
	select {
	case msg := <-alerts:
		if strings.Contains(msg, "HURT") || strings.Contains(msg, "Ali") || !strings.Contains(msg, "https://admin.example/arena") {
			t.Errorf("alert: %q", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no alert")
	}
	if _, err := w.e.Send(ctx, a, "global", "ok"); err != nil {
		t.Errorf("self-harm muted the writer: %v", err)
	}
}

// Reports are looked at at once: a message that is clearly wrong is taken
// down and the report closed; a cup's name is replaced; a player is left to
// the office with the check's view; the office can undo.
func TestReportTriage(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	_, a := w.student(t, "Ali", "Valiyev", "+998935553021")
	_, b := w.student(t, "Bek", "Nazarov", "+998935553022")
	// Written before the check was on.
	old, err := w.e.Send(ctx, a, "global", "BAD words from before")
	if err != nil || old.Pending {
		t.Fatalf("with the check off: %+v %v", old, err)
	}
	fine, _ := w.e.Send(ctx, a, "global", "see you in the cup")
	cup, err := w.e.MakeCup(ctx, w.player(t, a), CupInput{Name: "Weekend Cup", Public: true, Subject: "math", Format: "blitz", BestOf: 1, Size: 4, StartsAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	w.moderate(&flagger{})

	if _, err := w.e.MakeCup(ctx, w.player(t, a), CupInput{Name: "BAD Cup", Subject: "math", Format: "blitz", BestOf: 1, Size: 4, StartsAt: time.Now().Add(time.Hour)}); !errors.Is(err, ErrNameNotAllowed) {
		t.Errorf("a cup with a flagged name: %v", err)
	}

	report := func(kind, target, reason string) {
		t.Helper()
		if err := w.e.Report(ctx, b, ReportInput{Kind: kind, Target: target, Reason: reason}); err != nil {
			t.Fatal(err)
		}
	}
	waitAI := func(n int) {
		t.Helper()
		for range 100 {
			if w.count(t, `SELECT count(*) FROM arena_reports WHERE ai IS NOT NULL`) >= n {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("fewer than %d reports triaged", n)
	}
	report("message", itoa(old.ID), "rude")
	report("message", itoa(fine.ID), "rude")
	report("player", itoa(a), "name")
	report("player", itoa(a), "cheating")
	waitAI(4)
	if w.settled(t, old.ID) != "removed" || w.settled(t, fine.ID) == "removed" {
		t.Error("triage took down the wrong message")
	}
	open, err := w.e.AdminReports(ctx, false)
	if err != nil || len(open) != 3 {
		t.Fatalf("open reports: %d %v", len(open), err)
	}
	for _, r := range open {
		if r.AI == nil || r.Reporter == nil || r.Reporter.Name != "Bek Nazarov" {
			t.Errorf("open report %+v", r)
		}
		if r.Kind == "player" && (r.Player == nil || r.Player.Name != "Ali Valiyev") {
			t.Errorf("player report %+v", r)
		}
	}
	closed, _ := w.e.AdminReports(ctx, true)
	if len(closed) != 1 || closed[0].AI.Action != "removed" || closed[0].ResolvedBy == nil || *closed[0].ResolvedBy != "ai" || closed[0].Message.Review != "removed" {
		t.Fatalf("closed reports: %+v", closed)
	}

	// A cup's name: renamed and unlisted, with its card in the chat.
	if _, err := w.pool.Exec(ctx, `UPDATE arena_cups SET name = 'BAD name' WHERE id = $1`, mustUUID(t, cup.ID)); err != nil {
		t.Fatal(err)
	}
	report("cup", cup.ID, "name")
	waitAI(5)
	var name string
	var public bool
	if err := w.pool.QueryRow(ctx, `SELECT name, public FROM arena_cups WHERE id = $1`, mustUUID(t, cup.ID)).Scan(&name, &public); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(name, "Cup ") || public {
		t.Errorf("renamed cup: %q listed %v", name, public)
	}
	if n := w.count(t, `SELECT count(*) FROM arena_messages WHERE player_id IS NULL AND data->>'title' = $1`, name); n != 1 {
		t.Errorf("the cup's card wasn't renamed: %d", n)
	}
	closed, _ = w.e.AdminReports(ctx, true)
	var cupReport AdminReport
	for _, r := range closed {
		if r.Kind == "cup" {
			cupReport = r
		}
	}
	if cupReport.AI == nil || cupReport.AI.Action != "renamed" || cupReport.AI.Before != "BAD name" {
		t.Fatalf("cup report %+v", cupReport)
	}
	// The office undoes it.
	out, err := w.e.CloseReport(ctx, cupReport.ID, "Office Admin", true)
	if err != nil || out.AI.Action != "undone" || *out.ResolvedBy != "Office Admin" || out.Cup.Name != "BAD name" || !out.Cup.Public {
		t.Errorf("undo: %+v %v", out, err)
	}
	st, err := w.e.ModerationState(ctx)
	if err != nil || !st.On || st.Model != "test-model" || st.OpenReports != 3 {
		t.Errorf("state: %+v %v", st, err)
	}
}

// player is a player's Arena record.
func (w *world) player(t *testing.T, id int64) arenadb.ArenaPlayer {
	t.Helper()
	p, err := arenadb.New(w.pool).GetPlayer(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustUUID(t *testing.T, id string) pgtype.UUID {
	t.Helper()
	u, ok := parseUUID(id)
	if !ok {
		t.Fatalf("not a uuid: %s", id)
	}
	return u
}
