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

-- The group's lesson slots: which weekdays, between which dates, with whom.
-- name: Slots :many
SELECT begin_date, end_date, weekdays, teacher_ids FROM schedule_items WHERE group_id = @group_id;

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

-- name: NotifyTeacher :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
VALUES ('teacher', @person_id, 'rating', @title, @body, '/rating');

-- Operations (spec 29.6 on) ----------------------------------------------------

-- name: Settings :one
SELECT alpha, min_ratings, min_groups, top, edit_days, required_per_week, fine_uzs, reminder_hour, updated_by, updated_at
FROM rating_settings;

-- name: SaveSettings :exec
UPDATE rating_settings SET alpha = @alpha, min_ratings = @min_ratings, min_groups = @min_groups, top = @top, edit_days = @edit_days,
    required_per_week = @required_per_week, fine_uzs = @fine_uzs, reminder_hour = @reminder_hour, updated_by = @updated_by, updated_at = now();

-- Students kept off the board.
-- name: HiddenIDs :many
SELECT student_client_id FROM rating_hidden;

-- Changes to a group's lesson days in a span of dates.
-- name: Exceptions :many
SELECT date, action, reason, created_by FROM rating_exceptions
WHERE group_id = @group_id AND date >= @since::date AND date <= @until::date ORDER BY date;

-- name: IsRequired :one
SELECT COALESCE((SELECT required FROM rating_groups WHERE group_id = @group_id), false)::bool;

-- The groups whose lessons must be rated.
-- name: RequiredGroups :many
SELECT g.id FROM rating_groups rg JOIN groups g ON g.id = rg.group_id
WHERE rg.required AND g.removed_at IS NULL ORDER BY g.id;

-- Who a lesson's rating is due for: enrolled before that day and still in.
-- name: DueStudents :many
SELECT DISTINCT st.client_id
FROM enrollments e JOIN students st ON st.client_id = e.student_client_id
WHERE e.group_id = @group_id AND st.deactivated_at IS NULL
  AND (e.begin_date IS NULL OR e.begin_date < @day::date)
  AND (e.end_date IS NULL OR e.end_date >= @day::date)
ORDER BY st.client_id;

-- The teachers among these who can still sign in.
-- name: ActiveTeachers :many
SELECT id FROM teachers WHERE id = ANY (@ids::int[]) AND deactivated_at IS NULL ORDER BY id;

-- name: InsertObligations :execrows
INSERT INTO rating_obligations (group_id, student_client_id, lesson_date, teacher_ids)
SELECT @group_id, s, @lesson_date, @teacher_ids::int[] FROM unnest(@students::int[]) AS s
ON CONFLICT DO NOTHING;

-- The students a lesson's rating is due for.
-- name: DayObligations :many
SELECT student_client_id FROM rating_obligations WHERE group_id = @group_id AND lesson_date = @lesson_date;

-- Every due rating of a closed lesson that wasn't given becomes a fine, once.
-- A lesson cancelled before then is not billed.
-- name: SettleMissed :execrows
INSERT INTO rating_penalties (obligation_id, amount_uzs)
SELECT o.id, @amount_uzs::int FROM rating_obligations o
WHERE o.lesson_date < @closed_before::date
  AND NOT EXISTS (SELECT 1 FROM rating_penalties p WHERE p.obligation_id = o.id)
  AND NOT EXISTS (SELECT 1 FROM rating_exceptions e WHERE e.group_id = o.group_id AND e.date = o.lesson_date AND e.action = 'cancelled')
  AND NOT EXISTS (SELECT 1 FROM lesson_ratings r WHERE r.group_id = o.group_id AND r.student_client_id = o.student_client_id AND r.lesson_date = o.lesson_date)
ON CONFLICT DO NOTHING;

-- Closed lesson dates the admins haven't had their summary of.
-- name: UnreportedDays :many
SELECT o.lesson_date,
       count(*)::int AS expected,
       (count(*) FILTER (WHERE EXISTS (SELECT 1 FROM lesson_ratings r WHERE r.group_id = o.group_id AND r.student_client_id = o.student_client_id AND r.lesson_date = o.lesson_date)))::int AS completed,
       (count(*) FILTER (WHERE EXISTS (SELECT 1 FROM rating_penalties p WHERE p.obligation_id = o.id)))::int AS missed
FROM rating_obligations o
WHERE o.lesson_date < @closed_before::date AND o.lesson_date >= @since::date
  AND NOT EXISTS (SELECT 1 FROM rating_exceptions e WHERE e.group_id = o.group_id AND e.date = o.lesson_date AND e.action = 'cancelled')
  AND NOT EXISTS (SELECT 1 FROM rating_daily_reports d WHERE d.date = o.lesson_date)
GROUP BY o.lesson_date ORDER BY o.lesson_date;

-- name: InsertDailyReport :execrows
INSERT INTO rating_daily_reports (date, expected, completed, missed) VALUES (@date, @expected, @completed, @missed)
ON CONFLICT DO NOTHING;

