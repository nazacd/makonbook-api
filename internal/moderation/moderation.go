// Package moderation is the automatic check of what students write for
// others to read (spec 33): Arena chat, cup names, usernames and names,
// shared decks, and what is reported. A checker (Claude) says whether a text
// may be shown; the service records every check for the office and never
// stands in the way when the check can't answer: a failed or switched-off
// check lets the text through, unchecked. What someone wrote who doesn't let
// the AI read it (spec 45) is never sent: Check says so (Verdict.Withheld),
// and names, cups and decks wait for a person (waiting.go).
package moderation

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/moderation/moderationdb"
	"github.com/nazacd/makonbook-api/internal/permissions"
)

// Kind is what a text is.
type Kind string

const (
	// KindChat is a chat message; Input.Where says who reads it.
	KindChat Kind = "chat"
	// KindName is a username or a person's own first or last name.
	KindName Kind = "name"
	// KindCupName is the name of an Arena cup.
	KindCupName Kind = "cup_name"
	// KindDeck is a vocabulary deck shared with every student.
	KindDeck Kind = "deck"
	// KindReport is something reported to the office (Input.Report says why).
	KindReport Kind = "report"
)

// Where a chat message is read.
const (
	WhereGlobal = "global" // every student in the Arena
	WhereMatch  = "match"  // a match's two players and whoever watches it
	WhereDirect = "direct" // two friends
)

// Categories a check can name. None goes with an allowed text.
const (
	CategoryNone     = "none"
	CategorySelfHarm = "self_harm"
)

// Categories is every category, in the order the office reads them.
var Categories = []string{
	"none", "insult", "harassment", "hate", "sexual", "violence", "self_harm", "profanity",
	"drugs", "spam", "personal_info", "cheating", "impersonation", "other",
}

// Input is a text to check.
type Input struct {
	Kind Kind
	Text string
	// Where a chat message is read (WhereGlobal, WhereMatch, WhereDirect).
	Where string
	// Context is what came before a chat message, oldest first ("A: hi"), so
	// a reply is read as one. Only the text itself is judged.
	Context []string
	// Report is why someone reported the text (their reason and note).
	Report string
	// Subject names what was checked, for the record (arena_message:12).
	Subject string
	// Who wrote it, for the record; empty when unknown.
	PersonKind string
	PersonID   int32
}

// Verdict is what a check made of a text.
type Verdict struct {
	Allowed bool `json:"allowed"`
	// Checked: a checker answered. False when the check is off or failed:
	// the text is then allowed, unchecked.
	Checked  bool   `json:"checked"`
	Category string `json:"category"`
	Severity string `json:"severity"` // none, low, medium, high
	// Reason is the checker's one sentence for the office, in English.
	Reason string `json:"reason"`
	// Withheld: its writer doesn't let the AI read it, so nobody looked at
	// it. Allowed is false: a person decides, or it isn't shown.
	Withheld bool `json:"-"`
}

// Checker judges a text. Claude is the real one; tests use their own.
type Checker interface {
	Check(ctx context.Context, in Input) (Verdict, error)
}

// ErrLimit: the day's checks are used up (Service's DailyLimit).
var ErrLimit = errors.New("moderation: daily limit reached")

// Service runs checks and records them. A nil *Service is a check that is
// off: everything is allowed, unchecked.
type Service struct {
	pool    *pgxpool.Pool
	checker Checker
	model   string
	log     *slog.Logger
	// Timeout bounds one check; past it the text goes through unchecked.
	Timeout time.Duration
	// DailyLimit caps the checks a day (school time), so a flood of
	// messages can't run up the bill; 0: no cap.
	DailyLimit int
	// Alert tells the admins (Telegram) when a text suggests someone may
	// hurt themselves, with a link to the panel (AlertLink); nil: only the log.
	Alert     func(ctx context.Context, msg string) error
	AlertLink string
	loc       *time.Location

	mu    sync.Mutex
	day   string
	count int
}

// New makes the service; a nil checker leaves the check off (nil returned).
func New(pool *pgxpool.Pool, checker Checker, model string, loc *time.Location, log *slog.Logger) *Service {
	if checker == nil {
		return nil
	}
	if log == nil {
		log = slog.Default()
	}
	if loc == nil {
		loc = time.UTC
	}
	return &Service{pool: pool, checker: checker, model: model, log: log, loc: loc, Timeout: 20 * time.Second}
}

// On says whether texts are checked.
func (s *Service) On() bool { return s != nil }

