-- +goose Up
-- SATMAKON's own panel accounts (spec 13.2), for people HolliHop doesn't
-- list: a username and a password of ours. The password is chosen by the
-- person through a one-time setup link (48 hours) that whoever made the
-- account passes on; a new link is how a forgotten password is replaced.
-- Their access is an admin_access row of member_type 'Account', member_id
-- the account's id; taking it away deletes the account.
CREATE TABLE admin_accounts (
    id               integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username         text NOT NULL UNIQUE CHECK (username = lower(username)),
    name             text NOT NULL CHECK (name <> ''),
    password_hash    text,           -- argon2id; NULL until the setup link is used
    password_set_at  timestamptz,
    setup_hash       bytea UNIQUE,   -- sha256 of the one-time setup token
    setup_expires_at timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((setup_hash IS NULL) = (setup_expires_at IS NULL))
);

ALTER TABLE admin_access DROP CONSTRAINT admin_access_member_type_check;
ALTER TABLE admin_access ADD CONSTRAINT admin_access_member_type_check
    CHECK (member_type IN ('Employee', 'Teacher', 'Account'));

-- +goose Down
DELETE FROM admin_access WHERE member_type = 'Account';
ALTER TABLE admin_access DROP CONSTRAINT admin_access_member_type_check;
ALTER TABLE admin_access ADD CONSTRAINT admin_access_member_type_check
    CHECK (member_type IN ('Employee', 'Teacher'));
DROP TABLE admin_accounts;
