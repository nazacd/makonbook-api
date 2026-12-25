-- The teachers' Telegram group review (spec 9.4).

-- name: Settings :one
SELECT * FROM review_bot;

-- name: SaveOffset :exec
UPDATE review_bot SET update_offset = @update_offset;

-- name: MarkHourlyPost :exec
UPDATE review_bot SET last_post_at = @at;

-- name: OpenCount :one
SELECT count(*)::int FROM group_posts WHERE status = 'open' AND kind = 'review';

-- Questions for the group, in test order (so tests open one by one): yellow
-- or red, not approved, as the AI review left them (an editor who has worked
-- on one finishes it), with a fix, and never posted. Each comes with the
-- review of its first test.
-- name: Candidates :many
SELECT q.id, q.version, r.code AS test, r.qid
FROM questions q
CROSS JOIN LATERAL (
    SELECT t.code, ar.qid, ar.record
    FROM question_ai_reviews ar
    JOIN practice_tests t ON t.id = ar.test_id
    WHERE ar.question_id = q.id
    ORDER BY length(t.code), t.code, ar.qid
    LIMIT 1
) r
WHERE q.status = 'review'
  AND q.ai_risk IN ('red', 'yellow')
  AND jsonb_typeof(r.record -> 'fix') = 'object'
  AND NOT EXISTS (SELECT 1 FROM question_versions v WHERE v.question_id = q.id AND v.source = 'editor')
  AND NOT EXISTS (SELECT 1 FROM group_posts p WHERE p.question_id = q.id AND (p.kind = 'review' OR p.status = 'open'))
ORDER BY length(r.code), r.code, r.qid
LIMIT @lim;

-- name: InsertPost :one
INSERT INTO group_posts (question_id, version, test_code, qid, risk, caption, chat_id, photo_ids, vote_id, picture_version)
VALUES (@question_id, @version, @test_code, @qid, @risk, @caption, @chat_id, @photo_ids, @vote_id, @picture_version)
RETURNING id;

-- name: Post :one
SELECT * FROM group_posts WHERE id = @id;

-- Open posts the admin panel overtook: a review's question approved, or any
-- post's question at a new version, or a report post whose reports were all
-- resolved in the panel.
-- name: OvertakenPosts :many
SELECT p.*
FROM group_posts p
JOIN questions q ON q.id = p.question_id
WHERE p.status = 'open' AND (
    q.version <> p.version
    OR (p.kind = 'review' AND q.status = 'approved')
    OR (p.kind = 'report' AND NOT EXISTS (
        SELECT 1 FROM practice_reports r WHERE r.group_post_id = p.id AND r.status = 'open')));

-- Open posts that got too few votes to decide before the time given (now
-- less review_bot.vote_hours).
-- name: ExpiredPosts :many
SELECT * FROM group_posts WHERE status = 'open' AND posted_at < @before ORDER BY id;

-- Open posts drawn with another version of the picture page.
-- name: StalePictures :many
SELECT * FROM group_posts WHERE status = 'open' AND picture_version <> @picture_version ORDER BY id;

-- name: SetPictureVersion :exec
UPDATE group_posts SET picture_version = @picture_version WHERE id = @id;

-- name: Vote :exec
INSERT INTO group_votes (post_id, user_id, name, approve)
VALUES (@post_id, @user_id, @name, @approve)
ON CONFLICT (post_id, user_id) DO UPDATE SET approve = excluded.approve, name = excluded.name, voted_at = now();

-- name: Tally :one
UPDATE group_posts p
SET approvals = (SELECT count(*) FROM group_votes v WHERE v.post_id = p.id AND v.approve),
    denials   = (SELECT count(*) FROM group_votes v WHERE v.post_id = p.id AND NOT v.approve)
WHERE p.id = @id
RETURNING approvals, denials;

-- name: Decide :execrows
UPDATE group_posts SET status = @status, decided_at = now() WHERE id = @id AND status = 'open';

