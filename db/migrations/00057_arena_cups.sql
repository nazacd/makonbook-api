-- +goose Up
-- The Arena's cups (spec 32.12): tournaments made by players, played live,
-- round by round. 12 players or more: a group stage (groups of four, round
-- robin, the top two through), then a knockout; fewer: straight to the
-- knockout, with byes for the top seeds. A teacher's cup is official.
CREATE TABLE arena_cups (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code          text NOT NULL UNIQUE,
    name          text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    official      boolean NOT NULL DEFAULT false,
    public        boolean NOT NULL,
    subject       text NOT NULL CHECK (subject IN ('math', 'english')),
    format        text NOT NULL CHECK (format IN ('bullet', 'blitz', 'rapid')),
    best_of       smallint NOT NULL CHECK (best_of IN (1, 3)),
    size          smallint NOT NULL CHECK (size IN (4, 8, 16, 32)),
    password_hash text,
    creator       bigint REFERENCES arena_players ON DELETE SET NULL,
    starts_at     timestamptz NOT NULL,
    status        text NOT NULL DEFAULT 'registration' CHECK (status IN ('registration', 'groups', 'knockout', 'finished', 'cancelled')),
    round         smallint NOT NULL DEFAULT 0,   -- the round being played (or next)
    round_at      timestamptz,                   -- when it starts
    knockout_from smallint,                      -- the first knockout round
    created_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz
);
CREATE INDEX arena_cups_open_idx ON arena_cups (starts_at) WHERE status IN ('registration', 'groups', 'knockout');

CREATE TABLE arena_cup_players (
    cup_id    uuid NOT NULL REFERENCES arena_cups ON DELETE CASCADE,
    player_id bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    seed      smallint,          -- by rating, when the cup starts
    grp       text,              -- 'A', 'B'… in a group stage
    place     smallint,          -- 1, 2, 3 once finished
    joined_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (cup_id, player_id)
);
CREATE INDEX arena_cup_players_player_idx ON arena_cup_players (player_id);

-- A tie: two players (one null: a bye) in a round, played as a match.
CREATE TABLE arena_cup_ties (
    id       bigserial PRIMARY KEY,
    cup_id   uuid NOT NULL REFERENCES arena_cups ON DELETE CASCADE,
    stage    text NOT NULL CHECK (stage IN ('group', 'knockout')),
    round    smallint NOT NULL,
    grp      text,
    slot     smallint NOT NULL,  -- its place in the round (the bracket's order)
    p1       bigint REFERENCES arena_players ON DELETE SET NULL,
    p2       bigint REFERENCES arena_players ON DELETE SET NULL,
    match_id uuid REFERENCES arena_matches ON DELETE SET NULL,
    status   text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'playing', 'done')),
    winner   bigint REFERENCES arena_players ON DELETE SET NULL, -- null when done: a draw (or nobody came)
    score1   integer NOT NULL DEFAULT 0,
    score2   integer NOT NULL DEFAULT 0,
    forfeit  boolean NOT NULL DEFAULT false, -- decided by who came, not played
    UNIQUE (cup_id, round, slot)
);
CREATE INDEX arena_cup_ties_match_idx ON arena_cup_ties (match_id);

-- +goose Down
DROP TABLE arena_cup_ties;
DROP TABLE arena_cup_players;
DROP TABLE arena_cups;
