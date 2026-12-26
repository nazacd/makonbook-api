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

-- What the month's streams and the board are computed from, of active
-- students, oldest first: each lesson's rating, and from the switch to weekly
-- ratings on one value a week (rating_values, 29.12). Scores in halves.
-- name: SpanRatings :many
SELECT r.id::bigint AS id, r.student_client_id::int AS student_client_id, st.first_name, st.last_name, r.group_id::int AS group_id, g.name AS group_name,
       r.day::date AS day, r.homework::float8 AS homework, r.progress::float8 AS progress, r.activity::float8 AS activity,
       r.attendance::float8 AS attendance, r.behavior::float8 AS behavior
FROM rating_values r
JOIN students st ON st.client_id = r.student_client_id
JOIN groups g ON g.id = r.group_id
WHERE r.counts_on >= @since::date AND r.counts_on < @until::date AND st.deactivated_at IS NULL
ORDER BY r.day, r.id;

-- A student's ratings in a span, newest first, with the group and the
-- teacher: of lessons, and of weeks (week: the Monday; given_at) by the
-- Sunday they end on.
-- name: StudentHistory :many
SELECT r.id, r.lesson_date AS day, NULL::date AS week, NULL::timestamptz AS given_at, r.group_id, g.name AS group_name,
       t.first_name AS teacher_first, t.last_name AS teacher_last, r.homework, r.progress, r.activity, r.attendance, r.behavior, r.comment
FROM lesson_ratings r JOIN groups g ON g.id = r.group_id JOIN teachers t ON t.id = r.teacher_id
WHERE r.student_client_id = @student AND r.lesson_date >= @since::date AND r.lesson_date < @until::date
UNION ALL
SELECT w.id, (w.week + 6)::date, w.week, w.given_at, w.group_id, g.name, t.first_name, t.last_name,
       w.homework, w.progress, w.activity, w.attendance, w.behavior, w.comment
FROM week_ratings w JOIN groups g ON g.id = w.group_id JOIN teachers t ON t.id = w.teacher_id
WHERE w.student_client_id = @student AND w.week + 6 >= @since::date AND w.week + 6 < @until::date
ORDER BY day DESC, id DESC;

