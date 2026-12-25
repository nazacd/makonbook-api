-- +goose Up
-- The check 00093 added NOT VALID, validated apart: VALIDATE CONSTRAINT takes
-- only a light lock.
ALTER TABLE data_quality_issues VALIDATE CONSTRAINT data_quality_issues_kind_check;

-- +goose Down
-- Nothing to undo: a validated check is the same check.
SELECT 1;
