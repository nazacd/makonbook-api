package reviewbot

import (
	"context"
	"errors"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/reportfix"
	"github.com/nazacd/makonbook-api/internal/reviewbot/reviewbotdb"
)

// Students' reports (spec 9.6). A question with open question reports goes
// to the group at any hour, as it is now, with what the students wrote, under "Genuine
// issue" and "Not an issue". At review_bot.report_approvals (3) genuine
// votes the AI fixes it and the fix is applied at once, as a version of its
// own; at report_denials (3) the reports close. The AI works apart from the
// bot's reading of Telegram (a fix takes a minute or two), from posts in
// 'fixing', so a restart picks up where it was.

// Fixer proposes a fix of a reported question (internal/reportfix).
type Fixer interface {
	Fix(ctx context.Context, in reportfix.Input) (reportfix.Proposal, error)
}

// WithFixer lets the AI fix what the group agrees is genuine; without one, a
// genuine report goes to the editors.
func (b *Bot) WithFixer(f Fixer) *Bot {
	b.fixer = f
	return b
}

// maxFixTries is how many times a fix is asked for before the post goes to
// the editors.
const maxFixTries = 3

// postReport posts the question that has waited longest with open reports,
// while fewer than report_max_open report posts are open. One per call: the
// bot is called every 30 seconds, well inside Telegram's limits.
func (b *Bot) postReport(ctx context.Context, q *reviewbotdb.Queries, s reviewbotdb.ReviewBot) error {
	open, err := q.OpenReportCount(ctx)
	if err != nil || open >= int32(s.ReportMaxOpen) {
		return err
	}
	cands, err := q.ReportCandidates(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(cands, func(a, c reviewbotdb.ReportCandidatesRow) int { return a.CreatedAt.Time.Compare(c.CreatedAt.Time) })
	for _, c := range cands {
		err := b.PostReport(ctx, c)
		if err == nil {
			return nil
		}
		b.log.Warn("review bot: report not posted", "question", uuidString(c.QuestionID), "err", err)
	}
	return nil
}

// PostReport puts one reported question in the group: its picture, then the
// reports and the vote under it.
func (b *Bot) PostReport(ctx context.Context, c reviewbotdb.ReportCandidatesRow) error {
	q := reviewbotdb.New(b.pool)
	id := uuidString(c.QuestionID)
	reports, err := q.WaitingReports(ctx, c.QuestionID)
	if err != nil || len(reports) == 0 {
		return err
	}
	question, err := b.practice.Question(ctx, id)
	if err != nil {
		return err
	}
	var photoIDs []int64
	var replyTo int64
	if png, _, err := b.practice.Picture(ctx, id, "question", c.Test, nil); err == nil {
		msgs, err := retry(ctx, func() ([]telegram.Message, error) {
			return b.tg.SendPhotos(ctx, b.chatID, []telegram.Photo{{PNG: png, Caption: "As students see it"}})
		})
		if err != nil {
			return err
		}
		replyTo = msgs[0].MessageID
		photoIDs = []int64{replyTo}
	} else {
		b.log.Warn("review bot: report picture", "question", id, "err", err) // the text still goes
	}
	caption := reportCaption(question.PlaceLabel(c.Test), reports)
	s, err := q.Settings(ctx)
	if err != nil {
		return err
	}
	text := reportVoteText(caption, int(s.ReportApprovals), int(s.ReportDenials), 0)
	vote, err := retry(ctx, func() (telegram.Message, error) { return b.tg.SendMessage(ctx, b.chatID, text, replyTo, nil) })
	if err != nil {
		return err
	}
	if photoIDs == nil {
		photoIDs = []int64{}
	}
	postID, err := q.InsertReportPost(ctx, reviewbotdb.InsertReportPostParams{
		QuestionID: c.QuestionID, Version: question.Version, TestCode: c.Test, Caption: caption, ChatID: b.chatID,
		PhotoIds: photoIDs, VoteID: vote.MessageID, PictureVersion: b.practice.PictureVersion(),
	})
	if err != nil {
		return err
	}
	ids := make([]pgtype.UUID, len(reports))
	for i, r := range reports {
		ids[i] = r.ID
	}
	if err := q.AttachReports(ctx, reviewbotdb.AttachReportsParams{PostID: pgtype.Int8{Int64: postID, Valid: true}, Ids: ids}); err != nil {
		return err
	}
	if err := b.tg.EditMessage(ctx, b.chatID, vote.MessageID, text, reportKeyboard(postID)); err != nil {
		return err
	}
	b.log.Info("review bot: report posted", "question", id, "reports", len(reports), "post", postID)
	return nil
}

// reportDecided acts on a report post's vote reaching a side.
func (b *Bot) reportDecided(ctx context.Context, p reviewbotdb.GroupPost, genuine bool, yes, no int32) error {
	q := reviewbotdb.New(b.pool)
	if !genuine {
		if n, err := q.Decide(ctx, reviewbotdb.DecideParams{ID: p.ID, Status: "denied"}); err != nil || n == 0 {
			return err
		}
		by := fmt.Sprintf("%s: not an issue (%d for, %d against)", practice.GroupReviewer, yes, no)
		if err := q.ResolvePostReports(ctx, reviewbotdb.ResolvePostReportsParams{PostID: pgtype.Int8{Int64: p.ID, Valid: true}, ResolvedBy: pgtype.Text{String: by, Valid: true}}); err != nil {
			return err
		}
		b.edit(ctx, p, fmt.Sprintf("❌ <b>Not an issue</b>, the group says: %d for, %d against. The reports are closed.", yes, no))
		b.log.Info("review bot: report denied", "post", p.ID, "for", yes, "against", no)
		return nil
	}
	if n, err := q.StartFixing(ctx, p.ID); err != nil || n == 0 {
		return err
	}
	b.edit(ctx, p, fmt.Sprintf("🛠 <b>Genuine</b>, the group says: %d for, %d against. The AI is fixing it now.", yes, no))
	b.log.Info("review bot: report genuine", "post", p.ID, "for", yes, "against", no)
	select { // wake the fixer; it also looks every minute
	case b.kick <- struct{}{}:
	default:
	}
	return nil
}

// fixLoop fixes the posts the group found genuine, when woken and every
// minute, until ctx ends.
func (b *Bot) fixLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := b.FixPending(ctx); err != nil && ctx.Err() == nil {
			b.log.Warn("review bot: fix", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-b.kick:
		}
	}
}

