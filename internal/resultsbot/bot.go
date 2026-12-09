// Package resultsbot is the results group's collector (spec 37.5): it reads
// the school's Telegram group where teachers post their students' SAT
// results, takes every PDF sent there into the results (internal/satresults)
// and answers each one: counted, and for which teachers, or why not. It
// writes down how it is doing (it can see the group's messages, it is an
// admin, the last report it read), which the admin panel's settings show.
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
	ChatMember(ctx context.Context, chatID, userID int64) (string, error)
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
	SaveBotHealth(ctx context.Context, h satresults.BotHealth) error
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

	// How it is doing, written down for the admin panel.
	health satresults.BotHealth
	// What is wrong, in words ("" if nothing): Telegram's answer to the
	// last poll, the last report that failed, the last answer Telegram
	// refused, and what the last check of the group found.
	pollErr, reportErr, replyErr, setup string
	saved                               time.Time     // when health was last written down
	checked                             time.Time     // when the group was last checked
	tries                               map[int64]int // updates that failed, by update_id: how many times
}

// How often the bot looks at itself again, and writes down that it runs.
const (
	checkEvery = 10 * time.Minute
	saveEvery  = time.Minute
	// maxTries: an update that fails this often (Telegram's file, the
	// database or HolliHop out of reach) is answered "send it again".
	maxTries = 6
)

// New is a bot for the group chatID that leaves the topics skip alone.
func New(tg Telegram, results Results, chatID int64, skip []int64, log *slog.Logger) *Bot {
	b := &Bot{tg: tg, results: results, chatID: chatID, skip: map[int64]bool{}, log: log,
		topics: map[int64]string{}, albums: map[string]bool{}, pointed: map[int64]time.Time{}, now: time.Now,
		tries: map[int64]int{}}
	for _, t := range skip {
		b.skip[t] = true
	}
	return b
}

// Run reads Telegram until ctx ends.
func (b *Bot) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		err := b.check(ctx)
		if err == nil {
			break
		}
		b.log.Error("results bot: can't start", "err", err)
		sleep(ctx, time.Minute)
	}
	b.health.Started = true
	b.save(ctx, true)
	for ctx.Err() == nil {
		wait, err := b.poll(ctx)
		if err != nil && ctx.Err() == nil {
			b.log.Warn("results bot: updates", "err", err)
			sleep(ctx, wait)
		}
		if b.now().Sub(b.checked) > checkEvery {
			if err := b.check(ctx); err != nil {
				b.log.Warn("results bot: check", "err", err)
			}
		}
		b.save(ctx, false)
	}
	return nil
}

// check looks at the bot's own account and its place in the group, and
// says in the log (and the admin panel) what stops it reading the group.
func (b *Bot) check(ctx context.Context) error {
	b.checked = b.now()
	me, err := b.tg.Me(ctx)
	if err != nil {
		b.pollErr = problemOf(err)
		b.save(ctx, true)
		return fmt.Errorf("the bot's token: %w", err)
	}
	b.health.Username, b.health.ReadsAll = me.Username, me.CanReadAllGroupMessages
	b.setup, b.health.Member = "", ""
	if b.chatID == 0 {
		b.setup = "TELEGRAM_RESULTS_CHAT_ID isn't set: add the bot to the results group; its ID shows in the bot's log."
		b.log.Warn("TELEGRAM_RESULTS_CHAT_ID not set: add the bot to the results group; its ID shows here")
	} else {
		status, err := b.tg.ChatMember(ctx, b.chatID, me.ID)
		if err != nil {
			var e *telegram.Error
			if !errors.As(err, &e) {
				return err // Telegram out of reach: try again
			}
			status = "left"
		}
		b.health.Member = status
		b.setup = setupProblem(status, me.CanReadAllGroupMessages)
	}
	if b.setup != "" {
		b.log.Warn("results bot: "+b.setup, "bot", "@"+me.Username, "group", b.chatID, "member", b.health.Member,
			"reads_all", me.CanReadAllGroupMessages)
	} else {
		b.log.Info("results bot: reading the group", "bot", "@"+me.Username, "group", b.chatID, "member", b.health.Member)
	}
	return nil
}

