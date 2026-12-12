-- +goose Up
-- Push notifications (spec 39): what the notifications table already holds
-- also goes to the person's phones, through Expo's push service.
--
-- A notification row is the outbox: the pusher (the worker) takes rows with
-- pushed_at NULL, gives each live device of the person a delivery, and sends
-- the deliveries. Every new column has a default, so the places that insert
-- notifications today need no change. Rows that exist are marked taken: old
-- news is not pushed.
ALTER TABLE notifications
    ADD COLUMN inbox        boolean NOT NULL DEFAULT true, -- false: pushed only, never in the list
    ADD COLUMN category     text,                          -- what a person can switch off; NULL: from person_kind and kind
    ADD COLUMN device_id    text,                          -- a parent's phone, when it is for that phone alone
    ADD COLUMN texts        jsonb,                         -- {"ru": {"title", "body"}, …}: other languages of title and body
    ADD COLUMN collapse_key text,                          -- a later one with the same key replaces an earlier one on the phone
    ADD COLUMN dedup_key    text,                          -- the same event is told once
    ADD COLUMN not_before   timestamptz,                   -- not pushed before this
    ADD COLUMN expires_at   timestamptz,                   -- not pushed after this (NULL: a day after created_at)
    ADD COLUMN pushed_at    timestamptz;                   -- NULL: the pusher has not taken it yet
UPDATE notifications SET pushed_at = created_at;
CREATE UNIQUE INDEX notifications_dedup_idx ON notifications (dedup_key) WHERE dedup_key IS NOT NULL;
CREATE INDEX notifications_unpushed_idx ON notifications (id) WHERE pushed_at IS NULL;

-- Parents get notifications too (person_id is the child's client id: a
-- parent has no account, only sessions for a child on a phone).
ALTER TABLE notifications DROP CONSTRAINT notifications_person_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_person_kind_check CHECK (person_kind IN ('student', 'teacher', 'parent'));
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'assignment', 'rating', 'exam', 'support',
    'arena', 'practice', 'competition', 'reminder', 'attendance', 'office'));

-- A phone that can be pushed to: an Expo push token, registered by a session
-- (a person's, or a parent's for one child). It lives as long as its session:
-- a revoked or expired session's device gets nothing, with no extra work at
-- logout, a password change, a merge or an account's deletion.
CREATE TABLE push_devices (
    id                bigserial PRIMARY KEY,
    token             text NOT NULL,                     -- ExponentPushToken[…]
    auth_session_id   bigint REFERENCES auth_sessions ON DELETE CASCADE,
    parent_session_id bigint REFERENCES parent_sessions ON DELETE CASCADE,
    platform          text NOT NULL CHECK (platform IN ('ios', 'android')),
    lang              text NOT NULL DEFAULT 'en' CHECK (lang IN ('en', 'uz', 'ru')),
    channels          text[] NOT NULL DEFAULT '{}',      -- the Android channels the app has made
    app_version       text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    disabled_at       timestamptz,                       -- Expo said the token is gone; a new registration clears it
    disabled_reason   text,
    CHECK ((auth_session_id IS NULL) <> (parent_session_id IS NULL))
);
CREATE UNIQUE INDEX push_devices_auth_idx ON push_devices (auth_session_id) WHERE auth_session_id IS NOT NULL;
CREATE UNIQUE INDEX push_devices_parent_idx ON push_devices (parent_session_id) WHERE parent_session_id IS NOT NULL;
CREATE INDEX push_devices_token_idx ON push_devices (token);

-- One notification for one device. Sent in batches by the pusher, which
-- leases due rows (next_attempt_at) so that two workers, or one that died,
-- don't send a row twice at once.
CREATE TABLE push_deliveries (
    id              bigserial PRIMARY KEY,
    notification_id bigint NOT NULL REFERENCES notifications ON DELETE CASCADE,
    device_id       bigint NOT NULL REFERENCES push_devices ON DELETE CASCADE,
    status          text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'delivered', 'failed', 'expired')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    expires_at      timestamptz NOT NULL,
    ticket_id       text,                                -- Expo's, for the receipt
    sent_at         timestamptz,
    checked_at      timestamptz,                         -- the receipt was read (or given up on)
    last_error      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (notification_id, device_id)
);
CREATE INDEX push_deliveries_due_idx ON push_deliveries (next_attempt_at) WHERE status = 'pending';
CREATE INDEX push_deliveries_receipt_idx ON push_deliveries (sent_at) WHERE status = 'sent' AND checked_at IS NULL;

-- What a person switched off. A student's or teacher's choice follows the
-- account (device_id ''); a parent's is their phone's, for one child.
CREATE TABLE push_prefs (
    person_kind text NOT NULL CHECK (person_kind IN ('student', 'teacher', 'parent')),
    person_id   integer NOT NULL,
    device_id   text NOT NULL DEFAULT '',
    muted       text[] NOT NULL DEFAULT '{}',            -- categories not pushed
    quiet       boolean NOT NULL DEFAULT true,           -- keep the night quiet
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_kind, person_id, device_id)
);

-- How far a parent's phone has read the child's notifications: two parents of
-- one child read on their own.
CREATE TABLE parent_inbox_reads (
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE,
    device_id         text NOT NULL,
    read_upto         bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (student_client_id, device_id)
);

-- +goose Down
DROP TABLE parent_inbox_reads;
DROP TABLE push_prefs;
DROP TABLE push_deliveries;
DROP TABLE push_devices;
DELETE FROM notifications WHERE person_kind = 'parent' OR kind NOT IN ('assignment', 'rating', 'exam', 'support');
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment', 'rating', 'exam', 'support'));
ALTER TABLE notifications DROP CONSTRAINT notifications_person_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_person_kind_check CHECK (person_kind IN ('student', 'teacher'));
DROP INDEX notifications_unpushed_idx;
DROP INDEX notifications_dedup_idx;
ALTER TABLE notifications
    DROP COLUMN inbox, DROP COLUMN category, DROP COLUMN device_id, DROP COLUMN texts, DROP COLUMN collapse_key,
    DROP COLUMN dedup_key, DROP COLUMN not_before, DROP COLUMN expires_at, DROP COLUMN pushed_at;