-- The months a student has ratings in, newest first (a value's month: a
-- week's is the one it ends in).
-- name: StudentMonths :many
SELECT DISTINCT date_trunc('month', x.day)::date AS month FROM (
    SELECT r.lesson_date AS day FROM lesson_ratings r WHERE r.student_client_id = @student
    UNION SELECT v.counts_on FROM rating_values v WHERE v.student_client_id = @student) x
ORDER BY month DESC LIMIT 24;

-- The weeks that end in a span, of one student: the weekly rating, else the
-- mean of the week's lesson ratings (before the switch too), newest first.
-- given_at: when the teacher gave a weekly one; rated_on: the last lesson rated.
-- name: StudentWeeks :many
SELECT x.week::date AS week, x.group_id::int AS group_id, g.name AS group_name, x.weekly::bool AS weekly,
       x.homework::float8 AS homework, x.progress::float8 AS progress, x.activity::float8 AS activity,
       x.attendance::float8 AS attendance, x.behavior::float8 AS behavior, x.comment::text AS comment, x.given_at::timestamptz AS given_at, x.rated_on::date AS rated_on,
       coalesce(t.first_name, '')::text AS teacher_first, coalesce(t.last_name, '')::text AS teacher_last
FROM (
    SELECT w.week, w.group_id, true AS weekly, w.homework, w.progress, w.activity, w.attendance, w.behavior, w.comment, w.teacher_id,
           w.given_at, w.week AS rated_on
    FROM week_ratings w WHERE w.student_client_id = @student
    UNION ALL
    SELECT date_trunc('week', r.lesson_date)::date, r.group_id, false, avg(r.homework), avg(r.progress), avg(r.activity),
           avg(r.attendance), avg(r.behavior), '', NULL, NULL, max(r.lesson_date)
    FROM lesson_ratings r
    WHERE r.student_client_id = @student
      AND NOT EXISTS (SELECT 1 FROM week_ratings w WHERE w.group_id = r.group_id AND w.student_client_id = r.student_client_id
                      AND w.week = date_trunc('week', r.lesson_date)::date)
    GROUP BY date_trunc('week', r.lesson_date)::date, r.group_id) x
JOIN groups g ON g.id = x.group_id LEFT JOIN teachers t ON t.id = x.teacher_id
WHERE x.week + 6 >= @since::date AND x.week + 6 < @until::date
ORDER BY x.week DESC, g.name, x.group_id;

-- name: InsertNotification :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
VALUES ('student', @person_id, 'rating', @title, @body, '/rating');

-- name: NotifyTeacher :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
VALUES ('teacher', @person_id, 'rating', @title, @body, '/rating');

-- Operations (spec 29.6 on) ----------------------------------------------------

-- name: Settings :one
SELECT alpha, min_ratings, min_groups, top, edit_days, required_per_week, fine_uzs, reminder_hour, weekly_from, updated_by, updated_at
FROM rating_settings;

-- name: SaveSettings :exec
UPDATE rating_settings SET alpha = @alpha, min_ratings = @min_ratings, min_groups = @min_groups, top = @top, edit_days = @edit_days,
    required_per_week = @required_per_week, fine_uzs = @fine_uzs, reminder_hour = @reminder_hour, updated_by = @updated_by, updated_at = now();

-- The Monday weekly ratings begin on, for a change of it (one at a time).
-- name: LockWeeklyFrom :one
SELECT weekly_from FROM rating_settings FOR UPDATE;

-- name: SaveWeeklyFrom :exec
UPDATE rating_settings SET weekly_from = sqlc.narg('weekly_from')::date, updated_by = @updated_by, updated_at = now();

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
-- lesson (or week) had, between whom the fine is split. A week's fine is of
-- its Sunday.
-- name: TeacherPenalties :many
SELECT p.id, p.amount_uzs, p.status, o.day::date AS day, o.week::date AS week, o.group_id::int AS group_id, g.name AS group_name, st.first_name, st.last_name,
       cardinality(o.teacher_ids)::int AS sharers
FROM rating_penalties p
JOIN (SELECT id AS lesson_of, NULL::bigint AS week_of, group_id, student_client_id, lesson_date AS day, NULL::date AS week, teacher_ids FROM rating_obligations
      UNION ALL SELECT NULL, id, group_id, student_client_id, week + 6, week, teacher_ids FROM week_obligations) o
  ON o.lesson_of = p.obligation_id OR o.week_of = p.week_obligation_id
JOIN groups g ON g.id = o.group_id
JOIN students st ON st.client_id = o.student_client_id
WHERE @teacher_id::int = ANY (o.teacher_ids) AND o.day >= @since::date AND o.day < @until::date
ORDER BY o.day DESC, g.name, st.last_name, st.first_name;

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

-- updated_at is since when it is so (29.12: a week whose lessons were over
-- before that isn't due), so the same again changes nothing.
-- name: SetRequired :exec
INSERT INTO rating_groups (group_id, required, updated_by) VALUES (@group_id, @required, @updated_by)
ON CONFLICT (group_id) DO UPDATE SET required = EXCLUDED.required, updated_by = EXCLUDED.updated_by, updated_at = now()
WHERE rating_groups.required <> EXCLUDED.required;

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

-- A month's fines, in the admin's branches; a week's is of its Sunday.
-- name: AdminPenalties :many
SELECT p.id, p.amount_uzs, p.status, p.created_at, p.reviewed_by, p.reviewed_at, p.review_note,
       o.day::date AS day, o.week::date AS week, o.group_id::int AS group_id, g.name AS group_name, COALESCE(f.name, '') AS office,
       o.student_client_id::int AS student_client_id, st.first_name, st.last_name, o.teacher_ids::int[] AS teacher_ids
FROM rating_penalties p
JOIN (SELECT id AS lesson_of, NULL::bigint AS week_of, group_id, student_client_id, lesson_date AS day, NULL::date AS week, teacher_ids FROM rating_obligations
      UNION ALL SELECT NULL, id, group_id, student_client_id, week + 6, week, teacher_ids FROM week_obligations) o
  ON o.lesson_of = p.obligation_id OR o.week_of = p.week_obligation_id
JOIN groups g ON g.id = o.group_id
LEFT JOIN offices f ON f.id = g.office_id
JOIN students st ON st.client_id = o.student_client_id
WHERE o.day >= @since::date AND o.day < @until::date
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
ORDER BY o.day DESC, g.name, st.last_name, st.first_name, p.id;

-- A month's weeks that are settled (by their Sunday): due, given, missed, or
-- why the week wasn't counted.
-- name: AdminWeeks :many
SELECT w.week, w.not_counted, w.note, coalesce(x.expected, 0)::int AS expected, coalesce(x.completed, 0)::int AS completed, coalesce(x.missed, 0)::int AS missed
FROM rating_weeks w
LEFT JOIN (SELECT o.week,
                  count(*) FILTER (WHERE o.outcome <> 'excused') AS expected,
                  count(*) FILTER (WHERE o.outcome = 'rated') AS completed,
                  count(*) FILTER (WHERE o.outcome = 'missed') AS missed
           FROM week_obligations o JOIN groups g ON g.id = o.group_id
           WHERE o.settled_at IS NOT NULL AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
           GROUP BY o.week) x ON x.week = w.week
WHERE w.settled_at IS NOT NULL AND w.week + 6 >= @since::date AND w.week + 6 < @until::date AND (x.expected > 0 OR w.not_counted IS NOT NULL)
ORDER BY w.week DESC;

-- Waives a fine, or opens it again; only one of the admin's branches.
-- name: ReviewPenalty :execrows
UPDATE rating_penalties p SET status = @status, reviewed_by = @reviewed_by, reviewed_at = now(), review_note = @review_note
FROM groups g
WHERE p.id = @id AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND (g.id = (SELECT o.group_id FROM rating_obligations o WHERE o.id = p.obligation_id)
    OR g.id = (SELECT w.group_id FROM week_obligations w WHERE w.id = p.week_obligation_id));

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

-- Weekly ratings (spec 29.12) --------------------------------------------------

-- One change of a group's week at a time: a save, the worker's list of what
-- is due, and its settling.
-- name: LockWeek :exec
SELECT pg_advisory_xact_lock(hashtextextended('rating_week:' || @group_id::int || ':' || @week::date, 0));

-- The groups a teacher rates in a week: on their schedule in it or later, or
-- the teacher of one of its lessons (the schedule may have changed since).
-- name: TeacherWeekGroups :many
SELECT g.id FROM groups g
WHERE g.removed_at IS NULL AND (
    EXISTS (SELECT 1 FROM schedule_items s WHERE s.group_id = g.id AND @teacher_id::int = ANY (s.teacher_ids)
            AND (s.end_date IS NULL OR s.end_date >= @week::date))
    OR EXISTS (SELECT 1 FROM week_lesson_teachers t WHERE t.group_id = g.id AND @teacher_id::int = ANY (t.teacher_ids)
               AND t.day BETWEEN @week::date AND (@week::date) + 6))
ORDER BY g.id;

-- Whether a teacher taught one of a group's lessons of a week.
-- name: TaughtInWeek :one
SELECT EXISTS (SELECT 1 FROM week_lesson_teachers t WHERE t.group_id = @group_id AND @teacher_id::int = ANY (t.teacher_ids)
               AND t.day BETWEEN @week::date AND (@week::date) + 6)::bool;

-- The groups of the admin's branches with a schedule in a week.
-- name: AdminWeekGroups :many
SELECT g.id FROM groups g
WHERE g.removed_at IS NULL AND g.id > 0 AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND EXISTS (SELECT 1 FROM schedule_items s WHERE s.group_id = g.id AND (s.end_date IS NULL OR s.end_date >= @week::date)
              AND (s.begin_date IS NULL OR s.begin_date <= (@week::date) + 6))
ORDER BY g.id;

-- The groups with something due in a week that isn't settled.
-- name: UnsettledGroups :many
SELECT DISTINCT group_id FROM week_obligations WHERE week = @week AND settled_at IS NULL ORDER BY group_id;

-- The weeks as they are kept, from one on.
-- name: Weeks :many
SELECT * FROM rating_weeks WHERE week >= @since::date ORDER BY week;

-- A week keeps the extra days it was given (never fewer than before).
-- name: KeepWeekDays :exec
INSERT INTO rating_weeks (week, edit_days) VALUES (@week, @edit_days)
ON CONFLICT (week) DO UPDATE SET edit_days = greatest(rating_weeks.edit_days, EXCLUDED.edit_days) WHERE rating_weeks.decided_at IS NULL;

-- The start of a week's settling: whether and why it isn't counted, once.
-- name: DecideWeek :exec
INSERT INTO rating_weeks (week, decided_at, not_counted, note) VALUES (@week, now(), sqlc.narg('not_counted'), @note)
ON CONFLICT (week) DO UPDATE SET decided_at = now(), not_counted = EXCLUDED.not_counted, note = EXCLUDED.note WHERE rating_weeks.decided_at IS NULL;

-- name: GetWeek :one
SELECT * FROM rating_weeks WHERE week = @week;

-- Closes a week, only when nothing of it is open: another round may have
-- opened rows again since this one began (a mark as off taken back).
-- name: WeekSettled :exec
UPDATE rating_weeks SET settled_at = now() WHERE rating_weeks.week = @week AND settled_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM week_obligations o WHERE o.week = @week AND o.settled_at IS NULL);

-- The marks of a week as off: the whole school's first, then by branch.
-- name: WeeksOff :many
SELECT f.office_id, coalesce(o.name, '')::text AS office, f.reason, f.created_by, f.created_at
FROM rating_weeks_off f LEFT JOIN offices o ON o.id = f.office_id
WHERE f.week = @week ORDER BY o.name NULLS FIRST, f.id;

-- name: MarkWeekOff :exec
INSERT INTO rating_weeks_off (week, office_id, reason, created_by) VALUES (@week, sqlc.narg('office_id'), @reason, @created_by)
ON CONFLICT (week, coalesce(office_id, 0)) DO UPDATE SET reason = EXCLUDED.reason, created_by = EXCLUDED.created_by, created_at = now();

-- name: UnmarkWeekOff :execrows
DELETE FROM rating_weeks_off WHERE week = @week AND coalesce(office_id, 0) = coalesce(sqlc.narg('office_id')::int, 0);

-- name: LogWeekOff :exec
INSERT INTO rating_weeks_off_log (week, office_id, off, reason, by_name, at) VALUES (@week, sqlc.narg('office_id'), @off, @reason, @by_name, @at);

-- name: WeekOffLog :many
SELECT l.office_id, coalesce(o.name, '')::text AS office, l.off, l.reason, l.by_name, l.at
FROM rating_weeks_off_log l LEFT JOIN offices o ON o.id = l.office_id
WHERE l.week = @week ORDER BY l.id DESC;

-- A week settled as off, whose mark is taken back: its rows wait to be
-- settled again (those of a branch, or every one).
-- name: ReopenWeekRows :execrows
UPDATE week_obligations o SET outcome = NULL, not_counted = NULL, settled_at = NULL FROM groups g
WHERE g.id = o.group_id AND o.week = @week AND o.not_counted = 'week_off' AND (sqlc.narg('office_id')::int IS NULL OR g.office_id = sqlc.narg('office_id'));

-- name: ReopenWeek :exec
UPDATE rating_weeks SET settled_at = NULL, recounted = true,
    decided_at = CASE WHEN not_counted = 'week_off' THEN NULL ELSE decided_at END,
    note = CASE WHEN not_counted = 'week_off' THEN '' ELSE note END,
    not_counted = nullif(not_counted, 'week_off')
WHERE week = @week AND decided_at IS NOT NULL;

-- name: ForgetWeekReport :exec
DELETE FROM rating_week_reports WHERE week = @week;

-- Who is kept as due in a week, whether the office marked it as off or not:
-- not settled, or settled as off.
-- name: KeptWeekRows :many
SELECT group_id, student_client_id FROM week_obligations
WHERE week = @week AND group_id = ANY (@group_ids::int[]) AND (settled_at IS NULL OR not_counted = 'week_off');

-- The groups not counted in a week because nobody knows who taught them.
-- name: WeekGroupsNoTeacher :many
SELECT DISTINCT g.name, g.id FROM week_obligations o JOIN groups g ON g.id = o.group_id
WHERE o.week = @week AND o.not_counted = 'teachers_unknown' ORDER BY g.name, g.id;

-- The students of a settled week whose missing rating would have been a fine
-- (somebody would owe it: teacher_ids) but for a mark as a week off.
-- name: WeekUnfined :many
SELECT DISTINCT g.office_id, o.student_client_id FROM week_obligations o
JOIN groups g ON g.id = o.group_id LEFT JOIN rating_penalties p ON p.week_obligation_id = o.id
WHERE o.week = @week AND cardinality(o.teacher_ids) > 0 AND (o.not_counted = 'week_off' OR (o.outcome = 'missed' AND p.id IS NULL))
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]));

