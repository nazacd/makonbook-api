package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/moderation"
	"github.com/nazacd/makonbook-api/internal/tutor"
)

// ai stands in for the models: it keeps everything it is sent.
type ai struct {
	mu   sync.Mutex
	sent []string
}

func (a *ai) got(v any) {
	b, _ := json.Marshal(v)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent = append(a.sent, string(b))
}

// has says whether anything sent so far has these words in it.
func (a *ai) has(words string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Contains(strings.Join(a.sent, "\n"), words)
}

func (a *ai) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sent)
}

func (a *ai) Check(_ context.Context, in moderation.Input) (moderation.Verdict, error) {
	a.got(in)
	return moderation.Verdict{Allowed: true}, nil
}

func (a *ai) Guide(_ context.Context, q tutor.Question) (tutor.Guide, string, error) {
	return tutor.Guide{Hints: []string{"Read it again.", "Use the rule.", "Subtract."}, Solution: "x = 2."}, "test", nil
}

func (a *ai) Reply(_ context.Context, r tutor.ReplyRequest, _ func(string)) (tutor.Reply, error) {
	a.got(r)
	return tutor.Reply{Text: "Think about what x is.", Model: "test"}, nil
}

func (a *ai) Remix(context.Context, tutor.Question, string) (tutor.RemixContent, string, error) {
	return tutor.RemixContent{Stem: "If y + 4 = 7, what is y?", Choices: map[string]string{"A": "1", "B": "3", "C": "11", "D": "28"}, Correct: "B", Explanation: "y = 3."}, "test", nil
}

func (a *ai) Solve(_ context.Context, q tutor.Question) (string, error) { return *q.Key, nil }

const question = "00000000-0000-4000-8000-0000000000a1"

// newStores is the panel's world with the AI on, two enrolled students (11
// and 13) signed in, and an IT moderator.
func newStores(t *testing.T) (p *panel, models *ai, ali, dana string) {
	t.Helper()
	models = &ai{}
	p = newPanel(t, func(d *Deps) {
		d.Moderation = moderation.New(d.Pool, models, "test", d.Location, slog.New(slog.NewTextHandler(io.Discard, nil)))
		d.TutorBrain = models
	})
	p.exec(`INSERT INTO questions (id, subject, type, content_hash, stem, choices, correct, explanation, domain, skill, difficulty, status, approved_at)
		VALUES ('` + question + `', 'math', 'mcq', 'h1', 'If x + 3 = 5, what is x?', '{"A": "1", "B": "2", "C": "8", "D": "15"}', 'B', 'Subtract 3.', 'Algebra', 'Linear equations', 'easy', 'approved', now());
		INSERT INTO admin_access (member_type, member_id, name, role, office_ids) VALUES ('Employee', 9, 'It I', 'it', '{}');
		INSERT INTO admin_sessions (token_hash, member_type, member_id, expires_at) VALUES (sha256('it'), 'Employee', 9, now() + interval '1 hour')`)
	in := func(phone string) string {
		s, token := p.signIn(phone, phone[len(phone)-4:])
		if s != 200 {
			t.Fatalf("sign in %s: %d", phone, s)
		}
		if s, b := p.do("POST", "/v1/auth/password", "", token, map[string]any{"new_password": "a strong one"}); s != 204 {
			t.Fatalf("password: %d %v", s, b)
		}
		return token
	}
	return p, models, in("+998900000011"), in("+998900000013")
}

// check fails unless an answer has this status and error code ("" for none).
func (p *panel) check(what string, wantStatus int, wantCode string) func(int, map[string]any) map[string]any {
	return func(status int, body map[string]any) map[string]any {
		p.t.Helper()
		if code, _ := at(body, "error.code").(string); status != wantStatus || code != wantCode {
			p.t.Fatalf("%s: %d %v, want %d %s", what, status, body, wantStatus, wantCode)
		}
		return body
	}
}

