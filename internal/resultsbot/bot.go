// Package resultsbot is the results group's collector (spec 37.5): it reads
// the school's Telegram group where teachers post their students' SAT
// results, takes every PDF sent there into the results (internal/satresults)
// and answers only when something is wrong. A result that counts gets a
// reaction, so the group sees it was taken without a message.
package resultsbot

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/satresults"
)

// Telegram is what the bot needs of the Bot API (internal/platform/telegram).
type Telegram interface {
	Me(ctx context.Context) (telegram.User, error)
	Updates(ctx context.Context, offset int64, wait time.Duration) ([]telegram.Update, error)
	File(ctx context.Context, fileID string, max int64) ([]byte, error)
	Reply(ctx context.Context, chatID, threadID, replyTo int64, text string) (telegram.Message, error)
	React(ctx context.Context, chatID, messageID int64, emoji string) error
}

// Results is what the bot needs of the results (internal/satresults).
type Results interface {
	Ingest(ctx context.Context, c satresults.Certificate) (satresults.Ingested, error)
	UpdateOffset(ctx context.Context) (int64, error)
	SaveUpdateOffset(ctx context.Context, offset int64) error
}

// Bot collects the results of one group.
type Bot struct {
	tg      Telegram
	results Results
	chatID  int64          // the results group; 0: not set yet (the bot only says where it is)
	skip    map[int64]bool // topics it leaves alone (by message_thread_id)
	log     *slog.Logger
	topics  map[int64]string // topic names, as messages show them
	// Pictures are answered once per album, and once an hour per account.
	albums  map[string]bool
	pointed map[int64]time.Time
	now     func() time.Time
}

// New is a bot for the group chatID that leaves the topics skip alone.
func New(tg Telegram, results Results, chatID int64, skip []int64, log *slog.Logger) *Bot {
	b := &Bot{tg: tg, results: results, chatID: chatID, skip: map[int64]bool{}, log: log,
		topics: map[int64]string{}, albums: map[string]bool{}, pointed: map[int64]time.Time{}, now: time.Now}
	for _, t := range skip {
		b.skip[t] = true
	}
	return b
}

// Run reads Telegram until ctx ends.
func (b *Bot) Run(ctx context.Context) error {
	me, err := b.tg.Me(ctx)
	if err != nil {
		return fmt.Errorf("the bot's token: %w", err)
	}
	if b.chatID == 0 {
		b.log.Warn("TELEGRAM_RESULTS_CHAT_ID not set: add the bot to the results group; its ID shows here")
	}
	b.log.Info("results bot started", "bot", "@"+me.Username, "group", b.chatID)
	for ctx.Err() == nil {
		if err := b.poll(ctx); err != nil && ctx.Err() == nil {
			b.log.Warn("results bot: updates", "err", err)
			sleep(ctx, 5*time.Second)
		}
	}
	return nil
}

// poll handles what happened since the last poll, waiting up to 25 s.
func (b *Bot) poll(ctx context.Context) error {
	offset, err := b.results.UpdateOffset(ctx)
	if err != nil {
		return err
	}
	updates, err := b.tg.Updates(ctx, offset, 25*time.Second)
	if err != nil {
		return err
	}
	for _, u := range updates {
		if err := b.Handle(ctx, u); err != nil {
			if ctx.Err() != nil {
				return nil // stopping: the update is read again next time
			}
			b.log.Warn("results bot: update", "update", u.UpdateID, "err", err)
		}
		if err := b.results.SaveUpdateOffset(ctx, u.UpdateID+1); err != nil {
			return err
		}
	}
	return nil
}

// Handle takes one update.
func (b *Bot) Handle(ctx context.Context, u telegram.Update) error {
	if m := u.MyChatMember; m != nil {
		b.log.Info("results bot: added to or removed from a chat", "chat", m.Chat.ID, "title", m.Chat.Title, "status", m.NewChatMember.Status)
		return nil
	}
	m := u.Message
	if m == nil {
		return nil
	}
	if m.Chat.Type == "private" {
		if m.Document != nil || len(m.Photo) > 0 {
			_, err := retry(ctx, func() (telegram.Message, error) {
				return b.tg.Reply(ctx, m.Chat.ID, 0, m.MessageID, "I only collect results posted in the SAT Makon results group: send the PDF there.")
			})
			return err
		}
		return nil
	}
	if b.chatID == 0 || m.Chat.ID != b.chatID {
		if strings.HasPrefix(m.Text, "/start") {
			b.log.Info("results bot: a group's ID", "chat", m.Chat.ID, "title", m.Chat.Title)
		}
		return nil
	}
	thread := int64(0)
	if m.IsTopicMessage {
		thread = m.MessageThreadID
	}
	b.learnTopic(m, thread)
	if b.skip[thread] {
		return nil
	}
	switch {
	case m.Document != nil && isPDF(m.Document):
		return b.takePDF(ctx, m, thread)
	case len(m.Photo) > 0 || (m.Document != nil && strings.HasPrefix(m.Document.MimeType, "image/")):
		return b.pointToPDF(ctx, m, thread)
	}
	return nil
}

// learnTopic keeps the name of a message's topic, when the message shows it.
func (b *Bot) learnTopic(m *telegram.Message, thread int64) {
	switch {
	case m.ForumTopicCreated != nil:
		b.topics[m.MessageID] = m.ForumTopicCreated.Name
	case thread != 0 && m.ReplyToMessage != nil && m.ReplyToMessage.ForumTopicCreated != nil:
		b.topics[thread] = m.ReplyToMessage.ForumTopicCreated.Name
	}
}