-- name: OfficeExists :one
SELECT EXISTS (SELECT 1 FROM offices WHERE id = @id)::bool;

-- name: MarkWeekRun :exec
INSERT INTO rating_weeks (week, last_run, known_run) VALUES (@week, @last_run, CASE WHEN @known::bool THEN @last_run::timestamptz END)
ON CONFLICT (week) DO UPDATE SET last_run = greatest(rating_weeks.last_run, EXCLUDED.last_run), known_run = greatest(rating_weeks.known_run, EXCLUDED.known_run);

-- required_at: since when it is switched on (or off).
-- name: WeekGroups :many
SELECT g.id, g.name, g.discipline, g.level, g.office_id, coalesce(o.name, '')::text AS office, coalesce(rg.required, false)::bool AS required, rg.updated_at AS required_at,
       (EXISTS (SELECT 1 FROM week_obligations w WHERE w.group_id = g.id AND w.week = @week::date AND w.settled_at IS NOT NULL)
        OR EXISTS (SELECT 1 FROM rating_weeks w WHERE w.week = @week::date AND w.settled_at IS NOT NULL))::bool AS settled
FROM groups g LEFT JOIN offices o ON o.id = g.office_id LEFT JOIN rating_groups rg ON rg.group_id = g.id
WHERE g.id = ANY (@group_ids::int[]) AND g.removed_at IS NULL
ORDER BY g.name, g.id;