// FixPending fixes every post waiting for the AI, one after another.
func (b *Bot) FixPending(ctx context.Context) error {
	posts, err := reviewbotdb.New(b.pool).FixingPosts(ctx)
	if err != nil {
		return err
	}
	for _, p := range posts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := b.fixPost(ctx, p); err != nil {
			b.log.Warn("review bot: fix (will try again)", "post", p.ID, "err", err)
		}
	}
	return nil
}

// fixPost asks the AI for the fix of one genuine report and applies it. What
// the AI can't fix goes to the editors, its reports still open in the panel.
func (b *Bot) fixPost(ctx context.Context, p reviewbotdb.GroupPost) error {
	q := reviewbotdb.New(b.pool)
	votes := fmt.Sprintf("%d for, %d against", p.Approvals, p.Denials)
	toEditors := func(why, summary string) error {
		var s pgtype.Text
		if summary != "" {
			s = pgtype.Text{String: summary, Valid: true}
		}
		if n, err := q.FinishFix(ctx, reviewbotdb.FinishFixParams{ID: p.ID, Status: "closed", FixSummary: s}); err != nil || n == 0 {
			return err
		}
		b.edit(ctx, p, fmt.Sprintf("🛠 <b>Genuine</b>, the group says: %s.\n⚠️ %s The editors will fix it in the admin panel.", votes, why))
		b.log.Info("review bot: report to the editors", "post", p.ID, "why", why)
		return nil
	}
	if b.fixer == nil {
		return toEditors("The AI fixer is off on the server.", "")
	}
	tries, err := q.CountFixTry(ctx, p.ID)
	if err != nil {
		return err
	}
	if tries > maxFixTries {
		return toEditors("The AI couldn't be reached.", "")
	}
	id := uuidString(p.QuestionID)
	question, err := b.practice.Question(ctx, id)
	if errors.Is(err, practice.ErrNotFound) {
		return toEditors("The question is gone.", "")
	}
	if err != nil {
		return err
	}
	if question.Version != p.Version {
		return toEditors("The question was changed in the admin panel meanwhile.", "")
	}
	in := reportfix.Input{Question: fixQuestion(question, p.TestCode)}
	if png, _, err := b.practice.Picture(ctx, id, "question", p.TestCode, nil); err == nil {
		in.Picture = png
	}
	// The reports last, right before they are sent: drawing takes a while, and
	// a student may say no to the AI meanwhile.
	rows, err := q.PostReports(ctx, pgtype.Int8{Int64: p.ID, Valid: true})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if !r.Withheld {
			in.Reports = append(in.Reports, reportfix.Report{Reason: r.Reason.String, Text: r.Text})
		}
	}
	if len(rows) > 0 && len(in.Reports) == 0 {
		return toEditors("The students' words can't be sent to the AI.", "")
	}
	prop, err := b.fixer.Fix(ctx, in)
	switch {
	case errors.Is(err, reportfix.ErrDeclined):
		return toEditors("The AI declined to fix it.", "")
	case err != nil:
		return err // asked again in a minute, up to maxFixTries
	case !prop.Found:
		return toEditors("The AI found nothing wrong: "+html.EscapeString(prop.Summary), prop.Summary)
	case len(prop.Changes) == 0:
		return toEditors("The AI can't fix it itself: "+html.EscapeString(prop.Summary), prop.Summary)
	}
	by := fmt.Sprintf("%s (%s, %s)", practice.ReportFixer, practice.GroupReviewer, votes)
	version, before, err := b.practice.ApplyReportFix(ctx, id, p.Version, prop.Changes, by)
	var invalid *practice.InvalidError
	switch {
	case errors.Is(err, practice.ErrConflict):
		return toEditors("The question was changed in the admin panel meanwhile.", prop.Summary)
	case errors.As(err, &invalid):
		b.log.Warn("review bot: report fix invalid", "post", p.ID, "fields", invalid.Fields)
		return toEditors("The AI's fix doesn't pass the checks.", prop.Summary)
	case err != nil:
		return err
	}
	if n, err := q.FinishFix(ctx, reviewbotdb.FinishFixParams{ID: p.ID, Status: "fixed", FixSummary: pgtype.Text{String: prop.Summary, Valid: true}}); err != nil || n == 0 {
		return err
	}
	resolvedBy := fmt.Sprintf("%s, after %s (%s)", practice.ReportFixer, practice.GroupReviewer, votes)
	if err := q.ResolvePostReports(ctx, reviewbotdb.ResolvePostReportsParams{PostID: pgtype.Int8{Int64: p.ID, Valid: true}, ResolvedBy: pgtype.Text{String: resolvedBy, Valid: true}}); err != nil {
		return err
	}
	b.edit(ctx, p, fmt.Sprintf("🛠 <b>Genuine</b>, the group says: %s.\n✅ <b>Fixed by the AI</b> and applied as version %d: %s",
		votes, version, html.EscapeString(prop.Summary)))
	if png, _, err := b.practice.Picture(ctx, id, "changed", p.TestCode, &before); err == nil {
		_, err = retry(ctx, func() ([]telegram.Message, error) {
			return b.tg.SendPhotos(ctx, p.ChatID, []telegram.Photo{{PNG: png, Caption: "The AI's fix (changes highlighted)", ReplyTo: p.VoteID}})
		})
		if err != nil {
			b.log.Warn("review bot: fixed picture", "post", p.ID, "err", err)
		}
	}
	b.log.Info("review bot: report fixed", "post", p.ID, "question", id, "version", version)
	return nil
}

