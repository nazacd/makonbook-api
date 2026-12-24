-- +goose Up
-- The attempt kinds' check 00085 added NOT VALID, validated apart (as 00083
-- did for 00082): VALIDATE CONSTRAINT takes only a light lock.
ALTER TABLE foundation_attempts VALIDATE CONSTRAINT foundation_attempts_kind_check;

-- +goose Down
-- Nothing to undo: a validated check is the same check.
SELECT 1;
