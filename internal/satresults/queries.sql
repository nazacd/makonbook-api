-- Teachers' SAT results (spec 37).

-- name: Settings :one
SELECT math_min, english_min, points, updated_by, updated_at FROM sat_settings;

-- name: SavePoints :exec
-- The points table (spec 37.7); the thresholds are its first scores.
UPDATE sat_settings SET points = @points, math_min = @math_min, english_min = @english_min, updated_by = @updated_by, updated_at = now();

-- name: BotHealth :one
SELECT bot_username, bot_started_at, bot_seen_at, bot_report_at, bot_member, bot_reads_all, bot_problem FROM sat_settings;

-- name: SaveBotHealth :exec
-- What the results bot last found (spec 37.5): it got through to Telegram
-- now; started: it has just started; report: it has just read a report.
UPDATE sat_settings SET bot_username = @bot_username, bot_member = @bot_member, bot_reads_all = @bot_reads_all,
    bot_problem = @bot_problem, bot_seen_at = now(),
    bot_started_at = CASE WHEN @started::bool THEN now() ELSE bot_started_at END,
    bot_report_at = CASE WHEN @report::bool THEN now() ELSE bot_report_at END;

-- name: UpdateOffset :one
SELECT update_offset FROM sat_settings;

-- name: SaveUpdateOffset :exec
UPDATE sat_settings SET update_offset = @update_offset;

-- name: SaveFile :one
INSERT INTO sat_files (sha256, name, mime, data) VALUES (@sha256, @name, @mime, @data)
ON CONFLICT (sha256) DO UPDATE SET sha256 = excluded.sha256
RETURNING id;

-- name: File :one
SELECT f.name, f.mime, f.data
FROM sat_files f
WHERE f.id = @id;

-- name: PostOf :one
SELECT id, result_id, outcome FROM sat_posts
WHERE chat_id = @chat_id AND message_id = @message_id AND file_id = @file_id;

-- name: AddPost :one
INSERT INTO sat_posts (source, chat_id, message_id, topic, sender_id, sender_name, caption, posted_at, file_id, result_id, outcome)
VALUES (@source, @chat_id, @message_id, @topic, sqlc.narg(sender_id), @sender_name, @caption, @posted_at, @file_id, sqlc.narg(result_id), @outcome)
RETURNING id;

-- name: ResultByLocator :one
SELECT id, validity, reviewed_by FROM sat_results WHERE locator = @locator;

-- name: ResultByFile :one
SELECT id, validity, reviewed_by FROM sat_results WHERE file_id = @file_id ORDER BY id LIMIT 1;

-- name: ResultsLike :many
-- Results with the same scores on the same day: a copy without a record
-- locator (a picture) may be one of them.
SELECT id, validity, reviewed_by, locator, paper_name, sender_id FROM sat_results
WHERE test_date = @test_date AND reading_writing = @reading_writing AND math = @math AND validity <> 'inconsistent'
ORDER BY id;

-- name: AddResult :one
-- A new sitting's facts; settling it (who, whether it counts) comes next.
INSERT INTO sat_results (file_id, locator, kind, source, sender_id, validity, problems, paper_name, test_date, total,
                         reading_writing, math, match_outcome, status)
VALUES (@file_id, sqlc.narg(locator), @kind, @source, sqlc.narg(sender_id), @validity, @problems, @paper_name, @test_date, @total,
        @reading_writing, @math, 'unknown', 'review')
RETURNING id;

