package foundation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/foundation/foundationdb"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/marker"
	"github.com/nazacd/makonbook-api/internal/platform/scope"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// flowEnv is the Foundation fixture with four groups (all lessons every
// day): 100 (teacher 10, students 1 and 2), begun today, after the lesson
// flow: nothing started; 101 (teacher 10) with an anchor of the old count;
// 102 (teacher 10) begun before the flow, without an anchor; 103 in another
// branch (teacher 12). Teacher 11 teaches none of them (a Pre-SAT group, 200).
func flowEnv(t *testing.T) *env {
	t.Helper()
	return flowEnvWith(t, fixture())
}

// flowEnvWith is flowEnv with the course p.
func flowEnvWith(t *testing.T, p *Package) *env {
	t.Helper()
	pool := testdb.New(t)
	ctx := t.Context()
	tashkent, _ := time.LoadLocation("Asia/Tashkent")
	now := time.Now().In(tashkent)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	var down atomic.Bool
	var calls atomic.Int32
	fake := fakeMarker(t, &down, &calls)
	t.Cleanup(fake.Close)
	svc := NewService(pool).WithLocation(tashkent).WithMarker(marker.New(fake.URL, 100))
	if _, err := svc.Import(ctx, p, ImportOptions{MinStatus: "final"}); err != nil {
		t.Fatal(err)
	}
	slot := func(id int32, begin time.Time, teacher int32) []people.ScheduleItem {
		return []people.ScheduleItem{{ID: id, BeginDate: begin, BeginTime: 14 * time.Hour, EndTime: 15 * time.Hour, Weekdays: 127, TeacherIDs: []int32{teacher}}}
	}
	group := func(id int32, office int32, sched []people.ScheduleItem) people.Group {
		return people.Group{ID: id, Name: fmt.Sprintf("Foundation Math %d", id), Discipline: "FOUNDATION MATH", LearningType: "GROUP",
			OfficeID: office, Schedule: sched}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err = people.Apply(ctx, tx, people.Snapshot{
		Today: today, StudentsComplete: true, Offices: []people.Office{{ID: 3, Name: "NOVZA"}, {ID: 4, Name: "MINOR"}},
		Groups: []people.Group{group(100, 3, slot(1, today, 10)), group(101, 3, slot(2, today.AddDate(0, 0, -40), 10)),
			group(102, 3, slot(3, today.AddDate(0, 0, -40), 10)), group(103, 4, slot(4, today, 12)),
			{ID: 200, Name: "Pre SAT Math 1", Discipline: "PRE SAT MATH", LearningType: "GROUP", OfficeID: 3, Schedule: slot(5, today, 11)}},
		Teachers: []people.Teacher{{ID: 10, FirstName: "Ali", LastName: "Valiyev", PhoneRaw: "+998901000010"},
			{ID: 11, FirstName: "Bek", LastName: "Karimov", PhoneRaw: "+998901000011"},
			{ID: 12, FirstName: "Dilya", LastName: "Saidova", PhoneRaw: "+998901000012"}},
		Students: []people.Student{
			{ClientID: 1, FirstName: "S", LastName: "One", PhoneRaw: "+998902000001", StatusID: people.StatusStudying},
			{ClientID: 2, FirstName: "S", LastName: "Two", PhoneRaw: "+998902000002", StatusID: people.StatusStudying},
		},
		Enrollments: []people.Enrollment{{GroupID: 100, StudentClientID: 1, Weekdays: 127}, {GroupID: 100, StudentClientID: 2, Weekdays: 127}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	authHandler := auth.NewHandler(auth.NewService(pool, people.NewDirectory(pool), auth.NewHasher()), tashkent, false)
	authHandler.Register(mux)
	NewHandler(svc, authHandler.Require, authHandler.RequireContent).Register(mux)
	srv := httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(slog.New(slog.NewTextHandler(io.Discard, nil)))))
	t.Cleanup(srv.Close)
	return &env{t: t, ctx: ctx, pool: pool, srv: srv, svc: svc, today: today}
}

// places maps a flow's places by id.
func places(r reply) map[string]map[string]any {
	out := map[string]map[string]any{}
	ps, _ := r.body["places"].([]any)
	for _, x := range ps {
		p, _ := x.(map[string]any)
		out[p["id"].(string)] = p
	}
	return out
}

func next(r reply, what string) any {
	n, _ := r.body["next"].(map[string]any)
	return n[what]
}

func TestFlow(t *testing.T) {
	e := flowEnv(t)
	one, two := e.login("+998902000001", "0001", true), e.login("+998902000002", "0002", true)
	teacher, stranger := e.login("+998901000010", "0010", true), e.login("+998901000011", "0011", true)
	const get, post = http.MethodGet, http.MethodPost
	const flow = "/v1/teacher/groups/100/foundation/flow"
	act := func(what, body string) reply { return e.do(post, flow+what, teacher, body) }

	// Nothing started: only lesson 1 can start; nothing else applies.
	r := e.do(get, flow, teacher, "")
	if r.status != http.StatusOK || r.body["current"] != nil || next(r, "start") != "l-1" || next(r, "done") != nil ||
		next(r, "extra_stop_after") != nil || next(r, "undo") != nil || r.body["started_on"] != nil || len(r.body["places"].([]any)) != 4 {
		t.Fatalf("a new flow: %d %s", r.status, r.raw)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	if s, _ := lessonState(r, 0, 0); s != StateOpen || r.body["group_lesson"] != nil {
		t.Errorf("lesson 1 before it starts is open: %s", r.raw)
	}
	if s, lock := lessonState(r, 0, 1); s != StateLocked || lock != LockNotStarted {
		t.Errorf("lesson 2 before anything starts: %s %v", s, lock)
	}
	if r := e.do(get, flow, teacher, ""); r.body["setup"].(map[string]any)["done"] != false || r.body["setup"].(map[string]any)["suggested"] != "l-1" {
		t.Errorf("a new group's setup: %v", r.body["setup"])
	}
	for _, c := range []struct {
		path, body, code string
		status           int
	}{
		{"/start", `{"place":"l-2"}`, CodePlaceNotReady, http.StatusConflict},
		{"/done", `{"place":"l-1"}`, CodePlaceNotLearning, http.StatusConflict},
		{"/extra-stops", `{"after":"l-1"}`, CodeExtraStopNotHere, http.StatusConflict},
		{"/undo", `{"action":1}`, CodeNothingToUndo, http.StatusConflict},
		{"/undo", `{}`, CodeInvalidAnswer, http.StatusUnprocessableEntity},
		{"/start", `{"place":"l-9"}`, httpx.CodeNotFound, http.StatusNotFound},
		{"/start", `{}`, CodeInvalidAnswer, http.StatusUnprocessableEntity},
	} {
		if r := act(c.path, c.body); r.status != c.status || !strings.Contains(r.raw, c.code) {
			t.Errorf("%s %s: %d %s", c.path, c.body, r.status, r.raw)
		}
	}
	if r := e.do(post, flow+"/start", stranger, `{"place":"l-1"}`); r.status != http.StatusForbidden {
		t.Errorf("another teacher: %d", r.status)
	}
	if r := e.do(post, flow+"/start", one, `{"place":"l-1"}`); r.status != http.StatusForbidden {
		t.Errorf("a student: %d", r.status)
	}

	// Start lesson 1: learning; the students are told; a second tap is refused.
	r = act("/start", `{"place":"l-1"}`)
	if p := places(r)["l-1"]; r.status != http.StatusOK || r.body["current"] != "l-1" || p["state"] != FlowLearning ||
		p["started"].(map[string]any)["teacher"].(map[string]any)["name"] != "Ali Valiyev" || r.body["started_on"] != e.today.Format(time.DateOnly) ||
		next(r, "start") != nil || next(r, "done") != "l-1" || next(r, "extra_stop_after") != "l-1" || next(r, "undo").(map[string]any)["action"] != ActionStart {
		t.Fatalf("lesson 1 started: %d %s", r.status, r.raw)
	}
	if r := act("/start", `{"place":"l-1"}`); r.status != http.StatusConflict {
		t.Errorf("start twice: %d", r.status)
	}
	var told int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM notifications WHERE title = 'Lesson 1: Lesson 1 started' AND link = '/foundation/lessons/l-1'`).Scan(&told); err != nil || told != 2 {
		t.Errorf("told of the start: %d %v", told, err)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	l1 := r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)
	if s, _ := lessonState(r, 0, 0); s != StateOpen || l1["group_state"] != FlowLearning || r.body["group_lesson"] != 1.0 {
		t.Errorf("lesson 1 learning: %s", r.raw)
	}
	if s, lock := lessonState(r, 0, 1); s != StateLocked || lock != LockNotStarted {
		t.Errorf("lesson 2 while lesson 1 is learning: %s %v", s, lock)
	}

	// The students' mistakes: both miss the level check, one the class work.
	for _, tok := range []string{one, two} {
		r := e.do(post, "/v1/me/foundation/attempts", tok, `{"kind":"level_check","place":"l-1"}`)
		e.do(post, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/submit", tok, `{"answers":{"B1-01-0005":["1"]}}`)
	}
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"classwork","place":"l-1"}`)
	for range 2 {
		e.do(post, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/items/B1-01-0003/check", one, `{"parts":["7"]}`)
	}

	// An extra stop after the lesson learning: the own-pace work missed (never
	// a test's item: the level check's B1-01-0005 stays out), a fresh set and
	// a level check from the free pool (what's left short).
	r = act("/extra-stops", `{"after":"l-1"}`)
	x, _ := r.body["extra_stop"].(map[string]any)
	if r.status != http.StatusOK || x == nil {
		t.Fatalf("an extra stop: %d %s", r.status, r.raw)
	}
	stop := x["id"].(string)
	review, fresh, check := strs(x["review"]), strs(x["fresh"]), strs(x["level_check"])
	if !slices.Equal(review, []string{"B1-01-0003"}) || len(check) != 1 || len(fresh) != 1 || fresh[0] == check[0] ||
		!slices.Contains([]string{"B1-01-0101", "B1-01-0102"}, check[0]) || !slices.Contains([]string{"B1-01-0101", "B1-01-0102"}, fresh[0]) ||
		!slices.Equal(strs(x["short"]), []string{ShortFresh}) || len(x["notes"].([]any)) != 1 || x["number"] != 1.0 ||
		x["state"] != FlowNotYet || x["pass_percent"] != 80.0 {
		t.Errorf("the extra stop's content: %s", r.raw)
	}
	fl := r.body["flow"].(map[string]any)
	if ps := fl["places"].([]any); len(ps) != 5 || ps[1].(map[string]any)["id"] != stop || ps[1].(map[string]any)["title"] != "Extra stop 1 after lesson 1" {
		t.Errorf("the flow with its extra stop: %v", fl)
	}
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM notifications WHERE title = 'Extra stop after lesson 1: Lesson 1' AND link = $1`,
		"/foundation/extra-stops/"+stop).Scan(&told); err != nil || told != 2 {
		t.Errorf("told of the extra stop: %d %v", told, err)
	}
	// The teacher's view of it: the exercises with answers, the misses.
	r = e.do(get, "/v1/teacher/groups/100/foundation/extra-stops/"+stop, teacher, "")
	if m := r.body["missed"].(map[string]any); r.status != http.StatusOK || m["B1-01-0005"] != nil ||
		m["B1-01-0003"].(map[string]any)["wrong"] != 2.0 || m["B1-01-0003"].(map[string]any)["students"] != 1.0 || r.body["items"].(map[string]any)[check[0]].(map[string]any)["answer"] == nil {
		t.Errorf("the teacher's extra stop: %d %s", r.status, r.raw)
	}

	// Lesson 1 done: the extra stop opens early; lesson 2 doesn't.
	r = act("/done", `{"place":"l-1"}`)
	if r.status != http.StatusOK || next(r, "start") != stop || next(r, "extra_stop_after") != "l-1" {
		t.Fatalf("lesson 1 done: %d %s", r.status, r.raw)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	l1 = r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)
	es := l1["extra_stops"].([]any)
	if len(es) != 1 || es[0].(map[string]any)["state"] != StateOpen || es[0].(map[string]any)["group_state"] != FlowNotYet {
		t.Errorf("the extra stop on the map: %v", l1)
	}
	if s, lock := lessonState(r, 0, 1); s != StateLocked || lock != LockNotStarted {
		t.Errorf("lesson 2 after the extra stop's lesson: %s %v", s, lock)
	}
	r = e.do(get, "/v1/me/foundation/extra-stops/"+stop, one, "")
	if r.status != http.StatusOK || r.body["review"] != 1.0 || r.body["fresh"] != 1.0 || r.body["level_check"] != 1.0 || r.body["state"] != StateOpen ||
		r.body["lesson"] != 1.0 || r.body["number"] != 1.0 {
		t.Errorf("a student's extra stop: %d %s", r.status, r.raw)
	}
	// Its practice: the review at one's own pace, then the new level check,
	// which passes the lesson's.
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"stop_review","place":"`+stop+`"}`)
	if r.status != http.StatusOK || r.body["own_pace"] != true || len(itemsOf(r)) != 1 {
		t.Fatalf("the review: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/items/B1-01-0003/check", one, `{"parts":["6"]}`); stateOf(r, "B1-01-0003")["final"] != true {
		t.Errorf("a review exercise: %s", r.raw)
	}
	r = e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"stop_level_check","place":"`+stop+`"}`)
	if r.status != http.StatusOK || r.body["own_pace"] != false || r.body["pass_percent"] != 80.0 || itemsOf(r)[check[0]] == nil {
		t.Fatalf("the new level check: %d %s", r.status, r.raw)
	}
	want := map[string]string{"B1-01-0101": "202", "B1-01-0102": "204"}[check[0]]
	if r := e.do(post, "/v1/me/foundation/attempts/"+r.body["id"].(string)+"/submit", one, `{"answers":{"`+check[0]+`":["`+want+`"]}}`); r.body["result"].(map[string]any)["passed"] != true {
		t.Errorf("the new level check passed: %s", r.raw)
	}
	r = e.do(get, "/v1/me/foundation", one, "")
	l1 = r.body["units"].([]any)[0].(map[string]any)["lessons"].([]any)[0].(map[string]any)
	if l1["progress"].(map[string]any)["level_check"].(map[string]any)["passed"] != true ||
		l1["extra_stops"].([]any)[0].(map[string]any)["state"] != StateDone {
		t.Errorf("the lesson's level check passed through the extra stop: %v", l1)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", two, `{"kind":"stop_fresh","place":"nope"}`); r.status != http.StatusNotFound {
		t.Errorf("an unknown extra stop: %d", r.status)
	}

	// The extra stop started and done; a second one after it (the last done,
	// the next not started) belongs to lesson 1 too; the pool is used up.
	act("/start", `{"place":"`+stop+`"}`)
	act("/done", `{"place":"`+stop+`"}`)
	r = act("/extra-stops", `{"after":"`+stop+`"}`)
	x2 := r.body["extra_stop"].(map[string]any)
	if r.status != http.StatusOK || x2["lesson_id"] != "l-1" || x2["number"] != 2.0 || len(strs(x2["level_check"])) != 0 || len(strs(x2["fresh"])) != 0 ||
		!slices.Equal(strs(x2["short"]), []string{ShortLevelCheck, ShortFresh}) || !slices.Equal(strs(x2["review"]), []string{"B1-01-0003"}) {
		t.Errorf("a second extra stop: %d %s", r.status, r.raw)
	}
	if r := act("/extra-stops", `{"after":"l-1"}`); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeExtraStopNotHere) {
		t.Errorf("an extra stop after an older place: %d %s", r.status, r.raw)
	}
	if r := e.do(post, "/v1/me/foundation/attempts", one, `{"kind":"stop_level_check","place":"`+uuidOf(x2)+`"}`); r.status != http.StatusConflict ||
		!strings.Contains(r.raw, CodeNoItems) {
		t.Errorf("an empty level check: %d %s", r.status, r.raw)
	}

	// Undo: the second extra stop goes; a stale undo is refused; then the
	// first extra stop's done.
	r = e.do(get, flow, teacher, "")
	last := next(r, "undo").(map[string]any)
	if last["action"] != ActionExtraStop {
		t.Fatalf("the last action: %v", last)
	}
	if r := act("/undo", `{"action":1}`); r.status != http.StatusConflict || !strings.Contains(r.raw, CodeFlowChanged) {
		t.Errorf("a stale undo: %d %s", r.status, r.raw)
	}
	r = act("/undo", `{"action":`+num(last["id"])+`}`)
	if len(r.body["places"].([]any)) != 5 || next(r, "undo").(map[string]any)["action"] != ActionDone {
		t.Errorf("the second extra stop undone: %s", r.raw)
	}
	r = act("/undo", `{"action":`+num(next(r, "undo").(map[string]any)["id"])+`}`)
	if p := places(r)[stop]; p["state"] != FlowLearning || p["done"] != nil || r.body["current"] != stop {
		t.Errorf("the extra stop's done undone: %s", r.raw)
	}
	log := r.body["log"].([]any)
	if len(log) != 8 || log[0].(map[string]any)["action"] != ActionUndo || log[2].(map[string]any)["undone_at"] == nil {
		t.Errorf("the log: %v", log)
	}

	// The group's page: the extra stop, each student's cell of it.
	r = e.do(get, "/v1/teacher/groups/100/foundation", teacher, "")
	xs := r.body["extra_stops"].([]any)
	cell := r.body["students"].([]any)[0].(map[string]any)["extra_stops"].(map[string]any)[stop].(map[string]any)
	if r.status != http.StatusOK || len(xs) != 1 || cell["state"] != StateDone || cell["level_check"].(map[string]any)["passed"] != true ||
		r.body["position"].(map[string]any)["place"] != stop || r.body["lessons"].([]any)[0].(map[string]any)["group_state"] != FlowDone {
		t.Errorf("the group's page: %d %s", r.status, r.raw)
	}
	// The course's own path answers the same.
	if r := e.do(get, "/v1/teacher/groups/100/courses/"+CourseID+"/flow", teacher, ""); r.status != http.StatusOK || r.body["current"] != stop {
		t.Errorf("the flow on the course's path: %d %s", r.status, r.raw)
	}
}

func strs(v any) []string {
	out := []string{}
	xs, _ := v.([]any)
	for _, x := range xs {
		out = append(out, x.(string))
	}
	return out
}

func uuidOf(x map[string]any) string { return x["id"].(string) }

func num(v any) string {
	f, _ := v.(float64)
	return strconv.FormatInt(int64(f), 10)
}

// TestSeed: groups move from the old count once; a group begun after the
// lesson flow starts with nothing started.
func TestSeed(t *testing.T) {
	e := flowEnv(t)
	ctx, q := e.ctx, foundationdb.New(e.pool)
	lc, err := e.svc.live(ctx, CourseID)
	if err != nil {
		t.Fatal(err)
	}
	day := func(n int) time.Time { return e.today.AddDate(0, 0, n) }
	// 101: an anchor at lesson 2 three days ago, three lesson days held since
	// (by the schedule: it never took attendance): lesson 4 (the last).
	e.exec(`INSERT INTO foundation_group_position (group_id, course, lesson, since) VALUES (101, $1, 2, $2)`, CourseID, day(-3))
	for _, d := range []int{-3, -2, -1} {
		e.exec(`INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids) VALUES (101, $1, 60, '{2}')`, day(d))
	}
	info := func(id int32) foundationdb.GroupInfoRow {
		g, err := q.GroupInfo(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	// A read lays the seed out without storing it.
	flows, _, err := e.svc.groupFlows(ctx, lc, []foundationdb.GroupInfoRow{info(100), info(101), info(102)})
	if err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM foundation_group_flows`).Scan(&stored); err != nil || stored != 0 || !flows[101].virtual {
		t.Errorf("a read stored flows: %d %v", stored, err)
	}
	f := flows[101]
	states := func(f *flow) string {
		var out []string
		for _, p := range f.places {
			out = append(out, p.State)
		}
		return strings.Join(out, ",")
	}
	if states(f) != "done,done,done,learning" || f.row.SeededLesson.Int16 != 4 || !f.places[0].Done.ByMigration ||
		f.places[0].Done.Teacher != nil {
		t.Errorf("seeded from an anchor: %s %+v", states(f), f.row)
	}
	// The course start: the anchor's day, less one lesson day (lesson 1 before lesson 2).
	if s, ok := f.startedOn(e.svc.loc); !ok || !s.Equal(day(-4)) {
		t.Errorf("the seed's start: %v %v", s, ok)
	}
	// 102: begun before the flow, no anchor: the default (lesson 1, from the first import).
	if states(flows[102]) != "learning,not_yet,not_yet,not_yet" || flows[102].row.SeededLesson.Int16 != 1 {
		t.Errorf("seeded by default: %s", states(flows[102]))
	}
	// 100: begun after it: nothing.
	if states(flows[100]) != "not_yet,not_yet,not_yet,not_yet" || flows[100].row.SeededLesson.Valid {
		t.Errorf("not seeded: %s", states(flows[100]))
	}
	// The seed job stores them; again, it changes nothing.
	if made, seeded, err := e.svc.SeedFlows(ctx); err != nil || made != 4 || seeded != 2 {
		t.Errorf("seed: %d stored, %d seeded, %v", made, seeded, err)
	}
	if made, _, err := e.svc.SeedFlows(ctx); err != nil || made != 0 {
		t.Errorf("seed again: %d %v", made, err)
	}
	// Once: a later change to the old count is not read again.
	e.exec(`UPDATE foundation_group_position SET lesson = 1 WHERE group_id = 101`)
	flows, _, err = e.svc.groupFlows(ctx, lc, []foundationdb.GroupInfoRow{info(101)})
	if err != nil || states(flows[101]) != "done,done,done,learning" {
		t.Errorf("seeded once: %s %v", states(flows[101]), err)
	}
	// The seed's actions can be undone like a teacher's.
	teacher := Who{Kind: people.KindTeacher, ID: 10}
	v, err := e.svc.Flow(ctx, teacher, 101, CourseID)
	if err != nil || v.Next.Undo == nil {
		t.Fatalf("the seeded flow: %+v %v", v, err)
	}
	v, err = e.svc.Undo(ctx, teacher, 101, CourseID, v.Next.Undo.ID)
	if err != nil || v.Places[3].State != FlowNotYet || *v.Next.Start != "l-4" || v.SeededLesson == nil || *v.SeededLesson != 4 {
		t.Errorf("undo the seed's last start: %+v %v", v, err)
	}
	if _, err := e.svc.Undo(ctx, teacher, 101, CourseID, v.Log[0].ID); !errors.Is(err, ErrFlowChanged) {
		t.Errorf("a second undo naming the same action: %v", err)
	}
	if v, err = e.svc.Undo(ctx, teacher, 101, CourseID, v.Next.Undo.ID); err != nil || v.Places[2].State != FlowLearning {
		t.Errorf("undo the seed's last done: %v", err)
	}
}