// setupProblem says what the bot's place in the group stops, "" if nothing.
func setupProblem(status string, readsAll bool) string {
	switch status {
	case "creator", "administrator":
		return ""
	case "left", "kicked":
		return "The bot isn't in the results group (or TELEGRAM_RESULTS_CHAT_ID is another group's): add it to the group and make it an admin."
	case "restricted":
		return "The bot is restricted in the results group: make it an admin, so it can read the reports and answer."
	}
	if !readsAll {
		return "The bot can't see the teachers' messages: make it an admin of the results group " +
			"(or turn Group Privacy off in @BotFather, then remove the bot from the group and add it again)."
	}
	return ""
}

// problemOf says in words what an error talking to Telegram means.
func problemOf(err error) string {
	var e *telegram.Error
	if !errors.As(err, &e) {
		return "Telegram can't be reached from the server (" + err.Error() + ")."
	}
	switch {
	case e.Code == 401 || e.Code == 404:
		return "Telegram doesn't accept the bot's token: check TELEGRAM_RESULTS_TOKEN."
	case e.Code == 409 && strings.Contains(e.Description, "webhook"):
		return "A webhook is set for the bot's token, so it can't read updates: the token is used by something else. Give the results bot a token of its own."
	case e.Code == 409:
		return "Another program reads this bot's updates: the same token runs twice (is it also TELEGRAM_REVIEW_TOKEN?). Give the results bot a token of its own."
	}
	return "Telegram answered " + e.Error() + "."
}

// problem is what the admin panel shows: what goes wrong now, else what the
// check found.
func (b *Bot) problem() string {
	for _, p := range []string{b.pollErr, b.reportErr, b.replyErr, b.setup} {
		if p != "" {
			return p
		}
	}
	return ""
}

// save writes down how the bot is doing: now if now, else at most once a
// minute, or when the problem changed.
func (b *Bot) save(ctx context.Context, now bool) {
	h := b.health
	h.Problem = b.problem()
	if !now && !h.Report && h.Problem == b.health.Problem && b.now().Sub(b.saved) < saveEvery {
		return
	}
	if err := b.results.SaveBotHealth(ctx, h); err != nil {
		if ctx.Err() == nil {
			b.log.Warn("results bot: write down health", "err", err)
		}
		return
	}
	b.saved = b.now()
	b.health.Problem, b.health.Started, b.health.Report = h.Problem, false, false
}

// poll handles what happened since the last poll, waiting up to 25 s. On an
// error it says how long to wait before polling again; an update that
// failed is read again then, up to maxTries times.
func (b *Bot) poll(ctx context.Context) (time.Duration, error) {
	offset, err := b.results.UpdateOffset(ctx)
	if err != nil {
		return 5 * time.Second, err
	}
	updates, err := b.tg.Updates(ctx, offset, 25*time.Second)
	if err != nil {
		b.pollErr = problemOf(err)
		return 5 * time.Second, err
	}
	b.pollErr = ""
	for _, u := range updates {
		if err := b.Handle(ctx, u); err != nil {
			if ctx.Err() != nil {
				return 0, nil // stopping: the update is read again next time
			}
			b.tries[u.UpdateID]++
			n := b.tries[u.UpdateID]
			b.log.Warn("results bot: update", "update", u.UpdateID, "try", n, "err", err)
			b.reportErr = "A report couldn't be taken (" + err.Error() + ")."
			if n < maxTries {
				return time.Duration(min(5<<(n-1), 120)) * time.Second, err
			}
			b.giveUp(ctx, u)
		} else {
			b.reportErr = ""
		}
		delete(b.tries, u.UpdateID)
		if err := b.results.SaveUpdateOffset(ctx, u.UpdateID+1); err != nil {
			return 5 * time.Second, err
		}
	}
	return 0, nil
}

