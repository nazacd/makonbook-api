-- The store reviewers' demo account (internal/demo). It lives in the HolliHop
-- mirror tables under negative ids, which the sync leaves alone, so the app
-- shows it like any student. Nothing else writes these rows. People's ids are
-- -1 … -999999: further down are self-registered students (spec 21) and the
-- support teachers the office added (spec 36.6), which are real people and
-- never the demo's.

-- name: UpsertOffice :exec
INSERT INTO offices (id, name, utc_offset) VALUES (@id, @name, '+05:00')
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, updated_at = now();

-- name: UpsertTeacher :exec
INSERT INTO teachers (id, first_name, last_name, phone_raw, fired)
VALUES (@id, @first_name, @last_name, '', false)
ON CONFLICT (id) DO UPDATE
SET first_name = EXCLUDED.first_name, last_name = EXCLUDED.last_name, fired = false,
    deactivated_at = NULL, login_phone = NULL, updated_at = now();

-- name: UpsertGroup :exec
INSERT INTO groups (id, name, discipline, level, learning_type, office_id)
VALUES (@id, @name, @discipline, @level, @learning_type, @office_id)
ON CONFLICT (id) DO UPDATE
SET name = EXCLUDED.name, discipline = EXCLUDED.discipline, level = EXCLUDED.level,
    learning_type = EXCLUDED.learning_type, office_id = EXCLUDED.office_id, removed_at = NULL, updated_at = now();

-- name: DeleteScheduleItems :exec
DELETE FROM schedule_items WHERE group_id < 0;

-- name: InsertScheduleItem :exec
INSERT INTO schedule_items (id, group_id, begin_date, end_date, begin_time, end_time, weekdays, classroom, teacher_ids)
VALUES (@id, @group_id, @begin_date, NULL, @begin_time, @end_time, @weekdays, @classroom, @teacher_ids::int[]);

-- Active since activated_at (kept when the student already exists: a
-- password set later stays valid).
-- name: UpsertStudent :exec
INSERT INTO students (client_id, hh_student_id, first_name, last_name, phone_raw, hh_status_id, office_ids, activated_at)
VALUES (@client_id, @client_id, @first_name, @last_name, '', 2, @office_ids::int[], @activated_at)
ON CONFLICT (client_id) DO UPDATE
SET first_name = EXCLUDED.first_name, last_name = EXCLUDED.last_name, hh_status_id = 2,
    office_ids = EXCLUDED.office_ids, deactivated_at = NULL, login_phone = NULL, updated_at = now();

-- name: DeleteEnrollments :exec
DELETE FROM enrollments WHERE student_client_id BETWEEN -999999 AND -1;

-- name: InsertEnrollment :exec
INSERT INTO enrollments (group_id, student_client_id, begin_date, end_date, weekdays)
VALUES (@group_id, @student_client_id, @begin_date, NULL, 0);

-- What a reviewer answered or typed is asked of the next one again.
-- name: ForgetAnswers :exec
WITH waiting AS (DELETE FROM moderation_waiting WHERE person_id BETWEEN -999999 AND -1)
DELETE FROM person_permissions WHERE person_id BETWEEN -999999 AND -1;

-- name: DeleteRecords :exec
DELETE FROM attendance_records WHERE student_client_id = @student_client_id;

-- name: InsertRecords :exec
INSERT INTO attendance_records (group_id, student_client_id, date, pass)
SELECT unnest(@group_ids::int[]), @student_client_id::int, unnest(@dates::date[]), unnest(@passes::bool[]);

-- name: UsernameOwner :one
SELECT person_kind, person_id FROM credentials WHERE username = @username;

