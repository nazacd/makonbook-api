-- Teachers' own homework, their saved sets and the homework reminder (spec 46).

-- Settings and limits -----------------------------------------------------------

-- name: Settings :one
SELECT * FROM homework_settings;

-- reminders_since moves only when the reminders are switched on.
-- name: SaveSettings :exec
UPDATE homework_settings
SET import_on = @import_on, max_mb = @max_mb, max_pages = @max_pages, per_day = @per_day, month_dollars = @month_dollars,
    reminders_since = CASE WHEN @reminders_on::bool AND NOT reminders_on THEN @now::timestamptz ELSE reminders_since END,
    reminders_on = @reminders_on, updated_by = @updated_by, updated_at = @now::timestamptz;

-- One import at a time is counted and let in.
-- name: LockLimits :exec
SELECT pg_advisory_xact_lock(@key::bigint);

-- name: ImportsBy :one
SELECT count(*)::int FROM homework_imports WHERE teacher_id = @teacher_id AND created_at >= @since;

-- name: ImportsSince :one
SELECT count(*)::int FROM homework_imports WHERE created_at >= @since;

-- Uploads -------------------------------------------------------------------------

-- The same key again changes nothing.
-- name: StartUpload :exec
INSERT INTO homework_uploads (teacher_id, key, size, name, subject, title)
VALUES (@teacher_id, @key, @size, @name, @subject, @title)
ON CONFLICT (teacher_id, key) DO NOTHING;

-- A teacher's unfinished uploads but the latest few: their parts take room.
-- name: DropSpareUploads :exec
DELETE FROM homework_uploads u
WHERE u.teacher_id = @teacher_id AND u.set_id IS NULL
  AND u.id NOT IN (SELECT x.id FROM homework_uploads x WHERE x.teacher_id = @teacher_id AND x.set_id IS NULL ORDER BY x.id DESC LIMIT @keep);

-- name: GetUpload :one
SELECT * FROM homework_uploads WHERE teacher_id = @teacher_id AND key = @key;

-- name: LockUpload :one
SELECT * FROM homework_uploads WHERE teacher_id = @teacher_id AND key = @key FOR UPDATE;

-- name: UploadParts :many
SELECT n FROM homework_upload_parts WHERE upload_id = @upload_id ORDER BY n;

-- name: PutPart :exec
INSERT INTO homework_upload_parts (upload_id, n, body) VALUES (@upload_id, @n, @body)
ON CONFLICT (upload_id, n) DO UPDATE SET body = EXCLUDED.body;

-- name: PartBodies :many
SELECT body FROM homework_upload_parts WHERE upload_id = @upload_id ORDER BY n;

-- name: UploadDone :exec
UPDATE homework_uploads SET set_id = @set_id WHERE id = @id;

-- name: DropParts :exec
DELETE FROM homework_upload_parts WHERE upload_id = @upload_id;

-- Uploads never finished, and the keys of those that were, after a while.
-- name: DropOldUploads :execrows
DELETE FROM homework_uploads
WHERE (set_id IS NULL AND created_at < @unfinished) OR created_at < @finished;

-- Sets ------------------------------------------------------------------------------

-- name: InsertSet :one
INSERT INTO homework_sets (id, teacher_id, title, subject, state, file, file_name, file_sha, pages)
VALUES (@id, @teacher_id, @title, @subject, 'reading', @file, @file_name, @file_sha, sqlc.narg(pages))
RETURNING *;

-- The teacher's latest set made from the same file.
-- name: SetOfFile :one
SELECT * FROM homework_sets WHERE teacher_id = @teacher_id AND file_sha = @file_sha AND state <> 'failed'
ORDER BY created_at DESC LIMIT 1;

-- name: GetSet :one
SELECT * FROM homework_sets WHERE id = @id;

-- name: LockSet :one
SELECT * FROM homework_sets WHERE id = @id AND teacher_id = @teacher_id FOR UPDATE;

-- name: LockSetByID :one
SELECT * FROM homework_sets WHERE id = @id FOR UPDATE;

-- Last used first: given, or made.
-- name: ListSets :many
SELECT s.* FROM homework_sets s
WHERE s.teacher_id = @teacher_id AND (s.archived_at IS NOT NULL) = @archived::bool
  AND (@q::text = '' OR s.title ILIKE '%' || @q::text || '%')
