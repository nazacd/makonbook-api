-- Mid-term and final exams (spec 35).

-- Exams ------------------------------------------------------------------------

-- Exams with a group in the admin's branches, newest first.
-- name: ListExams :many
SELECT e.* FROM exams e
WHERE EXISTS (SELECT 1 FROM exam_groups eg JOIN groups g ON g.id = eg.group_id
              WHERE eg.exam_id = e.id AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[])))
ORDER BY e.created_at DESC;

-- name: GetExam :one
SELECT * FROM exams WHERE id = @id;

-- name: InsertExam :one
INSERT INTO exams (kind, academic_year, title, created_by) VALUES (@kind, @academic_year, @title, @created_by)
RETURNING *;

-- name: UpdateExam :exec
UPDATE exams SET kind = @kind, academic_year = @academic_year, title = @title, updated_at = now() WHERE id = @id;

-- name: DeleteExam :exec
DELETE FROM exams WHERE id = @id;

-- name: ExamGroups :many
SELECT eg.exam_id, eg.group_id, eg.subject, g.name, g.discipline, g.office_id
FROM exam_groups eg JOIN groups g ON g.id = eg.group_id
WHERE eg.exam_id = ANY (@exam_ids::uuid[])
ORDER BY g.name, g.id;

-- name: InsertExamGroup :exec
INSERT INTO exam_groups (exam_id, group_id, subject) VALUES (@exam_id, @group_id, @subject)
ON CONFLICT (exam_id, group_id) DO UPDATE SET subject = EXCLUDED.subject;

-- name: DeleteExamGroupsExcept :exec
DELETE FROM exam_groups WHERE exam_id = @exam_id AND NOT (group_id = ANY (@keep::int[]));

-- Groups of these that already sit another exam of the same year and kind.
-- The groups of these ids in the admin's branches (and not removed).
-- name: GroupsInScope :many
SELECT id, name, discipline, office_id FROM groups
WHERE id = ANY (@ids::int[]) AND removed_at IS NULL
  AND (@all_offices::bool OR office_id = ANY (@office_ids::int[]));

-- Groups an exam may be for: the admin's, with students now.
-- name: GroupOptions :many
SELECT g.id, g.name, g.discipline, g.office_id, o.name AS office_name,
       (SELECT count(DISTINCT e.student_client_id) FROM enrollments e
        WHERE e.group_id = g.id AND (e.begin_date IS NULL OR e.begin_date <= @today::date)
          AND (e.end_date IS NULL OR e.end_date >= @today::date))::int AS students
FROM groups g LEFT JOIN offices o ON o.id = g.office_id
WHERE g.removed_at IS NULL AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
  AND EXISTS (SELECT 1 FROM enrollments e WHERE e.group_id = g.id
              AND (e.end_date IS NULL OR e.end_date >= @today::date))
ORDER BY g.name, g.id;

-- Teachers who teach in the admin's branches now: who may keep a room.
-- name: TeacherOptions :many
SELECT t.id, t.first_name, t.last_name FROM teachers t
WHERE t.deactivated_at IS NULL AND NOT t.fired AND EXISTS (
    SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id
    WHERE t.id = ANY (s.teacher_ids) AND g.removed_at IS NULL
      AND (s.end_date IS NULL OR s.end_date >= @today::date)
      AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[])))
ORDER BY t.last_name, t.first_name, t.id;

-- name: TeacherName :one
SELECT first_name, last_name FROM teachers WHERE id = @id;

-- Variants ---------------------------------------------------------------------

-- Tests kept for exams, with each subject's questions and the sitting that
-- used the test, if any.
-- name: Variants :many
SELECT t.id, t.code, t.title,
       count(*) FILTER (WHERE tq.subject = 'english')::int AS english,
       count(*) FILTER (WHERE tq.subject = 'english' AND q.status = 'approved')::int AS english_approved,
       count(*) FILTER (WHERE tq.subject = 'math')::int AS math,
       count(*) FILTER (WHERE tq.subject = 'math' AND q.status = 'approved')::int AS math_approved,
       s.id AS session_id, e.title AS exam_title
FROM practice_tests t
JOIN practice_test_questions tq ON tq.test_id = t.id
JOIN questions q ON q.id = tq.question_id
LEFT JOIN exam_sessions s ON s.test_id = t.id
LEFT JOIN exams e ON e.id = s.exam_id
WHERE t.exam
GROUP BY t.id, s.id, e.title
ORDER BY length(t.code), t.code;

