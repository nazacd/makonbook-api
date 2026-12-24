-- +goose Up
-- The checks 00086 added NOT VALID, validated apart (as 00083 did for
-- 00082): VALIDATE CONSTRAINT takes only a light lock.
ALTER TABLE data_quality_issues VALIDATE CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE tutor_threads VALIDATE CONSTRAINT tutor_threads_subject_check;
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_kind_check;
ALTER TABLE foundation_attempts VALIDATE CONSTRAINT foundation_attempts_kind_check;

-- +goose Down
-- Nothing to undo: a validated check is the same check.
SELECT 1;
