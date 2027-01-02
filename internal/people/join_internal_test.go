package people

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nazacd/makonbook-api/internal/platform/migrate"
	"github.com/nazacd/makonbook-api/internal/platform/testdb"
)

// notTeachers are the integer columns named like an id that hold someone or
// something else.
var notTeachers = map[string]string{
	"admin_access.office_ids": "branches", "arena_reads.last_id": "a message", "attendance_audit.student_client_id": "a student",
	"attendance_records.group_id": "a group", "auth_tickets.checked_telegram_id": "Telegram's id", "auth_tickets.telegram_id": "Telegram's id",
	"goose_db_version.version_id": "a migration", "group_deny_reasons.user_id": "Telegram's id", "group_posts.chat_id": "Telegram's id",
	"group_posts.photo_ids": "messages", "group_posts.vote_id": "a message", "group_reason_requests.user_id": "Telegram's id",
	"group_votes.user_id": "Telegram's id", "hollihop_outbox.group_id": "a group", "hollihop_outbox.student_client_id": "a student",
	"lesson_days.schedule_item_ids": "schedule items", "office_places.office_id": "a branch", "staff.employee_id": "a HolliHop employee", "parent_bot_chats.chat_id": "Telegram's id",
	"question_ai_reviews.csv_id": "a question's", "sat_credit_shares.group_id": "a group", "sat_credit_shares.office_id": "a branch",
	"sat_credits.group_id": "a group", "sat_credits.office_id": "a branch", "sat_name_checks.student_id": "a student",
	"sat_name_links.student_id": "a student", "sat_posts.chat_id": "Telegram's id", "sat_posts.message_id": "Telegram's id",
	"sat_posts.sender_id": "Telegram's id", "sat_results.sender_id": "Telegram's id", "sat_results.student_id": "a student",
	"sat_senders.telegram_id": "Telegram's id", "students.client_id": "a student", "students.hh_status_id": "a status",
	"students.hh_student_id": "a student", "students.office_ids": "branches", "telegram_links.telegram_id": "Telegram's id",
	"telegram_phone_checks.telegram_user_id": "Telegram's id",
}

func strs(t *testing.T, pool *pgxpool.Pool, sql string) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), sql)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func handled() map[string]bool {
	out := map[string]bool{}
	for _, r := range teacherRefs {
		out[r.Table+"."+r.Column] = true
	}
	for k := range teacherRefsByHand {
		out[k] = true
	}
	return out
}

// Every column of the database that refers to a teacher is moved when an
// office account is joined to a HolliHop card: those with a foreign key to
// teachers (or support_teachers), and the integers named like an id. A new
// column fails here until it is in teacherRefs or teacherRefsByHand
// (join.go), or, when it holds something else, in notTeachers above.
func TestEveryTeacherColumnIsJoined(t *testing.T) {
	pool := testdb.New(t)
	columns := strs(t, pool, `
		SELECT c.table_name || '.' || c.column_name
		FROM information_schema.columns c JOIN information_schema.tables t USING (table_schema, table_name)
		CROSS JOIN LATERAL (SELECT
			coalesce(bool_or(k.confrelid IN ('teachers'::regclass, 'support_teachers'::regclass)), false) AS teacher,
			coalesce(bool_or(k.confrelid NOT IN ('teachers'::regclass, 'support_teachers'::regclass, 'admin_access'::regclass)), false) AS other
			FROM pg_constraint k JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = ANY (k.conkey)
			WHERE k.contype = 'f' AND k.conrelid = quote_ident(c.table_name)::regclass AND a.attname = c.column_name) fk
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE'
		  AND c.udt_name IN ('int2', 'int4', 'int8', '_int2', '_int4', '_int8')
		  AND (fk.teacher OR (NOT fk.other AND c.column_name ~
			'(teacher|person|member|actor|user|owner|who|sender|into|hidden|_by$|_by_|_to$|_id$|_ids$|_a$|_b$)'))
		ORDER BY 1`)
	if len(columns) < 60 {
		t.Fatalf("the catalog query finds %d columns", len(columns))
	}
	known := handled()
	for _, c := range columns {
		if !known[c] && notTeachers[c] == "" {
			t.Errorf("%s may hold a teacher's id and nobody says what a join does with it: add it to teacherRefs or teacherRefsByHand in join.go "+
				"(or, when it holds something else, to notTeachers here)", c)
		}
	}
	for c := range known {
		if !slices.Contains(columns, c) {
			t.Errorf("%s is in join.go and not (any longer) in the database", c)
		}
		if notTeachers[c] != "" {
			t.Errorf("%s is both", c)
		}
	}
	for c := range notTeachers {
		if !slices.Contains(columns, c) {
			t.Errorf("notTeachers has %s, which the query doesn't find", c)
		}
	}
	// A polymorphic column's Where names a column that exists.
	for _, r := range teacherRefs {
		if _, err := pool.Exec(t.Context(), fmt.Sprintf("SELECT 1 FROM %s x WHERE true%s LIMIT 0", r.Table, map[bool]string{true: "", false: " AND " + r.Where}[r.Where == ""])); err != nil {
			t.Errorf("%s.%s: %v", r.Table, r.Column, err)
		}
	}
}

