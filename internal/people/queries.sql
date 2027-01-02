-- Writes below are used only by the HolliHop sync (people.Apply). Upserts
-- skip rows whose values didn't change, so updated_at means "last changed".
-- Negative ids aren't in HolliHop, and the sync never removes, deactivates or
-- rewrites them: -1 … -999999 is the store reviewers' demo account
-- (internal/demo), -1000001 and below are self-registered students
-- (source 'self', spec 21), until linkSelfAccounts re-keys one, and among
-- teachers the support teachers the office added (source 'office', spec
-- 36.6), until JoinTeacher moves one to their HolliHop card.
-- The sync never writes the name overrides (first/last_name_custom).

-- name: UpsertOffices :batchexec
INSERT INTO offices (id, name, utc_offset)
VALUES (@id, @name, @utc_offset)
ON CONFLICT (id) DO UPDATE
SET name = EXCLUDED.name, utc_offset = EXCLUDED.utc_offset, updated_at = now()
WHERE (offices.name, offices.utc_offset) IS DISTINCT FROM (EXCLUDED.name, EXCLUDED.utc_offset);

-- name: UpsertGroups :batchexec
INSERT INTO groups (id, name, discipline, level, learning_type, office_id)
VALUES (@id, @name, @discipline, @level, @learning_type, @office_id)
ON CONFLICT (id) DO UPDATE
SET name = EXCLUDED.name,
    discipline = EXCLUDED.discipline,
    level = EXCLUDED.level,
    learning_type = EXCLUDED.learning_type,
    office_id = EXCLUDED.office_id,
    removed_at = NULL,
    updated_at = now()
WHERE (groups.name, groups.discipline, groups.level, groups.learning_type, groups.office_id, groups.removed_at)
    IS DISTINCT FROM
      (EXCLUDED.name, EXCLUDED.discipline, EXCLUDED.level, EXCLUDED.learning_type, EXCLUDED.office_id, NULL::timestamptz);

-- name: MarkGroupsRemoved :execrows
UPDATE groups
SET removed_at = now(), updated_at = now()
WHERE removed_at IS NULL AND id > 0 AND NOT (id = ANY (@present_ids::int[]));

-- name: DeleteScheduleItems :exec
DELETE FROM schedule_items WHERE group_id > 0;

-- name: InsertScheduleItems :copyfrom
INSERT INTO schedule_items (id, group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids)
VALUES (@id, @group_id, @begin_date, @end_date, @begin_time, @end_time, @weekdays, @classroom, @teacher_ids);

-- name: ListTeacherIDs :many
SELECT id FROM teachers;

-- The office's own accounts don't count: the mass-change guard is about
-- HolliHop's teachers.
-- name: CountActiveTeachers :one
SELECT count(*) FROM teachers WHERE deactivated_at IS NULL AND source = 'hollihop';

-- name: UpsertTeachers :batchexec
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired)
VALUES (@id, @first_name, @last_name, @phone_raw, @fired)
ON CONFLICT (id) DO UPDATE
SET first_name = EXCLUDED.first_name,
    last_name = EXCLUDED.last_name,
    phone_raw = EXCLUDED.phone_raw,
    fired = EXCLUDED.fired,
    updated_at = now()
WHERE (teachers.first_name, teachers.last_name, teachers.phone_raw, teachers.fired)
    IS DISTINCT FROM (EXCLUDED.first_name, EXCLUDED.last_name, EXCLUDED.phone_raw, EXCLUDED.fired);

-- HolliHop's list of teachers is always the whole one: a stored teacher who
-- isn't in it was deleted there.
-- name: MarkTeachersMissing :exec
UPDATE teachers SET missing_at = CASE WHEN id = ANY (@present_ids::int[]) THEN NULL ELSE now() END
WHERE id > 0 AND (missing_at IS NOT NULL) = (id = ANY (@present_ids::int[]));

-- name: DeactivateTeachersExcept :many
UPDATE teachers
SET deactivated_at = now(), login_phone = NULL, updated_at = now()
WHERE deactivated_at IS NULL AND id > 0 AND NOT (id = ANY (@active_ids::int[]))
RETURNING id;

-- name: ReactivateTeachers :many
UPDATE teachers
SET deactivated_at = NULL, activated_at = now(), updated_at = now()
WHERE deactivated_at IS NOT NULL AND id = ANY (@active_ids::int[])
RETURNING id;

-- name: ListStudentClientIDs :many
SELECT client_id FROM students;

-- Self-registered students don't count: the mass-change guard is about
-- HolliHop's students.
-- name: CountActiveStudents :one
SELECT count(*) FROM students WHERE deactivated_at IS NULL AND source = 'hollihop';

-- name: UpsertStudents :batchexec
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, hh_status_id, office_ids)
VALUES (@client_id, @hh_student_id, @first_name, @last_name, @phone_raw, @hh_status_id, @office_ids)
ON CONFLICT (client_id) DO UPDATE
SET hh_student_id = EXCLUDED.hh_student_id,
    first_name = EXCLUDED.first_name,
    last_name = EXCLUDED.last_name,
    phone_raw = EXCLUDED.phone_raw,
    hh_status_id = EXCLUDED.hh_status_id,
    office_ids = EXCLUDED.office_ids,
    updated_at = now()
WHERE (students.hh_student_id, students.first_name, students.last_name, students.phone_raw, students.hh_status_id, students.office_ids)
    IS DISTINCT FROM
      (EXCLUDED.hh_student_id, EXCLUDED.first_name, EXCLUDED.last_name, EXCLUDED.phone_raw, EXCLUDED.hh_status_id, EXCLUDED.office_ids);

