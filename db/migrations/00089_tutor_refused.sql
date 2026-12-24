-- +goose Up
-- Mako declined to explain a course's exercise (spec 43.1): remembered, so
-- that asking again costs no model call. A live table: a short lock, or give up.
SET LOCAL lock_timeout = '5s';
ALTER TABLE tutor_threads ADD COLUMN refused_at timestamptz;

-- +goose Down
DELETE FROM tutor_threads WHERE refused_at IS NOT NULL;
ALTER TABLE tutor_threads DROP COLUMN refused_at;
