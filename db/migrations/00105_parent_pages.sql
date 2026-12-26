-- +goose Up
-- The parents' pages (spec 12.6, 12.7): a teacher's Telegram username, which
-- parents of their students see once the teacher has confirmed it; the
-- school's phone; and, for when somebody is guessing children's codes, the
-- office's switch that lets only phones and networks used before sign in.
-- lock_timeout: give up rather than make others wait; migrate up again
-- continues.
SET LOCAL lock_timeout = '5s';

-- Without the @, as the teacher typed it. Not the Telegram sign-in
-- (telegram_links): that one says nothing to anybody. Two teachers can't both
-- have confirmed one.
ALTER TABLE teachers
    ADD COLUMN telegram_username text
        CONSTRAINT teachers_telegram_username_check CHECK (telegram_username ~ '^[A-Za-z][A-Za-z0-9_]{2,30}[A-Za-z0-9]$'),
    ADD COLUMN telegram_confirmed_at timestamptz,
    -- What the office said of a number (E.164) somebody else has too: that it is
    -- the teacher's, or that it isn't.
    ADD COLUMN phone_said text,
    ADD COLUMN phone_said_theirs boolean,
    ADD COLUMN phone_said_by text,
    ADD COLUMN phone_said_at timestamptz,
    ADD CONSTRAINT teachers_phone_said_check CHECK (num_nulls(phone_said, phone_said_theirs, phone_said_by, phone_said_at) IN (0, 4)),
    ADD CONSTRAINT teachers_telegram_confirmed_check CHECK (telegram_confirmed_at IS NULL OR telegram_username IS NOT NULL);
CREATE UNIQUE INDEX teachers_telegram_username_key ON teachers (lower(telegram_username)) WHERE telegram_confirmed_at IS NOT NULL;

-- One row. school_phone: parents can call it ('': none). known_only: from
-- when until when only phones and networks used before sign in with a code.
CREATE TABLE parent_settings (
    one              boolean PRIMARY KEY DEFAULT true CHECK (one),
    school_phone     text NOT NULL DEFAULT '' CHECK (school_phone = '' OR school_phone ~ '^\+[0-9]{7,15}$'), -- E.164
    updated_by       text NOT NULL DEFAULT '',
    updated_at       timestamptz NOT NULL DEFAULT now(),
    known_only_since timestamptz,
    known_only_until timestamptz,
    known_only_by    text NOT NULL DEFAULT '',
    CHECK ((known_only_since IS NULL) = (known_only_until IS NULL))
);
INSERT INTO parent_settings DEFAULT VALUES;

-- The networks the app is used from, for that switch: only a hash of the
-- address and when, never whose. trusted: by a teacher, an admin or a parent's
-- phone of longer than a day. Forgotten after 60 days unused.
CREATE TABLE parent_networks (
    network    bytea PRIMARY KEY, -- sha256
    trusted    boolean NOT NULL,
    first_seen timestamptz NOT NULL,
    last_seen  timestamptz NOT NULL
);

-- +goose Down
DROP TABLE parent_networks;
DROP TABLE parent_settings;
DROP INDEX teachers_telegram_username_key;
ALTER TABLE teachers DROP COLUMN phone_said_at, DROP COLUMN phone_said_by, DROP COLUMN phone_said_theirs, DROP COLUMN phone_said, DROP COLUMN telegram_confirmed_at, DROP COLUMN telegram_username;