-- Full pulls only: a student HolliHop no longer returns at all is treated as
-- having left.
-- name: MarkStudentsMissing :execrows
UPDATE students
SET hh_status_id = NULL, updated_at = now()
WHERE hh_status_id IS NOT NULL AND client_id > 0 AND NOT (client_id = ANY (@present_ids::int[]));

-- name: DeactivateStudents :many
UPDATE students
SET deactivated_at = now(), login_phone = NULL, updated_at = now()
WHERE deactivated_at IS NULL AND client_id > 0 AND hh_status_id IS DISTINCT FROM @studying_status::int
RETURNING client_id;

-- name: ReactivateStudents :many
UPDATE students
SET deactivated_at = NULL, activated_at = now(), updated_at = now()
WHERE deactivated_at IS NOT NULL AND hh_status_id = @studying_status::int AND source = 'hollihop'
RETURNING client_id;

-- Self-registered accounts and their verified phones: a new HolliHop student
-- with one of these numbers is the same person (linkSelfAccounts); anyone
-- else in HolliHop with one is a conflict for admins.
-- name: SelfStudentPhones :many
SELECT client_id, login_phone::text AS login_phone, first_name, last_name
FROM students
WHERE source = 'self' AND login_phone IS NOT NULL AND deactivated_at IS NULL;

-- A HolliHop student stored a moment ago in this run, removed again because
-- a self-registered account takes their id (RekeySelfStudent). Nothing points
-- to them yet: enrollments come later in the run.
-- name: DeleteNewStudent :one
DELETE FROM students WHERE client_id = @client_id AND source = 'hollihop'
RETURNING hh_student_id, first_name, last_name, phone_raw, hh_status_id, office_ids;

-- Enrolment: the self-registered account becomes the HolliHop student.
-- Every foreign key cascades the new id; the password, username, Google
-- link and sessions are moved by their owners (auth.MoveStudent). Its
-- activated_at stays, so its password and sessions stay valid, and so do the
-- name overrides.
-- name: RekeySelfStudent :execrows
UPDATE students
SET client_id = @client_id, hh_student_id = @hh_student_id, first_name = @first_name, last_name = @last_name,
    phone_raw = @phone_raw, hh_status_id = @hh_status_id, office_ids = @office_ids, source = 'hollihop',
    updated_at = now()
WHERE client_id = @self_id AND source = 'self';

-- name: DeleteEnrollments :exec
DELETE FROM enrollments WHERE student_client_id > 0;

-- name: InsertEnrollments :copyfrom
INSERT INTO enrollments (group_id, student_client_id, begin_date, end_date, weekdays, joined)
VALUES (@group_id, @student_client_id, @begin_date, @end_date, @weekdays, @joined);

-- name: ListActivePhones :many
SELECT 'student'::text AS person_kind, client_id AS person_id, phone_raw, first_name, last_name
FROM students WHERE deactivated_at IS NULL AND client_id > 0
UNION ALL
SELECT 'teacher'::text, id, phone_raw, first_name, last_name
FROM teachers WHERE deactivated_at IS NULL AND id > 0;

-- Login phones are updated in two passes — clear every value that is not
-- wanted, then set the wanted ones — so the UNIQUE index never sees a number
-- held by two rows mid-update.

-- name: ClearStudentLoginPhones :exec
UPDATE students s
SET login_phone = NULL
WHERE s.login_phone IS NOT NULL AND s.client_id > 0
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT unnest(@ids::int[]) AS id, unnest(@phones::text[]) AS phone) AS w
      WHERE w.id = s.client_id AND w.phone = s.login_phone);

-- name: SetStudentLoginPhones :exec
UPDATE students s
SET login_phone = w.phone
FROM (SELECT unnest(@ids::int[]) AS id, unnest(@phones::text[]) AS phone) AS w
WHERE s.client_id = w.id AND s.login_phone IS DISTINCT FROM w.phone;

-- name: ClearTeacherLoginPhones :exec
UPDATE teachers t
SET login_phone = NULL
WHERE t.login_phone IS NOT NULL AND t.id > 0
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT unnest(@ids::int[]) AS id, unnest(@phones::text[]) AS phone) AS w
      WHERE w.id = t.id AND w.phone = t.login_phone);

-- name: SetTeacherLoginPhones :exec
UPDATE teachers t
SET login_phone = w.phone
FROM (SELECT unnest(@ids::int[]) AS id, unnest(@phones::text[]) AS phone) AS w
WHERE t.id = w.id AND t.login_phone IS DISTINCT FROM w.phone;

-- name: UpsertIssues :batchexec
INSERT INTO data_quality_issues (person_kind, person_id, kind, detail)
VALUES (@person_kind, @person_id, @kind, @detail)
ON CONFLICT (person_kind, person_id, kind) WHERE resolved_at IS NULL
DO UPDATE SET detail = EXCLUDED.detail, last_seen_at = now();

-- name: ResolveIssuesExcept :execrows
UPDATE data_quality_issues i
SET resolved_at = now()
WHERE i.resolved_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT unnest(@person_kinds::text[]) AS person_kind, unnest(@person_ids::int[]) AS person_id, unnest(@kinds::text[]) AS kind) AS c
      WHERE c.person_kind = i.person_kind AND c.person_id = i.person_id AND c.kind = i.kind);

-- Reads for other features (see directory.go). -------------------------------

-- Names are as the person sees their own: their override, else HolliHop's.
-- name: FindByLoginPhone :many
SELECT 'student'::text AS kind, client_id AS id, coalesce(first_name_custom, first_name)::text AS first_name,
       coalesce(last_name_custom, last_name)::text AS last_name, login_phone, deactivated_at, activated_at, source
