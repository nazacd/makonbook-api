-- The homework check and the parent alerts (spec 43).

-- Support teachers attached to teachers (43.2) ---------------------------------

-- name: SupportTeacher :one
SELECT st.teacher_id, st.office_id, st.active,
       coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name,
       (t.deactivated_at IS NULL AND NOT t.fired)::bool AS employed
FROM support_teachers st JOIN teachers t ON t.id = st.teacher_id
WHERE st.teacher_id = @teacher_id;

-- name: Teacher :one
SELECT id, coalesce(first_name_custom, first_name)::text AS first_name, coalesce(last_name_custom, last_name)::text AS last_name,
       (deactivated_at IS NULL AND NOT fired)::bool AS employed
FROM teachers WHERE id = @id AND source = 'hollihop'; -- the office's accounts teach no group

-- The branches of the groups a teacher teaches now.
-- name: TeacherOffices :many
SELECT DISTINCT coalesce(g.office_id, 0)::int AS office_id
FROM schedule_items s JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
WHERE @teacher_id::int = ANY (s.teacher_ids) AND g.office_id IS NOT NULL
  AND (s.end_date IS NULL OR s.end_date >= @today::date);

-- The teachers a support teacher serves.
-- name: Attached :many
SELECT a.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name, a.attached_by, a.attached_at,
       (t.deactivated_at IS NULL AND NOT t.fired)::bool AS employed
FROM support_attachments a JOIN teachers t ON t.id = a.teacher_id
WHERE a.support_teacher_id = @support_teacher_id
ORDER BY last_name, first_name, a.teacher_id;

-- name: SupportOf :one
SELECT a.support_teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name
FROM support_attachments a JOIN teachers t ON t.id = a.support_teacher_id
WHERE a.teacher_id = @teacher_id;

-- Only while the support teacher is on: one switched off at the same moment
-- gets nobody.
-- name: Attach :execrows
INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by)
SELECT @teacher_id::int, st.teacher_id, @attached_by::text FROM support_teachers st
WHERE st.teacher_id = @support_teacher_id::int AND st.active FOR SHARE
ON CONFLICT (teacher_id) DO NOTHING;

-- What the office did, on the support teacher's page (36.6).
-- name: LogSupport :exec
INSERT INTO support_log (teacher_id, by_name, action, detail)
SELECT @support_teacher_id::int, @by_name::text, @action::text, jsonb_build_object('teacher', (t.first_name || ' ' || t.last_name))
FROM teachers t WHERE t.id = @teacher_id::int;

-- name: Detach :execrows
DELETE FROM support_attachments WHERE teacher_id = @teacher_id AND support_teacher_id = @support_teacher_id;

-- Every attachment of a support teacher who still works and is on.
-- name: LiveAttachments :many
SELECT a.teacher_id, a.support_teacher_id
FROM support_attachments a
JOIN support_teachers st ON st.teacher_id = a.support_teacher_id AND st.active
JOIN teachers t ON t.id = a.support_teacher_id AND t.deactivated_at IS NULL AND NOT t.fired
ORDER BY a.support_teacher_id, a.teacher_id;

-- The schedule slots of teachers (current and later), for the clash check.
-- name: Slots :many
SELECT s.id, s.group_id, g.name AS group_name, g.learning_type, coalesce(o.name, '')::text AS office,
       s.weekdays, s.begin_time, s.begin_date, s.end_date, s.teacher_ids
FROM schedule_items s
JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
LEFT JOIN offices o ON o.id = g.office_id
WHERE s.teacher_ids && @teacher_ids::int[] AND (s.end_date IS NULL OR s.end_date >= @today::date)
ORDER BY s.id;

-- name: TeacherNames :many
SELECT id, coalesce(first_name_custom, first_name)::text AS first_name, coalesce(last_name_custom, last_name)::text AS last_name
FROM teachers WHERE id = ANY (@ids::int[]);

-- The teachers an admin may attach: working, teaching a group of the
-- admin's branches now, by name. (Here and in the panel's lists below: not the
-- demo's, internal/demo, whose ids are all below zero.)
-- name: AttachCandidates :many
SELECT t.id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name,
       coalesce(a.support_teacher_id, 0)::int AS support_teacher_id
FROM teachers t
LEFT JOIN support_attachments a ON a.teacher_id = t.id
WHERE t.deactivated_at IS NULL AND NOT t.fired AND t.source = 'hollihop' AND t.id > 0
  AND EXISTS (SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
              WHERE t.id = ANY (s.teacher_ids) AND (s.end_date IS NULL OR s.end_date >= @today::date)
                AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[])))
  AND (@query::text = '' OR (t.first_name || ' ' || t.last_name) ILIKE '%' || @query::text || '%'
       OR (t.last_name || ' ' || t.first_name) ILIKE '%' || @query::text || '%')
ORDER BY last_name, first_name
LIMIT 50;

-- Clashes (43.2) -----------------------------------------------------------------

-- name: OpenClashes :many
SELECT * FROM support_clashes WHERE resolved_at IS NULL ORDER BY id;