func (b *Bot) topic(thread int64) string {
	if thread == 0 {
		return "General"
	}
	if n, ok := b.topics[thread]; ok {
		return n
	}
	return fmt.Sprintf("topic %d", thread)
}

func isPDF(d *telegram.Document) bool {
	return d.MimeType == "application/pdf" || strings.EqualFold(path.Ext(d.FileName), ".pdf")
}

// takePDF reads a PDF into the results and answers what is wrong with it.
func (b *Bot) takePDF(ctx context.Context, m *telegram.Message, thread int64) error {
	if m.Document.FileSize > satresults.MaxFileSize {
		return b.reply(ctx, m, thread, "This file is too large to be an SAT score report. Send the PDF downloaded from College Board.")
	}
	data, err := b.tg.File(ctx, m.Document.FileID, satresults.MaxFileSize)
	if errors.Is(err, telegram.ErrTooLarge) {
		return b.reply(ctx, m, thread, "This file is too large to be an SAT score report. Send the PDF downloaded from College Board.")
	} else if err != nil {
		return err
	}
	c := satresults.Certificate{Source: satresults.SourceTelegram, ChatID: m.Chat.ID, MessageID: m.MessageID, Topic: b.topic(thread),
		Caption: m.Caption, PostedAt: time.Unix(m.Date, 0), Name: m.Document.FileName, Mime: "application/pdf", Data: data}
	if m.From != nil && !m.From.IsBot {
		c.SenderID, c.SenderName = m.From.ID, m.From.Name()
	}
	if c.Name == "" {
		c.Name = "report.pdf"
	}
	got, err := b.results.Ingest(ctx, c)
	if err != nil {
		return err
	}
	if got.Before {
		return nil // an update read twice
	}
	b.log.Info("results bot: a report", "message", m.MessageID, "post", got.Post, "status", got.Status, "result", got.ResultID)
	if text := answer(got); text != "" {
		return b.reply(ctx, m, thread, text)
	}
	emoji := "👍"
	if len(got.Counts) > 0 {
		emoji = "🏆"
	}
	if err := b.tg.React(ctx, m.Chat.ID, m.MessageID, emoji); err != nil {
		b.log.Debug("results bot: react", "err", err) // reactions may be off in the group
	}
	return nil
}

// answer is the bot's reply to a report, "" when all is well.
func answer(got satresults.Ingested) string {
	name := ""
	if got.Report != nil && got.Report.Name != "" {
		name = esc(got.Report.Name) + ": "
	}
	switch {
	case got.Post == satresults.PostUnreadable:
		return "This PDF isn't an SAT score report from College Board, so it isn't counted. " +
			"Send the report as College Board gives it (Download Report on the scores page)."
	case got.Post == satresults.PostAgain:
		return "" // the same sitting again: the first copy counts
	case got.Status == satresults.StatusRejected:
		return name + "not counted: this file isn't College Board's original report (" + esc(why(got.Note)) + "). " +
			"Send the PDF exactly as it was downloaded from College Board, not printed, edited or saved again."
	case got.Status == satresults.StatusNotOurs && got.Match == satresults.Later:
		return name + "not counted: the student joined SAT Makon after this test."
	case got.Status == satresults.StatusNotOurs:
		return name + "not counted: no student with this name in HolliHop. If this is our student, tell the office which one."
	case got.Status == satresults.StatusReview:
		return name + "saved; the office will check it (" + esc(got.Note) + ")."
	}
	return ""
}

// esc makes text safe in Telegram's HTML.
var esc = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

// why is a rejection's reason without its heading.
func why(note string) string {
	for _, h := range []string{"edited: ", "not College Board's own PDF: "} {
		note = strings.TrimPrefix(note, h)
	}
	return note
}

// pointToPDF answers pictures: only College Board's PDF counts. Once per
// album, and once an hour per account.
func (b *Bot) pointToPDF(ctx context.Context, m *telegram.Message, thread int64) error {
	if m.MediaGroupID != "" {
		if b.albums[m.MediaGroupID] {
			return nil
		}
		b.albums[m.MediaGroupID] = true
	}
	if m.From != nil {
		if t, ok := b.pointed[m.From.ID]; ok && b.now().Sub(t) < time.Hour {
			return nil
		}
		b.pointed[m.From.ID] = b.now()
	}
	if len(b.albums) > 1000 { // forget old albums
		b.albums = map[string]bool{m.MediaGroupID: true}
	}
	return b.reply(ctx, m, thread, "Pictures of results aren't counted: send the PDF from College Board "+
		"(Download Report on the scores page), as it was downloaded.")
}

func (b *Bot) reply(ctx context.Context, m *telegram.Message, thread int64, text string) error {
	_, err := retry(ctx, func() (telegram.Message, error) { return b.tg.Reply(ctx, m.Chat.ID, thread, m.MessageID, text) })
	return err
}

// retry calls f again once after Telegram's "too many requests" wait.
func retry[T any](ctx context.Context, f func() (T, error)) (T, error) {
	v, err := f()
	var e *telegram.Error
	if errors.As(err, &e) && e.RetryAfter > 0 {
		sleep(ctx, e.RetryAfter)
		return f()
	}
	return v, err
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}
