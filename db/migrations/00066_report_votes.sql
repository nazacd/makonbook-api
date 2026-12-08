-- +goose Up
-- Students' question reports go to the teachers' group (spec 9.6): the review
-- bot posts the reported question with what the students wrote, and the
-- teachers vote whether the issue is genuine. Enough "genuine" votes
-- (review_bot.report_approvals, 3) send the question to the AI, which fixes it
-- and applies the fix at once, as a version of its own; enough "not an issue"
-- (report_denials, 3) close the reports.

-- A post is a review of the AI's fix (spec 9.4) or a students' report. A
-- report post has no risk, and may come from a set of bank questions, with no
-- test: its test_code and qid are then empty.
ALTER TABLE group_posts ADD COLUMN kind text NOT NULL DEFAULT 'review' CHECK (kind IN ('review', 'report'));
ALTER TABLE group_posts DROP CONSTRAINT group_posts_risk_check;
ALTER TABLE group_posts ADD CONSTRAINT group_posts_risk_check
    CHECK ((kind = 'review' AND risk IN ('red', 'yellow')) OR (kind = 'report' AND risk = ''));
-- 'fixing': the group said genuine, the AI is fixing it; 'fixed': its fix is
-- applied. A fix the AI couldn't make or that fails the checks closes the post.
ALTER TABLE group_posts DROP CONSTRAINT group_posts_status_check;
ALTER TABLE group_posts ADD CONSTRAINT group_posts_status_check
    CHECK (status IN ('open', 'approved', 'denied', 'closed', 'expired', 'fixing', 'fixed'));
-- How many times the AI was asked for this post's fix (a failed call is
-- tried again, a few times).
ALTER TABLE group_posts ADD COLUMN fix_tries smallint NOT NULL DEFAULT 0;
-- What the AI said it changed, for the admin panel and the post.
ALTER TABLE group_posts ADD COLUMN fix_summary text;

ALTER TABLE review_bot ADD COLUMN report_approvals smallint NOT NULL DEFAULT 3 CHECK (report_approvals > 0);
ALTER TABLE review_bot ADD COLUMN report_denials smallint NOT NULL DEFAULT 3 CHECK (report_denials > 0);
ALTER TABLE review_bot ADD COLUMN report_max_open smallint NOT NULL DEFAULT 10 CHECK (report_max_open > 0);

-- The group post a report went out in: every open question report of the
-- question when it was posted.
ALTER TABLE practice_reports ADD COLUMN group_post_id bigint REFERENCES group_posts ON DELETE SET NULL;
CREATE INDEX practice_reports_group_post ON practice_reports (group_post_id) WHERE group_post_id IS NOT NULL;
CREATE INDEX practice_reports_waiting ON practice_reports (created_at)
    WHERE status = 'open' AND kind = 'question' AND group_post_id IS NULL;

-- The AI's fix of a reported question is a version of its own.
ALTER TABLE question_versions DROP CONSTRAINT question_versions_source_check;
ALTER TABLE question_versions ADD CONSTRAINT question_versions_source_check
    CHECK (source IN ('import', 'ai_fix', 'group', 'editor', 'draft', 'report_fix'));

-- +goose Down
DELETE FROM question_versions WHERE source = 'report_fix';
ALTER TABLE question_versions DROP CONSTRAINT question_versions_source_check;
ALTER TABLE question_versions ADD CONSTRAINT question_versions_source_check
    CHECK (source IN ('import', 'ai_fix', 'group', 'editor', 'draft'));
DROP INDEX practice_reports_waiting;
DROP INDEX practice_reports_group_post;
ALTER TABLE practice_reports DROP COLUMN group_post_id;
ALTER TABLE review_bot DROP COLUMN report_max_open;
ALTER TABLE review_bot DROP COLUMN report_denials;
ALTER TABLE review_bot DROP COLUMN report_approvals;
DELETE FROM group_posts WHERE kind = 'report';
ALTER TABLE group_posts DROP COLUMN fix_summary;
ALTER TABLE group_posts DROP COLUMN fix_tries;
ALTER TABLE group_posts DROP CONSTRAINT group_posts_status_check;
ALTER TABLE group_posts ADD CONSTRAINT group_posts_status_check
    CHECK (status IN ('open', 'approved', 'denied', 'closed', 'expired'));
ALTER TABLE group_posts DROP CONSTRAINT group_posts_risk_check;
ALTER TABLE group_posts ADD CONSTRAINT group_posts_risk_check CHECK (risk IN ('red', 'yellow'));
ALTER TABLE group_posts DROP COLUMN kind;
