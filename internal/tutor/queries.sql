-- Guides ----------------------------------------------------------------------

-- name: GetGuide :one
SELECT guide, model FROM tutor_guides WHERE question_id = @question_id AND version = @version;

-- name: PutGuide :exec
INSERT INTO tutor_guides (question_id, version, guide, model) VALUES (@question_id, @version, @guide, @model)
ON CONFLICT (question_id, version) DO NOTHING;

-- Approved questions whose current version has no guide yet (the batch).
-- name: MissingGuides :many
SELECT q.id FROM questions q
WHERE q.status = 'approved'
  AND NOT EXISTS (SELECT 1 FROM tutor_guides g WHERE g.question_id = q.id AND g.version = q.version)
ORDER BY q.id
LIMIT @lim;

-- What a student may be helped with ---------------------------------------------

-- name: AssessmentFor :one
SELECT id, kind, finished_at, question_ids, practice, competition_id, assignment_id, answers
FROM roadmap_assessments WHERE id = @id AND student_client_id = @student::int;

-- Whether a competition has ended (its attempt can be reviewed then).
-- name: CompetitionEnded :one
SELECT (ends_at < now())::boolean FROM competitions WHERE id = @id;

-- Whether a question of a practice set at one's own pace was checked.
-- name: Checked :one
SELECT EXISTS (SELECT 1 FROM question_answers WHERE assessment_id = @assessment_id AND question_id = @question_id)::boolean;

-- Whether the student has answered a question in work that is over: a
-- finished set, a checked one, or a mock test whose attempt reached us.
-- name: Answered :one
SELECT (
  EXISTS (SELECT 1 FROM question_answers a
          LEFT JOIN roadmap_assessments r ON r.id = a.assessment_id
          WHERE a.student_client_id = @student::int AND a.question_id = @question_id
            AND (r.id IS NULL OR r.finished_at IS NOT NULL OR r.kind = 'practice'))
  OR EXISTS (SELECT 1 FROM practice_attempts t
             JOIN practice_test_questions q ON q.test_id = t.test_id AND q.subject = ANY (t.sections)
             WHERE t.student_client_id = @student::int AND q.question_id = @question_id)
)::boolean;

-- Whether the student has finished a homework with a teacher's own question.
-- name: AnsweredOwn :one
SELECT EXISTS (SELECT 1 FROM roadmap_assessments r
               WHERE r.student_client_id = @student::int AND r.finished_at IS NOT NULL AND r.assignment_id IS NOT NULL
                 AND @question_id::uuid = ANY (r.question_ids))::boolean;

-- Conversations -----------------------------------------------------------------

-- name: InsertThread :one
INSERT INTO tutor_threads (student_client_id, question_id, remix_id, assessment_id, mode)
VALUES (@student, @question_id, sqlc.narg('remix_id'), sqlc.narg('assessment_id'), @mode)
RETURNING *;

-- name: GetThread :one
SELECT * FROM tutor_threads WHERE id = @id AND student_client_id = @student;

-- name: TouchThread :exec
UPDATE tutor_threads SET updated_at = now(), step = @step WHERE id = @id;

-- A student's conversations about a question (or a remix), newest first.
-- name: ThreadsFor :many
SELECT t.*, (SELECT count(*) FROM tutor_messages m WHERE m.thread_id = t.id)::int AS messages
FROM tutor_threads t
WHERE t.student_client_id = @student AND t.question_id = @question_id
  AND t.remix_id IS NOT DISTINCT FROM sqlc.narg('remix_id')::uuid
ORDER BY t.updated_at DESC
LIMIT 20;

-- name: InsertMessage :one
INSERT INTO tutor_messages (thread_id, role, body, model, tokens_in, tokens_out, counted)
VALUES (@thread_id, @role, @body, @model, @tokens_in, @tokens_out, @counted)
RETURNING *;

-- name: ThreadMessages :many
SELECT * FROM tutor_messages WHERE thread_id = @thread_id ORDER BY id;

-- What a student sent today that a model answered (the day's allowance).
-- name: CountedSince :one
SELECT count(*)::int FROM tutor_messages m
JOIN tutor_threads t ON t.id = m.thread_id
WHERE t.student_client_id = @student AND m.counted AND m.created_at >= @since;

-- Everyone's model answers since a moment (the school's daily cap).
-- name: AllCountedSince :one
SELECT count(*)::int FROM tutor_messages WHERE counted AND created_at >= @since;

-- Help counts for teachers ------------------------------------------------------

-- name: AddHelp :exec
INSERT INTO tutor_help (assessment_id, question_id, student_client_id, hints, asks, solved_together)
VALUES (@assessment_id, @question_id, @student, @hints, @asks, @solved)
ON CONFLICT (assessment_id, question_id) DO UPDATE
SET hints = tutor_help.hints + EXCLUDED.hints,
    asks = tutor_help.asks + EXCLUDED.asks,
    solved_together = tutor_help.solved_together OR EXCLUDED.solved_together;

-- name: HelpFor :many
SELECT * FROM tutor_help WHERE assessment_id = ANY (@ids::uuid[]);

-- How many hints of a question a student has opened in an assessment.
-- name: HintsOpened :one
SELECT coalesce((SELECT hints FROM tutor_help WHERE assessment_id = @assessment_id AND question_id = @question_id), 0)::int;

-- Remixes -----------------------------------------------------------------------

-- A kept remix of a question the student hasn't had yet.
-- name: UnseenRemix :one
SELECT r.* FROM tutor_remixes r
WHERE r.question_id = @question_id AND r.version = @version AND r.level = @level
  AND NOT EXISTS (SELECT 1 FROM tutor_remix_seen s WHERE s.remix_id = r.id AND s.student_client_id = @student)