-- name: UpsertClash :one
INSERT INTO support_clashes (support_teacher_id, teacher_a, teacher_b, detail)
VALUES (@support_teacher_id, @teacher_a, @teacher_b, @detail)
ON CONFLICT (support_teacher_id, teacher_a, teacher_b) WHERE resolved_at IS NULL
DO UPDATE SET detail = EXCLUDED.detail
RETURNING *;

-- name: ResolveClashes :exec
UPDATE support_clashes SET resolved_at = now() WHERE id = ANY (@ids::bigint[]);

-- What the managers have been told of a clash (alerted: just now).
-- name: ClashTold :exec
UPDATE support_clashes SET told = @told::text[], alerted_at = CASE WHEN @alerted::bool THEN now() ELSE alerted_at END WHERE id = @id;

-- The clashes of the admin's branches' support teachers: open ones, and those
-- resolved in the last 30 days.
-- name: AdminClashes :many
SELECT c.*, st.office_id, o.name AS office_name
FROM support_clashes c
JOIN support_teachers st ON st.teacher_id = c.support_teacher_id
JOIN offices o ON o.id = st.office_id
WHERE st.office_id > 0 AND (@all_offices::bool OR st.office_id = ANY (@office_ids::int[]))
  AND (c.resolved_at IS NULL OR c.resolved_at > now() - interval '30 days')
ORDER BY (c.resolved_at IS NULL) DESC, c.found_at DESC;

-- The checks (43.3) ----------------------------------------------------------------

-- A day's lessons, with their times and teachers.
-- name: DayLessons :many
SELECT d.group_id, g.learning_type, coalesce(o.name, '')::text AS office,
       min(s.begin_time)::time AS begin_time, max(s.end_time)::time AS end_time,
       (SELECT coalesce(array_agg(DISTINCT x ORDER BY x), '{}')
          FROM schedule_items s2, unnest(s2.teacher_ids) x
         WHERE s2.group_id = d.group_id AND s2.id = ANY (d.schedule_item_ids))::int[] AS teacher_ids
FROM lesson_days d
JOIN groups g ON g.id = d.group_id AND g.removed_at IS NULL
LEFT JOIN offices o ON o.id = g.office_id
JOIN schedule_items s ON s.group_id = d.group_id AND s.id = ANY (d.schedule_item_ids)
WHERE d.date = @day::date
GROUP BY d.group_id, g.learning_type, o.name, d.schedule_item_ids
ORDER BY d.group_id;

-- Checks are planned one at a time (the worker's and an attach's never cross).
-- name: LockPlan :exec
SELECT pg_advisory_xact_lock(@key::bigint);

-- A day's check of a group: an open one follows the schedule and the
-- attachments; once something is marked it keeps its times and its marks,
-- but goes to the support teacher attached now.
-- name: PlanCheck :exec
INSERT INTO homework_checks (group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at, covers_from)
VALUES (@group_id, @day, @support_teacher_id, @teacher_ids, @starts_at, @ends_at,
        (SELECT max(p.day) FROM homework_checks p WHERE p.group_id = @group_id AND p.day < @day AND p.status = 'finished'))
ON CONFLICT (group_id, day) DO UPDATE
SET support_teacher_id = EXCLUDED.support_teacher_id, teacher_ids = EXCLUDED.teacher_ids,
    starts_at = CASE WHEN EXISTS (SELECT 1 FROM homework_marks m WHERE m.check_id = homework_checks.id)
                     THEN homework_checks.starts_at ELSE EXCLUDED.starts_at END,
    ends_at = CASE WHEN EXISTS (SELECT 1 FROM homework_marks m WHERE m.check_id = homework_checks.id)
                   THEN homework_checks.ends_at ELSE EXCLUDED.ends_at END,
    covers_from = EXCLUDED.covers_from
WHERE homework_checks.status = 'open';

-- A day's open checks nothing was marked in, whose group has no support
-- teacher now (or no lesson): they go.
-- name: DropUnplanned :execrows
DELETE FROM homework_checks c
WHERE c.day = @day::date AND c.status = 'open' AND NOT (c.group_id = ANY (@planned::int[]))
  AND NOT EXISTS (SELECT 1 FROM homework_marks m WHERE m.check_id = c.id);

-- Checks left open after their day are closed, without alerts.
-- name: CloseOld :execrows
UPDATE homework_checks SET status = 'closed' WHERE status = 'open' AND day < @today::date;

-- name: GetCheck :one
SELECT c.*, g.name AS group_name, coalesce(g.office_id, 0)::int AS office_id, coalesce(o.name, '')::text AS office_name
FROM homework_checks c JOIN groups g ON g.id = c.group_id LEFT JOIN offices o ON o.id = g.office_id
WHERE c.id = @id;

-- The course a group's teachers started lessons of last (never what the old
-- progress was carried over to, by HolliHop's discipline).
-- name: GroupCourse :one
SELECT a.course FROM foundation_flow_actions a
WHERE a.group_id = @group_id AND a.action IN ('start', 'set') AND NOT a.by_migration
  AND NOT EXISTS (SELECT 1 FROM foundation_flow_actions u WHERE u.undoes = a.id)
ORDER BY a.id DESC LIMIT 1;

