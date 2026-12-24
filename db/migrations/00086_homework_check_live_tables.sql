-- +goose Up
-- What the homework check (00085) changes in tables in use, each change
-- short, the busiest table last (its exclusive lock stops even reads, so
-- nothing is waited for while it is held). The checks are NOT VALID here
-- (no scan under the lock); 00087 validates them apart, as 00083 did for
-- 00082. lock_timeout: give up rather than make others wait.
SET LOCAL lock_timeout = '5s';

-- HolliHop's issues: an active student with no valid parent's number, a
-- parent's number on too many students (spec 12.5).
ALTER TABLE data_quality_issues DROP CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE data_quality_issues ADD CONSTRAINT data_quality_issues_kind_check
    CHECK (kind IN ('phone_missing', 'phone_invalid', 'phone_duplicate', 'self_account_conflict',
                    'parent_phone_missing', 'parent_phone_shared')) NOT VALID;

-- Mako on a course's exercise (spec 34, 43.1): a thread is about a bank
-- question (question_id) or a course exercise (course, course_item), never
-- both.
ALTER TABLE tutor_threads ALTER COLUMN question_id DROP NOT NULL;
ALTER TABLE tutor_threads ADD COLUMN course text, ADD COLUMN course_item text;
ALTER TABLE tutor_threads ADD CONSTRAINT tutor_threads_subject_check
    CHECK ((question_id IS NOT NULL) <> (course_item IS NOT NULL)) NOT VALID;

-- The app's notice to a parent: its own kind (and the parent's category
-- "homework", spec 39.5).
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'assignment', 'rating', 'exam', 'support',
    'arena', 'practice', 'competition', 'reminder', 'attendance', 'office', 'homework')) NOT VALID;

-- A similar problem is an attempt of its own kind, one exercise each, place
-- "<lesson>/<mistake>".
ALTER TABLE foundation_attempts DROP CONSTRAINT foundation_attempts_kind_check;
ALTER TABLE foundation_attempts ADD CONSTRAINT foundation_attempts_kind_check CHECK (kind IN (
    'warm_up', 'classwork', 'homework_core', 'homework_extra', 'level_check', 'extra_practice', 'checkpoint',
    'month_test', 'stop_review', 'stop_fresh', 'stop_level_check', 'homework_similar')) NOT VALID;

-- +goose Down
DELETE FROM notifications WHERE kind = 'homework';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'assignment', 'rating', 'exam', 'support',
    'arena', 'practice', 'competition', 'reminder', 'attendance', 'office'));
DELETE FROM data_quality_issues WHERE kind IN ('parent_phone_missing', 'parent_phone_shared');
ALTER TABLE data_quality_issues DROP CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE data_quality_issues ADD CONSTRAINT data_quality_issues_kind_check
    CHECK (kind IN ('phone_missing', 'phone_invalid', 'phone_duplicate', 'self_account_conflict'));
DELETE FROM tutor_threads WHERE course_item IS NOT NULL;
ALTER TABLE tutor_threads DROP CONSTRAINT tutor_threads_subject_check;
ALTER TABLE tutor_threads DROP COLUMN course_item, DROP COLUMN course;
ALTER TABLE tutor_threads ALTER COLUMN question_id SET NOT NULL;
DELETE FROM foundation_answers WHERE kind = 'homework_similar';
DELETE FROM foundation_attempts WHERE kind = 'homework_similar';
ALTER TABLE foundation_attempts DROP CONSTRAINT foundation_attempts_kind_check;
ALTER TABLE foundation_attempts ADD CONSTRAINT foundation_attempts_kind_check CHECK (kind IN (
    'warm_up', 'classwork', 'homework_core', 'homework_extra', 'level_check', 'extra_practice', 'checkpoint',
    'month_test', 'stop_review', 'stop_fresh', 'stop_level_check'));