-- Teachers with ratings still due today and no reminder yet.
-- name: PendingToday :many
SELECT t.id AS teacher_id, count(*)::int AS pending
FROM rating_obligations o
JOIN teachers t ON t.id = ANY (o.teacher_ids) AND t.deactivated_at IS NULL
WHERE o.lesson_date = @day::date
  AND NOT EXISTS (SELECT 1 FROM lesson_ratings r WHERE r.group_id = o.group_id AND r.student_client_id = o.student_client_id AND r.lesson_date = o.lesson_date)
  AND NOT EXISTS (SELECT 1 FROM rating_exceptions e WHERE e.group_id = o.group_id AND e.date = o.lesson_date AND e.action = 'cancelled')
  AND NOT EXISTS (SELECT 1 FROM rating_reminders m WHERE m.teacher_id = t.id AND m.date = o.lesson_date)
GROUP BY t.id ORDER BY t.id;

-- name: InsertReminder :execrows
INSERT INTO rating_reminders (teacher_id, date, pending) VALUES (@teacher_id, @date, @pending)
ON CONFLICT DO NOTHING;

-- A teacher's fines in a span, newest first. sharers: how many teachers that
-- lesson had, between whom the fine is split.
-- name: TeacherPenalties :many
SELECT p.id, p.amount_uzs, p.status, o.lesson_date, o.group_id, g.name AS group_name, st.first_name, st.last_name,
       cardinality(o.teacher_ids)::int AS sharers
FROM rating_penalties p
JOIN rating_obligations o ON o.id = p.obligation_id
JOIN groups g ON g.id = o.group_id
JOIN students st ON st.client_id = o.student_client_id
WHERE @teacher_id::int = ANY (o.teacher_ids) AND o.lesson_date >= @since::date AND o.lesson_date < @until::date
ORDER BY o.lesson_date DESC, g.name, st.last_name, st.first_name;

-- For the admins ---------------------------------------------------------------

-- The groups of the admin's branches that have lessons now or later.
-- name: AdminGroups :many
SELECT g.id, g.name, COALESCE(o.name, '') AS office, COALESCE(rg.required, false)::bool AS required,
       COALESCE(rg.updated_by, '') AS updated_by
FROM groups g
LEFT JOIN offices o ON o.id = g.office_id
LEFT JOIN rating_groups rg ON rg.group_id = g.id
WHERE g.removed_at IS NULL AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND EXISTS (SELECT 1 FROM schedule_items s WHERE s.group_id = g.id AND (s.end_date IS NULL OR s.end_date >= @today::date))
ORDER BY office, g.name, g.id;

-- name: AdminSlots :many
SELECT s.group_id, s.begin_date, s.end_date, s.weekdays, s.teacher_ids
FROM schedule_items s JOIN groups g ON g.id = s.group_id
WHERE g.removed_at IS NULL AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND (s.end_date IS NULL OR s.end_date >= @today::date);

-- name: AdminExceptions :many
SELECT e.group_id, e.date, e.action, e.reason, e.created_by
FROM rating_exceptions e JOIN groups g ON g.id = e.group_id
WHERE (@all_offices::bool OR g.office_id = ANY (@office_ids::int[])) AND e.date >= @since::date
ORDER BY e.date;

-- name: TeacherNames :many
SELECT id, first_name, last_name FROM teachers WHERE id = ANY (@ids::int[]);

-- Whether a group is one the admin may change.
-- name: GroupInScope :one
SELECT EXISTS (SELECT 1 FROM groups g WHERE g.id = @id AND g.removed_at IS NULL
    AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[])))::bool;

-- name: SetRequired :exec
INSERT INTO rating_groups (group_id, required, updated_by) VALUES (@group_id, @required, @updated_by)
ON CONFLICT (group_id) DO UPDATE SET required = EXCLUDED.required, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: SetException :exec
INSERT INTO rating_exceptions (group_id, date, action, reason, created_by) VALUES (@group_id, @date, @action, @reason, @created_by)
ON CONFLICT (group_id, date) DO UPDATE SET action = EXCLUDED.action, reason = EXCLUDED.reason, created_by = EXCLUDED.created_by, created_at = now();

-- name: DeleteException :execrows
DELETE FROM rating_exceptions WHERE group_id = @group_id AND date = @date;

-- A month's due ratings by day, in the admin's branches.
-- name: AdminDays :many
SELECT o.lesson_date,
       count(*)::int AS expected,
       (count(*) FILTER (WHERE EXISTS (SELECT 1 FROM lesson_ratings r WHERE r.group_id = o.group_id AND r.student_client_id = o.student_client_id AND r.lesson_date = o.lesson_date)))::int AS completed,
       (count(*) FILTER (WHERE EXISTS (SELECT 1 FROM rating_penalties p WHERE p.obligation_id = o.id)))::int AS missed
FROM rating_obligations o JOIN groups g ON g.id = o.group_id
WHERE o.lesson_date >= @since::date AND o.lesson_date < @until::date
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND NOT EXISTS (SELECT 1 FROM rating_exceptions e WHERE e.group_id = o.group_id AND e.date = o.lesson_date AND e.action = 'cancelled')
GROUP BY o.lesson_date ORDER BY o.lesson_date DESC;

