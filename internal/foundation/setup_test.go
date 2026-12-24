package foundation

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// chat is the admins' chat in a test.
type chat struct {
	mu   sync.Mutex
	msgs []string
}

func (c *chat) Notify(_ context.Context, msg string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, msg)
	return nil
}

func (c *chat) all() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.msgs)
}

// TestSetupAndLessonChanges: the "Where is your group?" setup, later
// changes with their preview, large jumps (a reason, a manager's review or
// undo, the admins' chat), lessons taught outside the app, and the delays'
// record of each jump.
func TestSetupAndLessonChanges(t *testing.T) {
	e := flowEnv(t)
	admins := &chat{}
	e.svc.WithNotifier(admins, "https://admin.example")
	one, teacher := e.login("+998902000001", "0001", true), e.login("+998901000010", "0010", true)
	const get, post = http.MethodGet, http.MethodPost
	set := func(body string) reply { return e.do(post, flowPath+"/lesson", teacher, body) }

	// The setup: lesson 3, nothing before it in the app.
	r := e.do(post, flowPath+"/lesson/preview", teacher, `{"lesson":"l-3"}`)
	if r.status != http.StatusOK || r.body["setup"] != true || r.body["needs_reason"] != false || !slices.Equal(strs(r.body["outside"]), []string{"l-1", "l-2"}) ||
		len(strs(r.body["reopened"])) != 0 || r.body["students"] != 2.0 || r.body["jump"] != 2.0 || r.body["after"].(map[string]any)["expected_end"] == nil {
		t.Fatalf("the setup's preview: %d %s", r.status, r.raw)
	}
	if r := e.do(get, flowPath, teacher, ""); r.body["current"] != nil || r.body["setup"].(map[string]any)["done"] != false {
		t.Fatalf("a preview changes nothing: %s", r.raw)
	}
	r = set(`{"lesson":"l-3"}`)
	fl := r.body["flow"].(map[string]any)
	ps := places(reply{body: fl})
	if at := fl["at"].(map[string]any); at["id"] != "l-3" || at["kind"] != PlaceLesson || at["lesson"] != 3.0 || at["state"] != FlowLearning ||
		fl["setup"].(map[string]any)["suggested"] != "l-1" {
		t.Errorf("where the group is, and the setup's guess: %v %v", fl["at"], fl["setup"])
	}
	if r.status != http.StatusOK || fl["current"] != "l-3" || ps["l-1"]["done"].(map[string]any)["outside"] != true || ps["l-2"]["state"] != FlowDone ||
		fl["setup"].(map[string]any)["done"] != true || fl["log"].([]any)[0].(map[string]any)["setup"] != true {
		t.Fatalf("the setup: %d %s", r.status, r.raw)
	}
	var told int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM notifications WHERE title = 'Your group is at lesson 3: Lesson 3'`).Scan(&told); err != nil || told != 2 {
		t.Errorf("the students told: %d %v", told, err)
	}
	// The students owe nothing in the lessons taught outside the app; they
	// count as done.
	r = e.do(get, "/v1/me/foundation", one, "")
	l1 := r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)
	if l1["taught_outside"] != true || l1["state"] != StateOpen || r.body["done_lessons"] != 2.0 {
		t.Errorf("a lesson taught outside the app: %v (done %v)", l1, r.body["done_lessons"])
	}
	if s, _ := lessonState(r, 1, 0); s != StateOpen {
		t.Errorf("the lesson set is open: %s", s)
	}
	r = e.do(get, "/v1/teacher/groups/100/foundation", teacher, "")
	row := r.body["students"].([]any)[0].(map[string]any)
	if row["done_lessons"] != 2.0 || row["lessons"].([]any)[0].(map[string]any)["taught_outside"] != true {
		t.Errorf("the progress table: %v", row)
	}
	due := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	if r := e.do(post, "/v1/teacher/groups/100/foundation/due-dates", teacher, `{"kind":"homework_core","place":"l-1","due_at":"`+due+`"}`); r.status != http.StatusOK {
		t.Errorf("a due date on a lesson taught outside the app: %d %s", r.status, r.raw)
	}

	// An extra stop after lesson 3, then a small change forward: no reason.
	e.do(post, flowPath+"/extra-stops", teacher, `{"after":"l-3"}`)
	if r := set(`{"lesson":"l-4"}`); r.status != http.StatusOK || r.body["needs_review"] != false || r.body["jump"] != 1.0 {
		t.Fatalf("a small change: %d %s", r.status, r.raw)
	}
	// A large one back (3 lessons) needs a reason; with it, it applies, waits
	// for review and the admins' chat is told.
	r = e.do(post, flowPath+"/lesson/preview", teacher, `{"lesson":"l-1"}`)
	stop := strs(r.body["extra_stops"])
	if r.body["needs_reason"] != true || r.body["jump"] != -3.0 || len(stop) != 1 || !slices.Contains(strs(r.body["reopened"]), "l-1") ||
		!slices.Contains(strs(r.body["reopened"]), "l-4") {
		t.Fatalf("a large change's preview: %s", r.raw)
	}
	if r := set(`{"lesson":"l-1"}`); r.status != http.StatusUnprocessableEntity || !strings.Contains(r.raw, CodeReasonRequired) {
		t.Errorf("a large change without a reason: %d %s", r.status, r.raw)
	}
	r = set(`{"lesson":"l-1","reason":"The group didn't follow lessons 2 and 3."}`)
	fl = r.body["flow"].(map[string]any)
	ps = places(reply{body: fl})
	if r.status != http.StatusOK || r.body["needs_review"] != true || fl["current"] != "l-1" || ps["l-1"]["done"] != nil || ps[stop[0]]["state"] != FlowNotYet ||
		ps["l-4"]["state"] != FlowNotYet {
		t.Fatalf("a large change: %d %s", r.status, r.raw)
	}
	if msgs := admins.all(); len(msgs) != 1 || !strings.Contains(msgs[0], "Foundation Math 100") || !strings.Contains(msgs[0], "didn't follow") ||
		!strings.Contains(msgs[0], "https://admin.example") {
		t.Errorf("the admins' chat: %v", msgs)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	if l1 := r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any); l1["taught_outside"] != false || r.body["done_lessons"] != 0.0 {
		t.Errorf("moved back before a lesson taught outside the app: %v", l1)
	}
	// The managers' review: listed in the branch, undone by a manager (the
	// group back where it was), the undo the manager's.
	all := scope.Offices{All: true}
	jumps, err := e.svc.Jumps(e.ctx, all, false)
	if err != nil || len(jumps) != 1 || jumps[0].Jump != -3 || jumps[0].Reason == nil || jumps[0].Office.Name != "NOVZA" ||
		jumps[0].Before.ExpectedEnd == nil || jumps[0].After.ExpectedEnd == nil {
		t.Fatalf("the jumps to review: %+v %v", jumps, err)
	}
	if j, _ := e.svc.Jumps(e.ctx, scope.Offices{IDs: []int32{4}}, true); len(j) != 0 {
		t.Errorf("another branch's jumps: %+v", j)
	}
	if err := e.svc.UndoJump(e.ctx, all, jumps[0].ID, "Manager M"); err != nil {
		t.Fatalf("a manager's undo: %v", err)
	}
	r = e.do(get, flowPath, teacher, "")
	if r.body["current"] != "l-4" || r.body["log"].([]any)[0].(map[string]any)["by_admin"] != "Manager M" {
		t.Errorf("after the manager's undo: %s", r.raw)
	}
	if j, _ := e.svc.Jumps(e.ctx, all, false); len(j) != 0 {
		t.Errorf("an undone jump still waits for review: %+v", j)
	}
	// Another large jump, reviewed; one the group has moved on from can't be
	// undone by a manager.
	set(`{"lesson":"l-1","reason":"Again."}`)
	jumps, _ = e.svc.Jumps(e.ctx, all, false)
	e.do(post, flowPath+"/done", teacher, `{"place":"l-1"}`)
	if err := e.svc.UndoJump(e.ctx, all, jumps[0].ID, "Manager M"); !errors.Is(err, ErrFlowChanged) {
		t.Errorf("undo a jump the group moved on from: %v", err)
	}
	if err := e.svc.ReviewJump(e.ctx, all, jumps[0].ID, "Manager M"); err != nil {
		t.Errorf("review: %v", err)
	}
	if j, _ := e.svc.Jumps(e.ctx, all, true); len(j) != 2 || j[0].ReviewedBy == nil || *j[0].ReviewedBy != "Manager M" {
		t.Errorf("every jump: %+v", j)
	}
	// The delays keep each set as its own record, and say how many lessons
	// were taught outside the app.
	d, err := e.svc.Delay(e.ctx, all, 100)
	if err != nil || len(d.JumpList) != 4 || !d.JumpList[3].Setup || d.Jumps != 2 || d.OpenReviews != 0 || d.LessonsDone != 1 {
		t.Errorf("the group's delays: %+v %v", d, err)
	}
	// Undo of a teacher's change restores the exact state before it.
	r = e.do(get, flowPath, teacher, "")
	undo := num(r.body["next"].(map[string]any)["undo"].(map[string]any)["id"])
	e.do(post, flowPath+"/undo", teacher, `{"action":`+undo+`}`) // the done of lesson 1
	r = e.do(get, flowPath, teacher, "")
	undo = num(r.body["next"].(map[string]any)["undo"].(map[string]any)["id"])
	r = e.do(post, flowPath+"/undo", teacher, `{"action":`+undo+`}`) // the jump back (reviewed already)
	if ps := places(r); r.body["current"] != "l-4" || ps["l-3"]["done"].(map[string]any)["outside"] != true || ps["l-1"]["done"].(map[string]any)["outside"] != true {
		t.Errorf("undo restores the state before the jump: %s", r.raw)
	}

	// A large jump the teacher undoes leaves the review: not listed, its log
	// entry no longer awaits review, its record kept (undone).
	set(`{"lesson":"l-1","reason":"Once more."}`)
	if j, _ := e.svc.Jumps(e.ctx, all, false); len(j) != 1 {
		t.Fatalf("a new jump to review: %+v", j)
	}
	r = e.do(get, flowPath, teacher, "")
	undo = num(r.body["next"].(map[string]any)["undo"].(map[string]any)["id"])
	r = e.do(post, flowPath+"/undo", teacher, `{"action":`+undo+`}`)
	if j, _ := e.svc.Jumps(e.ctx, all, false); len(j) != 0 {
		t.Errorf("an undone jump still awaits review: %+v", j)
	}
	for _, x := range r.body["log"].([]any) {
		if a := x.(map[string]any); a["id"] == r.body["log"].([]any)[1].(map[string]any)["id"] && (a["needs_review"] != false || a["undone_at"] == nil) {
			t.Errorf("the undone jump's log entry: %v", a)
		}
	}
	if err := e.svc.ReviewJump(e.ctx, all, jumpsAll(t, e)[0].ID, "Manager M"); !errors.Is(err, ErrFlowChanged) {
		t.Errorf("review an undone jump: %v", err)
	}
	if j := jumpsAll(t, e); j[0].UndoneAt == nil || j[0].NeedsReview {
		t.Errorf("the undone jump's record: %+v", j[0])
	}
	if r.body["at"].(map[string]any)["id"] != "l-4" {
		t.Errorf("back at lesson 4: %v", r.body["at"])
	}
}

func jumpsAll(t *testing.T, e *env) []Jump {
	t.Helper()
	j, err := e.svc.Jumps(e.ctx, scope.Offices{All: true}, true)
	if err != nil || len(j) == 0 {
		t.Fatalf("every jump: %+v %v", j, err)
	}
	return j
}