// fixQuestion is the question as the fixer reads it.
func fixQuestion(q practice.Question, test string) reportfix.Question {
	fq := reportfix.Question{
		Place: q.PlaceLabel(test), Subject: q.Subject, Type: q.Type, Passage: q.Passage, Stem: q.Stem,
		Choices: q.Choices, Accepted: q.Accepted, Explanation: q.Explanation, Domain: q.Domain, Skill: q.Skill,
	}
	if q.Correct != nil {
		fq.Correct = *q.Correct
	}
	for _, f := range q.Figures {
		fq.Figures = append(fq.Figures, reportfix.Figure{Key: f.Key, Alt: f.Alt})
	}
	return fq
}

// What a reason reads as in the group.
var reasonLabel = map[string]string{
	"answer_key_wrong": "Wrong answer key", "typo": "Typo", "unclear": "Unclear",
	"image_broken": "Broken image", "formatting": "Broken formatting", "other": "Other",
}

// maxShownReports is how many reports a post quotes; the rest are counted.
const maxShownReports = 5

// reportCaption is the head of a report post's vote message (Telegram
// HTML): the place, then each report (no names).
func reportCaption(place string, reports []reviewbotdb.WaitingReportsRow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "📣 <b>Reported: %s</b>", html.EscapeString(place))
	for i, r := range reports {
		if i == maxShownReports {
			fmt.Fprintf(&b, "\nand %d more", len(reports)-maxShownReports)
			break
		}
		b.WriteString("\n")
		if l, ok := reasonLabel[r.Reason.String]; ok {
			b.WriteString("<i>" + l + "</i>")
			if r.Text != "" {
				b.WriteString(": ")
			}
		}
		text := strings.Join(strings.Fields(r.Text), " ")
		if utf8.RuneCountInString(text) > 300 {
			text = string([]rune(text)[:300]) + "…"
		}
		b.WriteString(html.EscapeString(text))
	}
	return b.String()
}

// reportVoteText is an open report post's message: the totals stay hidden.
func reportVoteText(caption string, genuine, not, votes int) string {
	return fmt.Sprintf("%s\n\nIs it a genuine issue? At %d ✅ the AI fixes it and the fix is applied; at %d ❌ the reports close. Votes so far: %d.",
		caption, genuine, not, votes)
}

func reportKeyboard(postID int64) telegram.Keyboard {
	return telegram.Keyboard{{
		{Text: "✅ Genuine issue", Data: fmt.Sprintf("a:%d", postID)},
		{Text: "❌ Not an issue", Data: fmt.Sprintf("d:%d", postID)},
	}}
}