// TestDelays: the managers' page lays each group's places on its lesson
// days; an admin sees their branches' groups only.
func TestDelays(t *testing.T) {
	e := flowEnv(t)
	ctx := e.ctx
	teacher := Who{Kind: people.KindTeacher, ID: 10}
	// Group 100 has a lesson every day; one cancelled the day after tomorrow.
	e.exec(`INSERT INTO rating_exceptions (group_id, date, action, created_by) VALUES (100, $1, 'cancelled', 'test')`, e.today.AddDate(0, 0, 2))
	all := scope.Offices{All: true}
	rows, err := e.svc.Delays(ctx, all, "", nil)
	if err != nil || len(rows) != 4 {
		t.Fatalf("every group: %+v %v", rows, err)
	}
	byID := map[int32]DelayGroup{}
	for _, r := range rows {
		byID[r.Group.ID] = r
	}
	if d := byID[100]; d.StartedOn != nil || d.PlannedEnd != nil || d.Current == nil || d.Current.ID != "l-1" || d.Office.Name != "NOVZA" ||
		len(d.Teachers) != 1 || d.Teachers[0].Name != "Ali Valiyev" || d.Lessons != 4 {
		t.Errorf("a group not started: %+v", d)
	}
	if d := byID[102]; !d.Seeded || d.StartedOn == nil {
		t.Errorf("a seeded group: %+v", d)
	}
	if _, err := e.svc.StartPlace(ctx, teacher, 100, CourseID, "l-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddExtraStop(ctx, teacher, 100, CourseID, "l-1"); err != nil {
		t.Fatal(err)
	}
	day := func(n int) string { return e.today.AddDate(0, 0, n).Format(time.DateOnly) }
	rows, err = e.svc.Delays(ctx, scope.Offices{IDs: []int32{3}}, CourseID, nil)
	if err != nil || len(rows) != 3 {
		t.Fatalf("an admin's branch: %+v %v", rows, err)
	}
	d := rows[0]
	for _, r := range rows {
		if r.Group.ID == 100 {
			d = r
		}
	}
	// Four lessons from today, one a day, the day after tomorrow cancelled:
	// today, tomorrow, +3, +4. Five places from today: +5.
	if d.StartedOn == nil || *d.StartedOn != day(0) || *d.PlannedEnd != day(4) || *d.ExpectedEnd != day(5) || *d.LateDays != 1 ||
		d.DelayLessons != 1 || d.ExtraStops != 1 || d.Places != 5 || d.Current.ID != "l-1" || d.Current.State != FlowLearning {
		t.Errorf("a delayed group: %+v", d)
	}
	if rows, err := e.svc.Delays(ctx, scope.Offices{IDs: []int32{4}}, "", nil); err != nil || len(rows) != 1 || rows[0].Group.ID != 103 {
		t.Errorf("another branch: %+v %v", rows, err)
	}
	office := int32(4)
	if rows, err := e.svc.Delays(ctx, all, "", &office); err != nil || len(rows) != 1 {
		t.Errorf("one branch: %+v %v", rows, err)
	}
	if rows, err := e.svc.Delays(ctx, all, "math-pre-sat-v2", nil); err != nil || len(rows) != 0 {
		t.Errorf("a course with no groups: %+v %v", rows, err)
	}
	// A group's page: its flow and extra stops; not another branch's.
	detail, err := e.svc.Delay(ctx, scope.Offices{IDs: []int32{3}}, 100)
	if err != nil || len(detail.ExtraStopList) != 1 || detail.ExtraStopList[0].Teacher.Name != "Ali Valiyev" || len(detail.Flow.Log) != 2 {
		t.Errorf("a group's page: %+v %v", detail, err)
	}
	if _, err := e.svc.Delay(ctx, scope.Offices{IDs: []int32{4}}, 100); err == nil {
		t.Error("another branch's group")
	}
}