-- The groups' schedule slots that run in some of the week.
-- name: WeekSlots :many
SELECT id, group_id, begin_date, end_date, end_time, weekdays, teacher_ids FROM schedule_items
WHERE group_id = ANY (@group_ids::int[]) AND (begin_date IS NULL OR begin_date <= (@week::date) + 6) AND (end_date IS NULL OR end_date >= @week::date);

-- The admins' changes of lesson days in the week.
-- name: WeekExceptions :many
SELECT group_id, date, action FROM rating_exceptions
WHERE group_id = ANY (@group_ids::int[]) AND date BETWEEN @week::date AND (@week::date) + 6;

-- The groups' lesson days of the week as HolliHop has them (holidays and
-- called-off lessons gone).
-- name: WeekLessonDays :many
SELECT group_id, date, schedule_item_ids FROM lesson_days WHERE group_id = ANY (@group_ids::int[]) AND date BETWEEN @week::date AND (@week::date) + 6;

-- When the sync last read HolliHop's lesson days of each day of the week.
-- name: WeekDaysRead :many
SELECT day, read_at FROM lesson_days_read WHERE day BETWEEN @week::date AND (@week::date) + 6;

-- Who taught the week's lessons, as it was written on their days.
-- name: WeekLessonTeachers :many
SELECT group_id, day, teacher_ids FROM week_lesson_teachers WHERE group_id = ANY (@group_ids::int[]) AND day BETWEEN @week::date AND (@week::date) + 6;