ORDER BY greatest(s.created_at, (SELECT max(a.created_at) FROM assignments a WHERE a.set_id = s.id)) DESC, s.id
LIMIT @lim OFFSET @off;

-- name: CountSets :one
SELECT count(*)::int FROM homework_sets
WHERE teacher_id = @teacher_id AND (archived_at IS NOT NULL) = @archived::bool
  AND (@q::text = '' OR title ILIKE '%' || @q::text || '%');

-- The sets used or made last (the "give" screen), those with nothing left to
-- check first.
-- name: RecentSets :many
SELECT s.* FROM homework_sets s
WHERE s.teacher_id = @teacher_id AND s.archived_at IS NULL AND s.state <> 'failed'
ORDER BY (s.state = 'read' AND NOT EXISTS (SELECT 1 FROM homework_set_questions q
             WHERE q.set_id = s.id AND NOT q.left_out AND q.checked_at IS NULL AND cardinality(q.flags) > 0)) DESC,
         greatest(s.created_at, (SELECT max(a.created_at) FROM assignments a WHERE a.set_id = s.id)) DESC
LIMIT @lim;

-- What a set's questions come to.
-- name: SetCounts :many
SELECT set_id,
       (count(*) FILTER (WHERE NOT left_out))::int AS questions,
       (count(*) FILTER (WHERE NOT left_out AND checked_at IS NULL AND cardinality(flags) > 0))::int AS to_check,
       (count(*) FILTER (WHERE left_out))::int AS left_out,
       coalesce(sum(jsonb_array_length(figures)) FILTER (WHERE NOT left_out), 0)::int AS pictures
FROM homework_set_questions WHERE set_id = ANY (@ids::uuid[]) GROUP BY set_id;

-- To whom sets were given, latest first.
-- name: SetGiven :many
SELECT a.set_id, a.group_id, g.name AS group_name, count(*)::int AS times, max(a.created_at)::timestamptz AS last_at
FROM assignments a JOIN groups g ON g.id = a.group_id
WHERE a.set_id = ANY (@ids::uuid[])
GROUP BY a.set_id, a.group_id, g.name ORDER BY max(a.created_at) DESC, a.group_id;

-- name: SaveSet :exec
UPDATE homework_sets SET title = @title, archived_at = CASE WHEN @archived::bool THEN coalesce(archived_at, now()) END, updated_at = now()
WHERE id = @id;

-- name: TouchSet :exec
UPDATE homework_sets SET updated_at = now() WHERE id = @id;

-- name: AddOldFiles :exec
UPDATE homework_sets SET old_files = old_files || @files::text[] WHERE id = @id;

-- name: DeleteSet :exec
DELETE FROM homework_sets WHERE id = @id;

-- name: SetState :exec
UPDATE homework_sets SET state = @state, problem = sqlc.narg(problem), updated_at = now() WHERE id = @id;

-- name: SetPages :exec
UPDATE homework_sets SET pages = @pages WHERE id = @id;

-- name: SetNote :exec
UPDATE homework_sets SET note = @note WHERE id = @id;

-- name: SetPageFile :exec
UPDATE homework_sets SET page_files = page_files || jsonb_build_object(@page::text, @file::text) WHERE id = @id;

-- Questions ---------------------------------------------------------------------------

-- name: Questions :many
SELECT * FROM homework_set_questions WHERE set_id = @set_id ORDER BY number;

-- name: QuestionByNumber :one
SELECT * FROM homework_set_questions WHERE set_id = @set_id AND number = @number;

-- name: QuestionByID :one
SELECT * FROM homework_set_questions WHERE set_id = @set_id AND id = @id;

-- name: InsertQuestion :one
INSERT INTO homework_set_questions (set_id, number, label, module, type, passage, stem, choices, figures, correct, accepted, explanation,
                                    domain, skill, difficulty, flags, unclear, page, checked_at, edited_at, list_order, list_order_set)
VALUES (@set_id, @number, @label, @module, @type, sqlc.narg(passage), @stem, sqlc.narg(choices), @figures, sqlc.narg(correct),
        sqlc.narg(accepted), @explanation, @domain, @skill, sqlc.narg(difficulty), @flags, @unclear, sqlc.narg(page),
        sqlc.narg(checked_at), sqlc.narg(edited_at), sqlc.narg(list_order), @list_order_set)
RETURNING *;

