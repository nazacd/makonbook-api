-- The Foundation course (spec 41).

-- A course's live version: its latest.
-- name: LatestVersion :one
SELECT version, package_hash, git_commit, commit_date, dirty, course, imported_at
FROM foundation_versions WHERE course_id = @course_id ORDER BY version DESC LIMIT 1;

-- name: LatestVersionNumber :one
SELECT coalesce(max(version), 0)::int AS version FROM foundation_versions WHERE course_id = @course_id;

-- The highest version of any course (versions are one sequence).
-- name: MaxVersion :one
SELECT coalesce(max(version), 0)::int AS version FROM foundation_versions;

-- Every course with a version, and its live one.
-- name: LiveCourses :many
SELECT course_id, max(version)::int AS version FROM foundation_versions GROUP BY course_id ORDER BY course_id;

-- Whether a free account chose a roadmap in onboarding (spec 41.5: the old
-- roadmap's id now means the new course of its subject and level).
-- name: ChoseRoadmap :one
SELECT EXISTS (SELECT 1 FROM roadmap_choices WHERE student_client_id = @student AND roadmap_id = @roadmap_id);

-- name: Versions :many
SELECT v.version, v.course_id, v.package_hash, v.git_commit, v.commit_date, v.dirty, v.imported_at,
       (SELECT count(*) FROM foundation_lessons l WHERE l.version = v.version)::int AS lessons,
       (SELECT count(*) FROM foundation_items i WHERE i.version = v.version)::int AS items,
       (SELECT count(*) FROM foundation_figures f WHERE f.version = v.version)::int AS figures
FROM foundation_versions v ORDER BY v.course_id, v.version DESC;

-- name: InsertVersion :exec
INSERT INTO foundation_versions (version, course_id, package_hash, git_commit, commit_date, dirty, course)
VALUES (@version, @course_id, @package_hash, @git_commit, @commit_date, @dirty, @course);

-- name: InsertLessons :copyfrom
INSERT INTO foundation_lessons (version, lesson_id, number, status, meta, content, reveal, teacher)
VALUES (@version, @lesson_id, @number, @status, @meta, @content, @reveal, @teacher);

-- name: InsertItems :copyfrom
INSERT INTO foundation_items (version, item_id, set_id, lesson_id, step, student, reveal, note, sym, fast, choice_key, accepted)
VALUES (@version, @item_id, @set_id, @lesson_id, @step, @student, @reveal, @note, @sym, @fast, @choice_key, @accepted);

-- name: InsertPassages :copyfrom
INSERT INTO foundation_passages (version, passage_id, data) VALUES (@version, @passage_id, @data);

-- name: Passages :many
SELECT passage_id, data FROM foundation_passages WHERE version = @version AND passage_id = ANY (@ids::text[])
ORDER BY passage_id;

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

-- The day a course was first imported (the default anchor of a group's place).
-- name: FirstImport :one
SELECT min(imported_at)::timestamptz AS at FROM foundation_versions WHERE course_id = @course_id;

-- Items with everything marking needs (server only: sym, fast, the key and the accepted answers).
-- name: MarkItems :many
SELECT item_id, set_id, lesson_id, student, reveal, note, sym, fast, choice_key, accepted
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

-- Every group's course, for the managers' delays (spec 42.6): groups not
-- removed, with a schedule still running, in the admin's branches.
-- name: CourseGroups :many
SELECT g.id, g.name, g.discipline, g.level, g.office_id, coalesce(o.name, '')::text AS office,
       (SELECT min(s.begin_date) FROM schedule_items s WHERE s.group_id = g.id)::date AS starts_on,
       coalesce((SELECT array_agg(DISTINCT t ORDER BY t) FROM schedule_items s, unnest(s.teacher_ids) t
                 WHERE s.group_id = g.id AND (s.end_date IS NULL OR s.end_date >= @today::date)), '{}')::int[] AS teacher_ids
FROM groups g LEFT JOIN offices o ON o.id = g.office_id
WHERE g.removed_at IS NULL
  AND EXISTS (SELECT 1 FROM schedule_items s WHERE s.group_id = g.id AND (s.end_date IS NULL OR s.end_date >= @today::date))
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
ORDER BY o.name, g.name, g.id;

-- name: TeacherNames :many
SELECT id, first_name, last_name FROM teachers WHERE id = ANY (@ids::int[]) ORDER BY id;

-- A group's schedule, for its lesson days (spec 29.7).
-- name: GroupSlots :many
SELECT group_id, weekdays, begin_date, end_date FROM schedule_items WHERE group_id = ANY (@group_ids::int[])
ORDER BY group_id, id;

-- The admins' changes to groups' lesson days (spec 29.7).
-- name: GroupExceptions :many
SELECT group_id, date, action FROM rating_exceptions WHERE group_id = ANY (@group_ids::int[]) ORDER BY group_id, date;

-- A group's anchor in the old count (41.10), read once to seed its flow.
-- name: GetPosition :one
SELECT group_id, course, lesson, since, set_by_teacher, updated_at
FROM foundation_group_position WHERE group_id = @group_id AND course = @course;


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
DELETE FROM foundation_due_dates WHERE id = @id AND group_id = @group_id AND course = @course;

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
  AND kind IN ('level_check', 'checkpoint', 'month_test', 'stop_level_check');

-- The lesson flow (spec 42.3) --------------------------------------------------

-- name: EnsureFlow :exec
INSERT INTO foundation_group_flows (group_id, course) VALUES (@group_id, @course)
ON CONFLICT (group_id, course) DO NOTHING;

-- name: LockFlow :one
SELECT * FROM foundation_group_flows WHERE group_id = @group_id AND course = @course FOR UPDATE;

-- name: SeedFlow :exec
UPDATE foundation_group_flows SET seeded_lesson = @seeded_lesson, started_on = @started_on
WHERE group_id = @group_id AND course = @course;

-- name: GroupFlows :many
SELECT * FROM foundation_group_flows WHERE group_id = ANY (@group_ids::int[]) AND course = @course;

-- name: InsertAction :one
INSERT INTO foundation_flow_actions (group_id, course, action, place, undoes, teacher_id, by_migration)
VALUES (@group_id, @course, @action, @place, sqlc.narg('undoes'), sqlc.narg('teacher_id'), @by_migration)
RETURNING *;

-- The actions of groups' flows, oldest first.
-- name: FlowActions :many
SELECT * FROM foundation_flow_actions WHERE group_id = ANY (@group_ids::int[]) AND course = @course
ORDER BY group_id, id;

-- name: InsertExtraStop :one
INSERT INTO foundation_extra_stops (group_id, course, lesson_id, version, review, fresh, level_check, pass, short, teacher_id)
VALUES (@group_id, @course, @lesson_id, @version, @review::text[], @fresh::text[], @level_check::text[], @pass,
        @short::text[], @teacher_id)
RETURNING *;

-- name: RemoveExtraStop :exec
UPDATE foundation_extra_stops SET removed_at = now() WHERE id = @id AND removed_at IS NULL;

-- Groups' extra stops (removed ones too), oldest first.
-- name: GroupExtraStops :many
SELECT * FROM foundation_extra_stops WHERE group_id = ANY (@group_ids::int[]) AND course = @course
ORDER BY created_at, id;

-- name: ExtraStopsByID :many
SELECT * FROM foundation_extra_stops WHERE id = ANY (@ids::uuid[]);

-- The answers of a group's students in a lesson's practice: how often each
-- exercise was wrong, and by how many students (an extra stop's review).
-- name: LessonMisses :many
SELECT item_id, count(DISTINCT student_client_id)::int AS students, count(*)::int AS wrong
FROM foundation_answers
WHERE student_client_id = ANY (@ids::int[]) AND course = @course AND lesson_id = @lesson_id
  AND kind = ANY (@kinds::text[]) AND result = 'wrong'
GROUP BY item_id
ORDER BY students DESC, wrong DESC, item_id;

-- Every exercise a group's students have had in any attempt of a course.
-- name: SeenItems :many
SELECT DISTINCT unnest(item_ids)::text AS item_id FROM foundation_attempts
WHERE student_client_id = ANY (@ids::int[]) AND course = @course;

-- name: FlowCutover :one
SELECT coalesce(min(since), now())::timestamptz AS since FROM foundation_flow_cutover;

-- Setting a group's lesson (spec 42.3) ---------------------------------------

-- name: InsertSet :one
INSERT INTO foundation_flow_actions (group_id, course, action, place, teacher_id, setup, from_place, jump, reason, est_start,
    planned_before, planned_after, expected_before, expected_after, late_before, late_after, needs_review)
VALUES (@group_id, @course, 'set', @place, @teacher_id, @setup, sqlc.narg('from_place'), @jump, sqlc.narg('reason'),
    sqlc.narg('est_start'), sqlc.narg('planned_before'), sqlc.narg('planned_after'), sqlc.narg('expected_before'),
    sqlc.narg('expected_after'), sqlc.narg('late_before'), sqlc.narg('late_after'), @needs_review)
RETURNING *;

-- An admin's undo of an action (a manager's undo of a large jump).
-- name: InsertAdminUndo :one
INSERT INTO foundation_flow_actions (group_id, course, action, place, undoes, by_admin)
VALUES (@group_id, @course, 'undo', @place, @undoes, @by_admin)
RETURNING *;

-- name: GetAction :one
SELECT * FROM foundation_flow_actions WHERE id = @id;

-- An undone jump is not reviewed: it left the review.
-- name: ReviewAction :execrows
UPDATE foundation_flow_actions a SET reviewed_at = now(), reviewed_by = @reviewed_by
WHERE a.id = @id AND a.needs_review AND a.reviewed_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM foundation_flow_actions u WHERE u.undoes = a.id);

-- The large jumps waiting for review, and (with every) those reviewed too,
-- newest first.
-- name: Jumps :many
SELECT a.*, g.name AS group_name, g.office_id, coalesce(o.name, '')::text AS office,
       coalesce(t.first_name || ' ' || t.last_name, '')::text AS teacher_name,
       (SELECT u.created_at FROM foundation_flow_actions u WHERE u.undoes = a.id)::timestamptz AS undone_at
FROM foundation_flow_actions a JOIN groups g ON g.id = a.group_id LEFT JOIN offices o ON o.id = g.office_id
LEFT JOIN teachers t ON t.id = a.teacher_id
WHERE a.action = 'set' AND a.needs_review
  AND (@every::bool OR (a.reviewed_at IS NULL AND NOT EXISTS (SELECT 1 FROM foundation_flow_actions u WHERE u.undoes = a.id)))
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
ORDER BY a.created_at DESC, a.id DESC
LIMIT 500;

-- Homework done in the app (spec 43.1) ----------------------------------------

-- A student's revisions of their homework mistakes in a course.
-- name: StudentRevisions :many
SELECT * FROM foundation_revisions WHERE student_client_id = @student_client_id AND course = @course;

-- name: StudentsRevisions :many
SELECT * FROM foundation_revisions WHERE student_client_id = ANY (@ids::int[]) AND course = @course;

-- name: OpenSolution :one
INSERT INTO foundation_revisions (student_client_id, course, lesson_id, item_id, solution_opened_at)
VALUES (@student_client_id, @course, @lesson_id, @item_id, now())
ON CONFLICT (student_client_id, course, lesson_id, item_id)
DO UPDATE SET solution_opened_at = coalesce(foundation_revisions.solution_opened_at, now())
RETURNING *;

-- name: KeepRevised :exec
UPDATE foundation_revisions SET asked_at = now()
WHERE student_client_id = @student AND solution_opened_at IS NOT NULL AND explained_at IS NULL AND asked_at IS NULL;

-- name: SaveExplanation :one
INSERT INTO foundation_revisions (student_client_id, course, lesson_id, item_id, explained_at, thread_id)
VALUES (@student_client_id, @course, @lesson_id, @item_id, now(), @thread_id)
ON CONFLICT (student_client_id, course, lesson_id, item_id)
DO UPDATE SET explained_at = coalesce(foundation_revisions.explained_at, now()),
              thread_id = coalesce(foundation_revisions.thread_id, EXCLUDED.thread_id)
RETURNING *;

-- The student asked Mako, who couldn't answer: the solution is the revision.
-- name: SaveAsked :one
INSERT INTO foundation_revisions (student_client_id, course, lesson_id, item_id, asked_at)
VALUES (@student_client_id, @course, @lesson_id, @item_id, now())
ON CONFLICT (student_client_id, course, lesson_id, item_id)
DO UPDATE SET asked_at = coalesce(foundation_revisions.asked_at, now())
RETURNING *;

-- name: SimilarExhausted :one
INSERT INTO foundation_revisions (student_client_id, course, lesson_id, item_id, exhausted_at)
VALUES (@student_client_id, @course, @lesson_id, @item_id, now())
ON CONFLICT (student_client_id, course, lesson_id, item_id)
DO UPDATE SET exhausted_at = coalesce(foundation_revisions.exhausted_at, now())
RETURNING *;

-- The exercises of a set (similar problems).
-- name: SetItemIDs :many
SELECT item_id FROM foundation_items WHERE version = @version AND set_id = @set_id ORDER BY item_id;

-- The days a group had or has a lesson between two dates: the schedule as it
-- is planned, and each day a lesson surely was (its attendance was opened, or
-- its homework checked), even if HolliHop no longer has it.
-- name: GroupLessonDays :many
SELECT d.date AS day FROM lesson_days d WHERE d.group_id = @group_id AND d.date BETWEEN @from_day::date AND @to_day::date
UNION SELECT s.date FROM attendance_sessions s WHERE s.group_id = @group_id AND s.date BETWEEN @from_day::date AND @to_day::date
UNION SELECT c.day FROM homework_checks c WHERE c.group_id = @group_id AND c.day BETWEEN @from_day::date AND @to_day::date
ORDER BY 1;