-- What the attendance of a group's lesson says so far (pending: nothing yet).
-- name: AttendanceOf :many
SELECT m.student_client_id, m.state
FROM attendance_sessions s JOIN attendance_marks m ON m.session_id = s.id
WHERE s.group_id = @group_id AND s.date = @day::date AND m.state <> 'pending';

-- name: LockCheck :one
SELECT * FROM homework_checks WHERE id = @id FOR UPDATE;

-- Whether a support teacher (who works and is on) is attached now to one of
-- the teachers (a check's).
-- name: Serves :one
SELECT EXISTS (
    SELECT 1 FROM support_attachments a
    JOIN support_teachers st ON st.teacher_id = a.support_teacher_id AND st.active
    JOIN teachers t ON t.id = a.support_teacher_id AND t.deactivated_at IS NULL AND NOT t.fired
    WHERE a.support_teacher_id = @support_teacher_id AND a.teacher_id = ANY (@teacher_ids::int[]));

-- A support teacher's checks of a day, those of teachers they serve now.
-- name: SupportChecks :many
SELECT c.*, g.name AS group_name, coalesce(o.name, '')::text AS office_name
FROM homework_checks c JOIN groups g ON g.id = c.group_id LEFT JOIN offices o ON o.id = g.office_id
WHERE c.support_teacher_id = @support_teacher_id AND c.day = @day::date
  AND EXISTS (SELECT 1 FROM support_attachments a
              JOIN support_teachers st ON st.teacher_id = a.support_teacher_id AND st.active
              JOIN teachers t ON t.id = a.support_teacher_id AND t.deactivated_at IS NULL AND NOT t.fired
              WHERE a.support_teacher_id = c.support_teacher_id AND a.teacher_id = ANY (c.teacher_ids))
ORDER BY c.starts_at, g.name;

-- The group lessons of a day whose teachers include one the support teacher
-- is attached to (while they work and are on), but not one they give
-- themselves: that one is among their own lessons.
-- name: AttachedLessons :many
SELECT d.group_id, g.name AS group_name, g.discipline, g.learning_type, coalesce(o.name, '')::text AS office,
       min(s.begin_time)::time AS begin_time, max(s.end_time)::time AS end_time,
       coalesce(string_agg(DISTINCT s.classroom, ', ') FILTER (WHERE s.classroom <> ''), '')::text AS classroom,
       (SELECT coalesce(array_agg(DISTINCT x ORDER BY x), '{}')
          FROM schedule_items s2, unnest(s2.teacher_ids) x
         WHERE s2.group_id = d.group_id AND s2.id = ANY (d.schedule_item_ids))::int[] AS teacher_ids,
       (SELECT count(DISTINCT e.student_client_id)
          FROM enrollments e
          JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
         WHERE e.group_id = d.group_id
           AND (e.begin_date IS NULL OR e.begin_date <= d.date)
           AND (e.end_date IS NULL OR e.end_date >= d.date)
           AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM d.date)::int - 1)) <> 0))::int AS students
FROM lesson_days d
JOIN groups g ON g.id = d.group_id AND g.removed_at IS NULL
LEFT JOIN offices o ON o.id = g.office_id
JOIN schedule_items s ON s.group_id = d.group_id AND s.id = ANY (d.schedule_item_ids)
WHERE d.date = @day::date
GROUP BY d.group_id, d.date, g.name, g.discipline, g.learning_type, o.name, d.schedule_item_ids
HAVING EXISTS (SELECT 1 FROM schedule_items s3
               JOIN support_attachments a ON a.teacher_id = ANY (s3.teacher_ids) AND a.support_teacher_id = @support_teacher_id::int
               JOIN support_teachers sp ON sp.teacher_id = a.support_teacher_id AND sp.active
               JOIN teachers t ON t.id = a.support_teacher_id AND t.deactivated_at IS NULL AND NOT t.fired
               WHERE s3.group_id = d.group_id AND s3.id = ANY (d.schedule_item_ids))
   AND NOT EXISTS (SELECT 1 FROM schedule_items s4
                   WHERE s4.group_id = d.group_id AND s4.id = ANY (d.schedule_item_ids) AND @support_teacher_id::int = ANY (s4.teacher_ids))
ORDER BY min(s.begin_time), g.name;

-- Teachers with the photo they chose, else the school's portrait.
-- name: TeacherFaces :many
SELECT t.id, coalesce(t.first_name_custom, t.first_name)::text AS first_name, coalesce(t.last_name_custom, t.last_name)::text AS last_name,
       coalesce(c.photo_id, tp.photo_id, '')::text AS photo_id
FROM teachers t
LEFT JOIN credentials c ON c.person_kind = 'teacher' AND c.person_id = t.id
LEFT JOIN teacher_portraits tp ON tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = t.id), t.id)
WHERE t.id = ANY (@ids::int[]);

-- The students of a group on a day (HolliHop's names: staff work from
-- HolliHop, spec 21.6), with their photo and the day they joined the group
-- (null: not known, taken as always); a renewed enrollment joined when the
-- first one did.
-- name: RosterOn :many
SELECT st.client_id, st.first_name, st.last_name, cr.photo_id,
       (CASE WHEN bool_or(e.begin_date IS NULL) THEN NULL ELSE min(coalesce(e.joined, e.begin_date)) END)::date AS joined