-- name: UserVote :one
SELECT approve FROM group_votes WHERE post_id = @post_id AND user_id = @user_id;

-- name: AskReason :exec
INSERT INTO group_reason_requests (user_id, post_id) VALUES (@user_id, @post_id)
ON CONFLICT (user_id) DO UPDATE SET post_id = excluded.post_id, asked_at = now();

-- name: PendingReason :one
SELECT post_id FROM group_reason_requests WHERE user_id = @user_id;

-- name: DropReasonRequest :exec
DELETE FROM group_reason_requests WHERE user_id = @user_id;

-- name: AddReason :exec
INSERT INTO group_deny_reasons (post_id, user_id, name, reason) VALUES (@post_id, @user_id, @name, @reason);

-- A decided post's last line, and whether Telegram showed it.
-- name: SetOutcome :exec
UPDATE group_posts SET outcome = @outcome, outcome_shown = @shown WHERE id = @id;

-- Decided posts whose last edit Telegram refused, a few at a time.
-- name: UnshownOutcomes :many
SELECT * FROM group_posts WHERE status <> 'open' AND NOT outcome_shown AND outcome IS NOT NULL ORDER BY id LIMIT 10;

-- Students' reports (spec 9.6).

-- name: OpenReportCount :one
SELECT count(*)::int FROM group_posts WHERE status = 'open' AND kind = 'report';

-- Questions with open question reports that haven't been to the group, the
-- longest waiting first, with no open post of their own. Each comes with its
-- oldest waiting report's test (empty for a set's).
-- name: ReportCandidates :many
SELECT DISTINCT ON (r.question_id) r.question_id, q.version, coalesce(r.test, '')::text AS test, r.created_at
FROM practice_reports r
JOIN questions q ON q.id = r.question_id
WHERE r.status = 'open' AND r.kind = 'question' AND r.group_post_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM group_posts p WHERE p.question_id = r.question_id AND p.status IN ('open', 'fixing'))
ORDER BY r.question_id, r.created_at;

-- The open question reports of a question not yet posted, oldest first.
-- name: WaitingReports :many
SELECT id, reason, text FROM practice_reports
WHERE question_id = @question_id AND status = 'open' AND kind = 'question' AND group_post_id IS NULL
ORDER BY created_at, id;

-- name: InsertReportPost :one
INSERT INTO group_posts (kind, question_id, version, test_code, qid, risk, caption, chat_id, photo_ids, vote_id, picture_version)
VALUES ('report', @question_id, @version, @test_code, '', '', @caption, @chat_id, @photo_ids, @vote_id, @picture_version)
RETURNING id;

-- name: AttachReports :exec
UPDATE practice_reports SET group_post_id = @post_id WHERE id = ANY(@ids::uuid[]);

-- The reports a post carried, oldest first.
-- withheld: its student doesn't let the AI read what they write (spec 45).
-- name: PostReports :many
SELECT id, reason, text, ai_refused('student', student_client_id)::boolean AS withheld
FROM practice_reports WHERE group_post_id = @post_id ORDER BY created_at, id;

-- name: ResolvePostReports :exec
UPDATE practice_reports SET status = 'resolved', resolved_at = now(), resolved_by = @resolved_by
WHERE group_post_id = @post_id AND status = 'open';

-- The group said genuine: the post waits for the AI's fix.
-- name: StartFixing :execrows
UPDATE group_posts SET status = 'fixing', decided_at = now() WHERE id = @id AND status = 'open';

-- name: FixingPosts :many
SELECT * FROM group_posts WHERE status = 'fixing' ORDER BY id;

-- name: CountFixTry :one
UPDATE group_posts SET fix_tries = fix_tries + 1 WHERE id = @id RETURNING fix_tries;

-- name: FinishFix :execrows
UPDATE group_posts SET status = @status, fix_summary = sqlc.narg('fix_summary') WHERE id = @id AND status = 'fixing';
