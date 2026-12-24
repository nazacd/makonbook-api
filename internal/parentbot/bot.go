// Package parentbot is the parents' Telegram bot (spec 43.4): a parent
// opens it and shares their own contact with its button; the bot finds the
// children whose parents' numbers (copied from HolliHop) are that number
// and links the chat, so the homework alerts (internal/homework) come there
// too. Until a parent links, they get SMS only. /stop unlinks; /lang (or the
// button) switches between Uzbek, the default, and Russian. Only private
// chats; a number is never written to the log.
package parentbot

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/homework"
	"github.com/nazacd/makonbook-api/internal/parentbot/parentbotdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/telegram"
)

// Telegram is what the bot needs of the Bot API.
type Telegram interface {
	Updates(ctx context.Context, offset int64, wait time.Duration) ([]telegram.Update, error)
	SendText(ctx context.Context, chatID int64, text string, markup any) (telegram.Message, error)
}

// Bot is the parents' bot.
type Bot struct {
	tg   Telegram
	pool *pgxpool.Pool
	log  *slog.Logger
}

// New is the bot.
func New(pool *pgxpool.Pool, tg Telegram, log *slog.Logger) *Bot {
	if log == nil {
		log = slog.Default()
	}
	return &Bot{tg: tg, pool: pool, log: log}
}

// Run reads Telegram until ctx ends.
func (b *Bot) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		if err := b.Poll(ctx, 50*time.Second); err != nil && ctx.Err() == nil {
			wait := 5 * time.Second
			var te *telegram.Error
			if errors.As(err, &te) && te.RetryAfter > 0 {
				wait = te.RetryAfter
			}
			b.log.Warn("parents bot: updates", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(wait):
			}
		}
	}
	return nil
}

// Poll reads and answers one batch of updates (waiting up to wait for one).
func (b *Bot) Poll(ctx context.Context, wait time.Duration) error {
	q := parentbotdb.New(b.pool)
	offset, err := q.Offset(ctx)
	if err != nil {
		return err
	}
	updates, err := b.tg.Updates(ctx, offset, wait)
	if err != nil {
		return err
	}
	for _, u := range updates {
		if u.Message != nil && u.Message.Chat.Type == "private" && u.Message.From != nil {
			if err := b.handle(ctx, q, u.Message); err != nil {
				if ctx.Err() != nil {
					return err
				}
				b.log.Warn("parents bot: a message", "update", u.UpdateID, "err", err)
			}
		}
		offset = u.UpdateID + 1
	}
	if len(updates) > 0 {
		return q.SaveOffset(ctx, offset)
	}
	return nil
}

// keyboard is the share-my-number button and the other language's.
func keyboard(lang string) telegram.ReplyKeyboard {
	return telegram.ReplyKeyboard{ResizeKeyboard: true, Keyboard: [][]telegram.KeyButton{
		{{Text: homework.BotWord(lang, "share"), RequestContact: true}},
		{{Text: homework.BotWord(lang, "other")}},
	}}
}

func (b *Bot) handle(ctx context.Context, q *parentbotdb.Queries, m *telegram.Message) error {
	chat := m.Chat.ID
	lang := homework.LangUz
	row, err := q.Chat(ctx, chat)
	switch {
	case err == nil:
		lang = row.Lang
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	say := func(key string, markup any) error {
		_, err := b.tg.SendText(ctx, chat, homework.BotWord(lang, key), markup)
		return err
	}
	text := strings.TrimSpace(m.Text)
	cmd, _, _ := strings.Cut(text, " ")
	cmd, _, _ = strings.Cut(cmd, "@") // "/start@SomeBot"
	switch {
	case m.Contact != nil:
		return b.link(ctx, q, m, lang)
	case cmd == "/start":
		return say("start", keyboard(lang))
	case cmd == "/stop":
		if err := q.Unlink(ctx, chat); err != nil {
			return err
		}
		b.log.Info("parents bot: a chat unlinked")
		return say("stopped", telegram.RemoveKeyboard{RemoveKeyboard: true})
	case cmd == "/lang" || text == homework.BotWord(homework.LangUz, "other") || text == homework.BotWord(homework.LangRu, "other"):
		lang = homework.LangRu
		if text == homework.BotWord(homework.LangRu, "other") || (cmd == "/lang" && row.Lang == homework.LangRu) {
			lang = homework.LangUz
		}
		if err := q.SetLang(ctx, parentbotdb.SetLangParams{ChatID: chat, Lang: lang}); err != nil {
			return err
		}
		return say("start", keyboard(lang))
	}
	return say("help", keyboard(lang))
}

// link links a chat with the sender's own number, when it is a parent's
// number of an active student.
func (b *Bot) link(ctx context.Context, q *parentbotdb.Queries, m *telegram.Message, lang string) error {
	chat := m.Chat.ID
	if m.Contact.UserID != m.From.ID {
		_, err := b.tg.SendText(ctx, chat, homework.BotWord(lang, "not_own"), keyboard(lang))
		return err
	}
	raw := strings.TrimSpace(m.Contact.PhoneNumber)
	if !strings.HasPrefix(raw, "+") {
		raw = "+" + raw // Telegram sends the digits with the country's code
	}
	phone, ok := people.NormalizePhone(raw)
	var children []parentbotdb.ChildrenRow
	if ok {
		var err error
		if children, err = q.Children(ctx, parentbotdb.ChildrenParams{Phone: phone, MaxStudents: people.ParentPhoneMax}); err != nil {
			return err
		}
	}
	if len(children) == 0 {
		b.log.Info("parents bot: a number shared, no child found")
		_, err := b.tg.SendText(ctx, chat, homework.BotWord(lang, "not_found"), keyboard(lang))
		return err
	}
	if err := q.Link(ctx, parentbotdb.LinkParams{ChatID: chat, Phone: pgtype.Text{String: phone, Valid: true}, Lang: lang}); err != nil {
		return err
	}
	var names []string
	for _, c := range children {
		names = append(names, strings.TrimSpace(properName(c.FirstName)+" "+properName(c.LastName)))
	}
	b.log.Info("parents bot: a chat linked", "children", len(children))
	text := strings.Replace(homework.BotWord(lang, "linked"), "%s", htmlEscape(strings.Join(names, ", ")), 1)
	_, err := b.tg.SendText(ctx, chat, text, telegram.RemoveKeyboard{RemoveKeyboard: true})
	return err
}

func properName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s != strings.ToUpper(s) {
		return s
	}
	r := []rune(s)
	return string(r[0]) + strings.ToLower(string(r[1:]))
}

var htmlEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
