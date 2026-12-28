-- +goose Up
ALTER TABLE placement_attempts
 ADD COLUMN bank_version text NOT NULL DEFAULT 'legacy' CHECK (bank_version IN ('legacy','school1','online1')),
 ADD COLUMN locked_answers jsonb,
 ADD COLUMN breakdown jsonb;
-- +goose Down
ALTER TABLE placement_attempts DROP COLUMN breakdown, DROP COLUMN locked_answers, DROP COLUMN bank_version;
