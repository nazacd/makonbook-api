package ownhomework

import (
	"io"
	"testing"

	"github.com/nazacd/makonbook-api/internal/platform/migrate"
)

// Down with rows, and up again: the schema is what it was, and other work
// stays.
func TestMigrationsWithRows(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set := w.ready()
	w.do(200, "POST", base+"/give", w.teacher, body{"key": key(1), "set_id": set, "group_ids": []int{100}})
	as := value[string](w, `SELECT id::text FROM assignments`)
	work := w.do(200, "POST", "/v1/me/assignments/"+as+"/start", w.s1, nil)["id"].(string)
	w.do(200, "POST", "/v1/me/assessments/"+work+"/submit", w.s1, body{})
	w.exec(`INSERT INTO questions (id, subject, type, content_hash, stem, choices, correct, explanation, domain, skill, status, approved_at) VALUES
		($1, 'math', 'mcq', 'h', 'x', '{"A": "1", "B": "2", "C": "3", "D": "4"}', 'B', 'x', 'Algebra', 'x', 'approved', now())`, key(1))
	w.exec(`INSERT INTO tutor_guides (question_id, version, guide, model) SELECT id, 1, '{}'::jsonb, 'x' FROM questions UNION ALL SELECT id, 1, '{}'::jsonb, 'x' FROM homework_set_questions WHERE number = 1`)
	w.exec(`INSERT INTO assignments (group_id, teacher_id, kind, title, subject, opens_at, due_at, question_ids) VALUES (100, 10, 'homework', 'The bank''s', 'math', now(), now() + interval '1 day', ARRAY[$1::uuid])`, key(1))
	shape := `SELECT md5(string_agg(x, E'\n' ORDER BY x)) FROM (
		SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || coalesce(column_default, '') AS x FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT conrelid::regclass || ' ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE connamespace = 'public'::regnamespace
		UNION ALL SELECT indexdef FROM pg_indexes WHERE schemaname = 'public'
		UNION ALL SELECT pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal) s`
	before := value[string](w, shape)
	for value[int](w, `SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'homework_set%'`) > 0 { // later migrations may be there
		if err := migrate.Down(t.Context(), w.pool, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if n := value[int](w, `SELECT count(*) FROM information_schema.tables WHERE table_name LIKE 'homework_set%'`); n != 0 {
		t.Fatalf("%d tables stay", n)
	}
	if s := value[string](w, `SELECT string_agg(title, ',') FROM assignments`); s != "The bank's" {
		t.Errorf("assignments: %s", s)
	}
	if n := value[int](w, `SELECT count(*) FROM tutor_guides`); n != 1 {
		t.Errorf("%d guides", n)
	}
	if err := migrate.Up(t.Context(), w.pool, io.Discard); err != nil {
		t.Fatal(err)
	}
	if after := value[string](w, shape); after != before {
		t.Error("up again is another schema")
	}
	w.do(200, "GET", base, w.teacher, nil)
}
