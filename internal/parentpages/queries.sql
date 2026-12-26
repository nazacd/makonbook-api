-- The parents' pages (spec 12.6): what the other features don't already answer.

-- The groups a child is in now (a renewal that begins later is the same stay:
-- joined), with the weekdays they go on (0: all) for whose teachers are theirs.
-- name: ChildGroups :many
SELECT g.id, g.name, (CASE WHEN bool_or(e.weekdays = 0) THEN 0 ELSE bit_or(e.weekdays) END)::int AS weekdays
FROM enrollments e JOIN groups g ON g.id = e.group_id AND g.removed_at IS NULL
WHERE e.student_client_id = @student AND (e.end_date IS NULL OR e.end_date >= @today::date)
  AND (e.begin_date IS NULL OR least(e.joined, e.begin_date) <= @today::date)
GROUP BY g.id, g.name
ORDER BY g.name, g.id;

-- These groups' schedule from today on, with its teachers.
-- name: GroupSlots :many
SELECT group_id, begin_date, end_date, weekdays, teacher_ids
FROM schedule_items
WHERE group_id = ANY (@group_ids::int[]) AND (end_date IS NULL OR end_date >= @today::date) AND cardinality(teacher_ids) > 0
ORDER BY group_id, begin_date NULLS FIRST, id;

-- Who taught these groups' lessons of the last weeks, as the schedule had them
-- on their own days (the weekly ratings' worker writes it, spec 29.12), else as
-- who took the attendance; newest first.
-- name: LessonsTaught :many
SELECT x.group_id, x.day, x.teacher_ids::int[] AS teacher_ids FROM (
    SELECT group_id, day, teacher_ids FROM week_lesson_teachers WHERE cardinality(teacher_ids) > 0
    UNION ALL
    SELECT s.group_id, s.date, ARRAY[s.teacher_id] FROM attendance_sessions s
    WHERE NOT EXISTS (SELECT 1 FROM week_lesson_teachers w WHERE w.group_id = s.group_id AND w.day = s.date AND cardinality(w.teacher_ids) > 0)) x
WHERE x.group_id = ANY (@group_ids::int[]) AND x.day BETWEEN @since::date AND @today::date
ORDER BY x.group_id, x.day DESC;

-- The support teachers who serve these teachers now: a name and the school's
-- portrait, never a number.
-- name: SupportOf :many
SELECT a.teacher_id, st.teacher_id AS support_id, t.first_name, t.last_name, coalesce(p.photo_id, '')::text AS photo_id
FROM support_attachments a
JOIN support_teachers st ON st.teacher_id = a.support_teacher_id AND st.active
JOIN teachers t ON t.id = st.teacher_id AND t.deactivated_at IS NULL AND NOT t.fired
LEFT JOIN teacher_portraits p
       ON p.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = t.id), t.id)
WHERE a.teacher_id = ANY (@teacher_ids::int[])
ORDER BY t.first_name, t.last_name, st.teacher_id;