FROM students WHERE login_phone = @phone::text
UNION ALL
SELECT 'teacher'::text, id, coalesce(first_name_custom, first_name)::text, coalesce(last_name_custom, last_name)::text,
       login_phone, deactivated_at, activated_at, source
FROM teachers WHERE login_phone = @phone::text;

-- name: GetStudent :one
SELECT client_id, coalesce(first_name_custom, first_name)::text AS first_name,
       coalesce(last_name_custom, last_name)::text AS last_name, login_phone, deactivated_at, activated_at, source
FROM students WHERE client_id = @client_id;

-- name: GetTeacher :one
SELECT id, coalesce(first_name_custom, first_name)::text AS first_name,
       coalesce(last_name_custom, last_name)::text AS last_name, login_phone, deactivated_at, activated_at, source
FROM teachers WHERE id = @id;

-- Accounts (spec 21) ------------------------------------------------------------

-- A student who signed up themselves with a verified phone: not in HolliHop,
-- no branch, no groups. hh_student_id repeats the id (HolliHop never has it).
-- name: InsertSelfStudent :one
WITH n AS (SELECT nextval('self_student_ids')::int AS id)
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, login_phone, hh_status_id, office_ids, source)
SELECT n.id, n.id, @first_name, @last_name, coalesce(sqlc.narg('phone')::text, ''), sqlc.narg('phone')::text, NULL, '{}', 'self' FROM n
RETURNING client_id;

-- A registered student without a phone proves one (spec 21.4).
-- name: SetSelfPhone :execrows
UPDATE students SET login_phone = @phone::text, phone_raw = @phone::text
WHERE client_id = @client_id AND source = 'self' AND login_phone IS NULL;

-- Merging a registered student into another person (spec 21.4): what they
-- did moves to a student (practice and vocabulary rows are keyed by the
-- student; the people feature owns the merge as it owns the enrolment
-- link), and then they are removed. Goals move only when the other has none.
-- name: MoveStudentAttempts :exec
UPDATE practice_attempts SET student_client_id = @to_id::int WHERE student_client_id = @from_id::int;

-- name: MoveStudentReviews :exec
UPDATE vocab_reviews SET student_client_id = @to_id WHERE student_client_id = @from_id;

-- name: MoveStudentGames :exec
UPDATE vocab_game_results SET student_client_id = @to_id WHERE student_client_id = @from_id;

-- name: MoveStudentDecks :exec
UPDATE vocab_user_decks SET owner_client_id = @to_id WHERE owner_client_id = @from_id;

-- name: MoveStudentDeckAdds :exec
INSERT INTO vocab_deck_adds (student_client_id, deck_id, added_at)
SELECT @to_id::int, deck_id, added_at FROM vocab_deck_adds WHERE student_client_id = @from_id::int
ON CONFLICT DO NOTHING;

-- name: MoveStudentSavedUniversities :exec
INSERT INTO student_saved_universities (student_client_id, university_id, saved_at)
SELECT @to_id::int, university_id, saved_at FROM student_saved_universities WHERE student_client_id = @from_id::int
ON CONFLICT DO NOTHING;

-- name: MoveStudentAnswers :exec
UPDATE question_answers SET student_client_id = @to_id::int WHERE student_client_id = @from_id::int;

-- name: MoveStudentSavedQuestions :exec
INSERT INTO saved_questions (student_client_id, question_id, saved_at)
SELECT @to_id::int, question_id, saved_at FROM saved_questions WHERE student_client_id = @from_id::int
ON CONFLICT DO NOTHING;

-- name: MoveStudentParked :exec
UPDATE parked_questions SET student_client_id = @to_id WHERE student_client_id = @from_id;

-- name: MoveStudentReports :exec
UPDATE practice_reports SET student_client_id = @to_id WHERE student_client_id = @from_id;

-- name: MoveStudentGoals :exec
UPDATE student_goals AS s SET student_client_id = @to_id::int
WHERE s.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM student_goals g WHERE g.student_client_id = @to_id::int);

-- Gamification (spec 27): the ledger moves where the other has no row with the
-- key (a thing done counts once), days and achievements merge, quests move
-- where the period is free; the rest goes with the student.
-- name: MoveStudentXP :exec
UPDATE xp_events AS e SET student_client_id = @to_id::int
WHERE e.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM xp_events t WHERE t.student_client_id = @to_id::int AND t.key = e.key);

-- name: MoveStudentDays :exec
INSERT INTO student_days (student_client_id, day)
SELECT @to_id::int, day FROM student_days WHERE student_client_id = @from_id::int
ON CONFLICT DO NOTHING;

-- name: MoveStudentQuests :exec
UPDATE quest_progress AS p SET student_client_id = @to_id::int
WHERE p.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM quest_progress t WHERE t.student_client_id = @to_id::int AND t.code = p.code AND t.period_start = p.period_start);

-- name: MoveStudentAchievements :exec
INSERT INTO student_achievements (student_client_id, code, unlocked_at)
SELECT @to_id::int, code, unlocked_at FROM student_achievements WHERE student_client_id = @from_id::int
ON CONFLICT DO NOTHING;

-- Mako's room (spec 28): the layout comes along unless the other has one.
-- name: MoveStudentRoom :exec
INSERT INTO room_layouts (student_client_id, slots, seen, updated_at)
SELECT @to_id::int, slots, seen, updated_at FROM room_layouts WHERE student_client_id = @from_id::int
ON CONFLICT (student_client_id) DO NOTHING;

-- The teachers' ratings (spec 29) come along where the other has none for
-- that group and lesson.
-- name: MoveStudentRatings :exec
UPDATE lesson_ratings AS r SET student_client_id = @to_id::int
WHERE r.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM lesson_ratings t WHERE t.student_client_id = @to_id::int AND t.group_id = r.group_id AND t.lesson_date = r.lesson_date);

