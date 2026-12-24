-- +goose Up
-- Since when the student is in the group without a real break (spec 43.3): a
-- renewed enrollment keeps the first one's day. The sync works it out from
-- HolliHop's whole history; 1970-01-01: since the group's start; null: not
-- worked out yet (the next sync does). A live table: a short lock, or give up.
SET LOCAL lock_timeout = '5s';
ALTER TABLE enrollments ADD COLUMN joined date;

-- +goose Down
ALTER TABLE enrollments DROP COLUMN joined;