-- name: SetLessonTeachers :exec
INSERT INTO week_lesson_teachers (group_id, day, teacher_ids, seen_at) VALUES (@group_id, @day, @teacher_ids::int[], @seen_at)
ON CONFLICT (group_id, day) DO UPDATE SET teacher_ids = EXCLUDED.teacher_ids, seen_at = EXCLUDED.seen_at;

-- Every group that may have a lesson on a day: by its schedule, HolliHop's
-- lesson days or the admins' changes.
-- name: GroupsOnDay :many
SELECT g.id FROM groups g
WHERE g.removed_at IS NULL AND (
    EXISTS (SELECT 1 FROM lesson_days d WHERE d.group_id = g.id AND d.date = @day::date)
    OR EXISTS (SELECT 1 FROM rating_exceptions e WHERE e.group_id = g.id AND e.date = @day::date AND e.action = 'added')
    OR EXISTS (SELECT 1 FROM schedule_items s WHERE s.group_id = g.id AND s.weekdays & (1 << (extract(isodow FROM @day::date)::int - 1)) <> 0
               AND (s.begin_date IS NULL OR s.begin_date <= @day::date) AND (s.end_date IS NULL OR s.end_date >= @day::date)))
ORDER BY g.id;

-- The enrollments of active students that run in some of the week. joined:
-- the day the stay began (a renewal is no new student, and the sync keeps
-- only its row); null: not known.
-- name: WeekEnrollments :many
SELECT e.group_id, st.client_id, st.first_name, st.last_name, cr.photo_id, e.begin_date, e.end_date, e.weekdays,
       coalesce(e.joined, e.begin_date)::date AS joined
FROM enrollments e
JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
LEFT JOIN credentials cr ON cr.person_kind = 'student' AND cr.person_id = st.client_id
WHERE e.group_id = ANY (@group_ids::int[]) AND (e.begin_date IS NULL OR least(e.joined, e.begin_date) <= (@week::date) + 6) AND (e.end_date IS NULL OR e.end_date >= @week::date)
ORDER BY st.last_name, st.first_name, st.client_id;

-- What the app's attendance says of the week's lessons, with what is needed
-- to tell whether it looks taken (attendance.Doubt).
-- name: WeekMarks :many
SELECT s.group_id, s.date, m.student_client_id, m.state, coalesce(m.source IN ('teacher', 'admin'), false)::bool AS by_hand,
       (s.finished_at IS NOT NULL)::bool AS finished, coalesce(s.finished_by = 'auto', false)::bool AS by_itself,
       (count(*) FILTER (WHERE m.state IN ('present', 'late')) OVER (PARTITION BY s.id))::int AS there,
       (count(*) FILTER (WHERE m.state = 'absent') OVER (PARTITION BY s.id))::int AS absent
FROM attendance_sessions s JOIN attendance_marks m ON m.session_id = s.id
WHERE s.group_id = ANY (@group_ids::int[]) AND s.date BETWEEN @week::date AND (@week::date) + 6;

-- HolliHop's own marks of the week's lessons (pass: absent; not pass may be
-- a lesson nobody marked).
-- name: WeekRecords :many
SELECT group_id, date, student_client_id, pass FROM attendance_records
WHERE group_id = ANY (@group_ids::int[]) AND date BETWEEN @week::date AND (@week::date) + 6;

