-- +goose Up
-- A signed-in person changes their email with a code sent to the new address
-- (spec 21.10). The codes are those of 00031, under the same limits, but one
-- sent for a change belongs to that person and can't sign anybody in, and a
-- sign-in code can't change an email.
SET LOCAL lock_timeout = '5s';
ALTER TABLE email_codes
    ADD COLUMN person_kind text CHECK (person_kind IN ('student', 'teacher')),
    ADD COLUMN person_id integer,
    ADD CONSTRAINT email_codes_person_check CHECK ((person_kind IS NULL) = (person_id IS NULL));

-- +goose Down
DELETE FROM email_codes WHERE person_id IS NOT NULL;
ALTER TABLE email_codes DROP CONSTRAINT email_codes_person_check, DROP COLUMN person_id, DROP COLUMN person_kind;