// One row in every column a join handles, the account's (-1000001) and,
// where only one can be, also the card's (50).
const everywhere = `
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (11, 1, 'A', 'A', '', '{}'), (12, 2, 'B', 'B', '', '{}'), (13, 3, 'C', 'C', '', '{}');
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (7, 'Math A', 'MATH', '', 'GROUP', 1);
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) SELECT x, 'T', 'T', '', false FROM generate_series(60, 71) x;
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired, source) VALUES (-2000000, 'T', 'T', '', false, 'office');
INSERT INTO support_teachers (teacher_id, office_id, added_by, vouched_type, vouched_id) SELECT x, 1, 'x', 'Teacher', -1000001 FROM generate_series(62, 62) x;
INSERT INTO support_teachers (teacher_id, office_id, added_by) SELECT x, 1, 'x' FROM generate_series(63, 64) x;
INSERT INTO auth_sessions (id, token_hash, person_kind, person_id, device_id, expires_at) VALUES
  (901, 'a', 'teacher', -1000001, 'phone', now() + interval '1 day'), (902, 'b', 'teacher', 50, 'web', now() + interval '1 day'),
  (903, 'c', 'student', -1000001, 'web', now() + interval '1 day');
INSERT INTO auth_tickets (token_hash, purpose, expires_at, person_kind, person_id, phone) VALUES ('t', 'reset', now() + interval '1 day', 'teacher', -1000001, '+998900000000');
INSERT INTO oauth_states (state_hash, purpose, verifier, expires_at, person_kind, person_id) VALUES ('s', 'verify', 'v', now() + interval '1 day', 'teacher', -1000001);
INSERT INTO credentials (person_kind, person_id, username, password_hash, password_changed_at, email, failed_attempts) VALUES
  ('teacher', -1000001, 'aziza', 'hash-account', now(), 'aziza@example.com', 2), ('teacher', 50, 'aziza_hh', 'hash-card', now(), NULL, 0);
INSERT INTO email_codes (email, salt, code_hash, ip, expires_at, person_kind, person_id) VALUES ('new@example.com', '', '', '', now(), 'teacher', -1000001);
INSERT INTO google_links (sub, person_kind, person_id, email) VALUES ('g1', 'teacher', -1000001, 'aziza@example.com'), ('g2', 'teacher', 50, 'two@example.com');
INSERT INTO apple_links (sub, person_kind, person_id) VALUES ('a1', 'teacher', -1000001);
INSERT INTO telegram_links (telegram_id, person_kind, person_id) VALUES (777, 'teacher', -1000001), (778, 'teacher', 50);
INSERT INTO push_devices (token, auth_session_id, platform) VALUES ('ExponentPushToken[x]', 901, 'ios');
INSERT INTO push_prefs (person_kind, person_id, device_id, quiet) VALUES ('teacher', -1000001, 'phone', false), ('teacher', 50, 'phone', true), ('teacher', 50, 'web', true);
INSERT INTO notifications (person_kind, person_id, kind, title, body) VALUES ('teacher', -1000001, 'support', 'x', 'y'), ('student', -1000001, 'support', 'x', 'y');
INSERT INTO activity_days (person_kind, person_id, day) VALUES ('teacher', -1000001, '2026-12-01'), ('teacher', -1000001, '2026-12-02'), ('teacher', 50, '2026-12-02');
INSERT INTO library_progress (person_kind, person_id, book_id, page) VALUES ('teacher', -1000001, 'b1', 40), ('teacher', 50, 'b1', 12), ('teacher', -1000001, 'b2', 3);
INSERT INTO moderation_checks (kind, outcome, person_kind, person_id) VALUES ('name', 'allowed', 'teacher', -1000001);
INSERT INTO moderation_waiting (kind, person_kind, person_id, body) VALUES ('username', 'teacher', -1000001, 'new.one'), ('username', 'teacher', 50, 'old.one'), ('first_name', 'teacher', 50, 'Old'), ('last_name', 'teacher', -1000001, 'Typed');
INSERT INTO person_permissions (person_kind, person_id, what, allowed, version) VALUES ('teacher', -1000001, 'ai', true, 0), ('teacher', 50, 'ai', false, 0), ('teacher', 50, 'chat_rules', true, 2);
INSERT INTO support_teachers (teacher_id, office_id, headline, room, added_by) VALUES (-1000001, 1, 'Made here', '12', 'Admin'), (50, 2, 'From HolliHop', '7', 'Manager');
INSERT INTO support_hours (teacher_id, weekday, starts, ends) VALUES (-1000001, 1, '10:00', '12:00'), (50, 1, '11:00', '13:00'), (50, 2, '11:00', '13:00');
INSERT INTO support_sessions (id, teacher_id, topic_id, starts_at, ends_at, capacity) VALUES
  ('00000000-0000-0000-0000-0000000000a1', -1000001, 1, now(), now() + interval '1 hour', 5), ('00000000-0000-0000-0000-0000000000a2', 50, 1, now(), now() + interval '1 hour', 5);
INSERT INTO support_requests (student_client_id, teacher_id, topic_id, status, session_id, rating) VALUES
  (11, -1000001, 1, 'waiting', NULL, NULL), (11, 50, 1, 'waiting', NULL, NULL), (12, -1000001, 1, 'waiting', NULL, NULL),
  (13, -1000001, 1, 'done', '00000000-0000-0000-0000-0000000000a1', 5), (13, 50, 1, 'done', '00000000-0000-0000-0000-0000000000a2', 4);
INSERT INTO support_bookings (key, teacher_id, session_id) SELECT gen_random_uuid(), -1000001, id FROM support_sessions LIMIT 1;
INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by) VALUES (60, -1000001, 'x'), (61, 50, 'x'), (50, -1000001, 'x'), (-1000001, 62, 'x');
INSERT INTO support_clashes (support_teacher_id, teacher_a, teacher_b, detail) VALUES (-1000001, 60, 61, '[]'), (62, -1000001, 60, '[]'), (62, -1000001, 50, '[]'), (63, 50, 60, '[]'), (63, -1000001, 60, '[]');
INSERT INTO support_clashes (support_teacher_id, teacher_a, teacher_b, detail) VALUES (64, -2000000, -1000001, '[]');
INSERT INTO support_log (teacher_id, by_name, action) VALUES (-1000001, 'Admin', 'added');
INSERT INTO support_joins (account_id, person_kind, person_id, reason) VALUES (-1000001, 'teacher', 50, 'name');
INSERT INTO homework_checks (id, group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at) VALUES
  ('00000000-0000-0000-0000-0000000000b1', 7, '2026-12-01', -1000001, '{60,-1000001}', now(), now()), ('00000000-0000-0000-0000-0000000000b2', 7, '2026-12-02', 60, '{50,-1000001}', now(), now());
INSERT INTO homework_marks (check_id, student_client_id, done, marked_by) VALUES ('00000000-0000-0000-0000-0000000000b1', 11, true, -1000001);
INSERT INTO homework_sets (id, teacher_id, title, subject, state, file_sha) VALUES ('00000000-0000-0000-0000-0000000000d1', -1000001, 'x', 'math', 'read', '');
INSERT INTO homework_imports (teacher_id) VALUES (-1000001);
INSERT INTO homework_uploads (teacher_id, key, size, name, subject, title) VALUES (-1000001, '00000000-0000-0000-0000-0000000000d2', 1, 'x', 'math', 'x');
INSERT INTO homework_gives (teacher_id, key, group_id, assignment_id) VALUES (-1000001, '00000000-0000-0000-0000-0000000000d3', 7, gen_random_uuid());
INSERT INTO homework_lesson_answers (group_id, day, answer, teacher_id) VALUES (7, '2026-12-01', 'paper', -1000001);
INSERT INTO homework_told (teacher_id, group_id, day, again) VALUES (-1000001, 7, '2026-12-01', false);
INSERT INTO practice_attempts (id, teacher_id, test_id, test_version, sections, started_at, finished_at, answers, scores) VALUES
  ('00000000-0000-0000-0000-0000000000e1', -1000001, gen_random_uuid(), 1, '{math}', now(), now(), '[]', '{}');
INSERT INTO roadmap_assessments (id, teacher_id, kind, question_ids, practice, finished_at, percent) VALUES
  ('00000000-0000-0000-0000-0000000000e2', -1000001, 'practice', ARRAY[gen_random_uuid()], '{}', now(), 50), ('00000000-0000-0000-0000-0000000000e3', -1000001, 'practice', ARRAY[gen_random_uuid()], '{}', NULL, NULL),
  ('00000000-0000-0000-0000-0000000000e4', 50, 'practice', ARRAY[gen_random_uuid()], '{}', NULL, NULL);
INSERT INTO question_answers (teacher_id, question_id, answer, correct) VALUES (-1000001, gen_random_uuid(), 'A', true);
INSERT INTO saved_questions (teacher_id, question_id) VALUES (-1000001, '00000000-0000-0000-0000-0000000000e5'), (50, '00000000-0000-0000-0000-0000000000e5'), (-1000001, '00000000-0000-0000-0000-0000000000e6');
INSERT INTO assignments (group_id, teacher_id, kind, title, subject, opens_at, due_at, question_ids) VALUES
  (7, -1000001, 'homework', 'x', 'math', now(), now() + interval '1 day', ARRAY[gen_random_uuid()]);
INSERT INTO attendance_sessions (id, group_id, date, teacher_id, secret, starts_at, ends_at) VALUES ('00000000-0000-0000-0000-0000000000c1', 7, '2026-12-01', -1000001, 's', now(), now() + interval '1 hour');
INSERT INTO attendance_audit (session_id, student_client_id, actor_kind, actor_id, from_state, to_state, actor_member_type) VALUES
  ('00000000-0000-0000-0000-0000000000c1', 11, 'teacher', -1000001, 'pending', 'present', NULL), ('00000000-0000-0000-0000-0000000000c1', 11, 'admin', -1000001, 'present', 'late', 'Teacher'),
  ('00000000-0000-0000-0000-0000000000c1', 11, 'student', -1000001, 'pending', 'present', NULL);
INSERT INTO exam_sessions (exam_id, subject, starts_at, minutes, created_by, paper_id, teacher_id) VALUES (gen_random_uuid(), 'math', now(), 60, 'x', gen_random_uuid(), -1000001);
INSERT INTO foundation_due_dates (group_id, course, kind, place, due_at, teacher_id) VALUES (7, 'c', 'homework_core', 'p', now(), -1000001);
INSERT INTO foundation_extra_stops (group_id, course, lesson_id, version, review, fresh, level_check, pass, teacher_id) VALUES (7, 'c', 'l', 1, '{}', '{}', '{}', 0.7, -1000001);
INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id) VALUES (7, 'c', 'start', 'p', -1000001);
INSERT INTO foundation_group_position (group_id, course, lesson, since, set_by_teacher) VALUES (7, 'c', 1, '2026-12-01', -1000001);
INSERT INTO lesson_ratings (group_id, student_client_id, lesson_date, teacher_id, homework, progress, activity, attendance, behavior) VALUES (7, 11, '2026-12-01', -1000001, 1, 1, 1, 1, 1);
INSERT INTO rating_obligations (group_id, student_client_id, lesson_date, teacher_ids) VALUES (7, 11, '2026-12-01', '{-1000001,60}');
INSERT INTO week_ratings (group_id, student_client_id, week, teacher_id, homework, progress, activity, attendance, behavior, given_at) VALUES (7, 11, '2026-12-07', -1000001, 1, 1, 1, 1, 1, now());
INSERT INTO week_lesson_teachers (group_id, day, teacher_ids, seen_at) VALUES (7, '2026-12-07', '{-1000001,60}', now());
INSERT INTO week_rating_saves (group_id, student_client_id, week, teacher_id, content, given_at) VALUES (7, 11, '2026-12-07', -1000001, 'x', now());
INSERT INTO week_obligations (group_id, student_client_id, week, last_lesson, teacher_ids) VALUES (7, 11, '2026-12-07', '2026-12-07', '{-1000001,60}');
INSERT INTO rating_reminders (teacher_id, date, pending) VALUES (-1000001, '2026-12-01', 1), (50, '2026-12-01', 1), (-1000001, '2026-12-02', 1);
INSERT INTO schedule_items (id, group_id, begin_time, end_time, weekdays, classroom, teacher_ids) VALUES (1, 7, '10:00', '11:00', 1, '', '{-1000001}');
INSERT INTO vocab_user_decks (owner_client_id, title, hidden_by) VALUES (11, 'x', -1000001);
INSERT INTO sat_credits (result_id, subject, teacher_id) VALUES (1, 'math', -1000001);
INSERT INTO sat_credit_shares (result_id, subject, teacher_id, points) VALUES (1, 'math', -1000001, 1);
INSERT INTO sat_senders (telegram_id, name, teacher_id) VALUES (1, 'x', -1000001);
INSERT INTO sat_teacher_merges (teacher_id, into_id, set_by) VALUES (-1000001, 70, 'x'), (71, -1000001, 'x');
INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES (-1000001, 'p');
INSERT INTO staff (name, teacher_id) VALUES ('x', -1000001);
INSERT INTO admin_access (member_type, member_id, role) VALUES ('Teacher', -1000001, 'methodist'), ('Employee', -1000001, 'manager');
INSERT INTO admin_sessions (token_hash, member_type, member_id, expires_at) VALUES ('z', 'Teacher', -1000001, now() + interval '1 day');
INSERT INTO admin_access_changes (member_type, member_id, by_type, by_id) VALUES ('Teacher', -1000001, 'Teacher', -1000001);
INSERT INTO arena_players (person_kind, person_id) VALUES ('teacher', -1000001);
INSERT INTO data_quality_issues (person_kind, person_id, kind, detail) VALUES ('teacher', -1000001, 'phone_missing', 'x'), ('teacher', 50, 'support_account_conflict', 'x');
`