-- name: WeekRatings :many
SELECT r.*, t.first_name AS teacher_first, t.last_name AS teacher_last
FROM week_ratings r JOIN teachers t ON t.id = r.teacher_id
WHERE r.group_id = ANY (@group_ids::int[]) AND r.week = @week::date;

-- The lesson ratings of the week.
-- name: WeekLessonRatings :many
SELECT r.group_id, r.student_client_id, r.lesson_date, r.teacher_id, r.homework, r.progress, r.activity, r.attendance, r.behavior,
       t.first_name AS teacher_first, t.last_name AS teacher_last
FROM lesson_ratings r JOIN teachers t ON t.id = r.teacher_id
WHERE r.group_id = ANY (@group_ids::int[]) AND r.lesson_date BETWEEN @week::date AND (@week::date) + 6
ORDER BY r.lesson_date, r.id;

-- One row more, or the same row brought up to date; never one settled.
-- name: UpsertWeekObligations :execrows
INSERT INTO week_obligations (group_id, student_client_id, week, last_lesson, teacher_ids)
SELECT @group_id, s, @week, @last_lesson, @teacher_ids::int[] FROM unnest(@students::int[]) AS s
ON CONFLICT (group_id, student_client_id, week) DO UPDATE SET last_lesson = EXCLUDED.last_lesson, teacher_ids = EXCLUDED.teacher_ids
WHERE week_obligations.settled_at IS NULL
  AND (week_obligations.last_lesson, week_obligations.teacher_ids) IS DISTINCT FROM (EXCLUDED.last_lesson, EXCLUDED.teacher_ids);

-- What is no longer due while the week is open goes.
-- name: DropWeekObligations :execrows
DELETE FROM week_obligations WHERE group_id = @group_id AND week = @week AND settled_at IS NULL AND NOT (student_client_id = ANY (@students::int[]));

-- name: OpenWeekObligations :many
SELECT id, student_client_id, teacher_ids FROM week_obligations WHERE group_id = @group_id AND week = @week AND settled_at IS NULL ORDER BY id;

-- name: SettleWeekObligations :execrows
UPDATE week_obligations SET outcome = @outcome, not_counted = sqlc.narg('not_counted'), teacher_ids = coalesce(sqlc.narg('teacher_ids')::int[], teacher_ids), settled_at = now() WHERE id = ANY (@ids::bigint[]) AND settled_at IS NULL;

-- name: InsertWeekPenalties :execrows
INSERT INTO rating_penalties (week_obligation_id, amount_uzs)
SELECT o.id, @amount_uzs::int FROM week_obligations o WHERE o.id = ANY (@ids::bigint[]) AND o.outcome = 'missed'
ON CONFLICT DO NOTHING;

-- The settled weeks the admins haven't had their summary of. open_uzs: the
-- week's fines not waived; asked: some group must be rated, or was.
-- name: UnreportedWeeks :many
SELECT w.week, w.not_counted, w.note, w.recounted,
       coalesce(x.expected, 0)::int AS expected, coalesce(x.completed, 0)::int AS completed, coalesce(x.missed, 0)::int AS missed,
       coalesce(x.open_uzs, 0)::bigint AS open_uzs,
       (x.week IS NOT NULL OR EXISTS (SELECT 1 FROM rating_groups g JOIN groups gr ON gr.id = g.group_id AND gr.removed_at IS NULL WHERE g.required))::bool AS asked
FROM rating_weeks w
LEFT JOIN (SELECT o.week,
                  count(*) FILTER (WHERE o.outcome <> 'excused') AS expected,
                  count(*) FILTER (WHERE o.outcome = 'rated') AS completed,
                  count(*) FILTER (WHERE o.outcome = 'missed') AS missed,
                  sum(p.amount_uzs) FILTER (WHERE p.status = 'open') AS open_uzs
           FROM week_obligations o LEFT JOIN rating_penalties p ON p.week_obligation_id = o.id GROUP BY o.week) x ON x.week = w.week
WHERE w.settled_at IS NOT NULL AND w.week >= @since::date AND NOT EXISTS (SELECT 1 FROM rating_week_reports d WHERE d.week = w.week)
ORDER BY w.week;

-- name: InsertWeekReport :execrows
INSERT INTO rating_week_reports (week, expected, completed, missed) VALUES (@week, @expected, @completed, @missed)
ON CONFLICT DO NOTHING;

-- Teachers with weekly ratings still missing in the open weeks, and no
-- reminder today: of the groups whose last lesson of the week is today, and
-- of every group in the weeks that close tonight (closing).
-- name: PendingWeek :many
SELECT t.id AS teacher_id, count(*)::int AS students, count(DISTINCT (o.group_id, o.week))::int AS groups,
       min(o.week)::date AS first_week, max(o.week)::date AS last_week
