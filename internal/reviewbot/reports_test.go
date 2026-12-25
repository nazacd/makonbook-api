package reviewbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/telegram"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/practice"
	"github.com/nazacd/makonbook-api/internal/reportfix"
)

// fakeFixer answers with the proposal set for the question's stem.
type fakeFixer struct {
	answers map[string]reportfix.Proposal
	fail    int // calls to fail first
	inputs  []reportfix.Input
}

func (f *fakeFixer) Fix(_ context.Context, in reportfix.Input) (reportfix.Proposal, error) {
	f.inputs = append(f.inputs, in)
	if f.fail > 0 {
		f.fail--
		return reportfix.Proposal{}, errors.New("claude: 529")
	}
	return f.answers[in.Question.Stem], nil
}

func TestReportVotes(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	day := testDay(t, "DAY3", nil) // every question green: approved on import
	if _, err := (practice.Importer{Pool: pool}).Import(ctx, day, false); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
		VALUES (11, 1, 'Madina', 'K', '', '{1}'), (12, 2, 'Said', 'No', '', '{1}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES ('student', 12, 'ai', false)`); err != nil {
		t.Fatal(err)
	}
	qidOf := func(qid string) string {
		var id string
		if err := pool.QueryRow(ctx, `SELECT r.question_id::text FROM question_ai_reviews r WHERE r.qid = $1`, qid).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	by := 11
	report := func(qid, kind, reason, text string, minutesAgo int) {
		t.Helper()
		_, err := pool.Exec(ctx, `INSERT INTO practice_reports (id, student_client_id, test, version, subject, module, position, question_id, kind, reason, text, created_at)
			VALUES (gen_random_uuid(), $6, 'DAY3', 1, 'math', 1, 1, $1, $2, nullif($3, ''), $4, now() - make_interval(mins => $5))`,
			qidOf(qid), kind, reason, text, minutesAgo, by)
		if err != nil {
			t.Fatal(err)
		}
	}
	report("math-m1-01", "question", "answer_key_wrong", "It should be C, <b>not</b> B.", 50)
	report("math-m1-01", "question", "typo", "", 40)
	report("math-m1-02", "question", "unclear", "Makes no sense.", 30)
	report("math-m1-03", "question", "other", "Is the key right?", 20)
	report("math-m1-04", "technical", "", "The timer froze.", 10) // not for the group
	// Two students' words the AI may not read (spec 45.1): beside others' on
	// one question, alone on another.
	by = 12
	report("math-m1-01", "question", "other", "NOT-FOR-THE-AI", 35)
	report("math-m1-05", "question", "typo", "NOT-FOR-THE-AI", 5)
	by = 11

	tg := &fakeTelegram{edits: map[int64]string{}, kbs: map[int64]telegram.Keyboard{}, redrawn: map[int64]string{}}
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	b := New(pool, tg, &drawing{Service: practice.NewService(pool, nil), version: "v1"}, group, tashkent, slog.New(slog.NewTextHandler(io.Discard, nil)))
	b.username, b.pause = "makonbook_review_bot", 0
	fixer := &fakeFixer{answers: map[string]reportfix.Proposal{
		"Question math-m1-01 of DAY3?": {Found: true, Summary: "The key was B; the answer is C.", Changes: map[string]json.RawMessage{
			"key": json.RawMessage(`"C"`), "explanation": json.RawMessage(`"Because C.\n\n**Answer:** C"`)}},
		"Question math-m1-03 of DAY3?": {Found: false, Summary: "B is right: x = 2."},
	}, fail: 1}
	b.WithFixer(fixer)
	at := func(h, m int) time.Time { return time.Date(2026, 10, 21, h, m, 0, 0, tashkent) }
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	press := func(user int64, data string) {
		t.Helper()
		err := b.Handle(ctx, telegram.Update{CallbackQuery: &telegram.CallbackQuery{
			ID: "q", From: telegram.User{ID: user, FirstName: fmt.Sprint("Teacher ", user)}, Data: data,
			Message: &telegram.Message{Chat: telegram.Chat{ID: group}},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	postOf := func(qid string) (id, vote int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT id, vote_id FROM group_posts WHERE question_id = $1::uuid`, qidOf(qid)).Scan(&id, &vote); err != nil {
			t.Fatal(err)
		}
		return id, vote
	}

	// One report post a check, at any hour (here at night), the longest
	// waiting first, both reports of a question together, the technical one
	// never.
	if err := b.Tick(ctx, at(2, 0)); err != nil || len(tg.photos) != 1 {
		t.Fatalf("night: %v %d", err, len(tg.photos))
	}
	for i := range 4 {
		if err := b.Tick(ctx, at(2, i+1)); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(`SELECT count(*) FROM group_posts WHERE kind = 'report' AND status = 'open'`); n != 4 || len(tg.photos) != 4 {
		t.Fatalf("report posts: %d open, %d pictures", n, len(tg.photos))
	}
	if string(tg.photos[0][0].PNG) != "question" || tg.photos[0][0].Caption != "As students see it" {
		t.Errorf("picture: %+v", tg.photos[0])
	}
	first := tg.messages[0]
	for _, want := range []string{"Reported: DAY3, Math, Module 1, Question 1", "<i>Wrong answer key</i>: It should be C, &lt;b&gt;not&lt;/b&gt; B.",
		"<i>Typo</i>", "At 3 ✅ the AI fixes it", "at 3 ❌ the reports close"} {
		if !strings.Contains(first, want) {
			t.Errorf("first post lacks %q: %s", want, first)
		}
	}
	if strings.Contains(first, "Madina") {
		t.Error("a student's name in the group")
	}
	if n := count(`SELECT count(*) FROM practice_reports WHERE group_post_id IS NOT NULL`); n != 6 {
		t.Errorf("attached reports: %d", n)
	}
	keyPost, keyVote := postOf("math-m1-01")
	if kb := tg.kbs[keyVote]; len(kb) != 1 || kb[0][0].Text != "✅ Genuine issue" {
		t.Errorf("buttons: %+v", kb)
	}

	// Genuine: two votes, a change of mind, then the third. The fixer fails
	// once (asked again later), then fixes; the fix is applied as version 2,
	// still approved, and the reports close.
	press(1, fmt.Sprintf("a:%d", keyPost))
	press(2, fmt.Sprintf("d:%d", keyPost))
	if tg.answers[len(tg.answers)-1] != "Your vote: Not an issue ❌. You can change it until the decision." {
		t.Errorf("deny answer: %q (no private chat for reports)", tg.answers[len(tg.answers)-1])
	}
	press(2, fmt.Sprintf("a:%d", keyPost))
	press(3, fmt.Sprintf("a:%d", keyPost))
	if n := count(`SELECT count(*) FROM group_posts WHERE id = $1 AND status = 'fixing'`, keyPost); n != 1 {
		t.Fatal("not fixing after 3 genuine votes")
	}
	if !strings.Contains(tg.edits[keyVote], "<b>Genuine</b>, the group says: 3 for, 0 against. The AI is fixing it now.") || tg.kbs[keyVote] != nil {
		t.Errorf("fixing: %q %v", tg.edits[keyVote], tg.kbs[keyVote])
	}
	press(4, fmt.Sprintf("d:%d", keyPost))
	if tg.answers[len(tg.answers)-1] != "This vote is closed." {
		t.Errorf("late vote: %q", tg.answers[len(tg.answers)-1])
	}
	if err := b.FixPending(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM group_posts WHERE id = $1 AND status = 'fixing'`, keyPost); n != 1 {
		t.Fatal("a failed call should be tried again")
	}
	if err := b.FixPending(ctx); err != nil {
		t.Fatal(err)
	}
	in := fixer.inputs[len(fixer.inputs)-1]
	if len(in.Reports) != 2 || strings.Contains(fmt.Sprint(in.Reports), "NOT-FOR") || in.Reports[0].Reason != "answer_key_wrong" || in.Question.Correct != "B" || string(in.Picture) != "question" ||
		in.Question.Place != "DAY3, Math, Module 1, Question 1" {
		t.Errorf("fixer input: %+v", in)
	}
	id := qidOf("math-m1-01")
	var version int
	var correct, status, approvedBy string
	if err := pool.QueryRow(ctx, `SELECT version, correct, status, approved_by FROM questions WHERE id = $1`, id).Scan(&version, &correct, &status, &approvedBy); err != nil {
		t.Fatal(err)
	}
	if version != 2 || correct != "C" || status != "approved" || !strings.HasPrefix(approvedBy, practice.ReportFixer) {
		t.Errorf("question after the fix: v%d key %s %s by %q", version, correct, status, approvedBy)
	}
	if n := count(`SELECT count(*) FROM question_versions WHERE question_id = $1 AND source = 'report_fix' AND created_by = $2`, id, practice.ReportFixer); n != 1 {
		t.Error("no report_fix version")
	}
	if n := count(`SELECT count(*) FROM practice_reports WHERE group_post_id = $1 AND status = 'resolved' AND resolved_by LIKE 'AI fix%'`, keyPost); n != 3 {
		t.Errorf("resolved reports: %d", n)
	}
	if !strings.Contains(tg.edits[keyVote], "✅ <b>Fixed by the AI</b> and applied as version 2: The key was B; the answer is C.") {
		t.Errorf("fixed outcome: %q", tg.edits[keyVote])
	}
	last := tg.photos[len(tg.photos)-1][0]
	if string(last.PNG) != "changed" || last.ReplyTo != keyVote {
		t.Errorf("the fix's picture: %s, reply to %d", last.PNG, last.ReplyTo)
	}

	// Not an issue: three say so, the reports close, nothing changes.
	unclear, unclearVote := postOf("math-m1-02")
	for u := int64(1); u <= 3; u++ {
		press(u, fmt.Sprintf("d:%d", unclear))
	}
	if n := count(`SELECT count(*) FROM practice_reports WHERE group_post_id = $1 AND status = 'resolved' AND resolved_by LIKE '%not an issue%'`, unclear); n != 1 ||
		!strings.Contains(tg.edits[unclearVote], "<b>Not an issue</b>") {
		t.Errorf("not an issue: %d resolved, %q", n, tg.edits[unclearVote])
	}

	// Genuine, but the AI finds nothing: the editors, the report still open.
	nothing, nothingVote := postOf("math-m1-03")
	for u := int64(1); u <= 3; u++ {
		press(u, fmt.Sprintf("a:%d", nothing))
	}
	if err := b.FixPending(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM group_posts WHERE id = $1 AND status = 'closed' AND fix_summary = 'B is right: x = 2.'`, nothing); n != 1 ||
		!strings.Contains(tg.edits[nothingVote], "The AI found nothing wrong: B is right: x = 2. The editors will fix it") {
		t.Errorf("found nothing: %q", tg.edits[nothingVote])
	}
	if n := count(`SELECT count(*) FROM practice_reports WHERE group_post_id = $1 AND status = 'open'`, nothing); n != 1 {
		t.Error("the report should stay open for the editors")
	}

	// Genuine, but only from someone whose words the AI may not read: it
	// isn't asked, and the editors have it.
	withheld, withheldVote := postOf("math-m1-05")
	for u := int64(1); u <= 3; u++ {
		press(u, fmt.Sprintf("a:%d", withheld))
	}
	asked := len(fixer.inputs)
	if err := b.FixPending(ctx); err != nil {
		t.Fatal(err)
	}
	if len(fixer.inputs) != asked || !strings.Contains(tg.edits[withheldVote], "can't be sent to the AI. The editors will fix it") {
		t.Errorf("withheld: %d calls, %q", len(fixer.inputs)-asked, tg.edits[withheldVote])
	}

	// A new report on the fixed question goes out again, as a post of its
	// own; one resolved in the panel meanwhile closes its post.
	report("math-m1-01", "question", "typo", "Still a typo in A.", 0)
	if err := b.Tick(ctx, at(10, 0)); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM group_posts WHERE question_id = $1 AND kind = 'report'`, id); n != 2 {
		t.Fatalf("reposted: %d posts", n)
	}
	if _, err := pool.Exec(ctx, `UPDATE practice_reports SET status = 'resolved', resolved_at = now(), resolved_by = 'Admin' WHERE status = 'open' AND question_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := b.Tick(ctx, at(10, 1)); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM group_posts WHERE question_id = $1 AND status = 'closed'`, id); n != 1 {
		t.Errorf("overtaken report post: %d closed", n)
	}
}

// Without a fixer, a genuine report goes to the editors at once.
func TestReportWithoutFixer(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := (practice.Importer{Pool: pool}).Import(ctx, testDay(t, "DAY4", nil), false); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (11, 1, 'A', 'B', '', '{1}');
		INSERT INTO practice_reports (id, student_client_id, test, version, subject, module, position, question_id, kind, text)
		SELECT gen_random_uuid(), 11, 'DAY4', 1, 'math', 1, 1, question_id, 'question', 'Wrong.' FROM question_ai_reviews WHERE qid = 'math-m1-01'`); err != nil {
		t.Fatal(err)
	}
	tg := &fakeTelegram{edits: map[int64]string{}, kbs: map[int64]telegram.Keyboard{}, redrawn: map[int64]string{}}
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	b := New(pool, tg, &drawing{Service: practice.NewService(pool, nil), version: "v1"}, group, tashkent, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := b.Tick(ctx, time.Date(2026, 10, 21, 12, 0, 0, 0, tashkent)); err != nil {
		t.Fatal(err)
	}
	var post, vote int64
	if err := pool.QueryRow(ctx, `SELECT id, vote_id FROM group_posts`).Scan(&post, &vote); err != nil {
		t.Fatal(err)
	}
	for u := int64(1); u <= 3; u++ {
		if err := b.Handle(ctx, telegram.Update{CallbackQuery: &telegram.CallbackQuery{
			ID: "q", From: telegram.User{ID: u}, Data: fmt.Sprintf("a:%d", post), Message: &telegram.Message{Chat: telegram.Chat{ID: group}},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.FixPending(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tg.edits[vote], "The AI fixer is off on the server.") {
		t.Errorf("outcome: %q", tg.edits[vote])
	}
}