FROM enrollments e
JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
LEFT JOIN credentials cr ON cr.person_kind = 'student' AND cr.person_id = st.client_id
WHERE e.group_id = @group_id
  AND (e.begin_date IS NULL OR e.begin_date <= @day::date)
  AND (e.end_date IS NULL OR e.end_date >= @day::date)
  AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM @day::date)::int - 1)) <> 0)
GROUP BY st.client_id, st.first_name, st.last_name, cr.photo_id
ORDER BY st.last_name, st.first_name, st.client_id;

-- name: CheckMarks :many
SELECT m.*, st.first_name, st.last_name, coalesce(t.first_name_custom, t.first_name)::text AS by_first_name, coalesce(t.last_name_custom, t.last_name)::text AS by_last_name
FROM homework_marks m JOIN teachers t ON t.id = m.marked_by JOIN students st ON st.client_id = m.student_client_id
WHERE m.check_id = ANY (@ids::uuid[])
ORDER BY m.seq;

-- name: SetMark :exec
INSERT INTO homework_marks (check_id, student_client_id, done, marked_by) VALUES (@check_id, @student_client_id, @done, @marked_by)
ON CONFLICT (check_id, student_client_id) DO UPDATE
SET done = EXCLUDED.done, marked_by = EXCLUDED.marked_by, marked_at = now(),
    seq = nextval(pg_get_serial_sequence('homework_marks', 'seq'));

-- The last mark of a student of students (the check's list now).
-- name: LastMark :one
SELECT * FROM homework_marks WHERE check_id = @check_id AND student_client_id = ANY (@students::int[]) ORDER BY seq DESC LIMIT 1;

-- name: DeleteMark :execrows
DELETE FROM homework_marks WHERE check_id = @check_id AND student_client_id = @student_client_id;

-- name: FinishCheck :exec
UPDATE homework_checks SET status = 'finished', finished_at = @now WHERE id = @id;

-- Whether a teacher teaches a group now.
-- name: TeachesGroup :one
SELECT EXISTS (
    SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id
    WHERE s.group_id = @group_id AND g.removed_at IS NULL AND @teacher_id::int = ANY (s.teacher_ids)
      AND (s.end_date IS NULL OR s.end_date >= @today::date));

-- A group's checks between two days, newest first.
-- name: GroupChecks :many
SELECT c.*, g.name AS group_name, coalesce(o.name, '')::text AS office_name
FROM homework_checks c JOIN groups g ON g.id = c.group_id LEFT JOIN offices o ON o.id = g.office_id
WHERE c.group_id = @group_id AND c.day BETWEEN @from_day::date AND @to_day::date
ORDER BY c.day DESC;

-- A student's marks, newest first.
-- name: StudentMarks :many
SELECT c.id AS check_id, c.day, c.status, c.group_id, g.name AS group_name, m.done, m.marked_at,
       coalesce(t.first_name_custom, t.first_name)::text AS by_first_name, coalesce(t.last_name_custom, t.last_name)::text AS by_last_name
FROM homework_marks m
JOIN homework_checks c ON c.id = m.check_id
JOIN groups g ON g.id = c.group_id
JOIN teachers t ON t.id = m.marked_by
WHERE m.student_client_id = @student_client_id AND c.day >= @since::date AND c.status <> 'open'
ORDER BY c.day DESC, g.name;

-- Checks' teachers and room (the lesson's rooms on the schedule; '' when it
-- names none).
-- name: CheckPlaces :many
SELECT c.id, c.teacher_ids,
       coalesce((SELECT string_agg(DISTINCT s.classroom, ', ') FROM lesson_days d
                 JOIN schedule_items s ON s.group_id = d.group_id AND s.id = ANY (d.schedule_item_ids)
                 WHERE d.group_id = c.group_id AND d.date = c.day AND s.classroom <> ''), '')::text AS room
FROM homework_checks c WHERE c.id = ANY (@ids::uuid[]);

-- A student's marks in finished checks, newest first, for their parents: with
-- the day they joined the group as RosterOn has it, and nothing of who marked.
-- name: ParentChecks :many
SELECT c.id, c.day, c.ends_at, c.covers_from, c.group_id, g.name AS group_name, coalesce(o.name, '')::text AS office_name, m.done,
       (SELECT CASE WHEN bool_or(e.begin_date IS NULL) THEN NULL ELSE min(coalesce(e.joined, e.begin_date)) END
          FROM enrollments e
         WHERE e.group_id = c.group_id AND e.student_client_id = m.student_client_id
           AND (e.begin_date IS NULL OR e.begin_date <= c.day) AND (e.end_date IS NULL OR e.end_date >= c.day)
           AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM c.day)::int - 1)) <> 0))::date AS joined
FROM homework_marks m
JOIN homework_checks c ON c.id = m.check_id
JOIN groups g ON g.id = c.group_id
LEFT JOIN offices o ON o.id = g.office_id
WHERE m.student_client_id = @student_client_id AND c.day >= @since::date AND c.status = 'finished'
ORDER BY c.day DESC, c.starts_at DESC, c.id;

