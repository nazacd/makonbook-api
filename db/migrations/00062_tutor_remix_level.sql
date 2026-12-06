-- +goose Up
-- Mako's remixes (spec 34.4): a student chooses how hard the new question is
-- against the one it came from (a slider: slightly easier, the same, slightly
-- harder); the pool keeps each level apart.
ALTER TABLE tutor_remixes ADD COLUMN level text NOT NULL DEFAULT 'same' CHECK (level IN ('easier', 'same', 'harder'));
DROP INDEX tutor_remixes_question;
CREATE INDEX tutor_remixes_question ON tutor_remixes (question_id, version, level);

-- +goose Down
DROP INDEX tutor_remixes_question;
ALTER TABLE tutor_remixes DROP COLUMN level;
CREATE INDEX tutor_remixes_question ON tutor_remixes (question_id, version);