-- And of weeks (29.12), with what was due.
-- name: MoveStudentWeekRatings :exec
UPDATE week_ratings AS r SET student_client_id = @to_id::int
WHERE r.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM week_ratings t WHERE t.student_client_id = @to_id::int AND t.group_id = r.group_id AND t.week = r.week);

-- name: MoveStudentWeekObligations :exec
UPDATE week_obligations AS o SET student_client_id = @to_id::int
WHERE o.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM week_obligations t WHERE t.student_client_id = @to_id::int AND t.group_id = o.group_id AND t.week = o.week);

-- What was due for them (29.7) and their term grades (30) come along where the
-- other has none for the same lesson, or the same group, year and term.
-- name: MoveStudentObligations :exec
UPDATE rating_obligations AS o SET student_client_id = @to_id::int
WHERE o.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM rating_obligations t WHERE t.student_client_id = @to_id::int AND t.group_id = o.group_id AND t.lesson_date = o.lesson_date);

-- name: MoveStudentTermGrades :exec
UPDATE term_grades AS t SET student_client_id = @to_id::int
WHERE t.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM term_grades x WHERE x.student_client_id = @to_id::int AND x.group_id = t.group_id
      AND x.exam_id IS NOT DISTINCT FROM t.exam_id AND (t.exam_id IS NOT NULL OR (x.academic_year = t.academic_year AND x.term = t.term)));

-- The Arena (spec 32): their player (ratings, matches, settings) comes along
-- unless the other has one; then (or when the other is a teacher) it goes,
-- and their matches stay in the opponents' histories without them.
-- name: MoveStudentArena :exec
UPDATE arena_players SET person_id = @to_id::int
WHERE person_kind = 'student' AND person_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM arena_players t WHERE t.person_kind = 'student' AND t.person_id = @to_id::int);

-- name: DeleteStudentArena :exec
DELETE FROM arena_players WHERE person_kind = 'student' AND person_id = @client_id;

-- Rows a teacher can't take: removed with the student.
-- name: DeleteStudentAttempts :exec
DELETE FROM practice_attempts WHERE student_client_id = @client_id::int;

-- name: DeleteStudentReviews :exec
DELETE FROM vocab_reviews WHERE student_client_id = @client_id;

-- The rest goes with them (foreign keys cascade).
-- name: DeleteSelfStudent :execrows
DELETE FROM students WHERE client_id = @client_id AND source = 'self';

-- Name overrides: NULL clears one (back to HolliHop's name).
-- name: SetStudentNames :execrows
UPDATE students SET first_name_custom = @first_name, last_name_custom = @last_name
WHERE client_id = @client_id;

-- name: SetTeacherNames :execrows
UPDATE teachers SET first_name_custom = @first_name, last_name_custom = @last_name
WHERE id = @id;

-- One of the two names; the other stays as it is.
-- name: SetStudentName :execrows
UPDATE students
SET first_name_custom = CASE WHEN @first::boolean THEN sqlc.narg('name')::text ELSE first_name_custom END,
    last_name_custom = CASE WHEN @first::boolean THEN last_name_custom ELSE sqlc.narg('name')::text END
WHERE client_id = @client_id;

-- The name a web account signed up with, unless it chose its own since.
-- name: SetSelfName :execrows
UPDATE students
SET first_name = CASE WHEN @first::boolean THEN @name::text ELSE first_name END,
    last_name = CASE WHEN @first::boolean THEN last_name ELSE @name::text END
WHERE client_id = @client_id AND source = 'self'
  AND CASE WHEN @first::boolean THEN first_name_custom ELSE last_name_custom END IS NULL;

-- name: SetTeacherName :execrows
UPDATE teachers
SET first_name_custom = CASE WHEN @first::boolean THEN sqlc.narg('name')::text ELSE first_name_custom END,
    last_name_custom = CASE WHEN @first::boolean THEN last_name_custom ELSE sqlc.narg('name')::text END
WHERE id = @id;

-- Groups a student is enrolled in now or later.
-- name: StudentGroups :many
SELECT g.id, g.name, g.discipline, g.level, g.learning_type, coalesce(o.name, '')::text AS office
FROM groups g
LEFT JOIN offices o ON o.id = g.office_id
WHERE g.removed_at IS NULL
  AND EXISTS (
      SELECT 1 FROM enrollments e
      WHERE e.group_id = g.id AND e.student_client_id = @client_id
        AND (e.end_date IS NULL OR e.end_date >= @today::date))
ORDER BY g.discipline, g.name;

-- Groups a teacher teaches now or later.
-- name: TeacherGroups :many
SELECT g.id, g.name, g.discipline, g.level, g.learning_type, coalesce(o.name, '')::text AS office
FROM groups g
LEFT JOIN offices o ON o.id = g.office_id
WHERE g.removed_at IS NULL
  AND EXISTS (
      SELECT 1 FROM schedule_items s
      WHERE s.group_id = g.id AND @teacher_id::int = ANY (s.teacher_ids)
        AND (s.end_date IS NULL OR s.end_date >= @today::date))
ORDER BY g.discipline, g.name;

-- name: GroupSchedules :many
SELECT group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids
FROM schedule_items
WHERE group_id = ANY (@group_ids::int[])
  AND (end_date IS NULL OR end_date >= @today::date)
ORDER BY group_id, begin_time;

-- name: TeacherNames :many
SELECT id, first_name, last_name FROM teachers WHERE id = ANY (@ids::int[]);

-- The teachers' pictures as their students see them in a small circle: the
-- photo they chose, else the school's portrait (through merges).
-- name: TeacherFaces :many
SELECT t.id, coalesce(c.photo_id, p.photo_id, '')::text AS photo_id
FROM teachers t
LEFT JOIN credentials c ON c.person_kind = 'teacher' AND c.person_id = t.id
LEFT JOIN teacher_portraits p
       ON p.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = t.id), t.id)
