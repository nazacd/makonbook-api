-- The examiners' test library (spec 40.5).

-- Tests ------------------------------------------------------------------------

-- Every test with what the list shows: its questions, how many are flagged
-- and not yet checked, and the sitting that has it.
-- name: ListTests :many
SELECT t.*,
       (SELECT count(*) FROM exam_test_questions q WHERE q.test_id = t.id)::int AS questions,
       (SELECT count(*) FROM exam_test_questions q WHERE q.test_id = t.id AND q.checked_at IS NOT NULL)::int AS checked,
       (SELECT count(*) FROM exam_test_questions q
        WHERE q.test_id = t.id AND q.checked_at IS NULL AND cardinality(q.flags) > 0)::int AS flagged,
       s.id AS session_id, e.title AS session_exam
FROM exam_tests t
LEFT JOIN exam_sessions s ON s.paper_id = t.id
LEFT JOIN exams e ON e.id = s.exam_id
ORDER BY t.created_at DESC;

-- name: GetTest :one
SELECT t.*,
       (SELECT count(*) FROM exam_test_questions q WHERE q.test_id = t.id)::int AS questions,
       (SELECT count(*) FROM exam_test_questions q WHERE q.test_id = t.id AND q.checked_at IS NOT NULL)::int AS checked,
       (SELECT count(*) FROM exam_test_questions q
        WHERE q.test_id = t.id AND q.checked_at IS NULL AND cardinality(q.flags) > 0)::int AS flagged,
       s.id AS session_id, e.title AS session_exam
FROM exam_tests t
LEFT JOIN exam_sessions s ON s.paper_id = t.id
LEFT JOIN exams e ON e.id = s.exam_id
WHERE t.id = @id;

-- The test, locked for a change.
-- name: LockTest :one
SELECT t.*, EXISTS (SELECT 1 FROM exam_sessions s WHERE s.paper_id = t.id)::bool AS used
FROM exam_tests t WHERE t.id = @id FOR UPDATE;

-- name: NextNumber :one
SELECT nextval('exam_test_number')::bigint;

-- name: CodeTaken :one
SELECT EXISTS (SELECT 1 FROM exam_tests WHERE code = @code AND id <> @id)::bool;

-- name: InsertTest :one
INSERT INTO exam_tests (code, title, subject, level, kinds, source, state, created_by, original_name)
VALUES (@code, @title, @subject, @level, @kinds, 'import', 'importing', @created_by, @original_name)
RETURNING id;

-- name: SetOriginal :exec
UPDATE exam_tests SET original_file = @original_file, original_pages = sqlc.narg(original_pages), updated_at = now()
WHERE id = @id;

-- name: UpdateMeta :exec
UPDATE exam_tests SET code = @code, title = @title, subject = @subject, level = @level, kinds = @kinds,
                      modules = @modules, note = @note, updated_at = now()
WHERE id = @id;

-- name: SetState :exec
UPDATE exam_tests SET state = @state, updated_at = now(),
                      approved_by = CASE WHEN @state::text = 'ready' THEN sqlc.narg(approved_by) END,
                      approved_at = CASE WHEN @state::text = 'ready' THEN now() END
WHERE id = @id;

-- The content changed: the PDFs are older than it now.
-- name: Touch :exec
UPDATE exam_tests SET revision = revision + 1, updated_at = now() WHERE id = @id;

-- The PDFs made from this revision.
-- name: SetBuilt :exec
UPDATE exam_tests SET booklet_file = @booklet_file, key_file = @key_file, built_revision = @revision::int,
                      tried_revision = @revision::int, built_at = now(), build_error = NULL
WHERE id = @id;

-- name: SetBuildError :exec
UPDATE exam_tests SET build_error = @build_error, tried_revision = @revision::int WHERE id = @id;

-- Tests whose PDFs are older than their content, edited a while ago and not
-- tried at this revision, with no job open: the worker remakes them.
-- name: StaleTests :many
SELECT t.id FROM exam_tests t
WHERE t.state IN ('review', 'ready') AND t.tried_revision IS DISTINCT FROM t.revision
  AND t.updated_at < now() - make_interval(secs => @quiet_seconds::int)
  AND EXISTS (SELECT 1 FROM exam_test_questions q WHERE q.test_id = t.id)
  AND NOT EXISTS (SELECT 1 FROM exam_test_jobs j WHERE j.test_id = t.id AND j.finished_at IS NULL)
ORDER BY t.updated_at LIMIT 5;

-- name: DeleteTest :exec
DELETE FROM exam_tests WHERE id = @id;

-- name: TestFiles :one
SELECT code, title, original_file, original_name, booklet_file, key_file FROM exam_tests WHERE id = @id;

-- Questions --------------------------------------------------------------------

-- name: Questions :many
SELECT * FROM exam_test_questions WHERE test_id = @test_id ORDER BY number;

-- name: Question :one
SELECT * FROM exam_test_questions WHERE test_id = @test_id AND number = @number;

-- name: InsertQuestion :exec
INSERT INTO exam_test_questions (test_id, number, module, type, passage, stem, choices, figures, correct, accepted,
                                 explanation, domain, skill, difficulty, source_key, solves, flags, page)
