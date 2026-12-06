package arena

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/arena/arenadb"
	"github.com/nazacd/makonbook-api/internal/people"
)

func TestCupDraws(t *testing.T) {
	if got := bracketOrder(8); !slices.Equal(got, []int{1, 8, 4, 5, 2, 7, 3, 6}) {
		t.Errorf("bracketOrder(8) = %v", got)
	}
	for _, n := range []int{3, 4} {
		met := map[[2]int]int{}
		rounds := roundRobin(n)
		if len(rounds) != 3 {
			t.Errorf("a group of %d plays %d rounds, want 3", n, len(rounds))
		}
		for _, r := range rounds {
			seen := map[int]bool{}
			for _, p := range r {
				if seen[p[0]] || seen[p[1]] {
					t.Errorf("a player twice in a round: %v", r)
				}
				seen[p[0]], seen[p[1]] = true, true
				met[[2]int{min(p[0], p[1]), max(p[0], p[1])}]++
			}
		}
		if len(met) != n*(n-1)/2 {
			t.Errorf("a group of %d: %d pairs met, want %d", n, len(met), n*(n-1)/2)
		}
	}
	a1, a2 := &entrant{id: 1, group: "A"}, &entrant{id: 2, group: "A"}
	b1, b2 := &entrant{id: 3, group: "B"}, &entrant{id: 4, group: "B"}
	pairs := [][2]*entrant{{a1, a2}, {b1, b2}}
	apart(pairs)
	if pairs[0][0].group == pairs[0][1].group || pairs[1][0].group == pairs[1][1].group {
		t.Errorf("same-group pairs left: %v %v", pairs[0], pairs[1])
	}
}