-- A child's lessons between two days, for their parents' diary (12.6): the
-- lesson days they were on the group's list for, and every lesson the
-- attendance (the app's or HolliHop's) or a finished homework check names them
-- in. With what decides the state (diary.go): the attendance as Sight has it;
-- HolliHop's own mark of a day that is over (its pass: absent) and what became
-- of the app's write there; the check's mark. The day's places on the schedule are lists, by time.
-- name: ChildLessons :many
WITH days AS (
    SELECT d.group_id, d.date FROM lesson_days d
    JOIN enrollments e ON e.group_id = d.group_id AND e.student_client_id = @student
    WHERE d.date BETWEEN @from_day::date AND @to_day::date
      AND (e.begin_date IS NULL OR least(e.joined, e.begin_date) <= d.date) AND (e.end_date IS NULL OR e.end_date >= d.date)
      AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM d.date)::int - 1)) <> 0)
    UNION
    SELECT r.group_id, r.date FROM attendance_records r
    WHERE r.student_client_id = @student AND r.date BETWEEN @from_day::date AND @to_day::date AND r.date < @today::date
    UNION
    SELECT se.group_id, se.date FROM attendance_marks m JOIN attendance_sessions se ON se.id = m.session_id
    WHERE m.student_client_id = @student AND se.date BETWEEN @from_day::date AND @to_day::date AND m.state <> 'pending'
    UNION
    SELECT c.group_id, c.day FROM homework_marks m JOIN homework_checks c ON c.id = m.check_id
    WHERE m.student_client_id = @student AND c.day BETWEEN @from_day::date AND @to_day::date AND c.status = 'finished'
)
SELECT d.group_id::int AS group_id, g.name AS group_name, d.date::date AS date,
       coalesce(pl.begins, '{}')::time[] AS begins, coalesce(pl.ends, '{}')::time[] AS ends, coalesce(pl.rooms, '{}')::text[] AS rooms,
       (se.id IS NOT NULL)::bool AS held, se.starts_at, se.ends_at,
       coalesce(m.state, '')::text AS state, coalesce(m.source IN ('teacher', 'admin'), false)::bool AS by_hand,
       (se.finished_at IS NOT NULL)::bool AS finished, coalesce(se.finished_by = 'auto', false)::bool AS by_itself,
       greatest(se.ends_at, se.finished_at, x.marks_at)::timestamptz AS since, coalesce(x.there, 0)::int AS there, coalesce(x.absent, 0)::int AS absent,
       r.pass, coalesce(w.status, '')::text AS written, hm.done, c.ends_at AS check_ends_at
FROM days d
JOIN groups g ON g.id = d.group_id
LEFT JOIN LATERAL (SELECT array_agg(s.begin_time ORDER BY s.begin_time, s.id) AS begins, array_agg(s.end_time ORDER BY s.begin_time, s.id) AS ends,
                          array_agg(s.classroom ORDER BY s.begin_time, s.id) AS rooms
                   FROM lesson_days ld JOIN schedule_items s ON s.group_id = ld.group_id AND s.id = ANY (ld.schedule_item_ids)
                   WHERE ld.group_id = d.group_id AND ld.date = d.date) pl ON true
LEFT JOIN attendance_sessions se ON se.group_id = d.group_id AND se.date = d.date
LEFT JOIN attendance_marks m ON m.session_id = se.id AND m.student_client_id = @student
LEFT JOIN LATERAL (SELECT max(y.updated_at) AS marks_at,
                          count(*) FILTER (WHERE y.state IN ('present', 'late')) AS there,
                          count(*) FILTER (WHERE y.state = 'absent') AS absent
                   FROM attendance_marks y WHERE y.session_id = se.id) x ON true
LEFT JOIN attendance_records r ON r.group_id = d.group_id AND r.student_client_id = @student AND r.date = d.date AND r.date < @today::date
LEFT JOIN LATERAL (SELECT o.status FROM hollihop_outbox o WHERE o.session_id = se.id AND o.student_client_id = @student ORDER BY o.id DESC LIMIT 1) w ON true
LEFT JOIN homework_checks c ON c.group_id = d.group_id AND c.day = d.date AND c.status = 'finished'
LEFT JOIN homework_marks hm ON hm.check_id = c.id AND hm.student_client_id = @student
WHERE g.removed_at IS NULL OR d.date < @today::date
ORDER BY d.date, pl.begins[1] NULLS LAST, g.name, d.group_id;

-- The months a child has a lesson in, from a day to today, newest first.
-- name: ChildMonths :many
SELECT DISTINCT date_trunc('month', x.date)::date AS month FROM (
    SELECT d.date FROM lesson_days d JOIN enrollments e ON e.group_id = d.group_id AND e.student_client_id = @student
    WHERE d.date BETWEEN @from_day::date AND @today::date
      AND (e.begin_date IS NULL OR least(e.joined, e.begin_date) <= d.date) AND (e.end_date IS NULL OR e.end_date >= d.date)
      AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM d.date)::int - 1)) <> 0)
    UNION SELECT r.date FROM attendance_records r WHERE r.student_client_id = @student AND r.date BETWEEN @from_day::date AND @today::date
    UNION SELECT se.date FROM attendance_marks m JOIN attendance_sessions se ON se.id = m.session_id
    WHERE m.student_client_id = @student AND m.state <> 'pending' AND se.date BETWEEN @from_day::date AND @today::date) x
