-- +goose Up
-- Teachers' portraits by HolliHop teacher id (spec 37.10), no longer a
-- column of teachers: a teacher who left before MakonBook kept teachers
-- isn't in that table, yet their results are on the board.
CREATE TABLE teacher_portraits (
    teacher_id integer PRIMARY KEY,             -- HolliHop's teacher id
    photo_id   text NOT NULL UNIQUE REFERENCES photos ON DELETE CASCADE,
    set_at     timestamptz NOT NULL DEFAULT now()
);
INSERT INTO teacher_portraits (teacher_id, photo_id)
SELECT id, portrait_id FROM teachers WHERE portrait_id IS NOT NULL;
-- A record merged into another (spec 37.8) hands its portrait over when the
-- one it is merged into has none.
UPDATE teacher_portraits p SET teacher_id = x.into_id
FROM (SELECT DISTINCT ON (m.into_id) m.teacher_id, m.into_id
      FROM sat_teacher_merges m JOIN teacher_portraits tp ON tp.teacher_id = m.teacher_id
      WHERE NOT EXISTS (SELECT 1 FROM teacher_portraits o WHERE o.teacher_id = m.into_id)
      ORDER BY m.into_id, m.created_at) x
WHERE p.teacher_id = x.teacher_id;
ALTER TABLE teachers DROP COLUMN portrait_id;

-- Online students (spec 37.4): a result whose student HolliHop doesn't have
-- counts for the teacher of the account that sent it, as the online branch.
ALTER TABLE sat_results DROP CONSTRAINT sat_results_match_outcome_check,
    ADD CONSTRAINT sat_results_match_outcome_check
        CHECK (match_outcome IN ('matched', 'unclear', 'later', 'unknown', 'person', 'sender', 'online'));

-- The results bot's health (spec 37.5), for the admin panel: when it last
-- got through to Telegram, and what stops it reading the group.
ALTER TABLE sat_settings
    ADD COLUMN bot_username   text NOT NULL DEFAULT '',
    ADD COLUMN bot_started_at timestamptz,
    ADD COLUMN bot_seen_at    timestamptz,
    ADD COLUMN bot_report_at  timestamptz,
    ADD COLUMN bot_member     text NOT NULL DEFAULT '',  -- its place in the group: administrator, member, left…
    ADD COLUMN bot_reads_all  boolean NOT NULL DEFAULT false,
    ADD COLUMN bot_problem    text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sat_settings
    DROP COLUMN bot_username, DROP COLUMN bot_started_at, DROP COLUMN bot_seen_at, DROP COLUMN bot_report_at,
    DROP COLUMN bot_member, DROP COLUMN bot_reads_all, DROP COLUMN bot_problem;

DELETE FROM sat_credits WHERE result_id IN (SELECT id FROM sat_results WHERE match_outcome = 'online');
UPDATE sat_results SET match_outcome = 'unknown', status = 'not_ours',
    match_why = 'no student with this name', note = 'no student with this name'
WHERE match_outcome = 'online';
ALTER TABLE sat_results DROP CONSTRAINT sat_results_match_outcome_check,
    ADD CONSTRAINT sat_results_match_outcome_check
        CHECK (match_outcome IN ('matched', 'unclear', 'later', 'unknown', 'person', 'sender'));

ALTER TABLE teachers ADD COLUMN portrait_id text REFERENCES photos ON DELETE SET NULL;
UPDATE teachers t SET portrait_id = p.photo_id FROM teacher_portraits p WHERE p.teacher_id = t.id;
DELETE FROM photos WHERE id IN (
    SELECT p.photo_id FROM teacher_portraits p WHERE NOT EXISTS (SELECT 1 FROM teachers t WHERE t.id = p.teacher_id));
DROP TABLE teacher_portraits;