func TestCalendar(t *testing.T) {
	d := func(s string) time.Time { x, _ := time.Parse(time.DateOnly, s); return x }
	// Mondays and Wednesdays (1 + 4) from 1 December 2026; Wednesday 9
	// December cancelled, Sunday 13 December added.
	c := &calendar{slots: []foundationdb.GroupSlotsRow{{Weekdays: 5, BeginDate: pgtype.Date{Time: d("2026-12-01"), Valid: true}}},
		changes: map[time.Time]string{d("2026-12-09"): "cancelled", d("2026-12-13"): "added"}}
	if !c.lesson(d("2026-12-02")) || c.lesson(d("2026-12-03")) || c.lesson(d("2026-12-09")) || !c.lesson(d("2026-12-13")) || c.lesson(d("2026-11-30")) {
		t.Error("lesson days")
	}
	// 2 December (Wednesday), 7 (Monday), 13 (Sunday, added).
	if got, beyond, ok := c.next(d("2026-12-02"), 3); !ok || beyond || !got.Equal(d("2026-12-13")) {
		t.Errorf("the third lesson day from 2 December: %v", got)
	}
	if got := c.back(d("2026-12-14"), 2); !got.Equal(d("2026-12-07")) {
		t.Errorf("two lesson days before 14 December: %v", got)
	}
	if _, _, ok := (&calendar{changes: map[time.Time]string{}}).next(d("2026-12-02"), 1); ok {
		t.Error("no schedule, no lesson day")
	}
}