VALUES (@test_id, @number, @module, @type, sqlc.narg(passage), @stem, sqlc.narg(choices), @figures, sqlc.narg(correct),
        sqlc.narg(accepted), @explanation, @domain, @skill, sqlc.narg(difficulty), sqlc.narg(source_key), @solves, @flags,
        sqlc.narg(page));

-- An examiner's edit: the question is checked by them.
-- name: UpdateQuestion :exec
UPDATE exam_test_questions
SET module = @module, type = @type, passage = sqlc.narg(passage), stem = @stem, choices = sqlc.narg(choices),
    figures = @figures, correct = sqlc.narg(correct), accepted = sqlc.narg(accepted), explanation = @explanation,
    domain = @domain, skill = @skill, difficulty = sqlc.narg(difficulty),
    checked_by = @checked_by, checked_at = now()
WHERE test_id = @test_id AND number = @number;

-- name: SetChecked :exec
UPDATE exam_test_questions
SET checked_by = sqlc.narg(checked_by), checked_at = CASE WHEN sqlc.narg(checked_by)::text IS NULL THEN NULL ELSE now() END
WHERE test_id = @test_id AND number = @number;

-- name: DeleteQuestion :exec
DELETE FROM exam_test_questions WHERE test_id = @test_id AND number = @number;

-- Numbers from @first up move by @by (through a gap, the key being unique).
-- name: ShiftQuestions :exec
UPDATE exam_test_questions SET number = number + 10000 WHERE test_id = @test_id AND number >= @first;

-- name: UnshiftQuestions :exec
UPDATE exam_test_questions SET number = number - 10000 + @by::int WHERE test_id = @test_id AND number >= 10000;

-- name: DeleteQuestions :exec
DELETE FROM exam_test_questions WHERE test_id = @test_id;

-- name: SetFigures :exec
UPDATE exam_test_questions SET figures = @figures WHERE test_id = @test_id AND number = @number;

-- Jobs -------------------------------------------------------------------------

-- name: OpenJob :one
SELECT * FROM exam_test_jobs WHERE test_id = @test_id AND finished_at IS NULL;

-- name: LastJob :one
SELECT * FROM exam_test_jobs WHERE test_id = @test_id ORDER BY id DESC LIMIT 1;

-- The open jobs of the tests listed (one each at most).
-- name: OpenJobs :many
SELECT * FROM exam_test_jobs WHERE finished_at IS NULL;

-- name: InsertJob :one
INSERT INTO exam_test_jobs (test_id, kind, created_by, data) VALUES (@test_id, @kind, @created_by, @data) RETURNING id;

-- The next job of a kind to run: queued, or one whose worker stopped
-- beating (a restart), oldest first; taken by this worker.
-- name: ClaimJob :one
UPDATE exam_test_jobs SET heartbeat_at = now(), attempts = attempts + 1
WHERE id = (SELECT id FROM exam_test_jobs
            WHERE exam_test_jobs.kind = sqlc.arg(job_kind)::text AND finished_at IS NULL
              AND (heartbeat_at IS NULL OR heartbeat_at < now() - interval '3 minutes')
            ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;

-- name: BeatJob :exec
UPDATE exam_test_jobs SET heartbeat_at = now() WHERE id = @id;

-- Where a job is, with what its steps found so far.
-- name: SaveJob :exec
UPDATE exam_test_jobs SET step = @step, done = @done, total = @total, data = @data, heartbeat_at = now(),
                          tokens_in = tokens_in + @tokens_in::bigint, tokens_out = tokens_out + @tokens_out::bigint
WHERE id = @id;

-- name: FinishJob :exec
UPDATE exam_test_jobs SET finished_at = now(), error = sqlc.narg(error), heartbeat_at = now() WHERE id = @id;

-- Run again from where it stopped.
-- name: ReopenJob :exec
UPDATE exam_test_jobs SET finished_at = NULL, error = NULL, heartbeat_at = NULL, attempts = 0 WHERE id = @id;

-- The import's steps ---------------------------------------------------------------

-- name: SetSourceKey :exec
UPDATE exam_test_questions SET source_key = @source_key WHERE test_id = @test_id AND number = @number;

-- name: SetFiguresAndFlags :exec
UPDATE exam_test_questions SET figures = @figures, flags = @flags WHERE test_id = @test_id AND number = @number;

-- name: AddSolve :exec
UPDATE exam_test_questions SET solves = solves || jsonb_build_array(@solve::jsonb)
WHERE test_id = @test_id AND number = @number;

-- What the solutions and the key decided.
-- name: SetOutcome :exec
UPDATE exam_test_questions
SET correct = sqlc.narg(correct), accepted = sqlc.narg(accepted), explanation = @explanation, domain = @domain,
    skill = @skill, difficulty = sqlc.narg(difficulty), flags = @flags
WHERE test_id = @test_id AND number = @number;

-- name: SetModules :exec
UPDATE exam_tests SET modules = @modules, updated_at = now() WHERE id = @id;