// The rows of everywhere that are other people's with the account's number.
var others = map[string]bool{"auth_sessions.person_id": true, "notifications.person_id": true, "attendance_audit.actor_id": true, "admin_access.member_id": true}

func seed(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	// Without foreign keys and triggers: a row in every table needs no
	// school around it.
	if _, err := pool.Exec(t.Context(), "BEGIN; SET LOCAL session_replication_role = replica;"+sql+"COMMIT"); err != nil {
		t.Fatal(err)
	}
}

const twoTeachers = `
INSERT INTO offices (id, name) VALUES (1, 'Novza'), (2, 'Buxoro');
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired, source, activated_at, first_name_custom) VALUES
  (-1000001, 'Aziza', 'Test', '+998901112233', '+998901112233', false, 'office', now() - interval '30 days', 'Azi'),
  (50, 'AZIZA', 'TEST', '90 111 22 33', NULL, false, 'hollihop', now() - interval '1 day', NULL);`

func value[T any](t *testing.T, pool *pgxpool.Pool, sql string) T {
	t.Helper()
	var v T
	if err := pool.QueryRow(t.Context(), sql).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// join joins twoTeachers.
func join(t *testing.T, pool *pgxpool.Pool) (Join, error) {
	t.Helper()
	var j Join
	err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		var err error
		j, err = JoinTeacher(t.Context(), tx, -1000001, 50, "Manager")
		return err
	})
	return j, err
}