FROM week_obligations o
JOIN teachers t ON t.id = ANY (o.teacher_ids) AND t.deactivated_at IS NULL
WHERE o.settled_at IS NULL AND o.week = ANY (@weeks::date[]) AND (o.last_lesson = @today::date OR o.week = ANY (@closing::date[]))
  AND NOT EXISTS (SELECT 1 FROM week_ratings r WHERE r.group_id = o.group_id AND r.student_client_id = o.student_client_id AND r.week = o.week)
  AND NOT EXISTS (SELECT 1 FROM lesson_ratings r WHERE r.group_id = o.group_id AND r.student_client_id = o.student_client_id
                  AND r.lesson_date BETWEEN o.week AND o.week + 6)
  AND NOT EXISTS (SELECT 1 FROM rating_reminders m WHERE m.teacher_id = t.id AND m.date = @today::date)
  AND NOT EXISTS (SELECT 1 FROM rating_weeks_off f JOIN groups g ON g.id = o.group_id WHERE f.week = o.week AND (f.office_id IS NULL OR f.office_id = g.office_id))
GROUP BY t.id ORDER BY t.id;

-- name: GetWeekRating :one
SELECT * FROM week_ratings WHERE group_id = @group_id AND student_client_id = @student_client_id AND week = @week;

-- A null comment stays as it was. created: it is new.
-- name: UpsertWeekRating :one
INSERT INTO week_ratings (group_id, student_client_id, week, teacher_id, homework, progress, activity, attendance, behavior, comment, given_at)
VALUES (@group_id, @student_client_id, @week, @teacher_id, @homework, @progress, @activity, @attendance, @behavior,
        coalesce(sqlc.narg('comment')::text, ''), @given_at)
ON CONFLICT (group_id, student_client_id, week) DO UPDATE
    SET teacher_id = EXCLUDED.teacher_id, homework = EXCLUDED.homework, progress = EXCLUDED.progress, activity = EXCLUDED.activity,
        attendance = EXCLUDED.attendance, behavior = EXCLUDED.behavior, comment = coalesce(sqlc.narg('comment')::text, week_ratings.comment),
        given_at = EXCLUDED.given_at, updated_at = now()
RETURNING (xmax = 0)::bool AS created;

-- When the same request came first (by the phone's saved_at): it counts from then.
-- name: SameSave :many
SELECT s.given_at FROM week_rating_saves s
WHERE s.group_id = @group_id AND s.student_client_id = @student_client_id AND s.week = @week AND s.teacher_id = @teacher_id AND s.content = @content
  AND s.saved_at = @saved_at::timestamptz
ORDER BY s.given_at LIMIT 1;

-- name: LogSave :exec
INSERT INTO week_rating_saves (group_id, student_client_id, week, teacher_id, saved_at, content, given_at)
VALUES (@group_id, @student_client_id, @week, @teacher_id, sqlc.narg('saved_at'), @content, @given_at);

-- When the student's rating of the week was last taken back.
-- name: TakenBack :one
SELECT coalesce(max(given_at), '-infinity')::timestamptz AS at FROM week_rating_saves
WHERE group_id = @group_id AND student_client_id = @student_client_id AND week = @week AND content = '';

-- name: DeleteWeekRating :execrows
DELETE FROM week_ratings WHERE group_id = @group_id AND student_client_id = @student_client_id AND week = @week;

-- The students' ratings of the four weeks before a week in this group, newest
-- first: what "last week" and the suggestions from the teacher's own come
-- from. One line a week and student: the weekly rating, else the mean of the
-- lessons' (teacher_id: the one who gave them all, or 0).
-- name: EarlierWeeks :many
SELECT w.student_client_id::int AS student_client_id, w.week::date AS week, w.teacher_id::int AS teacher_id, w.homework::float8 AS homework, w.progress::float8 AS progress,
       w.activity::float8 AS activity, w.attendance::float8 AS attendance, w.behavior::float8 AS behavior
FROM (
    SELECT r.student_client_id, r.week, r.teacher_id, r.homework, r.progress, r.activity, r.attendance, r.behavior
    FROM week_ratings r WHERE r.group_id = @group_id AND r.week >= (@week::date) - 28 AND r.week < @week::date
    UNION ALL
    SELECT r.student_client_id, date_trunc('week', r.lesson_date)::date, CASE WHEN min(r.teacher_id) = max(r.teacher_id) THEN min(r.teacher_id) ELSE 0 END,
           avg(r.homework), avg(r.progress), avg(r.activity), avg(r.attendance), avg(r.behavior)
    FROM lesson_ratings r
    WHERE r.group_id = @group_id AND r.lesson_date >= (@week::date) - 28 AND r.lesson_date < @week::date
      AND NOT EXISTS (SELECT 1 FROM week_ratings x WHERE x.group_id = r.group_id AND x.student_client_id = r.student_client_id
                      AND x.week = date_trunc('week', r.lesson_date)::date)
    GROUP BY r.student_client_id, date_trunc('week', r.lesson_date)::date) w
ORDER BY w.week DESC, w.student_client_id;

-- The group's last lesson day before a week (HolliHop's), two weeks back at most.
-- name: LessonBefore :one
SELECT max(date)::date FROM lesson_days WHERE group_id = @group_id AND date < @week::date AND date >= (@week::date) - 14;