// Model is the checker's model, for the admin panel ("" when off).
func (s *Service) Model() string {
	if s == nil {
		return ""
	}
	return s.model
}

// Check judges a text and records the check. It never fails: when the check
// is off, over the day's limit, or can't answer in time, the text is allowed,
// unchecked (Verdict.Checked false). The text of a person who said no to AI is
// not sent (Verdict.Withheld); Input's other parts are the caller's to clear.
func (s *Service) Check(ctx context.Context, in Input) Verdict {
	allowed := Verdict{Allowed: true, Category: CategoryNone, Severity: "none"}
	if s == nil || in.Text == "" {
		return allowed
	}
	if in.PersonKind != "" && s.pool != nil {
		refused, err := permissions.AIRefused(ctx, s.pool, in.PersonKind, in.PersonID)
		if err != nil { // can't tell: not sent, and as when the check fails
			s.log.Error("moderation: a permission wasn't read, not checking", "kind", in.Kind, "subject", in.Subject, "err", err)
			return allowed
		}
		if refused {
			return Verdict{Withheld: true, Category: CategoryNone, Severity: "none"}
		}
	}
	if !s.take() {
		s.log.Warn("moderation: daily limit reached, not checking", "kind", in.Kind, "subject", in.Subject)
		return allowed
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.Timeout)
	defer cancel()
	start := time.Now()
	v, err := s.checker.Check(ctx, in)
	ms := int32(min(time.Since(start).Milliseconds(), 1<<30)) //nolint:gosec // capped
	if err != nil {
		s.log.Warn("moderation: check failed, letting it through", "kind", in.Kind, "subject", in.Subject, "err", err)
		s.record(in, "failed", allowed, err.Error(), ms)
		return allowed
	}
	v.Checked = true
	if v.Allowed {
		v.Category, v.Severity = CategoryNone, "none"
		s.record(in, "allowed", v, v.Reason, ms)
		return v
	}
	if v.Category == "" || v.Category == CategoryNone {
		v.Category = "other"
	}
	if v.Severity == "" || v.Severity == "none" || v.Severity == "low" {
		v.Severity = "medium"
	}
	s.record(in, "flagged", v, v.Reason, ms)
	if v.Category == CategorySelfHarm {
		s.alertSelfHarm(in)
	}
	return v
}

// alertSelfHarm tells the admins, without the text or the name (they read
// those in the panel).
func (s *Service) alertSelfHarm(in Input) {
	what := map[Kind]string{KindChat: "an Arena chat message", KindName: "a name", KindCupName: "a cup's name", KindDeck: "a shared deck", KindReport: "something reported"}[in.Kind]
	msg := "The automatic check held " + what + " that suggests a student may hurt themselves. Please look at it today"
	if s.AlertLink != "" {
		msg += ": " + s.AlertLink
	}
	s.log.Error("moderation: self-harm flagged", "kind", in.Kind, "subject", in.Subject)
	if s.Alert == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.Alert(ctx, msg); err != nil {
			s.log.Error("moderation: alert", "err", err)
		}
	}()
}

// take counts a check against the day's limit.
func (s *Service) take() bool {
	if s.DailyLimit <= 0 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	day := time.Now().In(s.loc).Format(time.DateOnly)
	if day != s.day {
		s.day, s.count = day, 0
	}
	if s.count >= s.DailyLimit {
		return false
	}
	s.count++
	return true
}

func (s *Service) record(in Input, outcome string, v Verdict, reason string, ms int32) {
	if s.pool == nil {
		return
	}
	p := moderationdb.InsertCheckParams{
		Kind: string(in.Kind), Subject: in.Subject, Outcome: outcome, Category: v.Category, Severity: v.Severity,
		Reason: clip(reason, 500), Model: s.model, Ms: ms,
	}
	if in.PersonKind != "" {
		p.PersonKind = pgtype.Text{String: in.PersonKind, Valid: true}
		p.PersonID = pgtype.Int4{Int32: in.PersonID, Valid: true}
	}
	if outcome != "allowed" {
		p.Body = pgtype.Text{String: clip(in.Text, 4000), Valid: true}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := moderationdb.New(s.pool).InsertCheck(ctx, p); err != nil {
		s.log.Error("moderation: record", "err", err)
	}
}

// Prune deletes old checks (allowed ones after 30 days, the rest after a
// year); the worker runs it daily.
func Prune(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	return moderationdb.New(pool).PruneChecks(ctx)
}

// clip cuts a text to n runes.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
