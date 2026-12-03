-- +goose Up
-- "Report an issue" from a set of bank questions (a practice set, homework,
-- a level check, a competition: spec 9.6), next to the reports from a test.
-- Such a report has no test, version or place: it names the question and the
-- kind of set it was in. The set itself may go (a discarded practice set);
-- the report stays.
ALTER TABLE practice_reports
    ALTER COLUMN test DROP NOT NULL,
    ALTER COLUMN version DROP NOT NULL,
    ALTER COLUMN module DROP NOT NULL,
    ALTER COLUMN position DROP NOT NULL,
    ADD COLUMN set_kind text CHECK (set_kind IN ('level_check', 'homework', 'practice', 'competition')),
    ADD COLUMN assessment_id uuid REFERENCES roadmap_assessments ON DELETE SET NULL,
    ADD CONSTRAINT practice_reports_place_check CHECK (
        CASE WHEN set_kind IS NULL
             THEN test IS NOT NULL AND version IS NOT NULL AND module IS NOT NULL AND position IS NOT NULL AND assessment_id IS NULL
             ELSE test IS NULL AND version IS NULL AND module IS NULL AND position IS NULL
        END);

-- +goose Down
DELETE FROM practice_reports WHERE set_kind IS NOT NULL;
ALTER TABLE practice_reports
    DROP CONSTRAINT practice_reports_place_check,
    DROP COLUMN assessment_id,
    DROP COLUMN set_kind,
    ALTER COLUMN test SET NOT NULL,
    ALTER COLUMN version SET NOT NULL,
    ALTER COLUMN module SET NOT NULL,
    ALTER COLUMN position SET NOT NULL;