-- The support teacher's homework marks of the week (43.3).
-- name: WeekHomeworkMarks :many
SELECT m.student_client_id, count(*)::int AS checks, (count(*) FILTER (WHERE m.done))::int AS done
FROM homework_marks m JOIN homework_checks c ON c.id = m.check_id
WHERE c.group_id = @group_id AND c.day BETWEEN @week::date AND (@week::date) + 6
GROUP BY m.student_client_id;

-- The homework the teachers gave the group in the app (23) that was due in
-- the week by now, and who has done it.
-- name: WeekAssigned :many
SELECT a.id, a.due_at, coalesce((SELECT array_agg(DISTINCT r.student_client_id) FROM roadmap_assessments r
                                 WHERE r.assignment_id = a.id AND r.finished_at IS NOT NULL), '{}')::int[] AS done_by
FROM assignments a
WHERE a.group_id = @group_id AND a.kind = 'homework' AND a.due_at >= @since AND a.due_at < @until;

-- The tests finished in the week in the group's course (its new one, its old
-- roadmap, or one a teacher gave the group): the best try of each, averaged.
-- name: WeekTests :many
SELECT x.student_client_id::int AS student_client_id, count(*)::int AS tests, round(avg(x.best))::int AS percent
FROM (
    SELECT a.student_client_id, a.kind || a.place AS what, max(a.percent) AS best
    FROM foundation_attempts a
    WHERE a.student_client_id = ANY (@students::int[]) AND a.course = @course::text AND a.kind IN ('level_check', 'stop_level_check', 'checkpoint', 'month_test')
      AND a.finished_at >= @since AND a.finished_at < @until AND a.percent IS NOT NULL
    GROUP BY 1, 2
    UNION ALL
    SELECT r.student_client_id, coalesce(r.lesson_id, r.assignment_id::text), max(r.percent)
    FROM roadmap_assessments r LEFT JOIN assignments g ON g.id = r.assignment_id
    WHERE r.student_client_id = ANY (@students::int[]) AND r.kind = 'level_check' AND (r.roadmap_id = @roadmap::text OR g.group_id = @group_id)
      AND r.finished_at >= @since AND r.finished_at < @until AND r.percent IS NOT NULL
    GROUP BY 1, 2) x
GROUP BY x.student_client_id;

-- The homework exercises answered in the week in the group's course, and how
-- many of them ended right.
-- name: WeekHomeworkAnswers :many
SELECT x.student_client_id::int AS student_client_id, sum(x.answers)::int AS answers, sum(x.good)::int AS good
FROM (
    SELECT a.student_client_id, count(DISTINCT a.item_id) AS answers, count(DISTINCT a.item_id) FILTER (WHERE a.result = 'right') AS good
    FROM foundation_answers a
    WHERE a.student_client_id = ANY (@students::int[]) AND a.course = @course::text AND a.kind IN ('homework_core', 'homework_extra')
      AND a.created_at >= @since AND a.created_at < @until
    GROUP BY 1
    UNION ALL
    SELECT r.student_client_id, sum(r.total), sum(r.correct)
    FROM roadmap_assessments r LEFT JOIN assignments g ON g.id = r.assignment_id
    WHERE r.student_client_id = ANY (@students::int[]) AND r.kind = 'homework' AND (r.roadmap_id = @roadmap::text OR g.group_id = @group_id)
      AND r.finished_at >= @since AND r.finished_at < @until
    GROUP BY 1) x
GROUP BY x.student_client_id;

-- A settled week's outcomes, for the panel.
-- name: WeekOutcomes :many
SELECT o.group_id, o.student_client_id, st.first_name, st.last_name, o.outcome, o.not_counted, o.teacher_ids, p.id AS penalty_id, p.amount_uzs, p.status
FROM week_obligations o JOIN students st ON st.client_id = o.student_client_id LEFT JOIN rating_penalties p ON p.week_obligation_id = o.id
WHERE o.week = @week::date AND o.group_id = ANY (@group_ids::int[]) AND o.settled_at IS NOT NULL;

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