-- name: ReplaceFacts :exec
-- A better copy of the same sitting (College Board's own file): its facts
-- replace the old ones.
UPDATE sat_results
SET file_id = @file_id, locator = COALESCE(sqlc.narg(locator), locator), kind = @kind, source = @source,
    sender_id = sqlc.narg(sender_id), validity = @validity,
    problems = @problems, paper_name = @paper_name, test_date = @test_date, total = @total,
    reading_writing = @reading_writing, math = @math, updated_at = now()
WHERE id = @id;

-- name: Facts :one
SELECT id, kind, source, sender_id, validity, problems, paper_name, test_date, reading_writing, math, student_id,
       match_outcome, status, reviewed_by
FROM sat_results WHERE id = @id;

-- name: SetMatch :exec
UPDATE sat_results
SET student_id = sqlc.narg(student_id), student_name = @student_name, match_outcome = @match_outcome, match_why = @match_why,
    match_score = sqlc.narg(match_score), candidates = @candidates, status = @status, note = @note,
    reviewed_by = @reviewed_by, reviewed_at = CASE WHEN @reviewed_by::text = '' THEN reviewed_at ELSE now() END,
    updated_at = now()
WHERE id = @id;

-- name: SetStatus :exec
UPDATE sat_results
SET status = @status, note = @note, reviewed_by = @reviewed_by,
    reviewed_at = CASE WHEN @reviewed_by::text = '' THEN reviewed_at ELSE now() END, updated_at = now()
WHERE id = @id;

-- name: ClearCredits :exec
-- Every credit but those a person set.
DELETE FROM sat_credits WHERE result_id = @result_id AND NOT manual;

-- name: ClearAllCredits :exec
DELETE FROM sat_credits WHERE result_id = @result_id;

-- name: AddCredit :exec
INSERT INTO sat_credits (result_id, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, manual)
VALUES (@result_id, @subject, sqlc.narg(teacher_id), @teacher_name, sqlc.narg(group_id), @group_name, sqlc.narg(office_id), @office_name, @manual)
ON CONFLICT (result_id, subject) DO NOTHING;

-- name: SetCredit :exec
INSERT INTO sat_credits (result_id, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, manual)
VALUES (@result_id, @subject, sqlc.narg(teacher_id), @teacher_name, sqlc.narg(group_id), @group_name, sqlc.narg(office_id), @office_name, true)
ON CONFLICT (result_id, subject) DO UPDATE
SET teacher_id = excluded.teacher_id, teacher_name = excluded.teacher_name, group_id = excluded.group_id,
    group_name = excluded.group_name, office_id = excluded.office_id, office_name = excluded.office_name, manual = true;

-- name: Credits :many
SELECT result_id, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, manual
FROM sat_credits WHERE result_id = ANY(@result_ids::bigint[])
ORDER BY result_id, subject;

-- name: CreditShares :many
-- The shares of the subjects a person split between teachers (spec 37.8).
SELECT result_id, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, points::float8 AS points
FROM sat_credit_shares WHERE result_id = ANY(@result_ids::bigint[])
ORDER BY result_id, subject, position, teacher_id;

-- name: ClearShares :exec
DELETE FROM sat_credit_shares WHERE result_id = @result_id AND subject = @subject;

-- name: AddShare :exec
INSERT INTO sat_credit_shares (result_id, subject, teacher_id, teacher_name, group_id, group_name, office_id, office_name, points, position)
VALUES (@result_id, @subject, @teacher_id, @teacher_name, sqlc.narg(group_id), @group_name, sqlc.narg(office_id), @office_name,
        @points::float8, @position);

-- name: Counted :many
-- Every credit of a counted result, the teacher as the statistics count them
-- (a merged record counts for the one it was merged into; 0: no teacher, a
-- credit to its place alone, spec 37.4). A subject split between teachers
-- (spec 37.8) comes as its shares instead, a row each: share is the
-- share's points as typed and shares all of the subject's together (0 and
-- 0 for a credit that isn't split).
SELECT r.id, r.student_id, r.student_name, r.paper_name, r.test_date, r.total, r.reading_writing, r.math, r.kind, r.validity,
       r.match_outcome, c.subject, coalesce(m.into_id, c.teacher_id, 0)::integer AS teacher_id, c.teacher_name, c.group_id,
       c.group_name, c.office_id, c.office_name, 0::float8 AS share, 0::float8 AS shares
FROM sat_results r
JOIN sat_credits c ON c.result_id = r.id
LEFT JOIN sat_teacher_merges m ON m.teacher_id = c.teacher_id
WHERE r.status = 'counted'
  AND (c.teacher_id IS NOT NULL OR c.office_id IS NOT NULL OR (r.match_outcome = 'online' AND NOT c.manual))
  AND NOT EXISTS (SELECT 1 FROM sat_credit_shares x WHERE x.result_id = c.result_id AND x.subject = c.subject)
  AND (@all_offices::bool OR c.office_id = ANY(@office_ids::int[]))
UNION ALL
SELECT r.id, r.student_id, r.student_name, r.paper_name, r.test_date, r.total, r.reading_writing, r.math, r.kind, r.validity,
       r.match_outcome, s.subject, coalesce(m.into_id, s.teacher_id)::integer AS teacher_id, s.teacher_name, s.group_id,
       s.group_name, s.office_id, s.office_name, s.points::float8 AS share,
       (SELECT sum(x.points) FROM sat_credit_shares x WHERE x.result_id = s.result_id AND x.subject = s.subject)::float8 AS shares
FROM sat_results r
JOIN sat_credit_shares s ON s.result_id = r.id
LEFT JOIN sat_teacher_merges m ON m.teacher_id = s.teacher_id
WHERE r.status = 'counted'
  AND (@all_offices::bool OR s.office_id = ANY(@office_ids::int[]));

-- name: Teachers :many
-- Teachers' names and pictures as MakonBook has them now: the office's
-- portrait (spec 37.10), and the teacher's own account photo. known: in
-- teachers (one who left before MakonBook kept teachers isn't; the credits
-- have their name).
SELECT x.id::integer AS id, (t.id IS NOT NULL)::bool AS known,
       coalesce(t.first_name_custom, t.first_name, '')::text AS first_name,
       coalesce(t.last_name_custom, t.last_name, '')::text AS last_name, coalesce(t.fired, true)::bool AS fired,
       tp.photo_id AS portrait_id, cr.photo_id
FROM unnest(@ids::int[]) AS x(id)
LEFT JOIN teachers t ON t.id = x.id
LEFT JOIN teacher_portraits tp ON tp.teacher_id = x.id
LEFT JOIN credentials cr ON cr.person_kind = 'teacher' AND cr.person_id = x.id;

-- name: Results :many
-- The results list: a status (or all), a search in the names, newest
-- sitting first. A branch admin sees results credited in their branches;
-- results with no credit yet only those who see every branch.
SELECT r.id, r.kind, r.validity, r.problems, r.paper_name, r.test_date, r.total, r.reading_writing, r.math,
       r.student_id, r.student_name, r.match_outcome, r.match_why, r.match_score, r.status, r.note,
       r.reviewed_by, r.reviewed_at, r.created_at, r.file_id,
       count(*) OVER () AS full_count
FROM sat_results r
WHERE (@status::text = '' OR r.status = @status)
  AND (@query::text = '' OR r.paper_name ILIKE '%' || @query || '%' OR r.student_name ILIKE '%' || @query || '%')
  AND (@all_offices::bool OR EXISTS (
        SELECT 1 FROM sat_credits c WHERE c.result_id = r.id AND c.office_id = ANY(@office_ids::int[])
        UNION ALL
        SELECT 1 FROM sat_credit_shares s WHERE s.result_id = r.id AND s.office_id = ANY(@office_ids::int[])))
ORDER BY r.test_date DESC, r.id DESC
LIMIT @lim OFFSET @off;

-- name: StatusCounts :many
SELECT r.status, count(*)::integer AS n
FROM sat_results r
WHERE @all_offices::bool OR EXISTS (
        SELECT 1 FROM sat_credits c WHERE c.result_id = r.id AND c.office_id = ANY(@office_ids::int[])
        UNION ALL
        SELECT 1 FROM sat_credit_shares s WHERE s.result_id = r.id AND s.office_id = ANY(@office_ids::int[]))
GROUP BY r.status;

-- name: Result :one
SELECT r.id, r.kind, r.source, r.validity, r.problems, r.paper_name, r.test_date, r.total, r.reading_writing, r.math, r.locator,
       r.student_id, r.student_name, r.match_outcome, r.match_why, r.match_score, r.candidates, r.status, r.note,
       r.reviewed_by, r.reviewed_at, r.created_at, r.file_id
FROM sat_results r
WHERE r.id = @id;

-- name: InScope :one
SELECT @all_offices::bool OR EXISTS (
    SELECT 1 FROM sat_credits c WHERE c.result_id = @id AND c.office_id = ANY(@office_ids::int[])
    UNION ALL
    SELECT 1 FROM sat_credit_shares s WHERE s.result_id = @id AND s.office_id = ANY(@office_ids::int[]))
AS ok;

-- name: Posts :many
SELECT id, source, chat_id, message_id, topic, sender_id, sender_name, caption, posted_at, file_id, outcome
FROM sat_posts WHERE result_id = @result_id ORDER BY posted_at;

-- name: ResultsForRematch :many
-- Results a fresh look at HolliHop may settle: still to review, not ours
-- (a student added since: and since the Online rule, none is not ours
-- unless a person said so), or counted as online (the student added to
-- HolliHop since, an account's teacher set since), none a person decided.
SELECT r.id FROM sat_results r
WHERE (r.status IN ('review', 'not_ours') OR r.match_outcome = 'online') AND r.reviewed_by = ''
ORDER BY r.id;

-- name: SenderFollowers :many
-- The results the accounts sent (first, or again) that follow the teacher
-- of an account that sent them: pictures with no name, students HolliHop
-- doesn't have in a group before the test or has nobody sure for (online,
-- spec 37.4), and names several students fit (the sender's one wins), none
-- a person decided.
SELECT r.id FROM sat_results r
WHERE (r.sender_id = ANY(@sender_ids::bigint[])
       OR EXISTS (SELECT 1 FROM sat_posts p WHERE p.result_id = r.id AND p.sender_id = ANY(@sender_ids::bigint[])))
  AND r.reviewed_by = '' AND (btrim(r.paper_name) = '' OR r.match_outcome IN ('unknown', 'later', 'online', 'unclear'))
ORDER BY r.id;

-- name: ResultSenders :many
-- The Telegram accounts that sent a result, first to last (spec 37.4: the
-- first with a teacher is the online student's teacher).
SELECT p.sender_id::bigint AS sender_id
FROM sat_posts p
WHERE p.result_id = @result_id AND p.sender_id IS NOT NULL
GROUP BY p.sender_id
ORDER BY min(p.posted_at), min(p.id);

-- name: SaveNameLink :exec
INSERT INTO sat_name_links (name_key, student_id, set_by) VALUES (@name_key, @student_id, @set_by)
ON CONFLICT (name_key) DO UPDATE SET student_id = excluded.student_id, set_by = excluded.set_by, created_at = now();

-- name: NameLink :one
SELECT student_id FROM sat_name_links WHERE name_key = @name_key;

-- name: Merges :many
SELECT teacher_id, into_id, set_by, created_at FROM sat_teacher_merges ORDER BY created_at;

-- name: SaveMerge :exec
INSERT INTO sat_teacher_merges (teacher_id, into_id, set_by) VALUES (@teacher_id, @into_id, @set_by)
ON CONFLICT (teacher_id) DO UPDATE SET into_id = excluded.into_id, set_by = excluded.set_by, created_at = now();

-- name: DeleteMerge :exec
DELETE FROM sat_teacher_merges WHERE teacher_id = @teacher_id;

-- name: Senders :many
SELECT s.telegram_id, s.name, s.teacher_id, s.learned, s.updated_at,
       (SELECT count(*) FROM sat_posts p WHERE p.sender_id = s.telegram_id)::integer AS posts
FROM sat_senders s
ORDER BY posts DESC, s.name;

-- name: Sender :one
SELECT teacher_id FROM sat_senders WHERE telegram_id = @telegram_id;

-- name: SeeSender :exec
-- A Telegram account that sent a certificate: its name kept up to date.
INSERT INTO sat_senders (telegram_id, name) VALUES (@telegram_id, @name)
ON CONFLICT (telegram_id) DO UPDATE SET name = excluded.name;

-- name: SetSender :exec
UPDATE sat_senders SET teacher_id = sqlc.narg(teacher_id), learned = @learned, updated_at = now()
WHERE telegram_id = @telegram_id;

-- name: SenderEvidence :many
-- For each account, how many of its matched results each teacher is
-- credited in: the account's own teacher is in nearly all of them.
SELECT p.sender_id::bigint AS sender_id, c.teacher_id::integer AS teacher_id, c.subject,
       count(DISTINCT r.id)::integer AS n
FROM sat_posts p
JOIN sat_results r ON r.id = p.result_id
JOIN sat_credits c ON c.result_id = r.id
WHERE p.sender_id IS NOT NULL AND c.teacher_id IS NOT NULL AND NOT c.manual
  AND r.match_outcome IN ('matched', 'person')
GROUP BY p.sender_id, c.teacher_id, c.subject;

-- name: SenderTotals :many
SELECT p.sender_id::bigint AS sender_id, count(DISTINCT r.id)::integer AS n
FROM sat_posts p
JOIN sat_results r ON r.id = p.result_id
WHERE p.sender_id IS NOT NULL AND r.match_outcome IN ('matched', 'person')
GROUP BY p.sender_id;

-- name: Photo :one
-- A teacher's portrait or photo for the statistics (the admin panel's origin
-- doesn't serve the app's /v1/photos).
SELECT p.content_type, p.data
FROM photos p
WHERE p.id = @id
  AND (EXISTS (SELECT 1 FROM credentials c WHERE c.person_kind = 'teacher' AND c.photo_id = p.id)
       OR EXISTS (SELECT 1 FROM teacher_portraits t WHERE t.photo_id = p.id));

-- name: PortraitTeachers :many
-- The teachers the office gives portraits to: those working now, and anyone
-- credited with a counted result (the board shows them, left or not). One
-- who left before MakonBook kept teachers has only the name on the credits.
WITH credited AS (
    SELECT DISTINCT coalesce(m.into_id, c.teacher_id) AS id
    FROM sat_credits c
    JOIN sat_results r ON r.id = c.result_id
    LEFT JOIN sat_teacher_merges m ON m.teacher_id = c.teacher_id
    WHERE r.status = 'counted' AND c.teacher_id IS NOT NULL
    UNION
    SELECT DISTINCT coalesce(m.into_id, s.teacher_id) AS id
    FROM sat_credit_shares s
    JOIN sat_results r ON r.id = s.result_id
    LEFT JOIN sat_teacher_merges m ON m.teacher_id = s.teacher_id
    WHERE r.status = 'counted'
), people AS (
    SELECT t.id FROM teachers t WHERE NOT t.fired
    UNION
    SELECT id FROM credited
)
SELECT x.id::integer AS id,
       coalesce(coalesce(t.first_name_custom, t.first_name) || ' ' || coalesce(t.last_name_custom, t.last_name),
                (SELECT c.teacher_name FROM sat_credits c WHERE c.teacher_id = x.id ORDER BY c.result_id DESC LIMIT 1),
                (SELECT s.teacher_name FROM sat_credit_shares s WHERE s.teacher_id = x.id ORDER BY s.result_id DESC LIMIT 1),
                '')::text AS name,
       coalesce(t.last_name_custom, t.last_name, '')::text AS last_name,
       coalesce(t.fired, true)::bool AS fired,
       tp.photo_id AS portrait_id, cr.photo_id,
       EXISTS (SELECT 1 FROM credited k WHERE k.id = x.id)::bool AS credited
FROM people x
LEFT JOIN teachers t ON t.id = x.id
LEFT JOIN teacher_portraits tp ON tp.teacher_id = x.id
LEFT JOIN credentials cr ON cr.person_kind = 'teacher' AND cr.person_id = x.id
WHERE x.id > 0 AND NOT EXISTS (SELECT 1 FROM sat_teacher_merges m WHERE m.teacher_id = x.id)
ORDER BY 3, 2, 1;

-- name: PortraitOwner :one
-- Whose portrait a teacher's is: one merged into another (spec 37.8) has it
-- on that one. A teacher MakonBook keeps, or one credited with results.
SELECT x.id::integer AS id
FROM (SELECT coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = @id), @id)::integer AS id) x
WHERE x.id > 0 AND (EXISTS (SELECT 1 FROM teachers t WHERE t.id = x.id)
                    OR EXISTS (SELECT 1 FROM sat_credits c WHERE c.teacher_id = x.id)
                    OR EXISTS (SELECT 1 FROM sat_credit_shares s WHERE s.teacher_id = x.id));

-- name: DropPortrait :exec
-- The teacher's portrait goes, its photo with it.
DELETE FROM photos WHERE id IN (SELECT photo_id FROM teacher_portraits WHERE teacher_id = @teacher_id);

-- name: AddPortrait :exec
INSERT INTO teacher_portraits (teacher_id, photo_id) VALUES (@teacher_id, @photo_id);

-- name: MovePortrait :exec
-- A teacher merged into another hands their portrait over, unless that one
-- has their own.
UPDATE teacher_portraits p SET teacher_id = @into_id::integer
WHERE p.teacher_id = @from_id::integer AND NOT EXISTS (SELECT 1 FROM teacher_portraits o WHERE o.teacher_id = @into_id::integer);

-- name: InsertPhoto :exec
INSERT INTO photos (id, content_type, data) VALUES (@id, @content_type, @data);

-- name: CreditOffices :many
-- The offices SAT credits and their shares name, for the places to place
-- (spec 38.5).
SELECT DISTINCT ON (office_id) office_id::integer AS office_id, office_name
FROM (SELECT office_id, office_name, result_id FROM sat_credits WHERE office_id IS NOT NULL
      UNION ALL
      SELECT office_id, office_name, result_id FROM sat_credit_shares WHERE office_id IS NOT NULL) a
ORDER BY office_id, result_id DESC;