func TestJoinMovesEverything(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+everywhere)
	// The seed has a row for every column, so a column added to join.go is
	// tried here too.
	for c := range handled() {
		table, column, _ := strings.Cut(c, ".")
		if c == "support_joins.person_id" {
			continue
		}
		if n := value[int](t, pool, fmt.Sprintf("SELECT count(*) FROM %s x WHERE to_jsonb(x.%s) @> '-1000001'", table, column)); n == 0 {
			t.Errorf("no row of the seed has the account in %s", c)
		}
	}
	rows := func() map[string]int {
		out := map[string]int{}
		for _, table := range strs(t, pool, `SELECT table_name::text FROM information_schema.tables WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`) {
			out[table] = value[int](t, pool, "SELECT count(*) FROM "+table)
		}
		return out
	}
	before := rows()

	j, err := join(t, pool)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"password", "support_profile", "telegram", "username"}; !slices.Equal(j.Dropped, want) {
		t.Errorf("dropped %v, want %v", j.Dropped, want)
	}

	// Nothing anywhere names the account any more, whatever the column.
	for _, c := range strs(t, pool, `SELECT c.table_name || '.' || c.column_name FROM information_schema.columns c
			JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE' AND c.udt_name IN ('int4', 'int8', '_int4', '_int8')`) {
		table, column, _ := strings.Cut(c, ".")
		n := value[int](t, pool, fmt.Sprintf("SELECT count(*) FROM %s x WHERE to_jsonb(x.%s) @> '-1000001'", table, column))
		if want := map[bool]int{true: 1}[others[c]]; n != want {
			t.Errorf("%s still has the account in %d rows, want %d", c, n, want)
		}
	}

	// No row went but those only one of the two can have.
	gone := map[string]int{"teachers": 1, "support_teachers": 1, "support_hours": 2, "credentials": 1, "telegram_links": 1, "push_prefs": 1,
		"activity_days": 1, "library_progress": 1, "rating_reminders": 1, "support_joins": 1,
		"roadmap_assessments": 1, "saved_questions": 1, // a set begun on both, a question saved on both
		"person_permissions": 1, "moderation_waiting": 2, // what they answered and typed last, and a name
		"support_attachments": 1,  // the card's own support teacher was the account
		"support_clashes":     1,  // the account against the card
		"notifications":       -1, // both had a lesson now
		"support_log":         -1}
	for table, n := range rows() {
		if before[table]-n != gone[table] {
			t.Errorf("%s: %d rows before, %d after, want %d fewer", table, before[table], n, gone[table])
		}
	}

	for sql, want := range map[string]string{
		// They sign in as before: the account's password and username, both one's sessions.
		`SELECT concat_ws(' ', username, password_hash, email, failed_attempts) FROM credentials WHERE person_id = 50`: "aziza hash-account aziza@example.com 2",
		`SELECT count(*)::text FROM auth_sessions s JOIN teachers t ON t.id = s.person_id
			WHERE s.person_kind = 'teacher' AND s.revoked_at IS NULL AND s.created_at >= t.activated_at`: "2",
		`SELECT person_id::text FROM push_devices d JOIN auth_sessions s ON s.id = d.auth_session_id`:                                "50",
		`SELECT string_agg(sub, ' ' ORDER BY sub) FROM google_links WHERE person_id = 50`:                                            "g1 g2",
		`SELECT telegram_id::text FROM telegram_links WHERE person_id = 50`:                                                          "777",
		`SELECT quiet::text FROM push_prefs WHERE person_id = 50 AND device_id = 'phone'`:                                            "false",
		`SELECT string_agg(page::text, ' ' ORDER BY book_id) FROM library_progress WHERE person_id = 50`:                             "40 3",
		`SELECT string_agg(concat_ws(' ', what, allowed, version), ', ' ORDER BY what) FROM person_permissions WHERE person_id = 50`: "ai f 0, chat_rules t 2",
		`SELECT string_agg(body, ' ' ORDER BY kind) FROM moderation_waiting WHERE person_id = 50`:                                    "Old new.one",
		// HolliHop's names from now on, the one they chose for themselves kept.
		`SELECT concat_ws(' ', first_name, last_name, first_name_custom, source) FROM teachers WHERE id = 50`: "AZIZA TEST Azi hollihop",
		// The support role is the account's; every session, request and rating stayed.
		`SELECT concat_ws(' ', headline, room, office_id, active) FROM support_teachers WHERE teacher_id = 50`:                             "Made here 12 1 t",
		`SELECT string_agg(starts::text, ' ') FROM support_hours WHERE teacher_id = 50`:                                                    "10:00:00",
		`SELECT string_agg(status, ' ' ORDER BY status) FROM support_requests WHERE teacher_id = 50`:                                       "cancelled done done waiting waiting",
		`SELECT string_agg(teacher_id::text, ' ' ORDER BY teacher_id) FROM support_attachments WHERE support_teacher_id = 50`:              "60 61",
		`SELECT support_teacher_id::text FROM support_attachments WHERE teacher_id = 50`:                                                   "62",
		`SELECT string_agg(teacher_ids::text, ' ' ORDER BY day) FROM homework_checks`:                                                      "{60,50} {50}",
		`SELECT detail->'other_profile'->>'headline' FROM support_log WHERE action = 'joined' AND teacher_id = 50 AND by_name = 'Manager'`: "From HolliHop",
		`SELECT count(*)::text FROM support_log WHERE teacher_id = 50`:                                                                     "2",
		`SELECT role FROM admin_access WHERE member_type = 'Teacher' AND member_id = 50`:                                                   "methodist",
		`SELECT count(*)::text FROM data_quality_issues WHERE resolved_at IS NULL`:                                                         "0",
	} {
		if got := value[string](t, pool, sql); got != want {
			t.Errorf("%s\n = %q, want %q", sql, got, want)
		}
	}
	if _, err := join(t, pool); err == nil {
		t.Error("joined twice")
	}
}

