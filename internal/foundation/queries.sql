-- The Foundation course (spec 41).

-- name: LatestVersion :one
SELECT version, package_hash, git_commit, commit_date, dirty, course, imported_at
FROM foundation_versions ORDER BY version DESC LIMIT 1;

-- name: LatestVersionNumber :one
SELECT coalesce(max(version), 0)::int AS version FROM foundation_versions;

-- Whether a free account chose the old Foundation roadmap in onboarding (spec 41.5: it now means this course).
-- name: ChoseFoundation :one
SELECT EXISTS (SELECT 1 FROM roadmap_choices WHERE student_client_id = @student AND roadmap_id = 'math-foundation');

-- name: Versions :many
SELECT v.version, v.package_hash, v.git_commit, v.commit_date, v.dirty, v.imported_at,
       (SELECT count(*) FROM foundation_lessons l WHERE l.version = v.version)::int AS lessons,
       (SELECT count(*) FROM foundation_items i WHERE i.version = v.version)::int AS items,
       (SELECT count(*) FROM foundation_figures f WHERE f.version = v.version)::int AS figures
FROM foundation_versions v ORDER BY v.version DESC;

-- name: InsertVersion :exec
INSERT INTO foundation_versions (version, package_hash, git_commit, commit_date, dirty, course)
VALUES (@version, @package_hash, @git_commit, @commit_date, @dirty, @course);

-- name: InsertLessons :copyfrom
INSERT INTO foundation_lessons (version, lesson_id, number, status, meta, content, reveal, teacher)
VALUES (@version, @lesson_id, @number, @status, @meta, @content, @reveal, @teacher);

-- name: InsertItems :copyfrom
INSERT INTO foundation_items (version, item_id, set_id, lesson_id, step, student, reveal, note, sym, fast)
VALUES (@version, @item_id, @set_id, @lesson_id, @step, @student, @reveal, @note, @sym, @fast);

-- name: InsertSets :copyfrom
INSERT INTO foundation_sets (version, set_id, data) VALUES (@version, @set_id, @data);

-- name: InsertFigures :copyfrom
INSERT INTO foundation_figures (version, path, body) VALUES (@version, @path, @body);

-- name: Lesson :one
SELECT number, status, meta, content, reveal, teacher
FROM foundation_lessons WHERE version = @version AND lesson_id = @lesson_id;

-- name: Items :many
SELECT item_id, student, reveal, note
FROM foundation_items WHERE version = @version AND item_id = ANY (@ids::text[])
ORDER BY item_id;

-- name: Sets :many
SELECT set_id, data FROM foundation_sets WHERE version = @version AND set_id = ANY (@ids::text[])
ORDER BY set_id;

-- name: Figures :many
SELECT path, body FROM foundation_figures WHERE version = @version AND path = ANY (@paths::text[])
ORDER BY path;

-- Practice, marking and progress (spec 41.6–41.11) ---------------------------

-- Every lesson's plan of a version (the practice lists, for progress).
-- name: LessonMetas :many
SELECT lesson_id, meta FROM foundation_lessons WHERE version = @version ORDER BY number;

