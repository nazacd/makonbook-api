-- +goose Up
-- The automatic check of what students write for others to read (spec 33):
-- Arena chat, cup names, usernames and names, shared decks, and what is
-- reported. One row per check; the text itself is kept only when it was
-- flagged or the check failed, for the office to look at.
CREATE TABLE moderation_checks (
    id          bigserial PRIMARY KEY,
    kind        text NOT NULL CHECK (kind IN ('chat', 'name', 'cup_name', 'deck', 'report')),
    subject     text NOT NULL DEFAULT '',          -- what it was, e.g. arena_message:12
    person_kind text,                              -- who wrote it
    person_id   integer,
    outcome     text NOT NULL CHECK (outcome IN ('allowed', 'flagged', 'failed')),
    category    text NOT NULL DEFAULT 'none',
    severity    text NOT NULL DEFAULT 'none',
    reason      text NOT NULL DEFAULT '',
    body        text,
    model       text NOT NULL DEFAULT '',
    ms          integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX moderation_checks_created_idx ON moderation_checks (created_at DESC);

-- A chat message is checked before others see it: pending until the check
-- answers, then ok, or removed (by the check or the office). none: written
-- while the check was off, or before it existed.
ALTER TABLE arena_messages
    ADD COLUMN review          text NOT NULL DEFAULT 'none' CHECK (review IN ('none', 'pending', 'ok', 'removed')),
    ADD COLUMN review_category text,
    ADD COLUMN review_reason   text,
    ADD COLUMN removed_by      text CHECK (removed_by IN ('ai', 'office')),
    ADD COLUMN reviewed_at     timestamptz;
CREATE INDEX arena_messages_removed_idx ON arena_messages (reviewed_at DESC) WHERE review = 'removed';

-- A player whose messages keep being removed can't write for a while.
ALTER TABLE arena_players ADD COLUMN muted_until timestamptz;

-- What the check made of a report (and did about it), and who closed it:
-- 'ai', or the admin's name.
ALTER TABLE arena_reports
    ADD COLUMN ai          jsonb,
    ADD COLUMN resolved_by text;

-- +goose Down
ALTER TABLE arena_reports DROP COLUMN resolved_by, DROP COLUMN ai;
ALTER TABLE arena_players DROP COLUMN muted_until;
DROP INDEX arena_messages_removed_idx;
ALTER TABLE arena_messages
    DROP COLUMN reviewed_at, DROP COLUMN removed_by, DROP COLUMN review_reason,
    DROP COLUMN review_category, DROP COLUMN review;
DROP TABLE moderation_checks;