WHERE t.id = ANY (@ids::int[]);

-- Open data-quality issues for the admin panel (spec 13), in the admin's
-- branches: students by their HolliHop offices or their groups' branches,
-- teachers by the branches they teach in. People with no branch at all are
-- visible only to those who see every branch.
-- name: OpenIssues :many
SELECT i.id, i.person_kind, i.person_id, i.kind, i.detail, i.first_seen_at,
       coalesce(st.first_name, t.first_name, '')::text AS first_name,
       coalesce(st.last_name, t.last_name, '')::text AS last_name,
       coalesce(st.phone_raw, t.phone_raw, '')::text AS phone_raw
FROM data_quality_issues i
LEFT JOIN students st ON i.person_kind = 'student' AND st.client_id = i.person_id
LEFT JOIN teachers t ON i.person_kind = 'teacher' AND t.id = i.person_id
WHERE i.resolved_at IS NULL
  AND (@all_offices::bool
       OR (i.person_kind = 'student' AND (
              st.office_ids && @office_ids::int[]
              OR EXISTS (SELECT 1 FROM enrollments e JOIN groups g ON g.id = e.group_id
                         WHERE e.student_client_id = i.person_id AND g.office_id = ANY (@office_ids::int[]))))
       OR (i.person_kind = 'teacher' AND EXISTS (
              SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
              WHERE i.person_id = ANY (s.teacher_ids) AND g.office_id = ANY (@office_ids::int[]))))
ORDER BY i.kind, i.person_kind, 8, 7;

-- Roadmaps (spec 22): an open assessment the other already has for the
-- same set gives way; the rest moves.
-- name: DropClashingAssessments :exec
DELETE FROM roadmap_assessments AS a
WHERE a.student_client_id = @from_id::int AND a.finished_at IS NULL
  AND EXISTS (SELECT 1 FROM roadmap_assessments b
              WHERE b.student_client_id = @to_id::int AND b.finished_at IS NULL
                AND b.lesson_id IS NOT DISTINCT FROM a.lesson_id AND b.kind = a.kind
                AND coalesce(b.homework_index, -1) = coalesce(a.homework_index, -1)
                AND b.assignment_id IS NOT DISTINCT FROM a.assignment_id);

-- A competition both took: the other's attempt stays (one each, ever).
-- name: DropClashingCompetitionAttempts :exec
DELETE FROM roadmap_assessments AS a
WHERE a.student_client_id = @from_id::int AND a.competition_id IS NOT NULL
  AND EXISTS (SELECT 1 FROM roadmap_assessments b WHERE b.student_client_id = @to_id::int AND b.competition_id = a.competition_id);

-- name: MoveStudentAssessments :exec
UPDATE roadmap_assessments SET student_client_id = @to_id::int WHERE student_client_id = @from_id::int;

-- Notifications (spec 23.5) have no foreign key to people: a merge moves or
-- deletes them.
-- name: MoveStudentNotifications :exec
UPDATE notifications SET person_id = @to_id WHERE person_kind = 'student' AND person_id = @from_id;

-- name: DeleteStudentNotifications :exec
DELETE FROM notifications WHERE person_kind = 'student' AND person_id = @from_id;

-- What the registered student switched off in push notifications (spec 37)
-- goes: the enrolled account keeps its own.
-- name: DeleteStudentPushPrefs :exec
DELETE FROM push_prefs WHERE person_kind = 'student' AND person_id = @from_id;

-- The registered student's place in the library's books goes with them
-- (CopyStudentLibrary, then DeleteStudentLibrary): where both have opened a
-- book, the further page stays.
-- name: CopyStudentLibrary :exec
INSERT INTO library_progress AS t (person_kind, person_id, book_id, page, opened_at, updated_at)
SELECT 'student', @to_id::int, f.book_id, f.page, f.opened_at, f.updated_at
FROM library_progress f
WHERE f.person_kind = 'student' AND f.person_id = @from_id::int
ON CONFLICT (person_kind, person_id, book_id) DO UPDATE
SET page = greatest(t.page, EXCLUDED.page),
    opened_at = least(t.opened_at, EXCLUDED.opened_at),
    updated_at = greatest(t.updated_at, EXCLUDED.updated_at);

-- name: DeleteStudentLibrary :exec
DELETE FROM library_progress WHERE person_kind = 'student' AND person_id = @from_id;

-- name: MoveStudentChoices :exec
UPDATE roadmap_choices AS c SET student_client_id = @to_id::int
WHERE c.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM roadmap_choices d WHERE d.student_client_id = @to_id::int AND d.roadmap_id = c.roadmap_id);

-- name: MoveStudentOnboarding :exec
UPDATE onboarding AS o SET student_client_id = @to_id::int
WHERE o.student_client_id = @from_id::int
  AND NOT EXISTS (SELECT 1 FROM onboarding p WHERE p.student_client_id = @to_id::int);

-- An admin settled a person's issue (merging a web account into them).
-- name: ResolveIssue :exec
UPDATE data_quality_issues SET resolved_at = now()
WHERE person_kind = @person_kind AND person_id = @person_id AND kind = @kind AND resolved_at IS NULL;

-- The self-registered account that logs in with this number, if any.
-- name: SelfStudentByPhone :one
SELECT client_id FROM students
WHERE source = 'self' AND login_phone = @phone AND deactivated_at IS NULL;

-- Parents' numbers (spec 12.5) ----------------------------------------------------

