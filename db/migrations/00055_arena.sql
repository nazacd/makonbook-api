-- +goose Up
-- The Arena (spec 32): head-to-head SAT duels, live, for students (free
-- accounts included) and teachers. A player is a person as the Arena knows
-- them; a match is two seats (a person or a bot) answering the same questions
-- at the same time, in one game or a best of three.
CREATE TABLE arena_players (
    id          bigserial PRIMARY KEY,
    person_kind text NOT NULL CHECK (person_kind IN ('student', 'teacher')),
    person_id   integer NOT NULL,
    challenge   text NOT NULL DEFAULT 'everyone' CHECK (challenge IN ('everyone', 'friends', 'nobody')),
    show_live   boolean NOT NULL DEFAULT true,   -- their duels on the Live list
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (person_kind, person_id)
);

-- A rating per subject (Elo, from 1000), changed by ranked matches only.
CREATE TABLE arena_ratings (
    player_id  bigint NOT NULL REFERENCES arena_players ON DELETE CASCADE,
    subject    text NOT NULL CHECK (subject IN ('math', 'english')),
    rating     integer NOT NULL DEFAULT 1000,
    best       integer NOT NULL DEFAULT 1000,
    games      integer NOT NULL DEFAULT 0,      -- ranked matches
    wins       integer NOT NULL DEFAULT 0,
    losses     integer NOT NULL DEFAULT 0,
    draws      integer NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (player_id, subject)
);
CREATE INDEX arena_ratings_board_idx ON arena_ratings (subject, rating DESC) WHERE games > 0;

CREATE TABLE arena_matches (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject     text NOT NULL CHECK (subject IN ('math', 'english')),
    format      text NOT NULL CHECK (format IN ('bullet', 'blitz', 'rapid', 'custom')),
    questions   smallint NOT NULL CHECK (questions BETWEEN 1 AND 20),
    seconds     smallint NOT NULL CHECK (seconds BETWEEN 10 AND 300),
    best_of     smallint NOT NULL CHECK (best_of IN (1, 3)),
    -- ranked changes ratings; casual (from the queue), bot, friendly (a room
    -- or a challenge) and cup don't.
    kind        text NOT NULL CHECK (kind IN ('ranked', 'casual', 'bot', 'friendly', 'cup')),
    topics      text[] NOT NULL DEFAULT '{}',  -- skills; empty: the whole subject
    public      boolean NOT NULL DEFAULT true, -- on the Live list
    -- Where the engine is: {"game", "index", "phase", "ends_at"}; read back
    -- when the server starts again.
    state       jsonb NOT NULL DEFAULT '{}',
    status      text NOT NULL DEFAULT 'playing' CHECK (status IN ('playing', 'finished', 'aborted')),
    result      smallint CHECK (result IN (0, 1, 2)), -- the winning seat; 0 a draw
    created_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK ((status = 'finished') = (result IS NOT NULL))
);
CREATE INDEX arena_matches_playing_idx ON arena_matches (created_at) WHERE status = 'playing';

-- The two seats. A seat is a player or a bot (by its code); a player whose
-- account is gone leaves the seat empty, and the match stays in the other's
-- history.
CREATE TABLE arena_match_players (
    match_id      uuid NOT NULL REFERENCES arena_matches ON DELETE CASCADE,
    seat          smallint NOT NULL CHECK (seat IN (1, 2)),
    player_id     bigint REFERENCES arena_players ON DELETE SET NULL,
    bot           text,
    rating_before integer NOT NULL,
    rating_after  integer,                   -- ranked matches, once finished
    points        integer NOT NULL DEFAULT 0, -- every game's points together
    games_won     smallint NOT NULL DEFAULT 0,
    resigned      boolean NOT NULL DEFAULT false,
    PRIMARY KEY (match_id, seat)
);
CREATE INDEX arena_match_players_player_idx ON arena_match_players (player_id, match_id);

CREATE TABLE arena_games (
    match_id     uuid NOT NULL REFERENCES arena_matches ON DELETE CASCADE,
    game         smallint NOT NULL CHECK (game BETWEEN 1 AND 3),
    question_ids uuid[] NOT NULL,
    points1      integer NOT NULL DEFAULT 0,
    points2      integer NOT NULL DEFAULT 0,
    started_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    PRIMARY KEY (match_id, game)
);

-- One answer per seat and question, written when it is given (or when the
-- time ran out: no choice, no points).
CREATE TABLE arena_answers (
    match_id    uuid NOT NULL,
    game        smallint NOT NULL,
    idx         smallint NOT NULL,
    seat        smallint NOT NULL CHECK (seat IN (1, 2)),
    question_id uuid NOT NULL,
    choice      text,
    correct     boolean NOT NULL,
    ms          integer NOT NULL CHECK (ms >= 0),
    points      integer NOT NULL CHECK (points >= 0),
    answered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (match_id, game, idx, seat),
    FOREIGN KEY (match_id, game) REFERENCES arena_games ON DELETE CASCADE
);

-- +goose Down
DROP TABLE arena_answers;
DROP TABLE arena_games;
DROP TABLE arena_match_players;
DROP TABLE arena_matches;
DROP TABLE arena_ratings;
DROP TABLE arena_players;