-- A teacher's change. content: what students or Mako read changed (a new version).
-- name: UpdateQuestion :one
UPDATE homework_set_questions
SET type = @type, passage = sqlc.narg(passage), stem = @stem, choices = sqlc.narg(choices), figures = @figures,
    correct = sqlc.narg(correct), accepted = sqlc.narg(accepted), explanation = @explanation, difficulty = sqlc.narg(difficulty),
    left_out = @left_out, checked_at = sqlc.narg(checked_at), list_order = sqlc.narg(list_order), list_order_set = @list_order_set,
    edited_at = CASE WHEN @content::bool THEN now() ELSE edited_at END,
    version = version + CASE WHEN @content::bool THEN 1 ELSE 0 END
WHERE id = @id
RETURNING *;

-- Whether a homework already given has the question.
-- name: QuestionGiven :one
SELECT EXISTS (SELECT 1 FROM assignments WHERE set_id = @set_id AND @question_id::uuid = ANY (question_ids));

-- name: ShiftQuestions :exec
UPDATE homework_set_questions SET number = number + 1 WHERE set_id = @set_id AND number > @after;

-- name: DropModulesAfter :exec
DELETE FROM homework_set_questions WHERE set_id = @set_id AND module > @before;

-- name: LastNumber :one
SELECT coalesce(max(number), 0)::int FROM homework_set_questions WHERE set_id = @set_id;

-- What an assignment's ids name (practice.Own).
-- name: OwnQuestions :many
SELECT q.*, s.subject, ai_refused('teacher', s.teacher_id)::bool AS no_ai FROM homework_set_questions q JOIN homework_sets s ON s.id = q.set_id WHERE q.id = ANY (@ids::uuid[]);

-- The import's steps --------------------------------------------------------------------

-- name: SetSourceKey :exec
UPDATE homework_set_questions SET source_key = @source_key WHERE set_id = @set_id AND number = @number;

-- name: SetFigures :exec
UPDATE homework_set_questions SET figures = @figures, flags = @flags, cut = sqlc.narg(cut) WHERE set_id = @set_id AND number = @number;

-- name: AddSolve :exec
UPDATE homework_set_questions SET solves = solves || jsonb_build_array(@solve::jsonb) WHERE set_id = @set_id AND number = @number;

-- name: SetOutcome :exec
UPDATE homework_set_questions
SET correct = sqlc.narg(correct), accepted = sqlc.narg(accepted), explanation = @explanation, domain = @domain,
    skill = @skill, difficulty = sqlc.narg(difficulty), flags = @flags, list_order = sqlc.narg(list_order)
WHERE set_id = @set_id AND number = @number;

-- name: InsertImport :one
INSERT INTO homework_imports (set_id, teacher_id, pages, model) VALUES (@set_id, @teacher_id, @pages, @model) RETURNING id;