// waitCup polls a cup until cond holds.
func waitCup(t *testing.T, w *world, reader int64, id, what string, cond func(Cup) bool) Cup {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		c, err := w.e.Cup(context.Background(), reader, id)
		if err != nil {
			t.Fatal(err)
		}
		if cond(c) {
			return c
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("waiting for %s", what)
	return Cup{}
}

func (w *world) rate(t *testing.T, player int64, rating int) {
	t.Helper()
	if _, err := w.pool.Exec(context.Background(), `INSERT INTO arena_ratings (player_id, subject, rating, best) VALUES ($1, 'math', $2, $2)`, player, rating); err != nil {
		t.Fatal(err)
	}
}

// A teacher's cup of four, straight to the knockout: a password, a code, a
// full cup, the maker's limit; seeds by rating; a player who isn't there
// loses their tie after the grace; the winners meet in the final; the
// places, the podium's XP and the result in the chat.
func TestCupKnockout(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := w.pool.Exec(ctx, `INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (4402, 'Nodira', 'Aliyeva', '', false)`); err != nil {
		t.Fatal(err)
	}
	teacher, err := w.e.Player(ctx, people.KindTeacher, 4402)
	if err != nil {
		t.Fatal(err)
	}
	aStudent, a := w.student(t, "Aziza", "Karimova", "+998935553001")
	bStudent, b := w.student(t, "Bobur", "Toshev", "+998935553002")
	_, c := w.student(t, "Cho", "Lee", "+998935553003")
	dStudent, d := w.student(t, "Dilnoza", "Rahimova", "+998935553004")
	_, e := w.student(t, "Erkin", "Saidov", "+998935553005")
	w.rate(t, a, 1200)
	w.rate(t, b, 1100)
	w.rate(t, c, 1000)
	w.rate(t, d, 900)

	if _, err := w.e.MakeCup(ctx, teacher, CupInput{Name: " ", Subject: "math", Format: "blitz", BestOf: 1, Size: 4, StartsAt: time.Now().Add(time.Hour)}); err == nil {
		t.Error("a cup without a name")
	}
	cup, err := w.e.MakeCup(ctx, teacher, CupInput{Name: "Friday  Cup", Public: true, Password: "open sesame", Subject: "math", Format: "blitz", BestOf: 1, Size: 4, StartsAt: time.Now().Add(time.Hour)})
	if err != nil || !cup.Official || !cup.HasPassword || cup.Name != "Friday Cup" || cup.Players != 0 || cup.Code == nil || !cup.Mine || cup.Status != CupRegistration {
		t.Fatalf("make: %+v %v", cup, err)
	}
	if n := w.count(t, `SELECT count(*) FROM arena_messages WHERE channel = 'global' AND data->>'kind' = 'Official cup' AND data->>'title' = 'Friday Cup'`); n != 1 {
		t.Error("the listed cup wasn't announced")
	}
	if _, err := w.e.JoinCup(ctx, a, cup.ID, "", "wrong"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	for _, p := range []int64{a, d, c} {
		if _, err := w.e.JoinCup(ctx, p, cup.ID, "", "open sesame"); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := w.e.JoinCup(ctx, b, "", *cup.Code, "open sesame"); err != nil || v.Players != 4 || !v.Joined || v.Code == nil {
		t.Fatalf("join by code: %+v %v", v, err)
	}
	if _, err := w.e.JoinCup(ctx, e, cup.ID, "", "open sesame"); !errors.Is(err, ErrCupFull) {
		t.Errorf("a fifth player: %v", err)
	}
	if v, err := w.e.LeaveCup(ctx, d, cup.ID); err != nil || v.Players != 3 || v.Joined {
		t.Errorf("leave: %+v %v", v, err)
	}
	if _, err := w.e.JoinCup(ctx, d, cup.ID, "", "open sesame"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := w.e.MakeCup(ctx, teacher, CupInput{Name: "Another", Subject: "math", Format: "rapid", BestOf: 1, Size: 8, StartsAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.e.MakeCup(ctx, teacher, CupInput{Name: "One too many", Subject: "math", Format: "rapid", BestOf: 1, Size: 8, StartsAt: time.Now().Add(time.Hour)}); !errors.Is(err, ErrTooManyCups) {
		t.Errorf("a fourth cup waiting: %v", err)
	}
	if list, err := w.e.Cups(ctx, e); err != nil || len(list) != 1 || list[0].Players != 4 || list[0].Creator == nil || !list[0].Creator.Teacher {
		t.Errorf("e's list: %+v %v", list, err)
	}
	if me, _ := w.e.MyCup(ctx, a); me == nil || me.ID != cup.ID || me.Status != CupRegistration {
		t.Errorf("a's cup: %+v", me)
	}

	// a, b and d are here; c isn't.
	conns := map[int64]*conn{}
	for _, p := range []int64{a, b, d} {
		conns[p] = w.e.connect(p, "")
		defer w.e.disconnect(conns[p])
	}
	if _, err := w.e.StartCupNow(ctx, a, cup.ID); !errors.Is(err, ErrNotCreator) {
		t.Errorf("a player starts the cup: %v", err)
	}
	v, err := w.e.StartCupNow(ctx, teacher.ID, cup.ID)
	if err != nil || v.Status != CupKnockout || len(v.Ties) != 3 || v.Entrants[0].Seed == nil {
		t.Fatalf("start: %+v %v", v, err)
	}
	if _, err := w.e.JoinCup(ctx, e, cup.ID, "", "open sesame"); !errors.Is(err, ErrCupStarted) {
		t.Errorf("joining a started cup: %v", err)
	}
	semi := func(v Cup, p int64) CupTie {
		for _, t := range v.Ties {
			if t.Round == 1 && (t.P1 != nil && t.P1.ID == p || t.P2 != nil && t.P2.ID == p) {
				return t
			}
		}
		return CupTie{}
	}
	// 1 v 4 and 2 v 3.
	if s := semi(v, a); s.P2 == nil || s.P2.ID != d {
		t.Errorf("a's semi-final: %+v", s)
	}
	v = waitCup(t, w, a, cup.ID, "a v d to start", func(v Cup) bool { return semi(v, a).MatchID != nil })
	m := *semi(v, a).MatchID
	if !has(drain(conns[a]), "cup", m) {
		t.Error("a wasn't sent to the match")
	}
	if _, err := w.e.Resign(d, m); err != nil {
		t.Fatal(err)
	}
	v = waitCup(t, w, a, cup.ID, "b to win by forfeit", func(v Cup) bool { s := semi(v, b); return s.Status == tieDone })
	if s := semi(v, b); !s.Forfeit || s.Winner == nil || *s.Winner != b {
		t.Errorf("b v c: %+v", s)
	}
	final := func(v Cup) CupTie {
		for _, t := range v.Ties {
			if t.Round == 2 {
				return t
			}
		}
		return CupTie{}
	}
	v = waitCup(t, w, a, cup.ID, "the final", func(v Cup) bool { return final(v).MatchID != nil })
	if f := final(v); f.P1 == nil || f.P1.ID != a || f.P2 == nil || f.P2.ID != b {
		t.Errorf("the final: %+v", f)
	}
	if _, err := w.e.Resign(b, *final(v).MatchID); err != nil {
		t.Fatal(err)
	}
	v = waitCup(t, w, e, cup.ID, "the end", func(v Cup) bool { return v.Status == CupFinished })
	places := map[int64]int{}
	for _, en := range v.Entrants {
		if en.Place != nil {
			places[en.Player.ID] = *en.Place
		}
	}
	if places[a] != 1 || places[b] != 2 || places[d] != 3 || places[c] != 0 || v.Winner == nil || v.Winner.ID != a {
		t.Errorf("places: %v", places)
	}
	time.Sleep(50 * time.Millisecond)
	podium := func(student int32) int32 {
		for _, ev := range w.xp.of(student) {
			if ev.Kind == "podium" && ev.Key == "cup:"+cup.ID {
				return ev.Amount
			}
		}
		return 0
	}
	if podium(aStudent) != 100 || podium(bStudent) != 60 || podium(dStudent) != 40 {
		t.Errorf("podium XP: %d %d %d", podium(aStudent), podium(bStudent), podium(dStudent))
	}
	if n := w.count(t, `SELECT count(*) FROM arena_messages WHERE channel = 'global' AND data->>'kind' = 'Cup result' AND data->'lines'->>0 = '1. Aziza K.'`); n != 1 {
		t.Error("the result wasn't in the chat")
	}
	if n := w.count(t, `SELECT count(*) FROM arena_matches WHERE kind = 'cup' AND public`); n != 2 {
		t.Errorf("%d cup matches, want 2 (public)", n)
	}
	if me, _ := w.e.MyCup(ctx, a); me != nil {
		t.Errorf("a finished cup is still a's: %+v", me)
	}
}

// Twelve players play groups first. Nobody comes, so every group tie is
// lost by both, the groups' order is the seeds', and every knockout tie goes
// to the higher seed; same-group players are kept apart in the first round.
func TestCupGroups(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	players := make([]int64, 12)
	for i := range players {
		_, players[i] = w.student(t, "Player", string(rune('A'+i))+"son", "+99893555310"+string(rune('a'+i)))
		w.rate(t, players[i], 1500-10*i)
	}
	maker, err := arenadb.New(w.pool).GetPlayer(ctx, players[0])
	if err != nil {
		t.Fatal(err)
	}
	cup, err := w.e.MakeCup(ctx, maker, CupInput{Name: "Big", Subject: "math", Format: "bullet", BestOf: 1, Size: 16, StartsAt: time.Now().Add(time.Hour), Join: true})
	if err != nil || cup.Official || cup.Public || cup.Players != 1 {
		t.Fatalf("make: %+v %v", cup, err)
	}
	if list, _ := w.e.Cups(ctx, players[1]); len(list) != 0 {
		t.Error("an unlisted cup is in others' list")
	}
	for _, p := range players[1:] {
		if _, err := w.e.JoinCup(ctx, p, "", *cup.Code, ""); err != nil {
			t.Fatal(err)
		}
	}
	v, err := w.e.StartCupNow(ctx, players[0], cup.ID)
	if err != nil || v.Status != CupGroups || len(v.Groups) != 3 || v.KnockoutFrom == nil || *v.KnockoutFrom != 4 {
		t.Fatalf("start: %+v %v", v, err)
	}
	group := map[int64]string{}
	for _, en := range v.Entrants {
		group[en.Player.ID] = *en.Group
	}
	// Snake seeding: A has seeds 1, 6, 7 and 12.
	if group[players[0]] != "A" || group[players[5]] != "A" || group[players[6]] != "A" || group[players[11]] != "A" || group[players[3]] != "C" {
		t.Errorf("groups: %v", group)
	}
	if n := len(v.Ties); n != 18 {
		t.Errorf("%d group ties, want 18", n)
	}
	v = waitCup(t, w, players[0], cup.ID, "the knockout", func(v Cup) bool { return v.Status == CupKnockout })
	for _, tie := range v.Ties {
		if tie.Stage == stageKnockout && tie.Round == 4 && tie.P1 != nil && tie.P2 != nil && group[tie.P1.ID] == group[tie.P2.ID] {
			t.Errorf("same group in the first knockout round: %+v", tie)
		}
	}
	through := 0
	for _, g := range v.Groups {
		for _, r := range g.Rows {
			if r.Through {
				through++
			}
			if r.Played != 3 || r.Lost != 3 || r.Points != 0 {
				t.Errorf("a no-show's row: %+v", r)
			}
		}
	}
	if through != 6 {
		t.Errorf("%d through, want 6", through)
	}
	v = waitCup(t, w, players[0], cup.ID, "the end", func(v Cup) bool { return v.Status == CupFinished })
	if v.Winner == nil || v.Winner.ID != players[0] || v.Rounds != 6 {
		t.Errorf("the winner: %+v, %d rounds", v.Winner, v.Rounds)
	}
}