-- A month's fines, in the admin's branches.
-- name: AdminPenalties :many
SELECT p.id, p.amount_uzs, p.status, p.created_at, p.reviewed_by, p.reviewed_at, p.review_note,
       o.lesson_date, o.group_id, g.name AS group_name, COALESCE(f.name, '') AS office,
       o.student_client_id, st.first_name, st.last_name, o.teacher_ids
FROM rating_penalties p
JOIN rating_obligations o ON o.id = p.obligation_id
JOIN groups g ON g.id = o.group_id
LEFT JOIN offices f ON f.id = g.office_id
JOIN students st ON st.client_id = o.student_client_id
WHERE o.lesson_date >= @since::date AND o.lesson_date < @until::date
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
ORDER BY o.lesson_date DESC, g.name, st.last_name, st.first_name, p.id;

-- Waives a fine, or opens it again; only one of the admin's branches.
-- name: ReviewPenalty :execrows
UPDATE rating_penalties p SET status = @status, reviewed_by = @reviewed_by, reviewed_at = now(), review_note = @review_note
FROM rating_obligations o JOIN groups g ON g.id = o.group_id
WHERE p.id = @id AND o.id = p.obligation_id AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]));

-- The students kept off the board, in the admin's branches.
-- name: HiddenStudents :many
SELECT st.client_id, st.first_name, st.last_name, h.hidden_by, h.hidden_at
FROM rating_hidden h JOIN students st ON st.client_id = h.student_client_id
WHERE (@all_offices::bool OR st.office_ids && @office_ids::int[])
ORDER BY st.last_name, st.first_name;

-- Active students of the admin's branches by name, to hide one.
-- name: FindStudents :many
SELECT st.client_id, st.first_name, st.last_name,
       EXISTS (SELECT 1 FROM rating_hidden h WHERE h.student_client_id = st.client_id)::bool AS hidden
FROM students st
WHERE st.deactivated_at IS NULL AND (@all_offices::bool OR st.office_ids && @office_ids::int[])
  AND (st.first_name || ' ' || st.last_name ILIKE '%' || @q::text || '%' OR st.last_name || ' ' || st.first_name ILIKE '%' || @q::text || '%')
ORDER BY st.last_name, st.first_name LIMIT 20;

-- name: StudentInScope :one
SELECT EXISTS (SELECT 1 FROM students st WHERE st.client_id = @id
    AND (@all_offices::bool OR st.office_ids && @office_ids::int[]))::bool;

-- name: Hide :exec
INSERT INTO rating_hidden (student_client_id, hidden_by) VALUES (@student_client_id, @hidden_by)
ON CONFLICT DO NOTHING;

-- name: Unhide :exec
DELETE FROM rating_hidden WHERE student_client_id = @student_client_id;

-- Term grades (spec 30) --------------------------------------------------------

-- A group's students now, each with the grade of that year and term entered
-- by hand, if there is one (an exam's results are its own, spec 30).
-- name: GroupTermGrades :many
SELECT st.client_id, st.first_name, st.last_name, t.score, t.maximum, t.awarded_on, t.updated_by, t.updated_at
FROM (SELECT DISTINCT e.student_client_id FROM enrollments e
      WHERE e.group_id = @group_id AND (e.begin_date IS NULL OR e.begin_date <= @today::date) AND (e.end_date IS NULL OR e.end_date >= @today::date)) m
JOIN students st ON st.client_id = m.student_client_id AND st.deactivated_at IS NULL
LEFT JOIN term_grades t ON t.student_client_id = st.client_id AND t.group_id = @group_id AND t.academic_year = @academic_year AND t.term = @term
    AND t.exam_id IS NULL
ORDER BY st.last_name, st.first_name, st.client_id;

-- name: UpsertTermGrade :exec
INSERT INTO term_grades (student_client_id, group_id, academic_year, term, score, maximum, awarded_on, updated_by)
VALUES (@student_client_id, @group_id, @academic_year, @term, @score, @maximum, @awarded_on, @updated_by)
ON CONFLICT (student_client_id, group_id, academic_year, term) WHERE exam_id IS NULL DO UPDATE
    SET score = EXCLUDED.score, maximum = EXCLUDED.maximum, awarded_on = EXCLUDED.awarded_on, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: DeleteTermGrade :exec
DELETE FROM term_grades WHERE student_client_id = @student_client_id AND group_id = @group_id AND academic_year = @academic_year AND term = @term
    AND exam_id IS NULL;

-- A student's term grades, newest first, with the exam's title (none when
-- entered by hand).
-- name: StudentTermGrades :many
SELECT t.group_id, g.name AS group_name, t.academic_year, t.term, t.score, t.maximum, t.awarded_on, e.title AS exam_title
FROM term_grades t JOIN groups g ON g.id = t.group_id
LEFT JOIN exams e ON e.id = t.exam_id
WHERE t.student_client_id = @student
ORDER BY t.awarded_on DESC, t.academic_year DESC, t.term, g.name;