func TestJoinSwitchedOffAccount(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+`
UPDATE teachers SET deactivated_at = now(), login_phone = NULL WHERE id = -1000001;
INSERT INTO credentials (person_kind, person_id, username, password_hash, password_changed_at) VALUES ('teacher', -1000001, 'aziza', 'old', now());
INSERT INTO auth_sessions (token_hash, person_kind, person_id, device_id, expires_at, created_at) VALUES ('a', 'teacher', -1000001, 'phone', now() + interval '1 day', now());
INSERT INTO support_teachers (teacher_id, office_id, headline, active, ended_at, ended_by, added_by) VALUES (-1000001, 1, 'Old', false, now(), 'Admin', 'Admin');
`)
	if _, err := join(t, pool); err != nil {
		t.Fatal(err)
	}
	// The history is theirs, the old password and sessions aren't.
	for sql, want := range map[string]string{
		`SELECT concat_ws(' ', username, coalesce(password_hash, 'none')) FROM credentials WHERE person_id = 50`: "aziza none",
		`SELECT count(*)::text FROM auth_sessions WHERE person_id = 50 AND revoked_at IS NULL`:                   "0",
		`SELECT (activated_at > now() - interval '2 days')::text FROM teachers WHERE id = 50`:                    "true",
		`SELECT concat_ws(' ', headline, active, ended_by) FROM support_teachers WHERE teacher_id = 50`:          "Old f Admin",
	} {
		if got := value[string](t, pool, sql); got != want {
			t.Errorf("%s\n = %q, want %q", sql, got, want)
		}
	}
}