-- The next to run: queued, one whose pause is over, or one whose worker stopped beating.
-- name: ClaimImport :one
UPDATE homework_imports SET heartbeat_at = now(), attempts = attempts + 1, wait_until = NULL
WHERE id = (SELECT id FROM homework_imports
            WHERE finished_at IS NULL AND set_id IS NOT NULL
              AND (heartbeat_at IS NULL OR heartbeat_at < now() - interval '3 minutes') AND (wait_until IS NULL OR wait_until <= now())
            ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
RETURNING *;

-- name: BeatImport :exec
UPDATE homework_imports SET heartbeat_at = now() WHERE id = @id;

-- name: SaveImport :exec
UPDATE homework_imports SET step = @step, done = @done, total = @total, data = @data, heartbeat_at = now() WHERE id = @id;

-- A request answered, with what it used.
-- name: AddCost :exec
INSERT INTO homework_costs AS c (import_id, month, step, requests, tokens_in, tokens_out, cost_micro)
VALUES (@import_id, @month, @step, 1, @tokens_in, @tokens_out, @cost_micro)
ON CONFLICT (import_id, month, step) DO UPDATE
SET requests = c.requests + 1, tokens_in = c.tokens_in + EXCLUDED.tokens_in, tokens_out = c.tokens_out + EXCLUDED.tokens_out,
    cost_micro = c.cost_micro + EXCLUDED.cost_micro;

-- name: SpentInMonth :one
SELECT coalesce(sum(cost_micro), 0)::bigint FROM homework_costs WHERE month = @month;

-- About what the imports let in and not finished still need; upto: only that
-- one and those let in before it (0: all).
-- name: WaitingCost :one
SELECT coalesce(sum(greatest(0, greatest(@least::bigint, i.pages * @page::bigint)
         - (SELECT coalesce(sum(c.cost_micro), 0) FROM homework_costs c WHERE c.import_id = i.id))), 0)::bigint
FROM homework_imports i WHERE i.finished_at IS NULL AND i.set_id IS NOT NULL AND (@upto::bigint = 0 OR i.id <= @upto);

-- What a reading cost, for the log.
-- name: ImportCost :many
SELECT step, sum(cost_micro)::bigint AS cost_micro FROM homework_costs WHERE import_id = @import_id GROUP BY step ORDER BY step;

-- name: ImportPages :exec
UPDATE homework_imports SET pages = @pages WHERE id = @id;

-- name: FinishImport :exec
UPDATE homework_imports SET finished_at = now(), heartbeat_at = now(), error = sqlc.narg(error), waiting = NULL, wait_until = NULL,
       questions = (SELECT count(*) FROM homework_set_questions q WHERE q.set_id = homework_imports.set_id)
WHERE homework_imports.id = @id;

-- name: ReopenImport :exec
UPDATE homework_imports SET finished_at = NULL, error = NULL, heartbeat_at = NULL, attempts = 0, busy_waits = 0, office_waits = 0, office_since = NULL WHERE id = @id;

-- How often in a row a reading waited for each, and for how many days for the
-- office.
-- name: ImportWaits :one
SELECT waiting, busy_waits, office_waits, coalesce(extract(epoch FROM now() - office_since) / 86400, 0)::int AS office_days FROM homework_imports WHERE id = @id;

-- A pause because nobody answers: the reading goes on by itself after it.
-- name: WaitBusy :exec
UPDATE homework_imports SET waiting = 'busy', busy_waits = busy_waits + 1, wait_until = now() + make_interval(secs => @seconds::int), heartbeat_at = NULL, attempts = 0
WHERE id = @id AND finished_at IS NULL;

-- A pause for the office. Somebody did answer, so the others' count begins anew.
-- name: WaitOffice :exec
UPDATE homework_imports SET waiting = @waiting, busy_waits = 0, office_waits = office_waits + 1, office_since = coalesce(office_since, now()),
       wait_until = now() + make_interval(secs => @seconds::int), heartbeat_at = NULL, attempts = 0
WHERE id = @id AND finished_at IS NULL;

-- The AI answers again.
-- name: ImportAnswered :exec
UPDATE homework_imports SET waiting = NULL, busy_waits = 0, office_waits = 0, office_since = NULL WHERE id = @id AND (waiting IS NOT NULL OR busy_waits + office_waits > 0);

-- Those that wait for one of these go on now.
-- name: WakeImports :exec
UPDATE homework_imports SET wait_until = now() WHERE finished_at IS NULL AND wait_until > now() AND waiting = ANY (@waiting::text[]);

-- name: AddFailure :exec
INSERT INTO homework_failures (import_id, step, page, model, status, kind, request_id, message, tokens_out)
VALUES (@import_id, @step, sqlc.narg(page), @model, sqlc.narg(status), @kind, @request_id, @message, @tokens_out);

-- name: DropOldFailures :exec
DELETE FROM homework_failures WHERE at < now() - interval '90 days';

-- The latest readings, for the panel. gone: their set was deleted.
-- name: PanelImports :many
SELECT i.id, i.created_at, i.finished_at, i.pages, i.questions, i.step, i.done, i.total, i.error, i.waiting, i.wait_until, i.attempts, (s.id IS NULL)::bool AS gone, s.problem,
       coalesce(t.first_name_custom, t.first_name)::text AS first_name, coalesce(t.last_name_custom, t.last_name)::text AS last_name,
       (SELECT coalesce(sum(c.cost_micro), 0) FROM homework_costs c WHERE c.import_id = i.id)::bigint AS cost_micro,
       (SELECT count(*) FROM homework_failures f WHERE f.import_id = i.id)::int AS failures
FROM homework_imports i JOIN teachers t ON t.id = i.teacher_id LEFT JOIN homework_sets s ON s.id = i.set_id
WHERE @before::bigint = 0 OR i.id < @before
ORDER BY i.id DESC LIMIT @most;

-- One reading's failed requests, the latest first.
-- name: PanelFailures :many
SELECT * FROM homework_failures WHERE import_id = @import_id AND (@before::bigint = 0 OR id < @before) ORDER BY id DESC LIMIT @most;

-- name: ImportExists :one
SELECT EXISTS (SELECT 1 FROM homework_imports WHERE id = @id);

-- A deleted set's reading is over.
-- name: EndImports :exec
UPDATE homework_imports SET finished_at = now(), waiting = NULL, wait_until = NULL WHERE set_id = @set_id AND finished_at IS NULL;

-- What only the office can solve ----------------------------------------------------------------

-- It is there (again). since: this time.
-- name: OfficeProblem :exec
INSERT INTO homework_office_problems AS p (code, model, message) VALUES (@code, @model, @message)
ON CONFLICT (code, model) DO UPDATE SET message = EXCLUDED.message, seen_at = now(), since = CASE WHEN p.over_at IS NULL THEN p.since ELSE now() END, over_at = NULL;

-- Whoever changes the row tells the chat: once until it is solved, and when it
-- comes back, not twice in six hours.
-- name: ToTellOffice :execrows
UPDATE homework_office_problems SET told_at = now()
WHERE code = @code AND model = @model AND over_at IS NULL AND (told_at IS NULL OR (since > told_at AND told_at < now() - interval '6 hours'));

-- name: OfficeNotTold :exec
UPDATE homework_office_problems SET told_at = NULL WHERE code = @code AND model = @model;

-- name: OfficeOver :exec
UPDATE homework_office_problems SET over_at = now() WHERE over_at IS NULL AND code = ANY (@codes::text[]);

-- The account may use the model: it answered.
-- name: ModelAllowed :exec
UPDATE homework_office_problems SET over_at = now() WHERE over_at IS NULL AND code = 'ai_model' AND model = @model;

-- A model nobody asked for two days isn't one of those used any longer.
-- name: OfficeProblems :many
SELECT code, model, message, since FROM homework_office_problems
WHERE over_at IS NULL AND (code <> 'ai_model' OR seen_at > now() - interval '2 days') ORDER BY since, code, model;

-- Each set's latest reading.
-- name: LastImports :many
SELECT DISTINCT ON (set_id) id, set_id, step, done, total, error, finished_at, attempts, waiting
FROM homework_imports WHERE set_id = ANY (@ids::uuid[]) ORDER BY set_id, id DESC;

-- Marking again ------------------------------------------------------------------------------

-- Finished work with a question of a set, given from it.
-- name: FinishedWith :many
SELECT r.id, r.question_ids, r.answers, r.marks, r.mark_notes
FROM roadmap_assessments r JOIN assignments a ON a.id = r.assignment_id
WHERE a.set_id = @set_id AND r.finished_at IS NOT NULL AND @question_id::uuid = ANY (r.question_ids)
ORDER BY r.id FOR UPDATE OF r;

-- name: SaveMarks :exec
UPDATE roadmap_assessments SET marks = @marks, mark_notes = sqlc.narg(mark_notes), correct = @correct, percent = @percent WHERE id = @id;

-- Giving -----------------------------------------------------------------------------------------

-- name: GivenWith :many
SELECT h.group_id, h.assignment_id, h.had_before_at, a.due_at
FROM homework_gives h JOIN assignments a ON a.id = h.assignment_id
WHERE h.teacher_id = @teacher_id AND h.key = @key;

-- name: InsertGive :exec
INSERT INTO homework_gives (teacher_id, key, group_id, assignment_id, had_before_at)
VALUES (@teacher_id, @key, @group_id, @assignment_id, sqlc.narg(had_before_at));

-- Groups and their lessons ---------------------------------------------------------------------------

-- The groups a teacher teaches now or later (as assignments' TeacherGroupIDs).
-- name: TeacherGroups :many
SELECT g.id, g.name, g.discipline, g.level, g.learning_type FROM groups g
WHERE g.removed_at IS NULL AND EXISTS (
    SELECT 1 FROM schedule_items s
    WHERE s.group_id = g.id AND @teacher_id::int = ANY (s.teacher_ids)
      AND (s.end_date IS NULL OR s.end_date >= @today::date))
ORDER BY g.name, g.id;

-- name: TeachesAny :one
SELECT EXISTS (
    SELECT 1 FROM schedule_items s JOIN groups g ON g.id = s.group_id
    WHERE g.removed_at IS NULL AND @teacher_id::int = ANY (s.teacher_ids) AND (s.end_date IS NULL OR s.end_date >= @today::date));

-- Groups' lessons between two days, as they will be held: HolliHop's lesson
-- days without those the office cancelled and without a week it marked as off
-- (a holiday, spec 29.12); with the day's teachers.
-- name: Lessons :many
SELECT d.group_id, d.date AS day, min(s.begin_time)::time AS begin_time, max(s.end_time)::time AS end_time,
       (SELECT coalesce(array_agg(DISTINCT x ORDER BY x), '{}')
          FROM schedule_items s2, unnest(s2.teacher_ids) x
         WHERE s2.group_id = d.group_id AND s2.id = ANY (d.schedule_item_ids))::int[] AS teacher_ids
FROM lesson_days d
JOIN schedule_items s ON s.group_id = d.group_id AND s.id = ANY (d.schedule_item_ids)
WHERE d.group_id = ANY (@groups::int[]) AND d.date BETWEEN @from_day::date AND @to_day::date
  AND NOT EXISTS (SELECT 1 FROM rating_exceptions x WHERE x.group_id = d.group_id AND x.date = d.date AND x.action = 'cancelled')
  AND NOT EXISTS (SELECT 1 FROM rating_weeks_off w JOIN groups g ON g.id = d.group_id
                  WHERE w.week = date_trunc('week', d.date)::date AND (w.office_id IS NULL OR w.office_id = g.office_id))
GROUP BY d.group_id, d.date, d.schedule_item_ids
ORDER BY d.group_id, d.date;

-- Groups with a lesson between two days, for the reminder and the office.
-- name: GroupsWithLessons :many
SELECT DISTINCT g.id, g.name, g.discipline, g.level, g.learning_type, coalesce(g.office_id, 0)::int AS office_id, coalesce(o.name, '')::text AS office_name,
       (f.group_id IS NOT NULL)::bool AS reminders_off
FROM lesson_days d JOIN groups g ON g.id = d.group_id AND g.removed_at IS NULL
LEFT JOIN offices o ON o.id = g.office_id
LEFT JOIN homework_reminders_off f ON f.group_id = g.id
WHERE d.date BETWEEN @from_day::date AND @to_day::date
  AND (@all_offices::bool OR g.office_id = ANY (@office_ids::int[]))
ORDER BY office_name, g.name, g.id;

-- Groups with a student enrolled now.
-- name: GroupsWithStudents :many
SELECT DISTINCT e.group_id FROM enrollments e JOIN students st ON st.client_id = e.student_client_id
WHERE e.group_id = ANY (@groups::int[]) AND st.deactivated_at IS NULL
  AND (e.begin_date IS NULL OR e.begin_date <= @today::date) AND (e.end_date IS NULL OR e.end_date >= @today::date);

-- Homework given to groups, or still to hand in, from a day on.
-- name: Given :many
SELECT id, group_id, set_id, title, cardinality(question_ids)::int AS questions, created_at, due_at, closed_at
FROM assignments
WHERE group_id = ANY (@groups::int[]) AND kind = 'homework' AND (created_at >= @since::timestamptz OR due_at >= @since::timestamptz)
ORDER BY created_at;

-- Each group's latest homework.
-- name: LastGiven :many
SELECT DISTINCT ON (group_id) id, group_id, set_id, title, cardinality(question_ids)::int AS questions, created_at, due_at
FROM assignments WHERE group_id = ANY (@groups::int[]) AND kind = 'homework'
ORDER BY group_id, created_at DESC;

-- When groups were last given a set.
-- name: HadSet :many
SELECT group_id, max(created_at)::timestamptz AS at FROM assignments
WHERE set_id = @set_id AND group_id = ANY (@groups::int[]) GROUP BY group_id;

-- Course lessons started (or set) for groups by a teacher, when the lesson
-- has homework of its own.
-- name: CourseStarts :many
SELECT a.group_id, a.created_at
FROM foundation_flow_actions a
WHERE a.group_id = ANY (@groups::int[]) AND a.action IN ('start', 'set') AND NOT a.by_migration AND a.created_at >= @since::timestamptz
  AND NOT EXISTS (SELECT 1 FROM foundation_flow_actions u WHERE u.undoes = a.id)
  AND EXISTS (SELECT 1 FROM foundation_lessons l
              WHERE l.version = (SELECT max(v.version) FROM foundation_versions v WHERE v.course_id = a.course)
                AND l.lesson_id = a.place
                AND CASE WHEN jsonb_typeof(l.meta -> 'practice' -> 'homework_core') = 'array'
                         THEN jsonb_array_length(l.meta -> 'practice' -> 'homework_core') > 0 ELSE false END)
ORDER BY a.created_at;

-- Due dates teachers set for the courses' own homework.
-- name: CourseDues :many
SELECT group_id, created_at, due_at FROM foundation_due_dates
WHERE group_id = ANY (@groups::int[]) AND kind = 'homework_core' AND due_at >= @since::timestamptz;

-- name: LessonAnswers :many
SELECT group_id, day, answer FROM homework_lesson_answers WHERE group_id = ANY (@groups::int[]) AND day >= @since::date;

-- name: SaveLessonAnswer :exec
INSERT INTO homework_lesson_answers (group_id, day, answer, teacher_id) VALUES (@group_id, @day, @answer, @teacher_id)
ON CONFLICT (group_id, day) DO UPDATE SET answer = EXCLUDED.answer, teacher_id = EXCLUDED.teacher_id, created_at = now();

-- name: DropLessonAnswer :exec
DELETE FROM homework_lesson_answers WHERE group_id = @group_id AND day = @day;

-- The reminder ------------------------------------------------------------------------------------

-- Teachers who can be told: working here now.
-- name: TeachersToTell :many
SELECT id FROM teachers WHERE id = ANY (@ids::int[]) AND deactivated_at IS NULL AND NOT fired;

-- 0 rows: this teacher was told of this lesson already.
-- name: TellOnce :execrows
INSERT INTO homework_told (teacher_id, group_id, day, again) VALUES (@teacher_id, @group_id, @day, @again) ON CONFLICT DO NOTHING;

-- A newer reminder takes the place of an unread one in the teacher's list.
-- name: DropOldReminders :exec
DELETE FROM notifications WHERE person_kind = 'teacher' AND person_id = @teacher_id AND kind = 'homework' AND collapse_key = 'give-homework'
  AND read_at IS NULL;

-- name: ReminderOff :exec
INSERT INTO homework_reminders_off (group_id, by) VALUES (@group_id, @by) ON CONFLICT (group_id) DO NOTHING;

-- name: ReminderOn :exec
DELETE FROM homework_reminders_off WHERE group_id = @group_id;

-- name: GroupOffice :one
SELECT coalesce(office_id, 0)::int FROM groups WHERE id = @id AND removed_at IS NULL;

-- The office ----------------------------------------------------------------------------------------

-- name: TeacherNames :many
SELECT id, coalesce(first_name_custom, first_name)::text AS first_name, coalesce(last_name_custom, last_name)::text AS last_name
FROM teachers WHERE id = ANY (@ids::int[]);

-- What reading PDFs used, by month and teacher: the imports of the month,
-- and the money spent in it.
-- name: UsageByMonth :many
WITH i AS (
    SELECT date_trunc('month', m.created_at AT TIME ZONE @zone::text)::date AS month, m.teacher_id, count(*)::int AS imports,
           (count(*) FILTER (WHERE m.error IS NOT NULL))::int AS failed, sum(m.pages)::int AS pages, sum(m.questions)::int AS questions
    FROM homework_imports m WHERE m.created_at >= @since GROUP BY 1, 2
), c AS (
    SELECT x.month, h.teacher_id, sum(x.tokens_in)::bigint AS tokens_in, sum(x.tokens_out)::bigint AS tokens_out, sum(x.cost_micro)::bigint AS cost_micro
    FROM homework_costs x JOIN homework_imports h ON h.id = x.import_id
    WHERE x.month >= @since_month::date GROUP BY 1, 2
)
SELECT coalesce(i.month, c.month)::date AS month, t.id AS teacher_id,
       coalesce(t.first_name_custom, t.first_name)::text AS first_name, coalesce(t.last_name_custom, t.last_name)::text AS last_name,
       coalesce(i.imports, 0)::int AS imports, coalesce(i.failed, 0)::int AS failed, coalesce(i.pages, 0)::int AS pages, coalesce(i.questions, 0)::int AS questions,
       coalesce(c.tokens_in, 0)::bigint AS tokens_in, coalesce(c.tokens_out, 0)::bigint AS tokens_out, coalesce(c.cost_micro, 0)::bigint AS cost_micro
FROM i FULL JOIN c ON c.month = i.month AND c.teacher_id = i.teacher_id
JOIN teachers t ON t.id = coalesce(i.teacher_id, c.teacher_id)
ORDER BY 1 DESC, 11 DESC, 2;
