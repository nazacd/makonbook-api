-- +goose Up
-- What Apple gave for a sign-in when the server has the key (spec 21.9): the
-- token that revokes it when the account is deleted, and the app it is for.
-- Both columns are empty at first, so the lock is for a moment.
SET LOCAL lock_timeout = '5s';
ALTER TABLE apple_links ADD COLUMN refresh_token text, ADD COLUMN client_id text;

-- +goose Down
ALTER TABLE apple_links DROP COLUMN client_id, DROP COLUMN refresh_token;