// A password of the card's from before its active period stays dead, though
// the period now begins where the account's did.
func TestJoinKeepsDeadPasswordsDead(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+`
INSERT INTO credentials (person_kind, person_id, password_hash, password_changed_at) VALUES ('teacher', 50, 'before they left', now() - interval '10 days');
INSERT INTO auth_sessions (token_hash, person_kind, person_id, device_id, expires_at, created_at) VALUES
  ('a', 'teacher', 50, 'phone', now() + interval '1 day', now() - interval '10 days'), ('b', 'teacher', -1000001, 'phone', now() + interval '1 day', now() - interval '10 days');
`)
	if _, err := join(t, pool); err != nil {
		t.Fatal(err)
	}
	if got := value[string](t, pool, `SELECT coalesce(string_agg(password_hash, ' '), 'none') FROM credentials WHERE person_id = 50`); got != "none" {
		t.Errorf("password = %q", got)
	}
	if got := value[string](t, pool, `SELECT string_agg(encode(token_hash, 'escape'), ' ') FROM auth_sessions WHERE person_id = 50 AND revoked_at IS NULL`); got != "b" {
		t.Errorf("live sessions = %q, want the account's only", got)
	}
}

// The database keeps the office's accounts, whatever image deletes "every
// teacher below zero".
func TestOfficeAccountsAreKept(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+`INSERT INTO teachers (id, first_name, last_name, phone_raw, fired) VALUES (-1, 'Demo', 'Teacher', '', false);`)
	tag, err := pool.Exec(t.Context(), `DELETE FROM teachers WHERE id < 0`)
	if err != nil || tag.RowsAffected() != 1 {
		t.Errorf("the old demo command: %d rows, %v", tag.RowsAffected(), err)
	}
	if n := value[int](t, pool, `SELECT count(*) FROM teachers WHERE id = -1000001`); n != 1 {
		t.Error("the account is gone")
	}
	// An earlier image's sync gives the card the account's number: without
	// it, instead of failing the run.
	if _, err := pool.Exec(t.Context(), `UPDATE teachers SET login_phone = '+998901112233' WHERE id = 50`); err != nil {
		t.Errorf("the old sync fails: %v", err)
	}
	if n := value[int](t, pool, `SELECT count(*) FROM teachers WHERE login_phone = '+998901112233' AND id = -1000001`); n != 1 {
		t.Error("the account lost its number")
	}
}