-- name: TestByCode :one
SELECT t.id, t.code, t.title, t.exam,
       EXISTS (SELECT 1 FROM practice_test_versions v WHERE v.test_id = t.id)::bool AS published,
       (SELECT count(*) FROM practice_test_questions tq
        WHERE tq.test_id = t.id AND EXISTS (
            SELECT 1 FROM practice_test_questions o JOIN practice_tests ot ON ot.id = o.test_id
            WHERE o.question_id = tq.question_id AND o.test_id <> t.id AND NOT ot.exam))::int AS shared,
       EXISTS (SELECT 1 FROM exam_sessions s WHERE s.test_id = t.id)::bool AS used
FROM practice_tests t WHERE t.code = @code;

-- name: SetTestExam :exec
UPDATE practice_tests SET exam = @exam WHERE id = @id;

-- A variant's questions of one subject, in the paper's order.
-- name: SubjectQuestions :many
SELECT tq.question_id, tq.module, q.status FROM practice_test_questions tq
JOIN questions q ON q.id = tq.question_id
WHERE tq.test_id = @test_id AND tq.subject = @subject
ORDER BY tq.module, tq.position;

-- Sessions ---------------------------------------------------------------------

-- name: ExamSessions :many
SELECT s.*, t.code AS test_code, t.title AS test_title,
       coalesce(tc.first_name || ' ' || tc.last_name, '')::text AS teacher_name,
       count(st.id)::int AS seats,
       count(st.id) FILTER (WHERE st.status = 'pending')::int AS pending,
       count(st.id) FILTER (WHERE st.status = 'pending' AND st.entered_at IS NOT NULL)::int AS entered,
       count(st.id) FILTER (WHERE st.status = 'checked')::int AS checked,
       count(st.id) FILTER (WHERE st.status = 'absent')::int AS absent,
       count(st.id) FILTER (WHERE st.status = 'late')::int AS late,
       count(st.id) FILTER (WHERE st.status = 'annulled')::int AS annulled,
       count(a.id) FILTER (WHERE a.status = 'open')::int AS appeals
FROM exam_sessions s
JOIN practice_tests t ON t.id = s.test_id
LEFT JOIN teachers tc ON tc.id = s.teacher_id
LEFT JOIN exam_seats st ON st.session_id = s.id
LEFT JOIN exam_appeals a ON a.seat_id = st.id
WHERE s.exam_id = ANY (@exam_ids::uuid[])
GROUP BY s.id, t.code, t.title, tc.first_name, tc.last_name
ORDER BY s.subject, s.retake, s.starts_at;

-- name: GetSession :one
SELECT s.*, e.kind, e.academic_year, e.title AS exam_title
FROM exam_sessions s JOIN exams e ON e.id = s.exam_id WHERE s.id = @id;

-- name: LockSession :one
SELECT * FROM exam_sessions WHERE id = @id FOR UPDATE;

-- name: MainSession :one
SELECT * FROM exam_sessions WHERE exam_id = @exam_id AND subject = @subject AND NOT retake;

-- name: InsertSession :one
INSERT INTO exam_sessions (exam_id, subject, retake, test_id, starts_at, minutes, room, teacher_id, created_by)
VALUES (@exam_id, @subject, @retake, @test_id, @starts_at, @minutes, @room, sqlc.narg(teacher_id), @created_by)
RETURNING id;

-- name: UpdateSession :exec
UPDATE exam_sessions SET starts_at = @starts_at, minutes = @minutes, room = @room, teacher_id = sqlc.narg(teacher_id)
WHERE id = @id;

-- name: DeleteSession :exec
DELETE FROM exam_sessions WHERE id = @id;

-- name: SessionTouched :one
SELECT EXISTS (SELECT 1 FROM exam_seats WHERE session_id = @id AND (status <> 'pending' OR entered_at IS NOT NULL))::bool;

-- name: SetPublishAt :exec
UPDATE exam_sessions SET publish_at = sqlc.narg(publish_at) WHERE id = @id;

-- name: MarkPublished :exec
UPDATE exam_sessions SET published_at = now(), published_by = sqlc.narg(published_by), publish_at = NULL WHERE id = @id;

-- Sessions whose scheduled publication is due.
-- name: DueSessions :many
SELECT id FROM exam_sessions WHERE published_at IS NULL AND publish_at IS NOT NULL AND publish_at <= now();