-- The day the course was first imported (the default anchor of a group's place).
-- name: FirstImport :one
SELECT min(imported_at)::timestamptz AS at FROM foundation_versions;

-- Items with everything marking needs (server only: sym and fast).
-- name: MarkItems :many
SELECT item_id, set_id, lesson_id, student, reveal, note, sym, fast
FROM foundation_items WHERE version = @version AND item_id = ANY (@ids::text[])
ORDER BY item_id;

-- The exercises of a lesson's sets (its pool): retakes and extra practice.
-- name: PoolItems :many
SELECT item_id, set_id, student FROM foundation_items
WHERE version = @version AND lesson_id = @lesson_id ORDER BY item_id;

-- name: InsertAttempt :one
INSERT INTO foundation_attempts (student_client_id, course, place, kind, version, item_ids, state, pass, deadline_at, due_id)
VALUES (@student_client_id, @course, @place, @kind, @version, @item_ids::text[], @state, sqlc.narg('pass'),
        sqlc.narg('deadline_at'), sqlc.narg('due_id'))
ON CONFLICT (student_client_id, course, place, kind) WHERE finished_at IS NULL DO NOTHING
RETURNING *;

-- name: OpenAttempt :one
SELECT * FROM foundation_attempts
WHERE student_client_id = @student_client_id AND course = @course AND place = @place AND kind = @kind
  AND finished_at IS NULL;

-- name: GetAttempt :one
SELECT * FROM foundation_attempts WHERE id = @id;

-- name: LockAttempt :one
SELECT * FROM foundation_attempts WHERE id = @id FOR UPDATE;

-- name: SaveAttempt :exec
UPDATE foundation_attempts SET state = @state, updated_at = now() WHERE id = @id;

-- name: FinishAttempt :exec
UPDATE foundation_attempts
SET state = @state, updated_at = now(), finished_at = @finished_at, late = @late,
    correct = @correct, total = @total, percent = @percent, passed = sqlc.narg('passed')
WHERE id = @id;

-- A student's attempts in a course, oldest first.
-- name: StudentAttempts :many
SELECT * FROM foundation_attempts
WHERE student_client_id = @student_client_id AND course = @course
ORDER BY started_at, id;

-- The attempts of several students (a group's table), oldest first.
-- name: StudentsAttempts :many
SELECT * FROM foundation_attempts
WHERE student_client_id = ANY (@ids::int[]) AND course = @course
ORDER BY started_at, id;

-- name: InsertAnswer :exec
INSERT INTO foundation_answers (student_client_id, course, attempt_id, lesson_id, item_id, kind, parts, result, marks, fast)
VALUES (@student_client_id, @course, sqlc.narg('attempt_id'), sqlc.narg('lesson_id'), @item_id, @kind,
        @parts::text[], @result, @marks, @fast);

-- A student's answers, newest first.
-- name: StudentAnswers :many
SELECT id, attempt_id, lesson_id, item_id, kind, parts, result, marks, fast, created_at
FROM foundation_answers
WHERE student_client_id = @student_client_id AND course = @course
ORDER BY created_at DESC, id DESC
LIMIT @max_rows;

-- Groups and their place ----------------------------------------------------

-- The groups a student is enrolled in now.
-- name: StudentGroups :many
SELECT g.id, g.name, g.discipline, g.level
FROM groups g
WHERE g.removed_at IS NULL
  AND EXISTS (
      SELECT 1 FROM enrollments e
      WHERE e.group_id = g.id AND e.student_client_id = @client_id
        AND (e.begin_date IS NULL OR e.begin_date <= @today::date)
        AND (e.end_date IS NULL OR e.end_date >= @today::date))
ORDER BY g.id;

-- A group, with the day its schedule began.
-- name: GroupInfo :one
SELECT g.id, g.name, g.discipline, g.level,
       (SELECT min(s.begin_date) FROM schedule_items s WHERE s.group_id = g.id)::date AS starts_on
FROM groups g WHERE g.id = @id AND g.removed_at IS NULL;

-- Whether a teacher teaches a group now or later (as assignments').
-- name: TeachesGroup :one
SELECT EXISTS (
    SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id
    WHERE s.group_id = @group_id AND g.removed_at IS NULL AND @teacher_id::int = ANY (s.teacher_ids)
      AND (s.end_date IS NULL OR s.end_date >= @today::date));

-- The students enrolled in a group now, by name.
-- name: Roster :many
SELECT DISTINCT st.client_id,
       coalesce(st.first_name_custom, st.first_name)::text AS first_name,
       coalesce(st.last_name_custom, st.last_name)::text AS last_name
FROM enrollments e JOIN students st ON st.client_id = e.student_client_id
WHERE e.group_id = @group_id AND st.deactivated_at IS NULL
  AND (e.begin_date IS NULL OR e.begin_date <= @today::date)
  AND (e.end_date IS NULL OR e.end_date >= @today::date)
ORDER BY last_name, first_name, st.client_id;

-- The groups a teacher has a lesson with on a day.
-- name: TeacherDayGroups :many
SELECT DISTINCT g.id, g.name, g.discipline, g.level
FROM lesson_days d
JOIN groups g ON g.id = d.group_id AND g.removed_at IS NULL
JOIN schedule_items s ON s.group_id = d.group_id AND s.id = ANY (d.schedule_item_ids)
WHERE d.date = @day::date AND @teacher_id::int = ANY (s.teacher_ids)
ORDER BY g.id;

-- name: GetPosition :one
SELECT group_id, course, lesson, since, set_by_teacher, updated_at
FROM foundation_group_position WHERE group_id = @group_id AND course = @course;

-- The default anchor, written once (a teacher's change replaces it).
-- name: InsertPosition :exec
INSERT INTO foundation_group_position (group_id, course, lesson, since, set_by_teacher)
VALUES (@group_id, @course, @lesson, @since, NULL)
ON CONFLICT (group_id, course) DO NOTHING;

-- name: SetPosition :exec
INSERT INTO foundation_group_position (group_id, course, lesson, since, set_by_teacher)
VALUES (@group_id, @course, @lesson, @since, @teacher_id)
ON CONFLICT (group_id, course) DO UPDATE
SET lesson = excluded.lesson, since = excluded.since, set_by_teacher = excluded.set_by_teacher, updated_at = now();

-- A group's lesson days from since to before today: those held (attendance
-- taken in the app or in HolliHop) and all of them; and whether the group
-- ever takes attendance.
-- name: HeldDays :one
SELECT count(*) FILTER (WHERE EXISTS (SELECT 1 FROM attendance_sessions a WHERE a.group_id = d.group_id AND a.date = d.date)
                           OR EXISTS (SELECT 1 FROM attendance_records r WHERE r.group_id = d.group_id AND r.date = d.date))::int AS held,
       count(*)::int AS scheduled,
       (EXISTS (SELECT 1 FROM attendance_sessions a WHERE a.group_id = @group_id)
        OR EXISTS (SELECT 1 FROM attendance_records r WHERE r.group_id = @group_id))::bool AS takes_attendance,
       (EXISTS (SELECT 1 FROM lesson_days t WHERE t.group_id = @group_id AND t.date = @today::date))::bool AS lesson_today
FROM lesson_days d
WHERE d.group_id = @group_id AND d.date >= @since::date AND d.date < @today::date;

-- Due dates ------------------------------------------------------------------

-- name: SetDue :one
INSERT INTO foundation_due_dates (group_id, course, kind, place, due_at, teacher_id)
VALUES (@group_id, @course, @kind, @place, @due_at, @teacher_id)
ON CONFLICT (group_id, course, kind, place) DO UPDATE
SET due_at = excluded.due_at, teacher_id = excluded.teacher_id, updated_at = now()
RETURNING *;

-- name: DeleteDue :execrows
DELETE FROM foundation_due_dates WHERE id = @id AND group_id = @group_id;

-- name: GroupDues :many
SELECT * FROM foundation_due_dates WHERE group_id = ANY (@group_ids::int[]) AND course = @course
ORDER BY due_at, id;

-- name: GetDue :one
SELECT * FROM foundation_due_dates WHERE id = @id;

-- A student is told once per due date and time.
-- name: Notify :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link, dedup_key)
VALUES ('student', @person_id, 'assignment', @title, @body, @link, @dedup_key)
ON CONFLICT (dedup_key) WHERE dedup_key IS NOT NULL DO NOTHING;

-- The exercises of a student's open tests: an own-pace set never shows
-- their answers until the test is submitted.
-- name: OpenTestItems :many
SELECT DISTINCT unnest(item_ids)::text AS item_id FROM foundation_attempts
WHERE student_client_id = @student_client_id AND course = @course AND finished_at IS NULL
  AND kind IN ('level_check', 'checkpoint', 'month_test');