// What someone does while the join runs isn't lost: here a mark saved before
// it (internal/app has the requests that come during it).
func TestJoinWaitsForWorkInProgress(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+`
INSERT INTO groups (id, name, discipline, level, learning_type, office_id) VALUES (7, 'Math A', 'MATH', '', 'GROUP', 1);
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, office_ids) VALUES (11, 1, 'A', 'A', '', '{}');
INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (-1000001, 1, 'Admin');
INSERT INTO homework_checks (id, group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at) VALUES
  ('00000000-0000-0000-0000-0000000000b1', 7, '2026-12-01', -1000001, '{60}', now(), now());`)
	marking, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := marking.Exec(t.Context(), `INSERT INTO homework_marks (check_id, student_client_id, done, marked_by)
		VALUES ('00000000-0000-0000-0000-0000000000b1', 11, true, -1000001)`); err != nil {
		t.Fatal(err)
	}
	joined := make(chan error, 1)
	go func() {
		_, err := join(t, pool)
		joined <- err
	}()
	select {
	case err := <-joined:
		t.Fatalf("the join didn't wait for the mark: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := marking.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-joined; err != nil {
		t.Fatal(err)
	}
	if n := value[int](t, pool, `SELECT count(*) FROM homework_marks WHERE marked_by = 50`); n != 1 {
		t.Errorf("marks of the card: %d, want the one made meanwhile", n)
	}
}