ORDER BY month DESC;

-- The admin panel's checks of a day in the admin's branches.
-- name: AdminChecks :many
SELECT c.*, g.name AS group_name, coalesce(g.office_id, 0)::int AS office_id, coalesce(o.name, '')::text AS office_name,
       coalesce(t.first_name_custom, t.first_name)::text AS support_first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS support_last_name
FROM homework_checks c
JOIN groups g ON g.id = c.group_id
LEFT JOIN offices o ON o.id = g.office_id
JOIN teachers t ON t.id = c.support_teacher_id
WHERE c.day = @day::date AND c.group_id > 0 AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND (sqlc.narg('office_id')::int IS NULL OR g.office_id = sqlc.narg('office_id'))
ORDER BY c.starts_at, g.name;

-- Parent alerts (43.4) -------------------------------------------------------------

-- A student's parents' numbers, each with how many active students have it.
-- name: ParentPhones :many
SELECT p.phone,
       (SELECT count(*) FROM parent_contacts x JOIN students s ON s.client_id = x.student_client_id AND s.deactivated_at IS NULL
        WHERE x.phone = p.phone)::int AS students
FROM parent_contacts p WHERE p.student_client_id = @student_client_id ORDER BY p.position, p.phone;

-- name: LinkedChats :many
SELECT chat_id FROM parent_bot_chats WHERE phone = ANY (@phones::text[]) AND linked_at IS NOT NULL ORDER BY chat_id;

-- An alert of a check (kind homework) or of a lesson's attendance (absence).
-- name: InsertAlert :exec
INSERT INTO homework_alerts (kind, check_id, session_id, student_client_id, channel, target, status, error, sent_at, next_at)
VALUES (@kind, @check_id, @session_id, @student_client_id, @channel, @target, @status, @error, sqlc.narg('sent_at'), @next_at)
ON CONFLICT DO NOTHING;

-- Students marked not done whose parents wait to be told.
-- name: InsertWait :exec
INSERT INTO homework_waits (check_id, student_client_id) VALUES (@check_id, @student_client_id) ON CONFLICT DO NOTHING;

-- The checks with a student who needn't wait any more (of one check alone with
-- check_id): the attendance says whether they were there or is finished, it
-- never came (the lesson ended before never), or the check was finished too
-- long ago.
-- name: ChecksToTell :many
SELECT DISTINCT w.check_id
FROM homework_waits w JOIN homework_checks c ON c.id = w.check_id
LEFT JOIN attendance_sessions se ON se.group_id = c.group_id AND se.date = c.day
LEFT JOIN attendance_marks m ON m.session_id = se.id AND m.student_client_id = w.student_client_id
WHERE se.finished_at IS NOT NULL OR m.state <> 'pending' OR c.ends_at <= @never::timestamptz OR c.finished_at <= @too_old::timestamptz;

-- A check's students who wait, taken by one worker.
-- name: LockWaits :many
SELECT w.student_client_id, c.group_id, c.day, c.ends_at, c.finished_at, g.name AS group_name,
       still_in_group(w.student_client_id, c.group_id, c.day, @today::date)::bool AS in_group
FROM homework_waits w JOIN homework_checks c ON c.id = w.check_id JOIN groups g ON g.id = c.group_id
WHERE w.check_id = @check_id
ORDER BY w.student_client_id
FOR UPDATE OF w SKIP LOCKED;

-- What a lesson's attendance says of a student (presence.go decides): their
-- mark ('' when they have none), whether anybody set it, whether the
-- attendance is finished and by itself, since when the marks are as they are,
-- and how many are there and absent. No row: no attendance.
-- name: Sight :one
SELECT coalesce(m.state, '')::text AS state, coalesce(m.source IN ('teacher', 'admin'), false)::bool AS by_hand,
       (s.finished_at IS NOT NULL)::bool AS finished, coalesce(s.finished_by = 'auto', false)::bool AS by_itself,
       greatest(s.ends_at, s.finished_at, x.marks_at)::timestamptz AS since, x.there::int AS there, x.absent::int AS absent
FROM attendance_sessions s
JOIN LATERAL (SELECT max(y.updated_at) AS marks_at,
                     count(*) FILTER (WHERE y.state IN ('present', 'late')) AS there,
                     count(*) FILTER (WHERE y.state = 'absent') AS absent
              FROM attendance_marks y WHERE y.session_id = s.id) x ON true
LEFT JOIN attendance_marks m ON m.session_id = s.id AND m.student_client_id = @student_client_id
WHERE s.group_id = @group_id AND s.date = @day;

-- name: DeleteWait :exec
DELETE FROM homework_waits WHERE check_id = @check_id AND student_client_id = @student_client_id;