// giveUp answers a report that failed maxTries times: it isn't taken, the
// teacher sends it again.
func (b *Bot) giveUp(ctx context.Context, u telegram.Update) {
	b.log.Error("results bot: gave up on an update", "update", u.UpdateID)
	m := u.Message
	if m == nil || m.Chat.ID != b.chatID || m.Document == nil {
		return
	}
	thread := int64(0)
	if m.IsTopicMessage {
		thread = m.MessageThreadID
	}
	b.reply(ctx, m, thread, "This file couldn't be taken just now. Send it again in a few minutes, please.")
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
			b.reply(ctx, m, 0, "I only collect results posted in the SAT Makon results group: send the PDF there.")
		}
		return nil
	}
	if b.chatID == 0 || m.Chat.ID != b.chatID {
		switch {
		case strings.HasPrefix(m.Text, "/start") || strings.HasPrefix(m.Text, "/status"):
			b.log.Info("results bot: a group's ID", "chat", m.Chat.ID, "title", m.Chat.Title)
		case m.Document != nil && isPDF(m.Document):
			b.log.Info("results bot: a PDF in a group that isn't TELEGRAM_RESULTS_CHAT_ID", "chat", m.Chat.ID, "title", m.Chat.Title)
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
	case strings.HasPrefix(m.Text, "/status"):
		b.status(ctx, m, thread)
	}
	return nil
}