// ask writes to Mako and answers the thread and his message's id.
func (p *panel) ask(token, message string) (thread string, id int64) {
	p.t.Helper()
	raw, _ := json.Marshal(map[string]any{"question_id": question, "kind": "ask", "message": message})
	r, err := http.NewRequestWithContext(p.t.Context(), "POST", p.srv.URL+"/v1/me/tutor/messages", bytes.NewReader(raw))
	if err != nil {
		p.t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close() //nolint:errcheck // a test
	if stream, _ := io.ReadAll(res.Body); !strings.Contains(string(stream), "event: done") {
		p.t.Fatalf("ask Mako: %d %s", res.StatusCode, stream)
	}
	if err := p.pool.QueryRow(p.t.Context(), `SELECT t.id::text, max(m.id) FROM tutor_threads t JOIN tutor_messages m ON m.thread_id = t.id AND m.role = 'mako'
		GROUP BY t.id, t.created_at ORDER BY t.created_at DESC LIMIT 1`).Scan(&thread, &id); err != nil {
		p.t.Fatalf("Mako's answer: %v", err)
	}
	return thread, id
}

// until waits for something the engine does by itself.
func (p *panel) until(what, sql string) {
	p.t.Helper()
	for range 150 {
		if p.value(sql) == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	p.t.Fatalf("%s: never happened", what)
}

const settled = `SELECT (count(*) = 0)::int FROM arena_messages WHERE review = 'pending'`

// Someone who wasn't asked is where they were; someone who said no sends the
// AI nothing, and nothing else is refused to them (spec 45.1, 45.2).
func TestNoToTheAI(t *testing.T) {
	p, models, ali, dana := newStores(t)
	const chat = "/v1/arena/chat/global"
	open := "/v1/me/tutor/questions/" + question

	// Not asked: as before.
	me := p.check("me", 200, "")(p.do("GET", "/v1/me", "", ali, nil))
	if v, ok := me["ai_permission"].(map[string]any); !ok || v["allowed"] != nil || v["answered_at"] != nil || at(me, "chat_rules.version") != nil {
		t.Fatalf("not asked: %v", me)
	}
	if b := p.check("mako", 200, "")(p.do("GET", "/v1/me/tutor", "", ali, nil)); b["available"] != true || b["permission"] != nil {
		t.Errorf("Mako before the question: %v", b)
	}
	thread, answer := p.ask(ali, "WORDS-TO-MAKO")
	old := p.check("chat", 201, "")(p.do("POST", chat, "", ali, map[string]any{"body": "WORDS-IN-CHAT"}))
	p.until("the chat's check", settled)
	if !models.has("WORDS-TO-MAKO") || !models.has("WORDS-IN-CHAT") {
		t.Fatal("not asked, yet nothing went to the AI")
	}

	// No.
	if b := p.check("no", 200, "")(p.do("PUT", "/v1/me/ai-permission", "", ali, map[string]any{"allowed": false})); at(b, "ai_permission.allowed") != false || at(b, "ai_permission.answered_at") == nil {
		t.Errorf("the answer: %v", b)
	}
	p.check("no answer", 400, "bad_request")(p.do("PUT", "/v1/me/ai-permission", "", ali, map[string]any{}))
	if b := p.check("mako", 200, "")(p.do("GET", "/v1/me/tutor", "", ali, nil)); b["available"] != false || b["permission"] != false {
		t.Errorf("Mako after a no: %v", b)
	}
	const no = "ai_not_allowed"
	p.check("open", 403, no)(p.do("GET", open, "", ali, nil))
	p.check("hints", 403, no)(p.do("POST", open+"/hints", "", ali, map[string]any{"n": 1}))
	p.check("remix", 403, no)(p.do("POST", open+"/remix", "", ali, map[string]any{}))
	p.check("ask", 403, no)(p.do("POST", "/v1/me/tutor/messages", "", ali, map[string]any{"question_id": question, "message": "ALI-AGAIN"}))
	p.check("write", 403, no)(p.do("POST", chat, "", ali, map[string]any{"body": "ALI-AGAIN"}))
	message := fmt.Sprintf("/v1/arena/messages/%d", int64(old["id"].(float64)))
	p.check("edit", 403, no)(p.do("PATCH", message, "", ali, map[string]any{"body": "ALI-AGAIN"}))

	// What they have stays theirs, and may still be reported.
	p.check("an old conversation", 200, "")(p.do("GET", "/v1/me/tutor/threads/"+thread, "", ali, nil))
	p.check("read the chat", 200, "")(p.do("GET", chat, "", ali, nil))
	p.check("play", 200, "")(p.do("GET", "/v1/arena/me", "", ali, nil))
	p.check("report", 201, "")(p.do("POST", "/v1/me/tutor/reports", "", ali, map[string]any{"message_id": answer, "reason": "wrong"}))

	// Somebody else's message is read without what they had written before it,
	// and a report on theirs, or by them, waits for the office.
	was := models.count()
	danas := p.check("dana writes", 201, "")(p.do("POST", chat, "", dana, map[string]any{"body": "HELLO-ALL"}))
	p.until("dana's check", settled)
	models.mu.Lock()
	for _, s := range models.sent[was:] {
		if strings.Contains(s, "WORDS-IN-CHAT") {
			t.Errorf("their earlier words went with somebody else's: %s", s)
		}
	}
	models.mu.Unlock()
	was = models.count()
	p.do("POST", "/v1/arena/reports", "", dana, map[string]any{"kind": "message", "target": fmt.Sprint(int64(old["id"].(float64))), "reason": "rude"})
	p.until("a report on them", `SELECT count(*) FROM arena_reports WHERE ai->>'action' = 'withheld' AND resolved_at IS NULL`)
	if models.count() != was {
		t.Error("a report sent their message to the AI")
	}
	p.do("POST", "/v1/arena/reports", "", ali, map[string]any{"kind": "message", "target": fmt.Sprint(int64(danas["id"].(float64))), "reason": "rude", "note": "NOTE-OF-ALI"})
	p.until("a report by them", `SELECT count(*) FROM arena_reports WHERE ai->>'action' = 'none' AND (ai->>'checked')::boolean`)

	// Names, a cup and a deck wait for a person; nothing fails.
	if b := p.check("username", 200, "")(p.do("PUT", "/v1/auth/username", "", ali, map[string]any{"username": "ali.wish"})); b["username"] != "ali.wish" || b["waiting"] != true {
		t.Errorf("a username: %v", b)
	}
	b := p.check("names", 200, "")(p.do("PUT", "/v1/me/profile", "", ali, map[string]any{"first_name": "ALIWISH", "last_name": "Valiyev"}))
	if b["first_name"] != "Ali" || b["username"] != nil || at(b, "names_waiting.first_name") != "ALIWISH" || at(b, "names_waiting.last_name") != nil || at(b, "names_waiting.username") != "ali.wish" {
		t.Errorf("a name: %v", b)
	}
	cup := p.check("cup", 201, "")(p.do("POST", "/v1/arena/cups", "", ali, map[string]any{"name": "ALI-CUP", "public": true, "subject": "math",
		"format": "blitz", "best_of": 1, "size": 8, "starts_at": time.Now().Add(time.Hour)}))
	if name, _ := cup["name"].(string); name != "Cup "+fmt.Sprint(cup["code"]) {
		t.Errorf("the cup: %v", cup["name"])
	}
	words := []map[string]any{}
	for _, w := range []string{"arid", "bleak", "candid", "deft", "elated"} {
		words = append(words, map[string]any{"word": w, "definition": "ALI-DECK " + w})
	}
	deck := p.check("deck", 201, "")(p.do("POST", "/v1/vocab/decks", "", ali, map[string]any{"title": "Mine", "description": "", "words": words}))
	deckID, _ := deck["id"].(string)
	if s, b := p.do("PUT", "/v1/vocab/decks/"+deckID+"/published", "", ali, nil); s >= 300 {
		t.Fatalf("share: %d %v", s, b)
	}
	if n := p.value(`SELECT count(*) FROM vocab_user_decks WHERE hidden_at IS NOT NULL`); n != 1 {
		t.Error("the deck is shown before anybody looked at it")
	}
	for _, w := range []string{"ALI-AGAIN", "NOTE-OF-ALI", "ali.wish", "ALIWISH", "ALI-CUP", "ALI-DECK"} {
		if models.has(w) {
			t.Errorf("%s went to the AI", w)
		}
	}

	// The panel: the IT moderator decides; a manager has no such right.
	const texts = "/v1/admin/waiting-texts"
	p.check("a manager", 403, "forbidden")(p.do("GET", texts, "manager", "", nil))
	id, text := map[string]string{}, map[string]string{}
	for _, x := range p.check("texts", 200, "")(p.do("GET", texts, "it", "", nil))["texts"].([]any) {
		w := x.(map[string]any)
		kind := w["kind"].(string)
		id[kind], text[kind] = fmt.Sprint(int64(w["id"].(float64))), w["text"].(string)
		if at(w, "person.last_name") != "Valiyev" {
			t.Errorf("whose: %v", w)
		}
	}
	if len(id) != 4 || text["first_name"] != "ALIWISH" || !strings.Contains(text["deck"], "ALI-DECK arid") {
		t.Fatalf("what waits: %v", text)
	}
	decide := func(kind string, accept bool, read string) (int, map[string]any) {
		return p.do("POST", texts+"/"+id[kind]+"/decide", "it", "", map[string]any{"accept": accept, "text": read})
	}
	p.check("an old text", 409, "version_conflict")(decide("username", true, "ali.other"))
	p.check("username", 204, "")(decide("username", true, text["username"]))
	p.check("username again", 404, "not_found")(decide("username", true, text["username"]))
	if b := p.check("the menu's number", 200, "")(p.do("GET", "/v1/admin/arena/moderation", "it", "", nil)); b["waiting"] != 3.0 {
		t.Errorf("the menu says %v wait, want 3", b["waiting"])
	}
	p.check("name", 204, "")(decide("first_name", false, text["first_name"]))
	p.check("cup", 204, "")(decide("cup_name", true, text["cup_name"]))
	// The deck: refused; sent again as it was it stays so; corrected, it is
	// looked at again, and accepted.
	p.check("deck", 204, "")(decide("deck", false, text["deck"]))
	const refusedDecks = `SELECT count(*) FROM vocab_user_decks WHERE hidden_reason LIKE '%doesn''t fit our rules%'`
	change := func(title string) {
		t.Helper()
		if s, b := p.do("PUT", "/v1/vocab/decks/"+deckID, "", ali, map[string]any{"title": title, "description": "", "words": words}); s >= 300 {
			t.Fatalf("change the deck: %d %v", s, b)
		}
	}
	change("Mine")
	if p.value(refusedDecks) != 1 || p.value(`SELECT count(*) FROM moderation_waiting`) != 0 {
		t.Error("the same deck waits again")
	}
	change("Corrected")
	again := p.check("texts", 200, "")(p.do("GET", texts, "it", "", nil))["texts"].([]any)
	if len(again) != 1 || p.value(refusedDecks) != 0 || !strings.HasPrefix(again[0].(map[string]any)["text"].(string), "Title: Corrected") {
		t.Fatalf("a corrected deck: %v", again)
	}
	id["deck"] = fmt.Sprint(int64(again[0].(map[string]any)["id"].(float64)))
	p.check("deck again", 204, "")(decide("deck", true, again[0].(map[string]any)["text"].(string)))
	// A username somebody else took meanwhile: whatever the office says, they
	// are told the right reason.
	for i, accept := range []bool{true, false} {
		name := fmt.Sprintf("wish%d", i)
		p.check("wish", 200, "")(p.do("PUT", "/v1/auth/username", "", ali, map[string]any{"username": name}))
		p.check("dana takes it", 200, "")(p.do("PUT", "/v1/auth/username", "", dana, map[string]any{"username": name}))
		id["username"] = fmt.Sprint(p.value(`SELECT id::int FROM moderation_waiting`))
		if s, b := decide("username", accept, name); (accept && at(b, "error.code") != "not_possible") || (!accept && s != 204) {
			t.Errorf("accept %v: %d %v", accept, s, b)
		}
		if p.value(`SELECT count(*) FROM moderation_waiting`) != 0 ||
			p.value(`SELECT count(*) FROM notifications WHERE person_id = 11 AND body LIKE 'Someone else took “`+name+`”%' AND body NOT LIKE '%rules%'`) != 1 {
			t.Errorf("accept %v: they weren't told why, or it still waits", accept)
		}
	}
	b = p.check("me", 200, "")(p.do("GET", "/v1/me", "", ali, nil))
	if b["username"] != "ali.wish" || b["first_name"] != "Ali" || at(b, "names_waiting.first_name") != nil || at(b, "names_waiting.username") != nil {
		t.Errorf("after the decisions: %v", b)
	}
	if n := p.value(`SELECT count(*) FROM arena_cups WHERE name = 'ALI-CUP' AND public`); n != 1 {
		t.Error("the cup hasn't its name")
	}
	if n := p.value(`SELECT count(*) FROM vocab_user_decks WHERE hidden_at IS NULL AND published_at IS NOT NULL`); n != 1 {
		t.Error("the deck is still hidden")
	}
	if n := p.value(`SELECT count(*) FROM notifications WHERE person_kind = 'student' AND person_id = 11 AND kind = 'office'`); n != 5 {
		t.Errorf("they were told %d times, want 5 (the deck says it itself)", n)
	}

	// Yes again: as before, and a new name is on at once.
	p.check("yes", 200, "")(p.do("PUT", "/v1/me/ai-permission", "", ali, map[string]any{"allowed": true}))
	p.check("open", 200, "")(p.do("GET", open, "", ali, nil))
	p.check("write", 201, "")(p.do("POST", chat, "", ali, map[string]any{"body": "back again"}))
	if b := p.check("username", 200, "")(p.do("PUT", "/v1/auth/username", "", ali, map[string]any{"username": "ali.v"})); b["waiting"] != false {
		t.Errorf("a username after a yes: %v", b)
	}
}

// The rules a person accepted: the highest edition stays, and nobody needs one
// to write (45.3). The pages' addresses are in the app's configuration (45.4).
func TestChatRulesAndPages(t *testing.T) {
	p := newPanel(t, func(d *Deps) { d.PrivacyURL = "https://example.com/privacy" })
	_, token := p.signIn("+998900000004", "0004") // a teacher, on their first password
	for _, c := range []struct{ send, want int }{{2, 2}, {1, 2}, {3, 3}} {
		b := p.check("rules", 200, "")(p.do("PUT", "/v1/me/chat-rules", "", token, map[string]any{"version": c.send}))
		if at(b, "chat_rules.version") != float64(c.want) || at(b, "chat_rules.accepted_at") == nil || at(b, "ai_permission.allowed") != nil {
			t.Errorf("version %d: %v", c.send, b["chat_rules"])
		}
	}
	p.check("no version", 400, "bad_request")(p.do("PUT", "/v1/me/chat-rules", "", token, map[string]any{}))
	b := p.check("config", 200, "")(p.do("GET", "/v1/app/config", "", "", nil))
	if _, there := b["contact_email"]; there || b["privacy_url"] != "https://example.com/privacy" {
		t.Errorf("config: %v", b)
	}
}

// "Report this answer" (45.5): once per person and answer, and in the panel
// with the question, what was asked and the answer.
func TestReportMako(t *testing.T) {
	p, _, ali, dana := newStores(t)
	const reports = "/v1/me/tutor/reports"
	thread, id := p.ask(ali, "What is x?")
	p.check("a reason", 422, "invalid_tutor")(p.do("POST", reports, "", ali, map[string]any{"message_id": id, "reason": "boring"}))
	p.check("two answers", 422, "invalid_tutor")(p.do("POST", reports, "", ali, map[string]any{"message_id": id, "remix_id": question, "reason": "wrong"}))
	p.check("a long note", 422, "invalid_tutor")(p.do("POST", reports, "", ali, map[string]any{"message_id": id, "reason": "wrong", "note": strings.Repeat("x", 501)}))
	p.check("somebody else's", 404, "not_found")(p.do("POST", reports, "", dana, map[string]any{"message_id": id, "reason": "wrong"}))
	p.check("their own words", 404, "not_found")(p.do("POST", reports, "", ali, map[string]any{"message_id": id - 1, "reason": "wrong"}))
	p.check("not a homework mistake", 404, "not_found")(p.do("POST", reports, "", ali, map[string]any{"thread_id": thread, "reason": "wrong"}))
	p.check("report", 201, "")(p.do("POST", reports, "", ali, map[string]any{"message_id": id, "reason": "wrong", "note": " It is 2. "}))
	p.check("again", 200, "")(p.do("POST", reports, "", ali, map[string]any{"message_id": id, "reason": "other"}))
	p.check("a hint", 201, "")(p.do("POST", reports, "", ali, map[string]any{"question_id": question, "hint": 2, "reason": "unclear"}))
	p.check("no such hint", 404, "not_found")(p.do("POST", reports, "", ali, map[string]any{"question_id": question, "hint": 4, "reason": "unclear"}))
	p.check("dana, the same hint", 201, "")(p.do("POST", reports, "", dana, map[string]any{"question_id": question, "hint": 2, "reason": "unclear"}))
	remix := p.check("remix", 200, "")(p.do("POST", "/v1/me/tutor/questions/"+question+"/remix", "", ali, map[string]any{}))
	p.check("a remix", 201, "")(p.do("POST", reports, "", ali, map[string]any{"remix_id": remix["id"], "reason": "offensive"}))
	// A homework mistake's explanation, by its conversation.
	p.exec(`INSERT INTO tutor_threads (id, student_client_id, course, course_item, mode) VALUES ('00000000-0000-4000-8000-0000000000c1', 11, 'math-foundation-v2', 'B1-01-0004', 'ask');
		INSERT INTO tutor_messages (thread_id, role, body) VALUES ('00000000-0000-4000-8000-0000000000c1', 'student', 'Where did I go wrong?'), ('00000000-0000-4000-8000-0000000000c1', 'mako', 'Add them.')`)
	p.check("an explanation", 201, "")(p.do("POST", reports, "", ali, map[string]any{"thread_id": "00000000-0000-4000-8000-0000000000c1", "reason": "wrong"}))
	p.check("the same by its message", 200, "")(p.do("POST", reports, "", ali, map[string]any{"message_id": id + 2, "reason": "wrong"}))
	ms := p.check("the conversation", 200, "")(p.do("GET", "/v1/me/tutor/threads/"+thread, "", ali, nil))["messages"].([]any)
	if ms[0].(map[string]any)["reported"] != false || ms[1].(map[string]any)["reported"] != true {
		t.Errorf("reported: %v", ms)
	}

	// The panel.
	const panel = "/v1/admin/tutor/reports"
	p.check("a branch's admin", 403, "forbidden")(p.do("GET", panel, "novza", "", nil))
	list := p.check("list", 200, "")(p.do("GET", panel, "manager", "", nil))["reports"].([]any)
	if len(list) != 5 {
		t.Fatalf("%d reports, want 5: %v", len(list), list)
	}
	first := list[4].(map[string]any)
	if first["asked"] != "What is x?" || first["answer"] != "Think about what x is." || first["note"] != "It is 2." || first["reason"] != "wrong" ||
		first["question"] != "If x + 3 = 5, what is x?\n\nA) 1\nB) 2\nC) 8\nD) 15" || at(first, "student.last_name") != "Valiyev" || first["question_id"] != question {
		t.Errorf("the report: %v", first)
	}
	one := fmt.Sprintf("%s/%d", panel, int64(first["id"].(float64)))
	if b := p.check("resolve", 200, "")(p.do("PUT", one, "manager", "", map[string]any{"status": "resolved"})); b["resolved_by"] != "Manager M" || b["resolved_at"] == nil {
		t.Errorf("resolved: %v", b)
	}
	if b := p.check("resolved", 200, "")(p.do("GET", panel+"?status=resolved", "manager", "", nil)); len(b["reports"].([]any)) != 1 {
		t.Errorf("resolved ones: %v", b)
	}
	if b := p.check("reopen", 200, "")(p.do("PUT", one, "manager", "", map[string]any{"status": "open"})); b["resolved_by"] != nil || b["status"] != "open" {
		t.Errorf("open again: %v", b)
	}
	p.check("no such report", 404, "not_found")(p.do("PUT", panel+"/999", "manager", "", map[string]any{"status": "open"}))
	p.exec(`INSERT INTO tutor_reports (student_client_id, target, kind, question, answer, reason) SELECT 13, 'x:' || n, 'hint', '', '', 'other' FROM generate_series(1, 230) n`)
	p.check("too many", 429, "rate_limited")(p.do("POST", reports, "", dana, map[string]any{"question_id": question, "hint": 1, "reason": "wrong"}))
	// Nothing is pushed out of the panel's list: it goes on, page by page.
	seen, before, pages := map[float64]bool{}, "", 0
	for more := true; more; pages++ {
		b := p.check("a page", 200, "")(p.do("GET", panel+"?status=open"+before, "manager", "", nil))
		for _, x := range b["reports"].([]any) {
			id := x.(map[string]any)["id"].(float64)
			seen[id], before = true, fmt.Sprintf("&before=%d", int64(id))
		}
		more = b["more"].(bool)
	}
	if len(seen) != 235 || pages != 3 {
		t.Errorf("%d reports on %d pages, want 235 on 3", len(seen), pages)
	}
	p.check("a page of nothing", 400, "bad_request")(p.do("GET", panel+"?before=x", "manager", "", nil))
}