-- An alert claimed whose worker never told how it ended (stopped mid-send):
-- it may have arrived, so it isn't sent again.
-- name: LoseAlerts :execrows
UPDATE homework_alerts SET status = 'unknown', to_report = true, error = 'the worker stopped while sending: it may have arrived'
WHERE status = 'sending' AND next_at <= @now::timestamptz;

-- Alerts of checks finished, or of lessons ended, too long ago are not sent
-- any more: failed when they were refused until then, else skipped.
-- name: ExpireAlerts :execrows
UPDATE homework_alerts a
SET status = CASE WHEN a.tries > 0 THEN 'failed' ELSE 'skipped' END, to_report = a.tries > 0,
    error = @error::text || CASE WHEN a.tries > 0 THEN '; refused until then: ' || a.error ELSE '' END
WHERE a.status = 'pending'
  AND coalesce((SELECT c.finished_at FROM homework_checks c WHERE c.id = a.check_id),
               (SELECT se.ends_at FROM attendance_sessions se WHERE se.id = a.session_id)) <= @before::timestamptz;

-- The next alert due, claimed until lease (another worker skips it). still:
-- the number is still a parent's of the student (or the chat still linked
-- with one), the student still active, the number not on too many students.
-- attendance: what the lesson's attendance says of the student now ('' when
-- nothing). in_group: they haven't left the group. An absence waits while the
-- lesson's marks are being corrected (one changed after quiet).
-- name: ClaimAlert :one
UPDATE homework_alerts a
SET status = 'sending', next_at = @lease::timestamptz, tries = a.tries + 1
FROM (SELECT x.id, coalesce(c.group_id, se.group_id) AS group_id, coalesce(c.day, se.date) AS day, coalesce(c.ends_at, se.ends_at) AS ends_at
      FROM homework_alerts x
      LEFT JOIN homework_checks c ON c.id = x.check_id
      LEFT JOIN attendance_sessions se ON se.id = x.session_id
      WHERE x.status = 'pending' AND x.next_at <= @now::timestamptz
        AND NOT EXISTS (SELECT 1 FROM attendance_marks q WHERE q.session_id = x.session_id AND q.updated_at > @quiet::timestamptz)
      ORDER BY x.next_at, x.id LIMIT 1 FOR UPDATE OF x SKIP LOCKED) l,
     groups g, students s
WHERE a.id = l.id AND g.id = l.group_id AND s.client_id = a.student_client_id
RETURNING a.id, a.kind, a.channel, a.target, a.tries, a.student_client_id, s.first_name, l.group_id::int AS group_id, g.name AS group_name, l.day::date AS day, l.ends_at::timestamptz AS ends_at,
          still_in_group(a.student_client_id, l.group_id, l.day, @today::date)::bool AS in_group,
          coalesce((SELECT m.state FROM attendance_sessions ses JOIN attendance_marks m ON m.session_id = ses.id
                    WHERE ses.group_id = l.group_id AND ses.date = l.day AND m.student_client_id = a.student_client_id AND m.state <> 'pending'), '')::text AS attendance,
          coalesce((SELECT b.lang FROM parent_bot_chats b WHERE a.channel = 'telegram' AND b.chat_id::text = a.target), 'uz')::text AS lang,
          (s.deactivated_at IS NULL AND EXISTS (
              SELECT 1 FROM parent_contacts p
              WHERE p.student_client_id = a.student_client_id
                AND (SELECT count(*) FROM parent_contacts y JOIN students ys ON ys.client_id = y.student_client_id AND ys.deactivated_at IS NULL
                     WHERE y.phone = p.phone) <= @max_students::int
                AND CASE WHEN a.channel = 'telegram'
                         THEN EXISTS (SELECT 1 FROM parent_bot_chats b WHERE b.chat_id::text = a.target AND b.phone = p.phone AND b.linked_at IS NOT NULL)
                         ELSE p.phone = a.target END))::bool AS still;

-- name: AlertSent :exec
UPDATE homework_alerts SET status = 'sent', sent_at = @now::timestamptz, error = '' WHERE id = @id;

-- name: AlertRetry :exec
UPDATE homework_alerts SET status = 'pending', error = @error, next_at = @next_at WHERE id = @id;

-- An alert claimed too early: not a try.
-- name: AlertPostponed :exec
UPDATE homework_alerts SET status = 'pending', tries = tries - 1, next_at = @next_at WHERE id = @id;

-- How an alert that wasn't sent ended: failed, skipped or unknown.
-- name: AlertEnded :exec
UPDATE homework_alerts SET status = @status, error = @error, to_report = @status::text IN ('failed', 'unknown') WHERE id = @id;

-- The admins' chat is told of failures by one worker at a time: no row while
-- another does, or when it was told after not_after.
-- name: LockReport :one
SELECT told_at FROM homework_alert_reports WHERE told_at <= @not_after::timestamptz FOR UPDATE SKIP LOCKED;

-- name: AlertsToReport :many
SELECT id, kind, channel, status, error FROM homework_alerts WHERE to_report AND student_client_id NOT BETWEEN -999999 AND -1 ORDER BY id;

-- name: AlertsReported :exec
UPDATE homework_alerts SET to_report = false WHERE id = ANY (@ids::bigint[]);