-- Seats ------------------------------------------------------------------------

-- The exam's students in a subject now: of its groups in that subject, each
-- in the first such group by name.
-- name: SubjectStudents :many
SELECT DISTINCT ON (st.client_id) st.client_id, st.first_name, st.last_name, g.id AS group_id, g.name AS group_name
FROM exam_groups eg
JOIN groups g ON g.id = eg.group_id
JOIN enrollments en ON en.group_id = g.id
JOIN students st ON st.client_id = en.student_client_id AND st.deactivated_at IS NULL
WHERE eg.exam_id = @exam_id AND eg.subject = @subject
  AND (en.begin_date IS NULL OR en.begin_date <= @today::date) AND (en.end_date IS NULL OR en.end_date >= @today::date)
ORDER BY st.client_id, g.name, g.id;

-- name: InsertSeat :exec
INSERT INTO exam_seats (session_id, student_client_id, group_id) VALUES (@session_id, @student_client_id, @group_id)
ON CONFLICT (session_id, student_client_id) DO NOTHING;

-- Every seat of a session, with the student and the group.
-- name: SessionSeats :many
SELECT st.*, s.first_name, s.last_name, g.name AS group_name
FROM exam_seats st
JOIN students s ON s.client_id = st.student_client_id
JOIN groups g ON g.id = st.group_id
WHERE st.session_id = @session_id
ORDER BY g.name, s.last_name, s.first_name, s.client_id;

-- The exam's seats in a subject, other than this session's: what a retake is chosen from.
-- name: OtherSeats :many
SELECT st.student_client_id, st.status, s.starts_at
FROM exam_seats st JOIN exam_sessions s ON s.id = st.session_id
WHERE s.exam_id = @exam_id AND s.subject = @subject AND s.id <> @session_id
ORDER BY s.starts_at;

-- name: LockSeat :one
SELECT * FROM exam_seats WHERE id = @id FOR UPDATE;

-- name: UpdateSeat :exec
UPDATE exam_seats SET answers = @answers, correct = sqlc.narg(correct), total = sqlc.narg(total), status = @status,
    reason = @reason, entered_by = sqlc.narg(entered_by), entered_at = sqlc.narg(entered_at),
    checked_by = sqlc.narg(checked_by), checked_at = sqlc.narg(checked_at), updated_at = now()
WHERE id = @id;

-- name: InsertChange :exec
INSERT INTO exam_changes (seat_id, field, old_value, new_value, reason, changed_by)
VALUES (@seat_id, @field, @old_value, @new_value, @reason, @changed_by);

-- name: SessionChanges :many
SELECT c.* FROM exam_changes c JOIN exam_seats st ON st.id = c.seat_id
WHERE st.session_id = @session_id ORDER BY c.changed_at DESC, c.id DESC LIMIT 2000;

-- Re-checks ----------------------------------------------------------------------

-- Every re-check of the exams' seats in these branches (all: every branch), open first.
-- name: Appeals :many
SELECT a.*, st.session_id, st.student_client_id, st.group_id, st.correct, st.total, st.status AS seat_status,
       s.first_name, s.last_name, g.name AS group_name, se.exam_id, se.subject, se.retake, se.starts_at,
       e.kind, e.academic_year, e.title AS exam_title
FROM exam_appeals a
JOIN exam_seats st ON st.id = a.seat_id
JOIN exam_sessions se ON se.id = st.session_id
JOIN exams e ON e.id = se.exam_id
JOIN students s ON s.client_id = st.student_client_id
JOIN groups g ON g.id = st.group_id
WHERE @all_offices::bool OR g.office_id = ANY (@office_ids::int[])
ORDER BY (a.status = 'open') DESC, a.created_at DESC
LIMIT 300;

-- The re-checks of a session's seats.
-- name: SessionAppeals :many
SELECT a.* FROM exam_appeals a JOIN exam_seats st ON st.id = a.seat_id WHERE st.session_id = @session_id;

-- name: LockAppeal :one
SELECT * FROM exam_appeals WHERE id = @id FOR UPDATE;

-- name: OpenAppealOfSeat :one
SELECT * FROM exam_appeals WHERE seat_id = @seat_id AND status = 'open' FOR UPDATE;

-- name: ResolveAppeal :exec
UPDATE exam_appeals SET status = @status, response = @response, resolved_by = @resolved_by, resolved_at = now()
WHERE id = @id;

