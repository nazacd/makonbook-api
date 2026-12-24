package foundation

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
)

// Tests of the review of the lesson flow (spec 42): answers never leak
// through an extra stop, retakes swap, compatibility, delays past a
// schedule's end, reads that don't write, lessons inserted by a new version,
// the migration's defaults.

// poolItem adds an easy exercise of lesson 1's set to its free pool: n + n.
func poolItem(p *Package, n int) string {
	id := fmt.Sprintf("B1-01-%04d", n)
	fast := fmt.Sprint(2 * n)
	p.Items[id] = Item{
		ItemStudent: ItemStudent{ID: id, Set: "B1-01-S01", Number: n, Page: 1, Difficulty: "easy", Check: "auto",
			Problem: fmt.Sprintf(`\(%d + %d\)`, n, n), Lesson: "l-1", Step: 1, Form: "value", Input: &Input{Parts: []InputPart{{Kind: "number"}}}},
		Answer: fmt.Sprintf(`\(%d\)`, 2*n), Sym: json.RawMessage(fmt.Sprintf(`{"task":"value","answer":"%d"}`, 2*n)), Fast: []*string{&fast},
	}
	return id
}

// bigPool is the fixture with twenty more exercises in lesson 1's free pool.
func bigPool() *Package {
	p := fixture()
	for n := 110; n < 130; n++ {
		poolItem(p, n)
	}
	p.Hash = strings.Repeat("5", 64)
	return p
}

