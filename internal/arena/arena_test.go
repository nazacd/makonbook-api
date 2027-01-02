package arena

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/auth"
	"github.com/nazacd/makonbook-api/internal/gamification"
	"github.com/nazacd/makonbook-api/internal/people"
	"github.com/nazacd/makonbook-api/internal/platform/httpx"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
	"github.com/nazacd/makonbook-api/internal/practice"
)

// Made-up questions, students and teachers only.

func TestRules(t *testing.T) {
	for _, tc := range []struct {
		correct   bool
		ms, limit int
		want      int
	}{{true, 0, 60000, 150}, {true, 25000, 60000, 129}, {true, 9500, 60000, 142}, {true, 60000, 60000, 100}, {true, 70000, 60000, 100}, {false, 1000, 60000, 0}} {
		if got := Points(tc.correct, tc.ms, tc.limit); got != tc.want {
			t.Errorf("Points(%v, %d, %d) = %d, want %d", tc.correct, tc.ms, tc.limit, got, tc.want)
		}
	}
	if d := EloDelta(1000, 1000, 1, 0); d != 24 {
		t.Errorf("a first win between equals: %d, want 24", d)
	}
	if d := EloDelta(1000, 1000, 0, 20); d != -16 {
		t.Errorf("a loss between equals, experienced: %d, want -16", d)
	}
	if d := EloDelta(1400, 1000, 1, 20); d >= 4 {
		t.Errorf("the favourite's win is worth little: %d", d)
	}
	for r, want := range map[int]string{850: "bronze", 1000: "silver", 1100: "gold", 1350: "platinum", 1600: "diamond", 1800: "master"} {
		if Tier(r) != want {
			t.Errorf("Tier(%d) = %s, want %s", r, Tier(r), want)
		}
	}
	if window(0) != 100 || window(7*time.Second) != 200 || window(44*time.Second) != 800 || window(45*time.Second) != 0 {
		t.Error("window")
	}
	if c := botChance(700, "hard"); c != 0.15 {
		t.Errorf("a weak bot on a hard question: %v", c)
	}
	if c := botChance(1700, "easy"); c != 0.95 {
		t.Errorf("a strong bot on an easy question: %v", c)
	}
	if m := mixFor("custom", 7); m["easy"] != 3 || m["medium"] != 2 || m["hard"] != 2 {
		t.Errorf("custom mix: %v", m)
	}
}

// fastTiming runs the engine's clock quicker for a test.
var fastTiming = Timing{Countdown: 20 * time.Millisecond, Reveal: 20 * time.Millisecond, Break: 30 * time.Millisecond, BotFill: 150 * time.Millisecond,
	QueueTick: 10 * time.Millisecond, KeepFinished: time.Hour, BotSpeed: 0.005,
	CupTick: 10 * time.Millisecond, CupGrace: 300 * time.Millisecond, CupBreak: 30 * time.Millisecond}

func addQuestions(t *testing.T, pool *pgxpool.Pool, subject, difficulty string, n int) {
	t.Helper()
	for range n {
		if _, err := pool.Exec(context.Background(), `
			INSERT INTO questions (subject, type, content_hash, stem, choices, correct, explanation, domain, skill, difficulty, status, approved_at)
			VALUES ($1, 'mcq', gen_random_uuid()::text, 'Which one?', '{"A": "1", "B": "2", "C": "3", "D": "4"}', 'B',
			        'Because.', 'Algebra', 'Linear functions', $2, 'approved', now())`, subject, difficulty); err != nil {
			t.Fatal(err)
		}
	}
}

type xpLog struct {
	mu     sync.Mutex
	events []gamification.Event
}

func (x *xpLog) hook(_ context.Context, e gamification.Event) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.events = append(x.events, e)
}

func (x *xpLog) of(student int32) []gamification.Event {
	x.mu.Lock()
	defer x.mu.Unlock()
	var out []gamification.Event
	for _, e := range x.events {
		if e.Student == student {
			out = append(out, e)
		}
	}
	return out
}