-- The numbers of students who left, and that they were read, go: the sync
-- brings them back with the student.
-- name: ForgetInactiveParents :execrows
WITH gone AS (
    DELETE FROM parent_contacts_read r USING students s
    WHERE s.client_id = r.student_client_id AND s.deactivated_at IS NOT NULL
)
DELETE FROM parent_contacts p USING students s
WHERE s.client_id = p.student_client_id AND s.deactivated_at IS NOT NULL;

-- name: ActiveStudentIDs :many
SELECT client_id FROM students WHERE deactivated_at IS NULL;

-- name: ParentContactCounts :many
SELECT student_client_id, count(*)::int AS n FROM parent_contacts GROUP BY student_client_id;

-- Numbers of students, by pairs.
-- name: ClearParentPhones :exec
DELETE FROM parent_contacts p
USING (SELECT unnest(@students::int[]) AS student, unnest(@phones::text[]) AS phone) x
WHERE p.student_client_id = x.student AND p.phone = x.phone;

-- What the runs of the last 24 hours dropped.
-- name: ParentDropsLastDay :one
SELECT coalesce(sum(dropped), 0)::int FROM parent_number_drops WHERE at > now() - interval '24 hours';

-- name: AddParentDrop :exec
WITH old AS (DELETE FROM parent_number_drops WHERE at <= now() - interval '2 days')
INSERT INTO parent_number_drops (dropped) VALUES (@dropped);

-- name: ClearParentContacts :exec
DELETE FROM parent_contacts WHERE student_client_id = ANY (@ids::int[]);

-- name: InsertParentContacts :copyfrom
INSERT INTO parent_contacts (student_client_id, phone, who_is, position, use_by_system)
VALUES (@student_client_id, @phone, @who_is, @position, @use_by_system);

-- name: UpsertParentReads :batchexec
INSERT INTO parent_contacts_read (student_client_id, agents, numbers, valid) VALUES (@student_client_id, @agents, @numbers, @valid)
ON CONFLICT (student_client_id) DO UPDATE
SET agents = EXCLUDED.agents, numbers = EXCLUDED.numbers, valid = EXCLUDED.valid, read_at = now();

-- Active HolliHop students whose contact persons were read and give no
-- valid number.
-- name: StudentsWithoutParentPhone :many
SELECT r.student_client_id, r.agents, r.numbers
FROM parent_contacts_read r
JOIN students s ON s.client_id = r.student_client_id AND s.deactivated_at IS NULL AND s.client_id > 0
WHERE r.valid = 0
ORDER BY r.student_client_id;

-- Active students with a parent's number that is on more than max_students
-- active students.
-- name: SharedParentPhones :many
WITH shared AS (
    SELECT p.phone, count(*)::int AS students
    FROM parent_contacts p JOIN students s ON s.client_id = p.student_client_id AND s.deactivated_at IS NULL
    GROUP BY p.phone HAVING count(*) > @max_students::int
)
SELECT p.student_client_id, p.phone, shared.students
FROM parent_contacts p
JOIN shared ON shared.phone = p.phone
JOIN students s ON s.client_id = p.student_client_id AND s.deactivated_at IS NULL
ORDER BY p.student_client_id, p.position;

-- The parents' numbers of the branches' active students (each once) by what
-- HolliHop's UseMobileBySystem says of them: allowed, not allowed (on any
-- student), not said.
-- name: SystemNumberCounts :one
WITH n AS (
    SELECT p.phone, bool_and(p.use_by_system) AS allowed
    FROM parent_contacts p JOIN students s ON s.client_id = p.student_client_id AND s.deactivated_at IS NULL
    WHERE @all_offices::bool OR s.office_ids && @office_ids::int[]
       OR EXISTS (SELECT 1 FROM enrollments e JOIN groups g ON g.id = e.group_id
                  WHERE e.student_client_id = s.client_id AND g.office_id = ANY (@office_ids::int[]))
    GROUP BY p.phone
)
SELECT count(*) FILTER (WHERE allowed)::int AS allowed, count(*) FILTER (WHERE NOT allowed)::int AS not_allowed,
       count(*) FILTER (WHERE allowed IS NULL)::int AS not_said
FROM n;

-- Support teachers' accounts the office makes (spec 36.6) ------------------------

-- Who has which number is decided by one at a time: the sync's run, an
-- account made or changed in the panel, a join.
-- name: LockPhones :exec
SELECT pg_advisory_xact_lock(@key::bigint);

-- name: TryLockPhones :one
SELECT pg_try_advisory_xact_lock(@key::bigint);

-- Active people's numbers, web accounts and the office's too, and the
-- numbers of the office's accounts that are switched off.
-- name: ListPhoneHolders :many
SELECT 'student'::text AS person_kind, client_id AS person_id, phone_raw, coalesce(login_phone, '')::text AS login_phone,
       first_name, last_name, source, true AS active, office_ids
FROM students WHERE deactivated_at IS NULL
UNION ALL
SELECT 'teacher'::text, id, phone_raw, coalesce(login_phone, '')::text, first_name, last_name, source, deactivated_at IS NULL, '{}'::int[]
FROM teachers WHERE deactivated_at IS NULL OR source = 'office';

-- name: InsertOfficeTeacher :one
INSERT INTO teachers (id, first_name, last_name, phone_raw, login_phone, fired, source)
VALUES (nextval('office_teacher_ids')::int, @first_name, @last_name, @phone::text, @phone::text, false, 'office')
RETURNING id;

-- name: LockOfficeTeacher :one
SELECT id, first_name, last_name, phone_raw, (deactivated_at IS NULL)::bool AS active
FROM teachers WHERE id = @id AND source = 'office'
FOR UPDATE;

