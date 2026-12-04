package gamification

import (
	"testing"
	"time"

	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// The Arena's achievements come from the duels played (made-up rows): three
// wins in a row (one over a teacher, one in a cup, one ranked against a
// higher rating, close and with every answer right and one quick), then a
// loss to a bot.
func TestArenaAchievements(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `
		INSERT INTO offices (id, name) VALUES (1, 'Main');
		INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids)
		VALUES (21, 1, 'Ali', 'Valiyev', '', '{1}'), (22, 2, 'Bek', 'Nazarov', '', '{1}');
		INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (77, 'Nodira', 'Aliyeva', '', false);
		INSERT INTO arena_players (id, person_kind, person_id) VALUES (1, 'student', 21), (2, 'teacher', 77), (3, 'student', 22);
		INSERT INTO arena_ratings (player_id, subject, rating, best, games) VALUES (1, 'math', 1120, 1120, 5);
		INSERT INTO arena_matches (id, subject, format, questions, seconds, best_of, kind, status, result, finished_at) VALUES
		  ('00000000-0000-4000-8000-000000000001', 'math', 'rapid', 3, 120, 1, 'ranked', 'finished', 1, now() - interval '4 hours'),
		  ('00000000-0000-4000-8000-000000000002', 'math', 'blitz', 5, 60, 1, 'casual', 'finished', 1, now() - interval '3 hours'),
		  ('00000000-0000-4000-8000-000000000003', 'math', 'blitz', 5, 60, 1, 'cup', 'finished', 2, now() - interval '2 hours'),
		  ('00000000-0000-4000-8000-000000000004', 'math', 'blitz', 5, 60, 1, 'bot', 'finished', 2, now() - interval '1 hour');
		INSERT INTO arena_match_players (match_id, seat, player_id, bot, rating_before, points) VALUES
		  ('00000000-0000-4000-8000-000000000001', 1, 1, NULL, 1000, 300), ('00000000-0000-4000-8000-000000000001', 2, 3, NULL, 1250, 295),
		  ('00000000-0000-4000-8000-000000000002', 1, 1, NULL, 1020, 400), ('00000000-0000-4000-8000-000000000002', 2, 2, NULL, 1000, 100),
		  ('00000000-0000-4000-8000-000000000003', 1, 3, NULL, 1000, 120), ('00000000-0000-4000-8000-000000000003', 2, 1, NULL, 1020, 380),
		  ('00000000-0000-4000-8000-000000000004', 1, 1, NULL, 1020, 100), ('00000000-0000-4000-8000-000000000004', 2, NULL, 'b1', 1100, 400);
		INSERT INTO arena_games (match_id, game, question_ids) VALUES ('00000000-0000-4000-8000-000000000001', 1, '{}'), ('00000000-0000-4000-8000-000000000003', 1, '{}');
		INSERT INTO arena_answers (match_id, game, idx, seat, question_id, choice, correct, ms, points) VALUES
		  ('00000000-0000-4000-8000-000000000001', 1, 0, 1, gen_random_uuid(), 'A', true, 2500, 149),
		  ('00000000-0000-4000-8000-000000000001', 1, 1, 1, gen_random_uuid(), 'B', true, 9000, 146),
		  ('00000000-0000-4000-8000-000000000001', 1, 2, 1, gen_random_uuid(), 'C', true, 9000, 146),
		  ('00000000-0000-4000-8000-000000000003', 1, 0, 2, gen_random_uuid(), 'A', false, 4000, 0);`); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Tashkent")
	svc := NewService(pool, loc, nil)
	if err := svc.Award(ctx, Event{Student: 21, Key: "arena:2026-12-04", Kind: "arena", Title: "Arena duels", Amount: 20, Cap: 150, HappenedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT code FROM student_achievements WHERE student_client_id = 21`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		got[c] = true
	}
	for _, c := range []string{"en_garde", "first_victory", "hat_trick", "giant_slayer", "flawless", "quick_draw", "gold_tier", "beat_the_teacher", "photo_finish", "bracket_debut"} {
		if !got[c] {
			t.Errorf("%s not unlocked", c)
		}
	}
	for _, c := range []string{"unstoppable", "gladiator", "diamond_tier", "bot_tamer", "champion"} {
		if got[c] {
			t.Errorf("%s unlocked", c)
		}
	}
}