type world struct {
	pool *pgxpool.Pool
	e    *Engine
	xp   *xpLog
	stop context.CancelFunc
	loc  *time.Location
	// shift moves the engine's clock forward (set with Store): the engine's
	// loops read the clock in their own goroutines, so a test never replaces
	// e.now once the engine runs.
	shift atomic.Int64
}

func newWorld(t *testing.T) *world {
	t.Helper()
	pool := testdb.New(t)
	loc, _ := time.LoadLocation("Asia/Tashkent")
	w := &world{pool: pool, xp: &xpLog{}, loc: loc}
	w.e = NewEngine(pool, practice.NewService(pool, nil), loc, slog.New(slog.NewTextHandler(io.Discard, nil))).WithXP(w.xp.hook)
	w.e.t = fastTiming
	w.e.now = func() time.Time { return time.Now().Add(time.Duration(w.shift.Load())) }
	ctx, cancel := context.WithCancel(context.Background())
	w.stop = cancel
	go w.e.Run(ctx)
	t.Cleanup(cancel)
	addQuestions(t, pool, "math", "easy", 12)
	addQuestions(t, pool, "math", "medium", 12)
	addQuestions(t, pool, "math", "hard", 8)
	return w
}

func (w *world) student(t *testing.T, first, last, phone string) (int32, int64) {
	t.Helper()
	id, err := people.CreateSelfStudent(context.Background(), w.pool, first, last, phone)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.e.Player(context.Background(), people.KindStudent, id)
	if err != nil {
		t.Fatal(err)
	}
	return id, p.ID
}

// waitFor polls a live match until cond holds (under its lock).
func waitFor(t *testing.T, l *live, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		ok := cond()
		l.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("waiting for %s", what)
}