-- name: SetReported :exec
UPDATE homework_alert_reports SET told_at = @now::timestamptz;

-- name: UnlinkChat :exec
DELETE FROM parent_bot_chats WHERE chat_id = @chat_id;

-- A check's alerts by status.
-- name: CheckAlertCounts :many
SELECT channel, status, count(*)::int AS n FROM homework_alerts WHERE check_id = @check_id GROUP BY channel, status ORDER BY channel, status;

-- The admin panel's alert log of a day (the lessons' day) in the admin's branches.
-- name: AdminAlerts :many
SELECT a.id, a.kind, a.check_id, a.session_id, a.student_client_id, a.channel, a.target, a.status, a.tries, a.error, a.created_at, a.sent_at,
       s.first_name, s.last_name, coalesce(c.day, se.date)::date AS day, g.id AS group_id, g.name AS group_name,
       coalesce(g.office_id, 0)::int AS office_id, coalesce(o.name, '')::text AS office_name
FROM homework_alerts a
LEFT JOIN homework_checks c ON c.id = a.check_id
LEFT JOIN attendance_sessions se ON se.id = a.session_id
JOIN groups g ON g.id = coalesce(c.group_id, se.group_id)
LEFT JOIN offices o ON o.id = g.office_id
JOIN students s ON s.client_id = a.student_client_id
WHERE coalesce(c.day, se.date) = @day::date AND g.id > 0 AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND (sqlc.narg('office_id')::int IS NULL OR g.office_id = sqlc.narg('office_id'))
ORDER BY g.name, s.last_name, s.first_name, a.kind, a.channel, a.id;

-- Absences (43.4) --------------------------------------------------------------------

-- A channel found on keeps the time it was first found so.
-- name: AbsenceChannelOn :one
INSERT INTO absence_channels (channel, on_since) VALUES (@channel, @now::timestamptz)
ON CONFLICT (channel) DO UPDATE SET on_since = absence_channels.on_since
RETURNING on_since;

-- name: AbsenceChannelOff :exec
DELETE FROM absence_channels WHERE channel = @channel;

-- Lessons that ended, whose attendance was finished and whose marks last
-- changed long enough ago (before), whose absences weren't told yet, nor held
-- back with the marks as they are.
-- name: AbsenceLessons :many
SELECT s.id, s.group_id, s.date, s.ends_at, (s.finished_by = 'auto')::bool AS by_itself, g.name AS group_name,
       m.marks_at::timestamptz AS marks_at, m.there::int AS there, m.absent::int AS absent, m.unmarked::int AS unmarked
FROM attendance_sessions s JOIN groups g ON g.id = s.group_id
JOIN LATERAL (SELECT coalesce(max(x.updated_at), '-infinity') AS marks_at,
                     count(*) FILTER (WHERE x.state IN ('present', 'late')) AS there,
                     count(*) FILTER (WHERE x.state = 'absent') AS absent,
                     count(*) FILTER (WHERE x.state = 'absent' AND x.source IS DISTINCT FROM 'teacher' AND x.source IS DISTINCT FROM 'admin') AS unmarked
              FROM attendance_marks x WHERE x.session_id = s.id) m ON true
WHERE s.group_id > 0 AND s.finished_at IS NOT NULL
  AND greatest(s.ends_at, s.finished_at, m.marks_at) <= @before::timestamptz AND s.ends_at > @ended_after::timestamptz
  AND NOT EXISTS (SELECT 1 FROM absence_lessons l WHERE l.session_id = s.id)
  AND NOT EXISTS (SELECT 1 FROM absence_held h WHERE h.session_id = s.id AND h.marks_at = m.marks_at)
ORDER BY s.ends_at, s.id;

-- name: HoldAbsences :exec
INSERT INTO absence_held (session_id, marks_at, why) VALUES (@session_id, @marks_at, @why)
ON CONFLICT (session_id) DO UPDATE SET marks_at = EXCLUDED.marks_at, why = EXCLUDED.why;

-- The log's lines of students held back until now (before HoldAbsences).
-- name: ClearHeld :exec
DELETE FROM homework_alerts a USING absence_held h
WHERE a.session_id = @session_id AND h.session_id = a.session_id AND a.status = 'skipped' AND a.error = h.why;

-- 0 rows: another worker told it.
-- name: TakeAbsenceLesson :execrows
INSERT INTO absence_lessons (session_id, told_at) VALUES (@session_id, @now::timestamptz) ON CONFLICT DO NOTHING;

-- A lesson's absent students not told about yet (some may have been while the
-- others were held back). by_hand: a teacher or an admin marked them.
-- name: AbsentStudents :many
SELECT m.student_client_id, coalesce(m.source IN ('teacher', 'admin'), false)::bool AS by_hand
FROM attendance_marks m JOIN attendance_sessions se ON se.id = m.session_id
WHERE m.session_id = @session_id AND m.state = 'absent' AND still_in_group(m.student_client_id, se.group_id, se.date, @today::date)
  AND NOT EXISTS (SELECT 1 FROM homework_alerts a WHERE a.session_id = m.session_id AND a.student_client_id = m.student_client_id)
ORDER BY m.student_client_id
FOR SHARE OF m;