-- A switched-off account signs in with nothing: its number is free.
-- name: ChangeOfficeTeacher :exec
UPDATE teachers SET first_name = @first_name, last_name = @last_name, phone_raw = @phone::text,
       login_phone = CASE WHEN deactivated_at IS NULL THEN @phone::text END, updated_at = now()
WHERE id = @id AND source = 'office';

-- name: SwitchOffOfficeTeacher :exec
UPDATE teachers SET deactivated_at = now(), login_phone = NULL, updated_at = now()
WHERE id = @id AND source = 'office' AND deactivated_at IS NULL;

-- Back like anyone who returns (spec 6.2): a new active period, so the
-- default password again.
-- name: SwitchOnOfficeTeacher :exec
UPDATE teachers SET deactivated_at = NULL, activated_at = now(), login_phone = phone_raw, updated_at = now()
WHERE id = @id AND source = 'office' AND deactivated_at IS NOT NULL;

-- The office's accounts, those switched on first.
-- name: OfficeTeachers :many
SELECT t.id, t.first_name, t.last_name, t.phone_raw, (t.deactivated_at IS NULL)::bool AS active, coalesce(o.name, '')::text AS office,
       coalesce(st.office_id, 0)::int AS office_id, coalesce(st.vouched_type, '')::text AS vouched_type,
       coalesce(st.vouched_id, 0)::int AS vouched_id, coalesce(st.vouched_all, false)::bool AS vouched_all,
       coalesce(st.vouched_offices, '{}')::int[] AS vouched_offices
FROM teachers t LEFT JOIN support_teachers st ON st.teacher_id = t.id LEFT JOIN offices o ON o.id = st.office_id
WHERE t.source = 'office'
ORDER BY (t.deactivated_at IS NULL) DESC, t.id DESC;

-- Pairs of an office account and a HolliHop person with one number that
-- someone decided to leave apart.
-- name: LeftApart :many
SELECT account_id, person_kind, person_id FROM support_joins WHERE left_at IS NOT NULL;

-- name: UpsertSupportJoin :exec
INSERT INTO support_joins (account_id, person_kind, person_id, reason)
VALUES (@account_id, @person_kind, @person_id, @reason)
ON CONFLICT (account_id, person_kind, person_id) DO UPDATE
SET reason = EXCLUDED.reason, resolved_at = NULL,
    found_at = CASE WHEN support_joins.resolved_at IS NULL THEN support_joins.found_at ELSE now() END;

-- name: SettleSupportJoins :exec
UPDATE support_joins s SET resolved_at = now()
WHERE s.resolved_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT unnest(@account_ids::int[]) AS account_id, unnest(@person_kinds::text[]) AS person_kind, unnest(@person_ids::int[]) AS person_id) AS c
      WHERE c.account_id = s.account_id AND c.person_kind = s.person_kind AND c.person_id = s.person_id);

-- HolliHop teachers who came from an account the office made and whose support
-- role isn't switched off (hidden from students or not).
-- name: JoinedSupportTeachers :many
SELECT t.id FROM teachers t JOIN support_teachers st ON st.teacher_id = t.id AND (st.ended_at IS NULL OR st.active)
WHERE t.source = 'hollihop'
  AND EXISTS (SELECT 1 FROM support_log l WHERE l.teacher_id = t.id AND l.action = 'joined');

-- A joined support teacher switched on again whose card has no lessons: a new
-- active period, as when the sync brings someone back.
-- name: ReactivateTeacher :exec
UPDATE teachers SET deactivated_at = NULL, activated_at = now(), login_phone = sqlc.narg('phone')::text, updated_at = now()
WHERE id = @id AND source = 'hollihop' AND deactivated_at IS NOT NULL AND NOT fired AND missing_at IS NULL;

-- Keeps a teacher's row while something is written for them: a join waits, or
-- was first (then there is no row).
-- name: HoldTeacher :one
SELECT id FROM teachers WHERE id = @id FOR KEY SHARE;

-- The HolliHop teacher an account the office made was joined to.
-- name: JoinedInto :one
SELECT teacher_id FROM support_log WHERE action = 'joined' AND detail ->> 'account_id' = @account_id::text
ORDER BY id DESC LIMIT 1;

-- The branches a HolliHop teacher teaches in: now, or from a day soon.
-- name: CardOffices :many
SELECT DISTINCT g.office_id::int AS office_id
FROM schedule_items s JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
WHERE @teacher_id::int = ANY (s.teacher_ids) AND g.office_id IS NOT NULL
  AND (s.begin_date IS NULL OR s.begin_date <= @soon::date) AND (s.end_date IS NULL OR s.end_date >= @today::date);

-- The branch a teacher is a support teacher of already.
-- name: SupportOfficeOf :one
SELECT office_id FROM support_teachers WHERE teacher_id = @teacher_id;

-- What parents see of teachers (spec 12.7) -------------------------------------------

-- Working HolliHop teachers, with their numbers as HolliHop and the staff list
-- have them (cards.go decides which is shown) and the school's portrait
-- (through merges), never the account's photo.
-- name: TeacherCards :many
SELECT t.id, t.first_name, t.last_name, t.phone_raw, coalesce(s.phone, '')::text AS staff_phone,
       coalesce(t.telegram_username, '')::text AS telegram_username, (t.telegram_confirmed_at IS NOT NULL)::bool AS telegram_confirmed,
       coalesce(t.phone_said, '')::text AS phone_said, coalesce(t.phone_said_theirs, false)::bool AS phone_said_theirs, coalesce(t.phone_said_by, '')::text AS phone_said_by, t.phone_said_at,
       coalesce(t.login_phone, '')::text AS login_phone, coalesce(t.phone_shown, '')::text AS phone_shown,
       coalesce(p.photo_id, '')::text AS photo_id
