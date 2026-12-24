-- +goose Up
-- The attempt kinds' check 00082 added NOT VALID, validated apart: VALIDATE
-- CONSTRAINT scans the rows under a SHARE UPDATE EXCLUSIVE lock, so attempts
-- go on being written meanwhile.
ALTER TABLE foundation_attempts VALIDATE CONSTRAINT foundation_attempts_kind_check;

-- +goose Down
-- Nothing to undo: a validated check is the same check.
SELECT 1;
