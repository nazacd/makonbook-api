-- The teachers' rating (spec 29).

-- Whether a teacher teaches a group now or later (as assignments' TeachesGroup).
-- name: TeachesGroup :one
SELECT EXISTS (
    SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id
    WHERE s.group_id = @group_id AND g.removed_at IS NULL AND @teacher_id::int = ANY (s.teacher_ids)
      AND (s.end_date IS NULL OR s.end_date >= @today::date));

-- name: GetGroup :one
SELECT id, name FROM groups WHERE id = @id AND removed_at IS NULL;

-- The students enrolled in the group now, by name.
-- name: Roster :many
SELECT DISTINCT st.client_id, st.first_name, st.last_name
FROM enrollments e JOIN students st ON st.client_id = e.student_client_id
WHERE e.group_id = @group_id AND st.deactivated_at IS NULL
  AND (e.begin_date IS NULL OR e.begin_date <= @today::date)
  AND (e.end_date IS NULL OR e.end_date >= @today::date)
ORDER BY st.last_name, st.first_name, st.client_id;

-- The group's lesson slots: which weekdays, and between which dates.
-- name: Slots :many
SELECT begin_date, end_date, weekdays FROM schedule_items WHERE group_id = @group_id;

-- The ratings of a group's lesson, with who saved each.
-- name: DayRatings :many
SELECT r.student_client_id, r.homework, r.progress, r.activity, r.attendance, r.behavior, r.comment, r.updated_at,
       t.first_name AS teacher_first, t.last_name AS teacher_last
FROM lesson_ratings r JOIN teachers t ON t.id = r.teacher_id
WHERE r.group_id = @group_id AND r.lesson_date = @lesson_date;

-- What the app's attendance says about that lesson, to suggest a score from.
-- name: DayAttendance :many
SELECT m.student_client_id, m.state
FROM attendance_sessions s JOIN attendance_marks m ON m.session_id = s.id
WHERE s.group_id = @group_id AND s.date = @lesson_date;

-- The days a group was rated on, with how many students.
-- name: RatedDays :many
SELECT lesson_date, count(*)::int AS students FROM lesson_ratings
WHERE group_id = @group_id AND lesson_date >= @since::date AND lesson_date < @until::date
GROUP BY lesson_date ORDER BY lesson_date;

-- Saves a rating; created says whether it is new.
-- name: UpsertRating :one
INSERT INTO lesson_ratings (group_id, student_client_id, lesson_date, teacher_id, homework, progress, activity, attendance, behavior, comment)
VALUES (@group_id, @student_client_id, @lesson_date, @teacher_id, @homework, @progress, @activity, @attendance, @behavior, @comment)
ON CONFLICT (group_id, student_client_id, lesson_date) DO UPDATE
    SET teacher_id = EXCLUDED.teacher_id, homework = EXCLUDED.homework, progress = EXCLUDED.progress, activity = EXCLUDED.activity,
        attendance = EXCLUDED.attendance, behavior = EXCLUDED.behavior, comment = EXCLUDED.comment, updated_at = now()
RETURNING (xmax = 0)::bool AS created;

-- name: DeleteRating :execrows
DELETE FROM lesson_ratings WHERE group_id = @group_id AND student_client_id = @student_client_id AND lesson_date = @lesson_date;

-- Every rating of active students in a span of dates, oldest first: what the
-- month's streams and the board are computed from.
-- name: SpanRatings :many
SELECT r.id, r.student_client_id, st.first_name, st.last_name, r.group_id, g.name AS group_name, r.lesson_date,
       r.homework, r.progress, r.activity, r.attendance, r.behavior
FROM lesson_ratings r
JOIN students st ON st.client_id = r.student_client_id
JOIN groups g ON g.id = r.group_id
WHERE r.lesson_date >= @since::date AND r.lesson_date < @until::date AND st.deactivated_at IS NULL
ORDER BY r.lesson_date, r.id;

-- A student's ratings in a span, newest first, with the group and the teacher.
-- name: StudentHistory :many
SELECT r.id, r.lesson_date, r.group_id, g.name AS group_name, t.first_name AS teacher_first, t.last_name AS teacher_last,
       r.homework, r.progress, r.activity, r.attendance, r.behavior, r.comment
FROM lesson_ratings r JOIN groups g ON g.id = r.group_id JOIN teachers t ON t.id = r.teacher_id
WHERE r.student_client_id = @student AND r.lesson_date >= @since::date AND r.lesson_date < @until::date
ORDER BY r.lesson_date DESC, r.id DESC;

-- The months a student has ratings in, newest first.
-- name: StudentMonths :many
SELECT DISTINCT date_trunc('month', lesson_date)::date AS month FROM lesson_ratings
WHERE student_client_id = @student ORDER BY month DESC LIMIT 24;

-- name: InsertNotification :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
VALUES ('student', @person_id, 'rating', @title, @body, '/rating');