-- name: InsertAppeal :one
INSERT INTO exam_appeals (seat_id, reason) VALUES (@seat_id, @reason) RETURNING id;

-- Students -----------------------------------------------------------------------

-- name: StudentSeats :many
SELECT st.*, se.exam_id, se.subject, se.retake, se.test_id, se.starts_at, se.minutes, se.room, se.published_at,
       e.kind, e.academic_year, e.title AS exam_title, g.name AS group_name,
       a.id AS appeal_id, a.reason AS appeal_reason, a.status AS appeal_status, a.response AS appeal_response,
       a.created_at AS appeal_created_at, a.resolved_at AS appeal_resolved_at
FROM exam_seats st
JOIN exam_sessions se ON se.id = st.session_id
JOIN exams e ON e.id = se.exam_id
JOIN groups g ON g.id = st.group_id
LEFT JOIN exam_appeals a ON a.seat_id = st.id
WHERE st.student_client_id = @student
ORDER BY se.starts_at DESC;

-- name: SeatWithSession :one
SELECT st.*, se.exam_id, se.subject, se.retake, se.test_id, se.starts_at, se.minutes, se.room, se.teacher_id,
       se.published_at, e.kind, e.academic_year, e.title AS exam_title
FROM exam_seats st
JOIN exam_sessions se ON se.id = st.session_id
JOIN exams e ON e.id = se.exam_id
WHERE st.id = @id;

-- Reminders ----------------------------------------------------------------------

-- Seats not yet sat in sessions starting within a day.
-- name: ReminderSeats :many
SELECT st.id, st.student_client_id, st.reminded_day_at, st.reminded_hour_at,
       se.subject, se.retake, se.starts_at, se.minutes, se.room, e.kind
FROM exam_seats st
JOIN exam_sessions se ON se.id = st.session_id
JOIN exams e ON e.id = se.exam_id
WHERE st.status = 'pending' AND st.entered_at IS NULL
  AND se.starts_at > now() AND se.starts_at <= now() + interval '24 hours'
  AND (st.reminded_day_at IS NULL OR st.reminded_hour_at IS NULL);

-- name: MarkRemindedDay :execrows
UPDATE exam_seats SET reminded_day_at = now() WHERE id = @id AND reminded_day_at IS NULL;

-- name: MarkRemindedHour :execrows
UPDATE exam_seats SET reminded_hour_at = now(), reminded_day_at = coalesce(reminded_day_at, now())
WHERE id = @id AND reminded_hour_at IS NULL;

-- Notifications and grades -------------------------------------------------------

-- name: Notify :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
VALUES (@person_kind, @person_id, 'exam', @title, @body, @link);

-- A result the exam gives (spec 30): one per student, group and exam.
-- name: UpsertTermGrade :exec
INSERT INTO term_grades (student_client_id, group_id, exam_id, academic_year, term, score, maximum, awarded_on, updated_by)
VALUES (@student_client_id, @group_id, @exam_id, @academic_year, @term, @score, @maximum, @awarded_on, @updated_by)
ON CONFLICT (student_client_id, group_id, exam_id) WHERE exam_id IS NOT NULL DO UPDATE
    SET academic_year = EXCLUDED.academic_year, term = EXCLUDED.term, score = EXCLUDED.score, maximum = EXCLUDED.maximum,
        awarded_on = EXCLUDED.awarded_on, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: DeleteTermGrade :exec
DELETE FROM term_grades WHERE student_client_id = @student_client_id AND group_id = @group_id AND exam_id = @exam_id;

-- Of these groups, those with a seat in the exam.
-- name: SeatedGroups :many
SELECT DISTINCT g.name FROM exam_seats st
JOIN exam_sessions s ON s.id = st.session_id
JOIN groups g ON g.id = st.group_id
WHERE s.exam_id = @exam_id AND st.group_id = ANY (@group_ids::int[])
ORDER BY g.name;

-- name: AnyPublished :one
SELECT EXISTS (SELECT 1 FROM exam_sessions WHERE exam_id = @exam_id AND published_at IS NOT NULL)::bool;

-- The student's newest published, checked paper in the exam's subject, but this one.
-- name: OtherPublishedChecked :one
SELECT st.correct, st.total, st.group_id, se.starts_at FROM exam_seats st
JOIN exam_sessions se ON se.id = st.session_id
WHERE se.exam_id = @exam_id AND se.subject = @subject AND st.student_client_id = @student AND st.id <> @seat_id
  AND se.published_at IS NOT NULL AND st.status = 'checked' AND st.correct IS NOT NULL
