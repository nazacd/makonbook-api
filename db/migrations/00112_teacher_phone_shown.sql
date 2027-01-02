-- +goose Up
-- Where the school's records give no number that parents may see (spec 12.7),
-- a teacher can let them see the one they sign in with. phone_shown is that
-- number (E.164) as it was when they agreed: another one is asked about anew.
SET LOCAL lock_timeout = '5s';
ALTER TABLE teachers
    ADD COLUMN phone_shown text,
    ADD COLUMN phone_shown_at timestamptz,
    ADD CONSTRAINT teachers_phone_shown_check CHECK ((phone_shown IS NULL) = (phone_shown_at IS NULL));

-- +goose Down
ALTER TABLE teachers DROP COLUMN phone_shown_at, DROP COLUMN phone_shown;