func ids2(r reply) []string {
	out := []string{}
	for id := range itemsOf(r) {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

const flowPath = "/v1/teacher/groups/100/foundation/flow"

// startStop starts lesson 1, adds an extra stop after it and confirms the
// lesson done (the stop opens); it returns the stop.
func (e *env) startStop(teacher string) map[string]any {
	e.t.Helper()
	e.do(http.MethodPost, flowPath+"/start", teacher, `{"place":"l-1"}`)
	r := e.do(http.MethodPost, flowPath+"/extra-stops", teacher, `{"after":"l-1"}`)
	if r.status != http.StatusOK {
		e.t.Fatalf("extra stop: %d %s", r.status, r.raw)
	}
	e.do(http.MethodPost, flowPath+"/done", teacher, `{"place":"l-1"}`)
	return r.body["extra_stop"].(map[string]any)
}

func (e *env) attemptOf(token, kind, place string) reply {
	e.t.Helper()
	r := e.do(http.MethodPost, "/v1/me/foundation/attempts", token, `{"kind":"`+kind+`","place":"`+place+`"}`)
	if r.status != http.StatusOK {
		e.t.Fatalf("start %s: %d %s", kind, r.status, r.raw)
	}
	return r
}

func (e *env) submitAll(token string, r reply, answer func(id string) string) reply {
	e.t.Helper()
	var parts []string
	for _, id := range ids2(r) {
		parts = append(parts, fmt.Sprintf(`%q:[%q]`, id, answer(id)))
	}
	return e.do(http.MethodPost, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/submit", token, `{"answers":{`+strings.Join(parts, ",")+`}}`)
}

// right is an item's answer in the fixture (n + n).
func right(id string) string {
	var n int
	_, _ = fmt.Sscanf(id, "B1-01-%04d", &n)
	return fmt.Sprint(2 * n)
}

func lesson1(e *env, token string) map[string]any {
	e.t.Helper()
	r := e.do(http.MethodGet, "/v1/me/foundation", token, "")
	return r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)
}

func lessonPassed(e *env, token string) bool {
	return lesson1(e, token)["progress"].(map[string]any)["level_check"].(map[string]any)["passed"] == true
}

// 1. The review holds own-pace work only: a level check's item missed by one
// student never reaches a groupmate who has not taken the test, nor does an
// earlier extra stop's level check.
func TestReviewHoldsNoTestItem(t *testing.T) {
	e := flowEnvWith(t, bigPool())
	one, two := e.login("+998902000001", "0001", true), e.login("+998902000002", "0002", true)
	teacher := e.login("+998901000010", "0010", true)
	e.do(http.MethodPost, flowPath+"/start", teacher, `{"place":"l-1"}`)
	e.submitAll(one, e.attemptOf(one, KindLevelCheck, "l-1"), func(string) string { return "1" }) // B1-01-0005 wrong
	cw := e.attemptOf(one, KindClasswork, "l-1")
	for range 2 {
		e.do(http.MethodPost, "/v1/me/foundation/attempts/"+cw.body["id"].(string)+"/items/B1-01-0003/check", one, `{"parts":["7"]}`)
	}
	r := e.do(http.MethodPost, flowPath+"/extra-stops", teacher, `{"after":"l-1"}`)
	x := r.body["extra_stop"].(map[string]any)
	if !slices.Equal(strs(x["review"]), []string{"B1-01-0003"}) {
		t.Fatalf("the review holds a test's item: %v", x["review"])
	}
	e.do(http.MethodPost, flowPath+"/done", teacher, `{"place":"l-1"}`)
	// Student two never took the level check: the review shows no answer of it,
	// and its own item's answer only once final.
	rv := e.attemptOf(two, KindStopReview, x["id"].(string))
	if _, has := itemsOf(rv)["B1-01-0005"]; has || itemsOf(rv)["B1-01-0003"]["item"].(map[string]any)["answer"] != nil {
		t.Errorf("student two's review: %s", rv.raw)
	}
	// One misses the extra stop's level check: a second extra stop's review
	// leaves it out too.
	e.submitAll(one, e.attemptOf(one, KindStopLevelCheck, x["id"].(string)), func(string) string { return "1" })
	r = e.do(http.MethodPost, flowPath+"/extra-stops", teacher, `{"after":"l-1"}`)
	x2 := r.body["extra_stop"].(map[string]any)
	for _, id := range strs(x["level_check"]) {
		if slices.Contains(strs(x2["review"]), id) {
			t.Errorf("an extra stop's level check item %s in a later review %v", id, x2["review"])
		}
	}
}

// 2. A retake of an extra stop's level check swaps its items; it passes the
// lesson's level check only when of full size and new to the student.
func TestStopLevelCheckRetake(t *testing.T) {
	e := flowEnvWith(t, bigPool())
	one := e.login("+998902000001", "0001", true)
	teacher := e.login("+998901000010", "0010", true)
	x := e.startStop(teacher)
	stop, first := x["id"].(string), strs(x["level_check"])
	r := e.submitAll(one, e.attemptOf(one, KindStopLevelCheck, stop), func(string) string { return "1" })
	if itemsOf(r)[first[0]]["item"].(map[string]any)["answer"] == nil {
		t.Fatalf("a submitted test shows its answers: %s", r.raw)
	}
	retake := e.attemptOf(one, KindStopLevelCheck, stop)
	got := ids2(retake)
	if len(got) != 1 || slices.Contains(first, got[0]) || slices.Contains(strs(x["fresh"]), got[0]) {
		t.Fatalf("the retake did not swap: %v (first %v, fresh %v)", got, first, x["fresh"])
	}
	e.submitAll(one, retake, right)
	if !lessonPassed(e, one) {
		t.Error("a swapped, passed retake of full size passes the lesson's level check")
	}
}

// 2. With nothing left to swap, the retake keeps its item: passing it then
// doesn't pass the lesson. Nor does a short level check.
func TestStopLevelCheckRepeatOrShort(t *testing.T) {
	t.Run("repeat", func(t *testing.T) {
		e := flowEnv(t) // the pool: one exercise for the level check, one for the fresh set
		one := e.login("+998902000001", "0001", true)
		teacher := e.login("+998901000010", "0010", true)
		x := e.startStop(teacher)
		stop := x["id"].(string)
		e.submitAll(one, e.attemptOf(one, KindStopLevelCheck, stop), func(string) string { return "1" })
		retake := e.attemptOf(one, KindStopLevelCheck, stop)
		if !slices.Equal(ids2(retake), strs(x["level_check"])) {
			t.Fatalf("nothing to swap, the item stays: %v", ids2(retake))
		}
		if r := e.submitAll(one, retake, right); r.body["result"].(map[string]any)["passed"] != true {
			t.Fatalf("the retake: %s", r.raw)
		}
		if lessonPassed(e, one) {
			t.Error("a retake with an item already seen passed the lesson's level check")
		}
	})
	t.Run("short", func(t *testing.T) {
		p := fixture()
		p.Lessons[0].Practice.LevelCheck.Items = append(p.Lessons[0].Practice.LevelCheck.Items, poolItem(p, 120))
		p.Lessons[0].Practice.LevelCheck.Pass = 0.5
		it := p.Items["B1-01-0102"]
		it.Difficulty = "medium"
		p.Items["B1-01-0102"] = it
		e := flowEnvWith(t, p)
		one := e.login("+998902000001", "0001", true)
		teacher := e.login("+998901000010", "0010", true)
		x := e.startStop(teacher)
		if !slices.Equal(strs(x["level_check"]), []string{"B1-01-0101"}) || !slices.Contains(strs(x["short"]), ShortLevelCheck) {
			t.Fatalf("a short level check: %v", x)
		}
		if r := e.submitAll(one, e.attemptOf(one, KindStopLevelCheck, x["id"].(string)), right); r.body["result"].(map[string]any)["passed"] != true {
			t.Fatalf("the short level check: %s", r.raw)
		}
		if lessonPassed(e, one) {
			t.Error("a short extra stop level check passed the lesson's")
		}
		if l := lesson1(e, one); l["extra_stops"].([]any)[0].(map[string]any)["state"] != StateDone {
			t.Errorf("the extra stop itself is done: %v", l["extra_stops"])
		}
		if x["counts_for_lesson"] != false || x["level_check_size"] != 1.0 || x["level_check_needed"] != 2.0 {
			t.Errorf("the teacher sees it is practice only: %v", x)
		}
		r := e.do(http.MethodGet, "/v1/me/foundation/extra-stops/"+x["id"].(string), one, "")
		if r.body["counts_for_lesson"] != false || r.body["level_check_needed"] != 2.0 {
			t.Errorf("the student sees it is practice only: %s", r.raw)
		}
	})
	// Two thirds of the lesson's (2 of 3, rounded up) counts, with the
	// lesson's pass mark.
	t.Run("two thirds", func(t *testing.T) {
		p := fixture()
		p.Lessons[0].Practice.LevelCheck.Items = append(p.Lessons[0].Practice.LevelCheck.Items, poolItem(p, 120), poolItem(p, 121))
		poolItem(p, 122)
		it := p.Items["B1-01-0102"]
		it.Difficulty = "medium"
		p.Items["B1-01-0102"] = it
		e := flowEnvWith(t, p)
		one := e.login("+998902000001", "0001", true)
		teacher := e.login("+998901000010", "0010", true)
		x := e.startStop(teacher)
		if len(strs(x["level_check"])) != 2 || !slices.Contains(strs(x["short"]), ShortLevelCheck) ||
			x["counts_for_lesson"] != true || x["level_check_needed"] != 2.0 || x["level_check_size"] != 2.0 {
			t.Fatalf("a level check of two thirds: %v", x)
		}
		lc := e.attemptOf(one, KindStopLevelCheck, x["id"].(string))
		wrongOne := ids2(lc)[0]
		if r := e.submitAll(one, lc, func(id string) string {
			if id == wrongOne {
				return "1"
			}
			return right(id)
		}); r.body["result"].(map[string]any)["passed"] != false {
			t.Fatalf("half right is below the pass mark: %s", r.raw)
		}
		if lessonPassed(e, one) {
			t.Error("a failed level check passed the lesson's")
		}
		// The retake swaps what it can; nothing is left, so it repeats: practice.
		e.submitAll(one, e.attemptOf(one, KindStopLevelCheck, x["id"].(string)), right)
		if lessonPassed(e, one) {
			t.Error("a retake of items already seen passed the lesson's")
		}
		// Another student, all right the first time: it counts.
		two := e.login("+998902000002", "0002", true)
		e.submitAll(two, e.attemptOf(two, KindStopLevelCheck, x["id"].(string)), right)
		if !lessonPassed(e, two) {
			t.Error("a passed level check of two thirds of the lesson's counts")
		}
	})
}

func TestCountsNeeded(t *testing.T) {
	for n, want := range map[int]int{1: 1, 2: 2, 3: 2, 4: 3, 9: 6, 10: 7, 12: 8} {
		if got := countsNeeded(n); got != want {
			t.Errorf("countsNeeded(%d) = %d, want %d", n, got, want)
		}
	}
}

// 3. Extra practice and level check retakes never draw an exercise of the
// student's groups' extra stops.
func TestStopItemsLeftOutOfDraws(t *testing.T) {
	e := flowEnvWith(t, bigPool())
	one := e.login("+998902000001", "0001", true)
	teacher := e.login("+998901000010", "0010", true)
	x := e.startStop(teacher)
	inStop := map[string]bool{}
	for _, k := range []string{"review", "fresh", "level_check"} {
		for _, id := range strs(x[k]) {
			inStop[id] = true
		}
	}
	e.submitAll(one, e.attemptOf(one, KindLevelCheck, "l-1"), func(string) string { return "1" })
	for _, kind := range []string{KindExtraPractice, KindLevelCheck} {
		r := e.attemptOf(one, kind, "l-1")
		for _, id := range ids2(r) {
			if inStop[id] {
				t.Errorf("%s drew %s, an item of the extra stop", kind, id)
			}
		}
		if kind == KindExtraPractice {
			for _, id := range ids2(r) { // finish it, so its items are seen
				e.do(http.MethodPost, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/items/"+id+"/check", one, `{"parts":["`+right(id)+`"]}`)
			}
		}
	}
	// The base pool: everything is in the extra stop, so there is no extra practice.
	e2 := flowEnv(t)
	one2, teacher2 := e2.login("+998902000001", "0001", true), e2.login("+998901000010", "0010", true)
	e2.startStop(teacher2)
	e2.submitAll(one2, e2.attemptOf(one2, KindLevelCheck, "l-1"), func(string) string { return "1" })
	if r := e2.do(http.MethodPost, "/v1/me/foundation/attempts", one2, `{"kind":"extra_practice","place":"l-1"}`); r.status != http.StatusConflict ||
		!strings.Contains(r.raw, CodeNoExtraPractice) {
		t.Errorf("extra practice from the extra stop's items: %d %s", r.status, r.raw)
	}
}

// 4, 6, 7. The group page keeps the old position's fields, filled from the
// flow; reads write nothing; an undo must name its action, so a double tap
// undoes one step.
func TestPositionCompatReadsUndo(t *testing.T) {
	e := flowEnv(t)
	one, teacher := e.login("+998902000001", "0001", true), e.login("+998901000010", "0010", true)
	count := func() int {
		var n int
		if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM foundation_group_flows`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, path := range []string{"/v1/teacher/groups/100/foundation", "/v1/teacher/groups/102/foundation", flowPath, "/v1/teacher/foundation/today"} {
		e.do(http.MethodGet, path, teacher, "")
	}
	e.do(http.MethodGet, "/v1/me/foundation", one, "")
	if n := count(); n != 0 {
		t.Errorf("reads stored %d flows", n)
	}
	r := e.do(http.MethodGet, "/v1/teacher/groups/100/foundation", teacher, "")
	pos := r.body["position"].(map[string]any)
	anchor, _ := pos["anchor"].(map[string]any)
	if anchor == nil || anchor["since"] != e.today.Format(time.DateOnly) || anchor["set_by"] != SetBySchedule || anchor["lesson"] != 1.0 ||
		pos["held"] != 0.0 || pos["counted"] != "schedule" || anchor["updated_at"] == nil {
		t.Errorf("the old position's fields: %v", pos)
	}
	e.do(http.MethodPost, flowPath+"/start", teacher, `{"place":"l-1"}`)
	e.do(http.MethodPost, flowPath+"/done", teacher, `{"place":"l-1"}`)
	r = e.do(http.MethodGet, "/v1/teacher/groups/100/foundation", teacher, "")
	pos = r.body["position"].(map[string]any)
	if pos["lesson"] != 2.0 || pos["anchor"].(map[string]any)["lesson"] != 2.0 {
		t.Errorf("the position after lesson 1: %v", pos)
	}
	e.do(http.MethodPost, flowPath+"/start", teacher, `{"place":"l-2"}`)
	r = e.do(http.MethodGet, "/v1/teacher/groups/100/foundation", teacher, "")
	if a := r.body["position"].(map[string]any)["anchor"].(map[string]any); a["set_by"] != SetByTeacher || a["teacher_id"] != 10.0 {
		t.Errorf("a teacher's start as the anchor: %v", a)
	}
	undo := num(r.body["flow"].(map[string]any)["next"].(map[string]any)["undo"].(map[string]any)["id"])
	if r := e.do(http.MethodPost, flowPath+"/undo", teacher, `{"action":`+undo+`}`); r.status != http.StatusOK {
		t.Fatalf("undo: %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodPost, flowPath+"/undo", teacher, `{"action":`+undo+`}`); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeFlowChanged) {
		t.Errorf("a double tap: %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodPost, flowPath+"/undo", teacher, ``); r.status == http.StatusOK {
		t.Errorf("an undo naming nothing: %d", r.status)
	}
	if r := e.do(http.MethodGet, flowPath, teacher, ""); places(r)["l-1"]["state"] != FlowDone || r.body["current"] != nil {
		t.Errorf("one undo, one step: %s", r.raw)
	}
}

// 5. Past the schedule's end the delays go on on its last weekdays, flagged.
func TestDelaysPastScheduleEnd(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }
	c := &calendar{changes: map[time.Time]string{}, slots: []foundationdb.GroupSlotsRow{{Weekdays: 127,
		BeginDate: pgtype.Date{Time: day(-30), Valid: true}, EndDate: pgtype.Date{Time: day(5), Valid: true}}}}
	if d, beyond, ok := c.next(day(0), 6); !ok || beyond || !d.Equal(day(5)) {
		t.Errorf("within the schedule: %v %v %v", d, beyond, ok)
	}
	if d, beyond, ok := c.next(day(0), 7); !ok || !beyond || !d.Equal(day(6)) {
		t.Errorf("past its end: %v %v %v", d, beyond, ok)
	}
	c.changes[day(6)] = "cancelled"
	if d, _, _ := c.next(day(0), 7); !d.Equal(day(7)) {
		t.Errorf("a cancelled day past the end: %v", d)
	}
	e := flowEnv(t)
	e.exec(`UPDATE schedule_items SET end_date = $1 WHERE group_id = 100`, e.today.AddDate(0, 0, 2))
	if _, err := e.svc.StartPlace(e.ctx, Who{Kind: "teacher", ID: 10}, 100, CourseID, "l-1"); err != nil {
		t.Fatal(err)
	}
	rows, err := e.svc.Delays(e.ctx, scope.Offices{All: true}, CourseID, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range rows {
		if d.Group.ID == 100 && (d.ExpectedEnd == nil || d.PlannedEnd == nil || d.LateDays == nil || !d.BeyondSchedule ||
			*d.ExpectedEnd != e.today.AddDate(0, 0, 3).Format(time.DateOnly)) {
			t.Errorf("a group past its schedule: %+v", d)
		}
	}
}

// 8. A new version that puts a lesson among those the group has done keeps
// every place's state; the new lesson is skipped (open to the students) and
// the group goes on after its furthest place.
func TestFlowAcrossAnInsertedLesson(t *testing.T) {
	e := flowEnv(t)
	one, teacher := e.login("+998902000001", "0001", true), e.login("+998901000010", "0010", true)
	for _, l := range []string{"l-1", "l-2"} {
		e.do(http.MethodPost, flowPath+"/start", teacher, `{"place":"`+l+`"}`)
		e.do(http.MethodPost, flowPath+"/done", teacher, `{"place":"`+l+`"}`)
	}
	p := fixture()
	p.Hash = strings.Repeat("6", 64)
	extra := p.Lessons[1]
	extra.ID, extra.Title = "l-1b", "Lesson one and a half"
	extra.Content = json.RawMessage(strings.ReplaceAll(string(extra.Content), "l-2", "l-1b"))
	p.Lessons = slices.Insert(p.Lessons, 1, extra)
	for i := range p.Lessons {
		p.Lessons[i].Number = i + 1
	}
	p.Units[0].Lessons = []string{"l-1", "l-1b", "l-2"}
	if _, err := e.svc.Import(e.ctx, p, ImportOptions{MinStatus: "final"}); err != nil {
		t.Fatal(err)
	}
	r := e.do(http.MethodGet, flowPath, teacher, "")
	ps := places(r)
	if ps["l-1"]["state"] != FlowDone || ps["l-2"]["state"] != FlowDone || ps["l-1b"]["state"] != FlowNotYet || ps["l-1b"]["skipped"] != true ||
		next(r, "start") != "l-3" || next(r, "extra_stop_after") != "l-2" {
		t.Fatalf("the flow across an inserted lesson: %s", r.raw)
	}
	if s, _ := lessonState(e.do(http.MethodGet, "/v1/me/foundation", one, ""), 0, 1); s != StateOpen {
		t.Errorf("the skipped lesson is open to the students: %s", s)
	}
}

// 9. The migration keeps course_id's default (a binary from before it still
// imports Foundation) and the attempt kinds' check is validated.
func TestMigrationDefaults(t *testing.T) {
	e := flowEnv(t)
	e.exec(`INSERT INTO foundation_versions (version, package_hash, git_commit, course) VALUES (99, 'h', 'c', '{}')`)
	var course string
	var valid bool
	if err := e.pool.QueryRow(e.ctx, `SELECT course_id FROM foundation_versions WHERE version = 99`).Scan(&course); err != nil || course != CourseID {
		t.Errorf("the default course: %q %v", course, err)
	}
	if err := e.pool.QueryRow(e.ctx, `SELECT convalidated FROM pg_constraint WHERE conname = 'foundation_attempts_kind_check'`).Scan(&valid); err != nil || !valid {
		t.Errorf("the kind check is validated: %v %v", valid, err)
	}
}
