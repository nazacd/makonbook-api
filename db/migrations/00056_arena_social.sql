-- +goose Up
-- The Arena's social side (spec 32.6–32.8): friends, blocks, chat and
-- reports. Rooms and challenges live in the engine's memory, like the queue.

-- A friendship is one row per pair: requested by one, accepted by the other.
CREATE TABLE arena_friends (
    requester   bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    addressee   bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    accepted_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (requester, addressee),
    CHECK (requester <> addressee)
);
CREATE UNIQUE INDEX arena_friends_pair_idx ON arena_friends (least(requester, addressee), greatest(requester, addressee));
CREATE INDEX arena_friends_addressee_idx ON arena_friends (addressee);

-- Whom a player blocked: no challenges, messages or friendship between them,
-- no queue match, and the blocked one's messages hidden from the blocker.
CREATE TABLE arena_blocks (
    player_id  bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    blocked_id bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (player_id, blocked_id),
    CHECK (player_id <> blocked_id)
);
CREATE INDEX arena_blocks_blocked_idx ON arena_blocks (blocked_id);

-- Messages: the global chat ('global'), a direct one between two friends
-- ('dm:<lower id>:<higher id>') and a match's ('match:<uuid>'). A system
-- message has no player and its card in data (a cup's news).
CREATE TABLE arena_messages (
    id         bigserial PRIMARY KEY,
    channel    text NOT NULL,
    player_id  bigint REFERENCES arena_players ON DELETE CASCADE,
    body       text NOT NULL DEFAULT '' CHECK (char_length(body) <= 500),
    data       jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    edited_at  timestamptz,
    deleted_at timestamptz,
    CHECK (player_id IS NOT NULL OR data IS NOT NULL)
);
CREATE INDEX arena_messages_channel_idx ON arena_messages (channel, id DESC);

-- How far a player read a channel (direct ones: what is unread).
CREATE TABLE arena_reads (
    player_id bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    channel   text NOT NULL,
    last_id   bigint NOT NULL,
    PRIMARY KEY (player_id, channel)
);

-- Reports to the office: a message, a player or a cup.
CREATE TABLE arena_reports (
    id          bigserial PRIMARY KEY,
    reporter    bigint REFERENCES arena_players ON DELETE SET NULL,
    kind        text NOT NULL CHECK (kind IN ('message', 'player', 'cup')),
    target      text NOT NULL,
    reason      text NOT NULL CHECK (reason IN ('rude', 'cheating', 'spam', 'name', 'other')),
    note        text NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    created_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz
);

-- +goose Down
DROP TABLE arena_reports;
DROP TABLE arena_reads;
DROP TABLE arena_messages;
DROP TABLE arena_blocks;
DROP TABLE arena_friends;