ORDER BY se.published_at DESC LIMIT 1;

-- name: TeacherActive :one
SELECT EXISTS (SELECT 1 FROM teachers WHERE id = @id AND deactivated_at IS NULL AND NOT fired)::bool;

-- Course grades (spec 40) --------------------------------------------------------

-- name: GradeSettings :one
SELECT rating_weight, monthly_weight, midterm_weight, final_weight, drop_lowest_monthly, scale, updated_by, updated_at
FROM grade_settings;

-- name: SaveGradeSettings :exec
UPDATE grade_settings SET rating_weight = @rating_weight, monthly_weight = @monthly_weight, midterm_weight = @midterm_weight,
    final_weight = @final_weight, drop_lowest_monthly = @drop_lowest_monthly, scale = @scale, updated_by = @updated_by,
    updated_at = now();

-- The exams of these groups that have a main sitting in the group's subject:
-- its day puts the exam in one of the group's courses.
-- name: GradeExams :many
SELECT eg.group_id, e.id, e.kind, e.title, s.starts_at, (s.published_at IS NOT NULL)::bool AS published
FROM exam_groups eg
JOIN exams e ON e.id = eg.exam_id
JOIN exam_sessions s ON s.exam_id = e.id AND s.subject = eg.subject AND NOT s.retake
WHERE eg.group_id = ANY (@group_ids::int[])
ORDER BY s.starts_at, e.id;

-- The results in these groups (spec 30), of one student or (0) everyone.
-- name: GradeResults :many
SELECT t.student_client_id, t.group_id, t.exam_id, t.term, t.score, t.maximum, t.awarded_on
FROM term_grades t
WHERE t.group_id = ANY (@group_ids::int[]) AND (@student::int = 0 OR t.student_client_id = @student::int);

-- Published papers that gave no result (absent, late, annulled), the latest
-- sitting last.
-- name: GradeMissed :many
SELECT st.student_client_id, st.group_id, s.exam_id, st.status
FROM exam_seats st JOIN exam_sessions s ON s.id = st.session_id
WHERE st.group_id = ANY (@group_ids::int[]) AND (@student::int = 0 OR st.student_client_id = @student::int)
  AND s.published_at IS NOT NULL AND st.status IN ('absent', 'late', 'annulled')
ORDER BY s.starts_at, st.id;

-- Ratings in these groups (spec 29): the five in halves add up to a percent.
-- name: GradeRatings :many
SELECT student_client_id, group_id, lesson_date, (homework + progress + activity + attendance + behavior)::int AS points
FROM lesson_ratings
WHERE group_id = ANY (@group_ids::int[]) AND (@student::int = 0 OR student_client_id = @student::int);

-- A group's students now, and these others (who have something in it).
-- name: GradeStudents :many
SELECT st.client_id, st.first_name, st.last_name,
       EXISTS (SELECT 1 FROM enrollments e WHERE e.group_id = @group_id AND e.student_client_id = st.client_id
               AND (e.begin_date IS NULL OR e.begin_date <= @today::date)
               AND (e.end_date IS NULL OR e.end_date >= @today::date))::bool AS current
FROM students st
WHERE st.client_id = ANY (@others::int[])
   OR (st.deactivated_at IS NULL AND EXISTS (
        SELECT 1 FROM enrollments e WHERE e.group_id = @group_id AND e.student_client_id = st.client_id
          AND (e.begin_date IS NULL OR e.begin_date <= @today::date) AND (e.end_date IS NULL OR e.end_date >= @today::date)))
ORDER BY st.last_name, st.first_name, st.client_id;

-- The groups a student may have a grade in: theirs now, and any with a result,
-- a paper or a rating of theirs.
-- name: StudentGradeGroups :many
SELECT g.id, g.name FROM groups g
WHERE g.id IN (
    SELECT e.group_id FROM enrollments e WHERE e.student_client_id = @student
      AND (e.begin_date IS NULL OR e.begin_date <= @today::date) AND (e.end_date IS NULL OR e.end_date >= @today::date)
    UNION SELECT t.group_id FROM term_grades t WHERE t.student_client_id = @student
    UNION SELECT st.group_id FROM exam_seats st WHERE st.student_client_id = @student
    UNION SELECT r.group_id FROM lesson_ratings r WHERE r.student_client_id = @student)
ORDER BY g.name, g.id;