// status answers /status in the group: whether the bot reads it, and what
// to change if not. Commands reach a bot even when it can't see the rest.
func (b *Bot) status(ctx context.Context, m *telegram.Message, thread int64) {
	if err := b.check(ctx); err != nil {
		b.log.Warn("results bot: check", "err", err)
	}
	text := "I read this group and answer every PDF of an SAT score report."
	if p := b.problem(); p != "" {
		text = esc(p)
	}
	b.reply(ctx, m, thread, text)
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

// takePDF reads a PDF into the results and answers what came of it.
func (b *Bot) takePDF(ctx context.Context, m *telegram.Message, thread int64) error {
	if m.Document.FileSize > satresults.MaxFileSize {
		b.reply(ctx, m, thread, "This file is too large to be an SAT score report. Send the PDF downloaded from College Board.")
		return nil
	}
	data, err := b.tg.File(ctx, m.Document.FileID, satresults.MaxFileSize)
	if errors.Is(err, telegram.ErrTooLarge) {
		b.reply(ctx, m, thread, "This file is too large to be an SAT score report. Send the PDF downloaded from College Board.")
		return nil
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
	b.health.Report = true
	b.log.Info("results bot: a report", "message", m.MessageID, "post", got.Post, "status", got.Status, "result", got.ResultID)
	b.reply(ctx, m, thread, answer(got))
	if got.Status == satresults.StatusCounted && len(got.Counts) > 0 && got.Post != satresults.PostAgain {
		if err := b.tg.React(ctx, m.Chat.ID, m.MessageID, "🏆"); err != nil {
			b.log.Debug("results bot: react", "err", err) // reactions may be off in the group
		}
	}
	return nil
}

// answer is the bot's reply to a report: what was counted and for whom, or
// why it wasn't.
func answer(got satresults.Ingested) string {
	if got.Post == satresults.PostUnreadable {
		return "This PDF isn't an SAT score report from College Board, so it isn't counted. " +
			"Send the report as College Board gives it (Download Report on the scores page)."
	}
	who, name := "", ""
	if r := got.Report; r != nil {
		if r.Name != "" {
			name = esc(r.Name)
			who = name + ", "
		}
		who += fmt.Sprintf("%d (R&amp;W %d, Math %d)", r.Total, r.ReadingWriting, r.Math)
		if !r.TestDate.IsZero() {
			who += ", " + r.TestDate.Format("January 2006")
		}
	}
	if name != "" {
		name += ": "
	}
	again := got.Post == satresults.PostAgain
	before := ""
	if again {
		before = " (sent before)"
	}
	switch got.Status {
	case satresults.StatusRejected:
		return name + "not counted: this file isn't College Board's original report (" + esc(why(got.Note)) + "). " +
			"Send the PDF exactly as it was downloaded from College Board, not printed, edited or saved again."
	case satresults.StatusNotOurs:
		online := " An online student counts once the office links this Telegram account to their teacher."
		if got.Match == satresults.Later {
			return name + "not counted: the student joined SAT Makon after this test." + online
		}
		return name + "not counted: no student with this name in HolliHop. If this is our student, tell the office which one." + online
	case satresults.StatusReview:
		return "<b>Saved</b>" + before + ": " + who + ". The office will check it: " + esc(got.Note) + "."
	case satresults.StatusCounted:
	default:
		return "<b>Saved</b>" + before + ": " + who + "."
	}
	head := "<b>Saved</b>"
	switch {
	case len(got.Counts) > 0 && again:
		head = "🏆 <b>Already counted</b>"
	case len(got.Counts) > 0:
		head = "🏆 <b>Counted</b>"
	case again:
		head = "<b>Already saved</b>"
	}
	lines := []string{head + ": " + who + "."}
	if got.Match == satresults.Online {
		lines = append(lines, "Not in a HolliHop group before the test: an online student of the teacher who sent it.")
	}
	for _, s := range []satresults.Subject{satresults.English, satresults.Math} {
		lines = append(lines, creditLine(got, s))
	}
	return strings.Join(lines, "\n")
}

// creditLine says who a subject is counted for, or why not.
func creditLine(got satresults.Ingested, s satresults.Subject) string {
	label, score, min := "R&amp;W", 0, got.Thresholds.English
	if s == satresults.Math {
		label, min = "Math", got.Thresholds.Math
	}
	if r := got.Report; r != nil {
		score = r.ReadingWriting
		if s == satresults.Math {
			score = r.Math
		}
	}
	head := fmt.Sprintf("%s %d", label, score)
	c, ok := got.Credits[s]
	switch {
	case (!ok || c.TeacherID == 0) && got.Match == satresults.Online:
		return head + ": no teacher (the teacher who sent it teaches the other subject)."
	case !ok || c.TeacherID == 0:
		return head + ": no teacher (no " + label + " group in HolliHop before the test)."
	case score < min:
		return fmt.Sprintf("%s: %s, below %d, so not in the teachers' statistics.", head, esc(properName(c.TeacherName)), min)
	}
	return head + ": " + esc(properName(c.TeacherName)) + "."
}

// properName writes a name typed in capitals (HolliHop has many) as a name.
func properName(name string) string {
	words := strings.Fields(name)
	for i, w := range words {
		if len([]rune(w)) > 2 && strings.ToUpper(w) == w && strings.ToLower(w) != w {
			r := []rune(strings.ToLower(w))
			words[i] = strings.ToUpper(string(r[0])) + string(r[1:])
		}
	}
	return strings.Join(words, " ")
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
	b.reply(ctx, m, thread, "Pictures of results aren't counted: send the PDF from College Board "+
		"(Download Report on the scores page), as it was downloaded.")
	return nil
}

// reply answers a message. A reply Telegram refuses (the bot may not write
// in the group) is written down for the admin panel, not tried again: the
// report itself is taken.
func (b *Bot) reply(ctx context.Context, m *telegram.Message, thread int64, text string) {
	_, err := retry(ctx, func() (telegram.Message, error) { return b.tg.Reply(ctx, m.Chat.ID, thread, m.MessageID, text) })
	switch {
	case err != nil && ctx.Err() == nil:
		b.log.Warn("results bot: reply", "message", m.MessageID, "err", err)
		if m.Chat.ID == b.chatID {
			b.replyErr = "The bot can't answer in the results group (" + err.Error() + "): make it an admin."
		}
	case err == nil && m.Chat.ID == b.chatID:
		b.replyErr = ""
	}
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