func (w *world) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A ranked blitz between two students: the same questions for both, the
// opponent's choice hidden until the reveal, points for speed, the winner
// decided by points, Elo moved, the answers kept, XP awarded, a review.
func TestRankedDuel(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	aStudent, a := w.student(t, "Aziza", "Karimova", "+998935551001")
	bStudent, b := w.student(t, "Bobur", "Toshev", "+998935551002")
	l, err := w.e.Start(ctx, MatchSpec{Subject: "math", Format: "blitz", BestOf: 1, Kind: KindRanked, Public: true, Seats: [2]SeatSpec{{Player: a}, {Player: b}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Start(ctx, MatchSpec{Subject: "math", Format: "blitz", BestOf: 1, Kind: KindRanked, Seats: [2]SeatSpec{{Player: a}, {Bot: &Bots[0]}}}); err == nil {
		t.Error("a player started a second match while in one")
	}
	if l.questions != 5 || l.seconds != 60 || len(l.cur().ids) != 5 {
		t.Fatalf("blitz is 5 questions of a minute: %d %d %d", l.questions, l.seconds, len(l.cur().ids))
	}
	for i := range 5 {
		waitFor(t, l, "question", func() bool { return l.phase == phaseQuestion && l.index == i })
		if _, err := w.e.Answer(a, l.id, 1, i, "B"); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if _, err := w.e.Answer(a, l.id, 1, i, "C"); !errors.Is(err, ErrAnswered) {
				t.Errorf("a second answer: %v", err)
			}
			l.mu.Lock()
			theirs, mine, spectator := l.view(2), l.view(1), l.view(0)
			l.mu.Unlock()
			if !theirs.Seats[0].Answered || theirs.Seats[0].Choice != nil || spectator.Seats[0].Choice != nil {
				t.Error("the opponent saw a choice before the reveal")
			}
			if mine.Seats[0].Choice == nil || *mine.Seats[0].Choice != "B" {
				t.Error("a player doesn't see their own choice")
			}
			if theirs.Question == nil || theirs.Reveal != nil {
				t.Error("the open question without its key")
			}
		}
		if _, err := w.e.Answer(b, l.id, 1, i, "A"); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			l.mu.Lock()
			v := l.view(2)
			l.mu.Unlock()
			if v.Phase != phaseReveal || v.Reveal == nil || v.Reveal.Correct != "B" || v.Seats[0].Choice == nil || v.Reveal.Answers[0].Points < 100 || v.Reveal.Answers[1].Points != 0 {
				t.Errorf("the reveal: %+v", v.Reveal)
			}
		}
	}
	if _, err := w.e.Answer(a, l.id, 1, 9, "B"); err == nil {
		t.Error("an answer to no open question")
	}
	waitFor(t, l, "the end", func() bool { return l.status == statusFinished })
	l.mu.Lock()
	result, after := l.result, *l.seats[0].after
	l.mu.Unlock()
	if result != 1 || after != 1024 {
		t.Errorf("result %d, the winner's rating %d (want seat 1, 1024)", result, after)
	}
	if n := w.count(t, `SELECT count(*) FROM arena_ratings WHERE subject = 'math' AND (player_id = $1 AND rating = 1024 AND wins = 1 OR player_id = $2 AND rating = 976 AND losses = 1)`, a, b); n != 2 {
		t.Error("the ratings weren't stored")
	}
	if n := w.count(t, `SELECT count(*) FROM arena_answers WHERE match_id = $1`, l.uid); n != 10 {
		t.Errorf("%d answers stored, want 10", n)
	}
	if n := w.count(t, `SELECT count(*) FROM arena_matches WHERE id = $1 AND status = 'finished' AND result = 1`, l.uid); n != 1 {
		t.Error("the match wasn't stored as finished")
	}
	time.Sleep(50 * time.Millisecond) // XP goes after the match is stored
	if ev := w.xp.of(aStudent); len(ev) != 1 || ev[0].Amount != 10+2*5+10 || ev[0].Right != 5 || !strings.HasPrefix(ev[0].Key, "arena:") || ev[0].Cap != 150 {
		t.Errorf("the winner's XP: %+v", ev)
	}
	if ev := w.xp.of(bStudent); len(ev) != 1 || ev[0].Amount != 10 {
		t.Errorf("the loser's XP: %+v", ev)
	}
	if w.e.matchOf(a) != "" || w.e.matchOf(b) != "" {
		t.Error("the players are still marked playing")
	}
	rv, err := w.e.Review(ctx, a, l.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(rv.Items) != 5 || rv.Items[0].Correct != "B" || rv.Items[0].Explanation != "Because." || *rv.Items[0].Answers[1].Choice != "A" || rv.Match.You != 1 {
		t.Errorf("review: %+v", rv.Items[0])
	}
	// Read from the database once the engine has let it go.
	w.e.forget(l.id)
	v, err := w.e.Match(ctx, b, l.id)
	if err != nil || v.Status != statusFinished || *v.Result != 1 || v.You != 2 || *v.Seats[1].RatingAfter != 976 || v.Seats[0].Player.Name != "Aziza K." {
		t.Errorf("stored match: %+v %v", v, err)
	}
	pr, err := w.e.Profile(ctx, b, a)
	if err != nil || pr.Record.Wins != 1 || pr.Record.Streak != 1 || len(pr.History["math"]) != 1 || pr.Ratings[0].Rank == nil || *pr.Ratings[0].Rank != 1 || len(pr.Activity) != 1 || pr.Settings != nil {
		t.Errorf("profile: %+v %v", pr, err)
	}
	board, err := w.e.Board(ctx, b, BoardQuery{Subject: "math"})
	if err != nil || len(board.Rows) != 2 || board.Rows[0].Player.ID != a || board.Me.Rank == nil || *board.Me.Rank != 2 || board.Total != 2 {
		t.Errorf("board: %+v %v", board, err)
	}
	if board, _ := w.e.Board(ctx, b, BoardQuery{Subject: "math", Search: "bob"}); len(board.Rows) != 1 || board.Rows[0].Player.ID != b {
		t.Errorf("board search: %+v", board.Rows)
	}
	hist, err := w.e.Matches(ctx, a, time.Now().Add(time.Minute))
	if err != nil || len(hist) != 1 || hist[0].Outcome != "win" || hist[0].Seats[1].Player.Name != "Bobur T." {
		t.Errorf("history: %+v %v", hist, err)
	}
}

// A best of three against a bot: three games of new questions at most, a
// winner by games, no rating change, a teacher marked as one.
func TestBotBestOfThree(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.pool.Exec(ctx, `INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (4401, 'Nodira', 'Aliyeva', '', false)`); err != nil {
		t.Fatal(err)
	}
	p, err := w.e.Player(ctx, people.KindTeacher, 4401)
	if err != nil {
		t.Fatal(err)
	}
	bot := Bots[0]
	l, err := w.e.Start(ctx, MatchSpec{Subject: "math", Format: FormatCustom, Questions: 2, Seconds: 10, BestOf: 3, Kind: KindBot, Seats: [2]SeatSpec{{Player: p.ID}, {Bot: &bot}}})
	if err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	teacher := l.view(1).Seats[0].Player
	l.mu.Unlock()
	if teacher == nil || !teacher.Teacher || teacher.Name != "Nodira A." {
		t.Errorf("the teacher's card: %+v", teacher)
	}
	seen := map[string]bool{}
	for game := 1; game <= 3; game++ {
		for i := range 2 {
			waitFor(t, l, "a question", func() bool {
				return l.status != statusPlaying || l.phase == phaseQuestion && l.game == game && l.index == i
			})
			l.mu.Lock()
			done := l.status != statusPlaying
			if !done {
				id := l.cur().ids[i]
				if seen[id] {
					t.Errorf("question %s came twice", id)
				}
				seen[id] = true
			}
			l.mu.Unlock()
			if done {
				break
			}
			if _, err := w.e.Answer(p.ID, l.id, game, i, "B"); err != nil && !errors.Is(err, ErrNotNow) {
				t.Fatal(err)
			}
		}
	}
	waitFor(t, l, "the end", func() bool { return l.status == statusFinished })
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seats[0].after != nil || len(l.games) < 2 {
		t.Errorf("a bot match moved a rating, or ended after one game: %d games", len(l.games))
	}
	if l.seats[0].won < 2 && l.seats[1].won < 2 && len(l.games) != 3 {
		t.Errorf("games won %d–%d after %d games", l.seats[0].won, l.seats[1].won, len(l.games))
	}
	if n := w.count(t, `SELECT count(*) FROM arena_answers WHERE match_id = $1 AND seat = 2`, l.uid); n == 0 {
		t.Error("the bot never answered")
	}
	if n := w.count(t, `SELECT count(*) FROM arena_ratings WHERE games > 0`); n != 0 {
		t.Error("a bot match counted as ranked")
	}
	if len(w.xp.events) != 0 {
		t.Error("a teacher got XP")
	}
}

// The queue: two players asking for the same thing meet; different asks
// don't; bots fill in for whoever allows them; leaving works.
func TestQueue(t *testing.T) {
	w := newWorld(t)
	_, a := w.student(t, "Ali", "Valiyev", "+998935551011")
	_, b := w.student(t, "Bek", "Nazarov", "+998935551012")
	_, c := w.student(t, "Cho", "Lee", "+998935551013")
	_, d := w.student(t, "Dil", "Saidova", "+998935551014")
	in := QueueInput{Subject: "math", Format: "bullet", BestOf: 1, Ranked: true, Topics: []string{}}
	w.e.joinQueue(a, in, 1000, nil, true, false)
	other := in
	other.Ranked = false
	w.e.joinQueue(c, other, 1000, nil, true, false) // casual: not with the ranked ones
	w.e.joinQueue(b, in, 1050, nil, true, false)
	deadline := time.Now().Add(3 * time.Second)
	for w.e.matchOf(a) == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	m := w.e.matchOf(a)
	if m == "" || w.e.matchOf(b) != m || w.e.matchOf(c) != "" {
		t.Fatalf("a and b should meet, c wait: %q %q %q", m, w.e.matchOf(b), w.e.matchOf(c))
	}
	if l := w.e.get(m); l == nil || l.kind != KindRanked || l.questions != 7 {
		t.Error("the queued match isn't a ranked bullet")
	}
	if !w.e.queueStatus(c).Searching {
		t.Error("c left the queue")
	}
	w.e.leaveQueue(c)
	if w.e.queueStatus(c).Searching {
		t.Error("c is still queued")
	}
	botsOn := in
	botsOn.Bots = true
	w.e.joinQueue(d, botsOn, 1000, nil, true, false)
	deadline = time.Now().Add(3 * time.Second)
	for w.e.matchOf(d) == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	l := w.e.get(w.e.matchOf(d))
	if l == nil || l.kind != KindBot || l.seats[1].bot == nil {
		t.Fatal("no bot came")
	}
}

// Resigning gives the other seat the match; the questions answered count.
func TestResign(t *testing.T) {
	w := newWorld(t)
	_, a := w.student(t, "Ali", "Valiyev", "+998935551021")
	_, b := w.student(t, "Bek", "Nazarov", "+998935551022")
	l, err := w.e.Start(context.Background(), MatchSpec{Subject: "math", Format: "rapid", BestOf: 1, Kind: KindRanked, Seats: [2]SeatSpec{{Player: a}, {Player: b}}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, l, "question", func() bool { return l.phase == phaseQuestion })
	if _, err := w.e.Answer(b, l.id, 1, 0, "B"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.Resign(b, l.id); err != nil {
		t.Fatal(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.status != statusFinished || l.result != 1 || !l.seats[1].resigned || l.seats[1].total < 100 || *l.seats[0].after <= 1000 {
		t.Errorf("after resigning: status %s result %d", l.status, l.result)
	}
	if _, err := w.e.Resign(a, "not-a-match"); !errors.Is(err, ErrNotFound) {
		t.Error("resign from nowhere")
	}
}

// A restart: the match is read back, the open question asked again, and it
// plays to the end.
func TestResume(t *testing.T) {
	w := newWorld(t)
	_, a := w.student(t, "Ali", "Valiyev", "+998935551031")
	_, b := w.student(t, "Bek", "Nazarov", "+998935551032")
	l, err := w.e.Start(context.Background(), MatchSpec{Subject: "math", Format: "rapid", BestOf: 1, Kind: KindCasual, Seats: [2]SeatSpec{{Player: a}, {Player: b}}})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, l, "question 0", func() bool { return l.phase == phaseQuestion && l.index == 0 })
	_, _ = w.e.Answer(a, l.id, 1, 0, "B")
	_, _ = w.e.Answer(b, l.id, 1, 0, "B")
	waitFor(t, l, "question 1", func() bool { return l.phase == phaseQuestion && l.index == 1 })
	_, _ = w.e.Answer(a, l.id, 1, 1, "B") // b hasn't answered when the server stops
	// The server stops: this engine plays no more.
	l.mu.Lock()
	l.status, l.seq = statusAborted, l.seq+1000
	l.mu.Unlock()
	w.stop()
	e2 := NewEngine(w.pool, practice.NewService(w.pool, nil), w.loc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e2.t = fastTiming
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e2.Run(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for e2.get(l.id) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	l2 := e2.get(l.id)
	if l2 == nil {
		t.Fatal("not resumed")
	}
	waitFor(t, l2, "question 1 again", func() bool { return l2.phase == phaseQuestion && l2.index == 1 })
	if _, ok := l2.answers[[3]int{1, 0, 1}]; !ok {
		t.Error("the first question's answers were lost")
	}
	for i := 1; i < 3; i++ {
		waitFor(t, l2, "question", func() bool { return l2.phase == phaseQuestion && l2.index == i })
		_, _ = e2.Answer(a, l.id, 1, i, "B")
		_, _ = e2.Answer(b, l.id, 1, i, "A")
	}
	waitFor(t, l2, "the end", func() bool { return l2.status == statusFinished })
	l2.mu.Lock()
	defer l2.mu.Unlock()
	if l2.result != 1 {
		t.Errorf("result %d", l2.result)
	}
}

// A match asked for while the engine is still taking up the matches that were
// playing waits for that: taken for one of them, its answers were deleted and
// it was called off.
func TestStartWaitsForRecovery(t *testing.T) {
	w := newWorld(t)
	_, a := w.student(t, "Ali", "Valiyev", "+998935551051")
	_, b := w.student(t, "Bek", "Nazarov", "+998935551052")
	e := NewEngine(w.pool, practice.NewService(w.pool, nil), w.loc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.t = fastTiming
	spec := MatchSpec{Subject: "math", Format: "blitz", BestOf: 1, Kind: KindCasual, Seats: [2]SeatSpec{{Player: a}, {Player: b}}}

	// The engine hasn't run yet: no match can start.
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := e.Start(short, spec); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a match started before the engine took up the others: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM arena_matches`); n != 0 {
		t.Fatalf("%d matches stored, want none", n)
	}

	// Once it runs, the match that waited starts and is left alone.
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go e.Run(ctx)
	l, err := e.Start(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, l, "question 0", func() bool { return l.phase == phaseQuestion && l.index == 0 })
	if n := w.count(t, `SELECT count(*) FROM arena_matches WHERE id = $1 AND status = 'playing'`, l.uid); n != 1 {
		t.Error("the new match was called off")
	}
}

// Over HTTP: the stream says hello and brings the match; a bot match from
// start to resignation; the codes clients branch on.
func TestHandler(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	tashkent := w.loc
	directory := people.NewDirectory(w.pool)
	hash, _ := auth.NewHasher().Hash("a-good-password")
	student, err := people.CreateSelfStudent(ctx, w.pool, "Web", "Student", "+998935551041")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.pool.Exec(ctx, `INSERT INTO credentials (person_kind, person_id, password_hash, password_changed_at, username) VALUES ('student', $1, $2, now(), 'webby')`, student, hash); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	authSvc := auth.NewService(w.pool, directory, auth.NewHasher())
	authHandler := auth.NewHandler(authSvc, tashkent, false)
	authHandler.Register(mux)
	NewHandler(w.e, authHandler.RequireContent).Register(mux)
	srv := httptest.NewServer(httpx.Chain(mux, httpx.WithRequestContext(slog.New(slog.NewTextHandler(io.Discard, nil)))))
	defer srv.Close()
	do := func(method, path, token string, body any) (int, map[string]any) {
		t.Helper()
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	_, login := do("POST", "/v1/auth/login", "", map[string]string{"login": "webby", "password": "a-good-password", "device_id": "d"})
	token, _ := login["token"].(string)
	if token == "" {
		t.Fatalf("login: %v", login)
	}
	if s, _ := do("GET", "/v1/arena/me", "", nil); s != http.StatusUnauthorized {
		t.Errorf("signed out: %d", s)
	}
	s, me := do("GET", "/v1/arena/me", token, nil)
	player, _ := me["player"].(map[string]any)
	if s != http.StatusOK || player["name"] != "webby" || player["teacher"] != false || len(me["formats"].([]any)) != 3 {
		t.Fatalf("me: %d %v", s, me)
	}

	// The stream.
	streamCtx, stopStream := context.WithCancel(ctx)
	defer stopStream()
	req, _ := http.NewRequestWithContext(streamCtx, "GET", srv.URL+"/v1/arena/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Errorf("stream headers: %v", resp.Header)
	}
	events := make(chan string, 256)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			if kind, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				events <- kind
			}
		}
		close(events)
	}()
	expect := func(kind string) {
		t.Helper()
		timeout := time.After(3 * time.Second)
		for {
			select {
			case k, ok := <-events:
				if !ok {
					t.Fatalf("the stream closed before %s", kind)
				}
				if k == kind {
					return
				}
			case <-timeout:
				t.Fatalf("no %s event", kind)
			}
		}
	}
	expect("hello")

	if s, _ := do("POST", "/v1/arena/bots/nobody/play", token, map[string]any{"subject": "math", "format": "blitz"}); s != http.StatusNotFound {
		t.Errorf("an unknown bot: %d", s)
	}
	if s, body := do("POST", "/v1/arena/bots/bot-madina/play", token, map[string]any{"subject": "physics", "format": "blitz"}); s != http.StatusUnprocessableEntity || body["error"].(map[string]any)["code"] != CodeInvalidArena {
		t.Errorf("a bad subject: %d %v", s, body)
	}
	s, match := do("POST", "/v1/arena/bots/bot-madina/play", token, map[string]any{"subject": "math", "format": "blitz", "best_of": 1})
	id, _ := match["id"].(string)
	if s != http.StatusCreated || id == "" || match["you"] != float64(1) || match["kind"] != KindBot {
		t.Fatalf("play a bot: %d %v", s, match)
	}
	expect("match")
	if s, body := do("POST", "/v1/arena/queue", token, map[string]any{"subject": "math", "format": "blitz"}); s != http.StatusConflict || body["match_id"] != id {
		t.Errorf("queueing while playing: %d %v", s, body)
	}
	if s, body := do("POST", "/v1/arena/matches/"+id+"/answer", token, map[string]any{"game": 1, "index": 4, "choice": "B"}); s != http.StatusConflict || body["error"].(map[string]any)["code"] != CodeQuestionShut {
		t.Errorf("an answer to a later question: %d %v", s, body)
	}
	if s, body := do("GET", "/v1/arena/matches/"+id+"/review", token, nil); s != http.StatusConflict || body["error"].(map[string]any)["code"] != CodeNotOver {
		t.Errorf("a review while playing: %d %v", s, body)
	}
	if s, body := do("POST", "/v1/arena/matches/"+id+"/resign", token, nil); s != http.StatusOK || body["status"] != statusFinished || body["result"] != float64(2) {
		t.Errorf("resign: %d %v", s, body)
	}
	if s, body := do("POST", "/v1/arena/matches/"+id+"/resign", token, nil); s != http.StatusConflict || body["error"].(map[string]any)["code"] != CodeMatchOver {
		t.Errorf("resign twice: %d %v", s, body)
	}
	if s, body := do("GET", "/v1/arena/matches/"+id+"/review", token, nil); s != http.StatusOK || body["match"] == nil {
		t.Errorf("review: %d %v", s, body)
	}
	if s, body := do("GET", "/v1/arena/players/me", token, nil); s != http.StatusOK || body["me"] != true || body["record"].(map[string]any)["losses"] != float64(1) || body["settings"] == nil {
		t.Errorf("own profile: %d %v", s, body)
	}
	if s, body := do("PUT", "/v1/arena/me/settings", token, map[string]any{"challenge": "friends", "show_live": false}); s != http.StatusOK || body["challenge"] != "friends" {
		t.Errorf("settings: %d %v", s, body)
	}
	if s, _ := do("PUT", "/v1/arena/me/settings", token, map[string]any{"challenge": "anyone"}); s != http.StatusUnprocessableEntity {
		t.Errorf("bad settings: %d", s)
	}
	if s, body := do("GET", "/v1/arena/topics?subject=math", token, nil); s != http.StatusOK || len(body["topics"].([]any)) != 1 {
		t.Errorf("topics: %d %v", s, body)
	}
	if s, body := do("GET", "/v1/arena/players/me/matches", token, nil); s != http.StatusOK || len(body["matches"].([]any)) != 1 {
		t.Errorf("history: %d %v", s, body)
	}
	if s, body := do("GET", "/v1/arena/leaderboard?subject=math", token, nil); s != http.StatusOK || body["total"] != float64(0) {
		t.Errorf("an empty board (bot matches aren't ranked): %d %v", s, body)
	}
	if s, body := do("POST", "/v1/arena/queue", token, map[string]any{"subject": "math", "format": "bullet", "ranked": true}); s != http.StatusOK || body["searching"] != true {
		t.Errorf("queue: %d %v", s, body)
	}
	expect("queue")
	if s, body := do("DELETE", "/v1/arena/queue", token, nil); s != http.StatusOK || body["searching"] != false {
		t.Errorf("leave the queue: %d %v", s, body)
	}
}