FROM teachers t
LEFT JOIN staff s ON s.teacher_id = t.id AND s.left_at IS NULL
LEFT JOIN teacher_portraits p
       ON p.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = t.id), t.id)
WHERE t.id = ANY (@ids::int[]) AND t.source = 'hollihop' AND t.deactivated_at IS NULL AND NOT t.fired AND t.missing_at IS NULL;

-- The school's portrait of a teacher (through merges).
-- name: Portrait :one
SELECT p.photo_id FROM teacher_portraits p
WHERE p.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = @id::int), @id::int);

-- Everybody who has one of these numbers, by its last nine digits however it
-- is typed: teachers, employees and students of today, web accounts, and the
-- students whose parent has it. teacher: whose HolliHop card an employee is.
-- surname: a student's. offices: whose admins may read the name.
-- name: NumberHolders :many
SELECT x.kind, x.id, x.teacher, x.name, x.surname, x.key, x.offices::int[] AS offices FROM (
    SELECT 'teacher'::text AS kind, t.id::int AS id, t.id::int AS teacher, (t.first_name || ' ' || t.last_name)::text AS name, ''::text AS surname,
           right(regexp_replace(t.phone_raw, '\D', '', 'g'), 9)::text AS key,
           ARRAY(SELECT g.office_id FROM schedule_items i JOIN groups g ON g.id = i.group_id AND g.office_id IS NOT NULL WHERE t.id = ANY (i.teacher_ids)
                 UNION SELECT st.office_id FROM support_teachers st WHERE st.teacher_id = t.id) AS offices
    FROM teachers t WHERE right(regexp_replace(t.phone_raw, '\D', '', 'g'), 9) = ANY (@keys::text[])
      AND t.deactivated_at IS NULL AND NOT t.fired AND t.missing_at IS NULL
    UNION ALL
    SELECT 'employee', s.id, coalesce(s.teacher_id, 0), s.name, '', right(regexp_replace(s.phone, '\D', '', 'g'), 9), array_remove(ARRAY[s.office_id], NULL)
    FROM staff s WHERE right(regexp_replace(s.phone, '\D', '', 'g'), 9) = ANY (@keys::text[]) AND s.left_at IS NULL
    UNION ALL
    SELECT CASE WHEN s.source = 'self' THEN 'account' ELSE 'student' END, s.client_id, 0, s.first_name || ' ' || s.last_name, s.last_name, k.key,
           s.office_ids || ARRAY(SELECT g.office_id FROM enrollments e JOIN groups g ON g.id = e.group_id AND g.office_id IS NOT NULL WHERE e.student_client_id = s.client_id)
    FROM students s, LATERAL (SELECT right(regexp_replace(s.phone_raw, '\D', '', 'g'), 9) AS key UNION SELECT right(s.login_phone, 9)) k
    WHERE s.deactivated_at IS NULL AND k.key = ANY (@keys::text[])
    UNION ALL
    SELECT 'parent', s.client_id, 0, s.first_name || ' ' || s.last_name, s.last_name, right(c.phone, 9),
           s.office_ids || ARRAY(SELECT g.office_id FROM enrollments e JOIN groups g ON g.id = e.group_id AND g.office_id IS NOT NULL WHERE e.student_client_id = s.client_id)
    FROM parent_contacts c JOIN students s ON s.client_id = c.student_client_id AND s.deactivated_at IS NULL
    WHERE right(c.phone, 9) = ANY (@keys::text[])) x
ORDER BY x.kind, x.id;

-- The teachers of the branches' groups now.
-- name: TeachingNow :many
SELECT t.id, string_agg(DISTINCT g.name, ', ')::text AS groups
FROM teachers t
JOIN schedule_items s ON t.id = ANY (s.teacher_ids) AND (s.end_date IS NULL OR s.end_date >= @today::date)
JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
WHERE t.id > 0 AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
GROUP BY t.id;

-- Teachers from HolliHop alone: an account the office made is seen by no
-- parent. A new name is to be confirmed; the same one again changes nothing.
-- name: SetTelegramUsername :execrows
UPDATE teachers SET telegram_username = sqlc.narg('username'),
    telegram_confirmed_at = CASE WHEN lower(telegram_username) = lower(sqlc.narg('username')) THEN telegram_confirmed_at END, updated_at = now()
WHERE id = @id AND source = 'hollihop';

-- The number a teacher lets parents see, or none. It is the one they sign in with.
-- name: ShowPhone :execrows
UPDATE teachers SET phone_shown = sqlc.narg('phone')::text, phone_shown_at = CASE WHEN sqlc.narg('phone')::text IS NOT NULL THEN now() END, updated_at = now()
WHERE id = @id AND source = 'hollihop' AND deactivated_at IS NULL AND (sqlc.narg('phone')::text IS NULL OR login_phone = sqlc.narg('phone')::text);

-- name: TelegramTaken :one
SELECT EXISTS (SELECT 1 FROM teachers WHERE lower(telegram_username) = lower(@username::text) AND telegram_confirmed_at IS NOT NULL AND id <> @id::int);

-- name: ConfirmTelegram :execrows
UPDATE teachers SET telegram_confirmed_at = coalesce(telegram_confirmed_at, now()), updated_at = now()
WHERE id = @id AND source = 'hollihop' AND lower(telegram_username) = lower(@username::text);

-- What the office says of a number; without one: its word is taken back.
-- name: SayPhone :exec
UPDATE teachers SET phone_said = sqlc.narg('phone'), phone_said_theirs = sqlc.narg('theirs'), phone_said_by = sqlc.narg('by_name'),
    phone_said_at = CASE WHEN sqlc.narg('phone')::text IS NOT NULL THEN now() END, updated_at = now()
WHERE id = @id;