// Both had a lesson at 14:00: both stay, the teacher is told, and the log
// says which.
func TestJoinTellsOfLessonsAtOneHour(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+`
INSERT INTO support_teachers (teacher_id, office_id, added_by) VALUES (-1000001, 1, 'Admin'), (50, 1, 'Admin');
INSERT INTO support_sessions (teacher_id, topic_id, starts_at, ends_at, capacity, status) VALUES
  (-1000001, 1, now() + interval '1 day', now() + interval '25 hours', 5, 'scheduled'), (50, 2, now() + interval '24 hours 30 minutes', now() + interval '26 hours', 5, 'scheduled'),
  (-1000001, 1, now() + interval '3 days', now() + interval '73 hours', 5, 'scheduled'), (50, 2, now() + interval '3 days', now() + interval '73 hours', 5, 'cancelled'),
  (50, 2, now() + interval '73 hours', now() + interval '74 hours', 5, 'scheduled');`)
	j, err := join(t, pool)
	if err != nil || j.Overlaps != 1 {
		t.Fatalf("join: %+v %v", j, err)
	}
	if n := value[int](t, pool, `SELECT count(*) FROM support_sessions WHERE teacher_id = 50 AND status = 'scheduled'`); n != 4 {
		t.Errorf("planned lessons = %d, want all 4", n)
	}
	if n := value[int](t, pool, `SELECT jsonb_array_length(detail->'overlaps'->0->'topics') FROM support_log WHERE action = 'joined'`); n != 2 {
		t.Error("the log doesn't say which lessons")
	}
	if n := value[int](t, pool, `SELECT count(*) FROM notifications WHERE person_kind = 'teacher' AND person_id = 50 AND kind = 'support'`); n != 1 {
		t.Errorf("notifications = %d", n)
	}
}

// Down and up again keep a switched-off account one that can be switched on.
func TestMigratingDownAndUpKeepsAccounts(t *testing.T) {
	pool := testdb.New(t)
	seed(t, pool, twoTeachers+`
UPDATE teachers SET deactivated_at = now(), login_phone = NULL WHERE id = -1000001;
INSERT INTO support_teachers (teacher_id, office_id, active, ended_at, ended_by, added_by) VALUES (-1000001, 1, false, now(), 'Admin', 'Admin');`)
	there := func() int {
		return value[int](t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'teachers' AND column_name = 'source'`)
	}
	for there() > 0 { // down to and with 00093
		if err := migrate.Down(t.Context(), pool, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if err := migrate.Up(t.Context(), pool, io.Discard); err != nil {
		t.Fatal(err)
	}
	if n := value[int](t, pool, `SELECT count(*) FROM teachers t JOIN support_teachers st ON st.teacher_id = t.id
		WHERE t.id = -1000001 AND t.source = 'office' AND st.ended_at IS NOT NULL AND NOT st.active`); n != 1 {
		t.Error("the account isn't one that is switched off any more")
	}
}