ORDER BY r.created_at
LIMIT 1;

-- name: InsertRemix :one
INSERT INTO tutor_remixes (question_id, version, content, model, made_for, level) VALUES (@question_id, @version, @content, @model, @made_for, @level)
RETURNING *;

-- A student's remix tries since a moment, oldest first (their allowance).
-- name: RemixTriesSince :many
SELECT ok, created_at FROM tutor_remix_tries
WHERE student_client_id = @student AND created_at >= @since
ORDER BY created_at;

-- name: InsertRemixTry :exec
INSERT INTO tutor_remix_tries (student_client_id, question_id, ok, created_at) VALUES (@student, @question_id, @ok, @created_at);

-- name: GetRemix :one
SELECT * FROM tutor_remixes WHERE id = @id;

-- name: SeeRemix :exec
INSERT INTO tutor_remix_seen (student_client_id, remix_id) VALUES (@student, @remix_id)
ON CONFLICT DO NOTHING;

-- name: GetSeen :one
SELECT * FROM tutor_remix_seen WHERE student_client_id = @student AND remix_id = @remix_id;

-- name: AnswerRemix :exec
UPDATE tutor_remix_seen SET answer = @answer, correct = @correct
WHERE student_client_id = @student AND remix_id = @remix_id AND answer IS NULL;

-- A course's exercise (spec 43.1: a homework mistake) ---------------------------

-- name: InsertCourseThread :one
INSERT INTO tutor_threads (student_client_id, course, course_item, mode)
VALUES (@student, @course, @course_item, 'ask')
RETURNING *;

-- Mako declined to explain a course's exercise to the student.
-- name: InsertCourseRefusal :one
INSERT INTO tutor_threads (student_client_id, course, course_item, mode, refused_at)
VALUES (@student, @course, @course_item, 'ask', now())
RETURNING id;

-- name: CourseRefused :one
SELECT EXISTS (SELECT 1 FROM tutor_threads
               WHERE student_client_id = @student AND course = @course AND course_item = @course_item AND refused_at IS NOT NULL);

-- The student's kept explanation of a course's exercise: its thread's last
-- Mako message.
-- name: CourseExplanation :one
SELECT t.id AS thread_id, m.body
FROM tutor_threads t
JOIN tutor_messages m ON m.thread_id = t.id AND m.role = 'mako'
WHERE t.student_client_id = @student AND t.course = @course AND t.course_item = @course_item
ORDER BY m.id DESC
LIMIT 1;

-- "Report this answer" (spec 45.5) ----------------------------------------------

-- An answer of Mako in one of the student's conversations, with what they had
-- asked and what the conversation is about.
-- name: AnswerToReport :one
SELECT m.id, m.body, m.model, t.question_id, t.remix_id, t.course, t.course_item,
       coalesce((SELECT p.body FROM tutor_messages p WHERE p.thread_id = m.thread_id AND p.role = 'student' AND p.id < m.id
                 ORDER BY p.id DESC LIMIT 1), '')::text AS asked
FROM tutor_messages m
JOIN tutor_threads t ON t.id = m.thread_id
WHERE m.id = @id AND m.role = 'mako' AND t.student_client_id = @student;

-- The explanation of a homework mistake: its conversation's only answer.
-- name: ExplanationID :one
SELECT m.id FROM tutor_messages m
JOIN tutor_threads t ON t.id = m.thread_id
WHERE t.id = @thread_id AND t.student_client_id = @student AND t.course IS NOT NULL AND m.role = 'mako'
ORDER BY m.id DESC
LIMIT 1;

-- A course's exercise as the student reads it, from the live version.
-- name: CourseItemText :one
SELECT i.student FROM foundation_items i
JOIN foundation_versions v ON v.version = i.version
WHERE v.course_id = @course::text AND i.item_id = @item::text
ORDER BY i.version DESC
LIMIT 1;

-- A student's reports are stored one at a time, so the day's limit holds.
-- name: LockReports :exec
SELECT pg_advisory_xact_lock(hashtextextended('tutor_reports:' || @student::int, 0));

-- name: InsertReport :execrows
INSERT INTO tutor_reports (student_client_id, target, kind, question_id, course, course_item, question, asked, answer, model, reason, note)
VALUES (@student, @target, @kind, sqlc.narg('question_id'), sqlc.narg('course'), sqlc.narg('course_item'), @question, @asked, @answer, @model, @reason, @note)
ON CONFLICT (student_client_id, target) DO NOTHING;

-- name: HasReported :one
SELECT EXISTS (SELECT 1 FROM tutor_reports WHERE student_client_id = @student AND target = @target);

-- name: ReportsSince :one
SELECT count(*)::int FROM tutor_reports WHERE student_client_id = @student AND created_at >= @since;

-- Which answers the student has reported.
-- name: ReportedTargets :many
SELECT target FROM tutor_reports WHERE student_client_id = @student AND target = ANY (@targets::text[]);

-- name: AdminReports :many
SELECT sqlc.embed(r), s.first_name, s.last_name
FROM tutor_reports r JOIN students s ON s.client_id = r.student_client_id
WHERE r.status = @status AND r.id < @before
ORDER BY r.id DESC
LIMIT @lim;

-- name: AdminReport :one
SELECT sqlc.embed(r), s.first_name, s.last_name
FROM tutor_reports r JOIN students s ON s.client_id = r.student_client_id
WHERE r.id = @id;

-- Setting it as it is already changes nothing (who resolved it stays).
-- name: SetReportStatus :exec
UPDATE tutor_reports
SET status = @status::text,
    resolved_at = CASE WHEN @status::text = 'resolved' THEN now() END,
    resolved_by = CASE WHEN @status::text = 'resolved' THEN @by::text END
WHERE id = @id AND status <> @status::text;