-- Lesson days, so the demo teacher has lessons on their Today screen (one
-- schedule item per group, with the group's id).
-- name: DeleteLessonDays :exec
DELETE FROM lesson_days WHERE group_id < 0;

-- name: InsertLessonDays :exec
INSERT INTO lesson_days (group_id, date, minutes, schedule_item_ids)
SELECT x.g, x.d, x.m, ARRAY[x.g]
FROM (SELECT unnest(@group_ids::int[]) AS g, unnest(@dates::date[]) AS d, unnest(@minutes::int[]) AS m) AS x;

-- Attendance taken in the demo groups before today (today's stays: a
-- reviewer may be in the middle of it).
-- name: DeleteOldSessions :exec
DELETE FROM attendance_sessions WHERE group_id < 0 AND date < @today::date;

-- name: SetCredential :exec
INSERT INTO credentials (person_kind, person_id, username, password_hash, password_changed_at)
VALUES (@person_kind, @person_id, @username, @password_hash, now())
ON CONFLICT (person_kind, person_id) DO UPDATE
SET username = EXCLUDED.username, password_hash = EXCLUDED.password_hash,
    password_changed_at = now(), failed_attempts = 0, locked_until = NULL;

-- The support teacher (spec 36 and 43): their card and hours, the two
-- teachers they are attached to, and what is planned, waiting and held, all
-- made again each time.
-- name: UpsertSupportTeacher :exec
INSERT INTO support_teachers (teacher_id, office_id, headline, bio, subjects, languages, room, active, added_by)
VALUES (@teacher_id, @office_id, @headline, @bio, '{}', @languages, @room, true, 'demo')
ON CONFLICT (teacher_id) DO UPDATE
SET office_id = EXCLUDED.office_id, headline = EXCLUDED.headline, bio = EXCLUDED.bio, subjects = '{}', languages = EXCLUDED.languages,
    room = EXCLUDED.room, meeting_link = '', notice_hours = 2, active = true, ended_at = NULL, ended_by = NULL, updated_at = now();

-- name: DeleteSupportHours :exec
DELETE FROM support_hours WHERE teacher_id = @teacher_id;

-- name: InsertSupportHours :exec
INSERT INTO support_hours (teacher_id, weekday, starts, ends)
SELECT @teacher_id, unnest(@weekdays::smallint[]), @starts, @ends;

-- name: Attach :exec
INSERT INTO support_attachments (teacher_id, support_teacher_id, attached_by)
SELECT unnest(@teacher_ids::int[]), @support_teacher_id::int, 'demo'
ON CONFLICT (teacher_id) DO UPDATE SET support_teacher_id = EXCLUDED.support_teacher_id;

-- name: DeleteSupportRequests :exec
DELETE FROM support_requests WHERE teacher_id BETWEEN -999999 AND -1 OR student_client_id BETWEEN -999999 AND -1;

-- name: DeleteSupportBookings :exec
DELETE FROM support_bookings WHERE teacher_id BETWEEN -999999 AND -1;

-- name: DeleteSupportSessions :exec
DELETE FROM support_sessions WHERE teacher_id BETWEEN -999999 AND -1;

-- The office's own topics of a subject, as students choose from.
-- name: SupportTopics :many
SELECT id, minutes FROM support_topics WHERE subject = @subject AND active AND NOT written ORDER BY position, lower(name), id LIMIT 3;

-- A topic in the demo's own words (never in a list), when the office has none.
-- name: WrittenTopic :one
INSERT INTO support_topics (subject, name, written) VALUES (@subject, @name, true)
ON CONFLICT (subject, lower(name)) WHERE written DO UPDATE SET name = EXCLUDED.name
RETURNING id, minutes;

-- name: InsertSupportSession :one
INSERT INTO support_sessions (teacher_id, topic_id, starts_at, ends_at, capacity, room, note, status)
VALUES (@teacher_id, @topic_id, @starts_at, @ends_at, @capacity, @room, @note, @status)
RETURNING id;

-- name: InsertSupportRequest :exec
INSERT INTO support_requests (student_client_id, teacher_id, topic_id, note, session_id, status, rating, feedback, rated_at, created_at)
VALUES (@student_client_id, @teacher_id, @topic_id, @note, @session_id, @status, sqlc.narg('rating'), @feedback,
        CASE WHEN sqlc.narg('rating')::smallint IS NULL THEN NULL ELSE @created_at::timestamptz END, @created_at);

-- The homework checks before today, finished; today's is laid out by the
-- worker like any (spec 43.3) and stays as the reviewer marked it.
-- name: DeleteOldChecks :exec
DELETE FROM homework_checks WHERE group_id < 0 AND day < @today::date;

-- name: InsertCheck :one
INSERT INTO homework_checks (group_id, day, support_teacher_id, teacher_ids, starts_at, ends_at, covers_from, status, finished_at)
VALUES (@group_id, @day, @support_teacher_id, @teacher_ids::int[], @starts_at, @ends_at, @covers_from, 'finished', @finished_at)
RETURNING id;

-- name: InsertMarks :exec
INSERT INTO homework_marks (check_id, student_client_id, done, marked_by, marked_at)
SELECT @check_id, unnest(@student_ids::int[]), unnest(@done::bool[]), @marked_by, @marked_at;

-- The results Setup makes (fixed ids), made again each time.
-- name: DeleteSeededAttempts :exec
DELETE FROM practice_attempts WHERE student_client_id BETWEEN -999999 AND -1 AND id = ANY (@ids::uuid[]);

-- Removing the account: everything under the negative ids. Parent codes,
-- sessions and reports, attendance records and enrollments go with the
-- student (ON DELETE CASCADE); schedule items and homework checks with the
-- groups.

-- name: DeleteCredentials :exec
DELETE FROM credentials WHERE person_id BETWEEN -999999 AND -1;

-- name: DeleteSessions :exec
DELETE FROM auth_sessions WHERE person_id BETWEEN -999999 AND -1;

-- name: DeleteAttendance :exec
DELETE FROM attendance_sessions WHERE group_id < 0;

-- name: DeleteAttempts :exec
DELETE FROM practice_attempts WHERE student_client_id BETWEEN -999999 AND -1;

-- name: DeleteVocabReviews :exec
DELETE FROM vocab_reviews WHERE student_client_id BETWEEN -999999 AND -1;

-- name: DeleteStudents :exec
DELETE FROM students WHERE client_id BETWEEN -999999 AND -1;

-- name: DeleteGroups :exec
DELETE FROM groups WHERE id < 0;

-- Their hours, attachments and the clashes found go with them.
-- name: DeleteSupportTeachers :exec
DELETE FROM support_teachers WHERE teacher_id BETWEEN -999999 AND -1;

-- name: DeleteTeachers :exec
DELETE FROM teachers WHERE id BETWEEN -999999 AND -1;

-- name: DeleteOffices :exec
DELETE FROM offices WHERE id < 0;
