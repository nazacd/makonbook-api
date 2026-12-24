-- +goose Up
-- One course model for every course, and the teacher-driven lesson flow
-- (spec 42, D72). Only adds; the Foundation course keeps its id and data.

-- Which course a version belongs to. Versions stay numbered across all
-- courses (one sequence); each course's live version is its latest. Every
-- version imported so far is the Foundation course's. The default stays, so
-- a binary from before this migration still imports Foundation.
ALTER TABLE foundation_versions ADD COLUMN course_id text NOT NULL DEFAULT 'math-foundation-v2';
CREATE INDEX foundation_versions_course_idx ON foundation_versions (course_id, version DESC);

-- Multiple choice and grid-in exercises, marked in Go (server only, like
-- sym): a multiple choice exercise's key (one letter), a grid-in's accepted
-- answers (numbers, compared exactly).
ALTER TABLE foundation_items ADD COLUMN choice_key text, ADD COLUMN accepted text[];

-- Reading passages that exercises name (English and SAT-style courses).
CREATE TABLE foundation_passages (
    version    integer NOT NULL REFERENCES foundation_versions ON DELETE CASCADE,
    passage_id text NOT NULL,
    data       jsonb NOT NULL,
    PRIMARY KEY (version, passage_id)
);

-- An extra stop's practice: its review, its fresh set and its level check.
-- NOT VALID here (no scan under the exclusive lock); 00083 validates it in its
-- own transaction, which takes only a light lock.
ALTER TABLE foundation_attempts DROP CONSTRAINT foundation_attempts_kind_check;
ALTER TABLE foundation_attempts ADD CONSTRAINT foundation_attempts_kind_check CHECK (kind IN (
    'warm_up', 'classwork', 'homework_core', 'homework_extra', 'level_check', 'extra_practice', 'checkpoint',
    'month_test', 'stop_review', 'stop_fresh', 'stop_level_check')) NOT VALID;

-- When the lesson flow replaced the old count (41.10): a Foundation group
-- with a place in the old count (foundation_group_position), or whose
-- schedule began before this, is seeded from the old count the first time
-- its flow is needed; later groups, and every other course, start with
-- nothing started.
CREATE TABLE foundation_flow_cutover (since timestamptz NOT NULL);
INSERT INTO foundation_flow_cutover (since) VALUES (now());

-- A group's course flow: one row per group and course once its flow exists.
-- A seeded group has the lessons before the old count's place done and that
-- one learning (seeded_lesson); started_on is the course start the seed
-- estimated. The row is also what an action locks.
CREATE TABLE foundation_group_flows (
    group_id      integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    course        text NOT NULL,
    seeded_lesson smallint CHECK (seeded_lesson > 0),
    started_on    date,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, course)
);

-- An extra stop: a revision lesson a teacher added for a group after a
-- lesson. Its exercises are chosen by the API when it is added and kept
-- (from `version`); short names the parts that came out shorter than asked.
-- removed_at: its adding was undone.
CREATE TABLE foundation_extra_stops (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    group_id    integer NOT NULL,
    course      text NOT NULL,
    lesson_id   text NOT NULL,
    version     integer NOT NULL REFERENCES foundation_versions,
    review      text[] NOT NULL,
    fresh       text[] NOT NULL,
    level_check text[] NOT NULL,
    pass        real NOT NULL CHECK (pass > 0 AND pass <= 1),
    short       text[] NOT NULL DEFAULT '{}',
    teacher_id  integer REFERENCES teachers ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    removed_at  timestamptz,
    FOREIGN KEY (group_id, course) REFERENCES foundation_group_flows ON DELETE CASCADE
);
CREATE INDEX foundation_extra_stops_group_idx ON foundation_extra_stops (group_id, course, created_at);

-- Every action of a group's flow, never changed: a place started or done,
-- an extra stop added (place: its id), an undo of one of them (undoes).
-- teacher_id is null for the seed's actions (by_migration).
CREATE TABLE foundation_flow_actions (
    id           bigserial PRIMARY KEY,
    group_id     integer NOT NULL,
    course       text NOT NULL,
    action       text NOT NULL CHECK (action IN ('start', 'done', 'extra_stop', 'undo')),
    place        text NOT NULL,
    undoes       bigint UNIQUE REFERENCES foundation_flow_actions ON DELETE CASCADE,
    teacher_id   integer REFERENCES teachers ON DELETE SET NULL,
    by_migration boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (group_id, course) REFERENCES foundation_group_flows ON DELETE CASCADE,
    CHECK ((action = 'undo') = (undoes IS NOT NULL))
);
CREATE INDEX foundation_flow_actions_group_idx ON foundation_flow_actions (group_id, course, id);

-- +goose Down
DROP TABLE foundation_flow_actions;
DROP TABLE foundation_extra_stops;
DROP TABLE foundation_group_flows;
DROP TABLE foundation_flow_cutover;
DELETE FROM foundation_attempts WHERE kind IN ('stop_review', 'stop_fresh', 'stop_level_check');
ALTER TABLE foundation_attempts DROP CONSTRAINT foundation_attempts_kind_check;
ALTER TABLE foundation_attempts ADD CONSTRAINT foundation_attempts_kind_check CHECK (kind IN (
    'warm_up', 'classwork', 'homework_core', 'homework_extra', 'level_check', 'extra_practice', 'checkpoint',
    'month_test')) NOT VALID;
ALTER TABLE foundation_attempts VALIDATE CONSTRAINT foundation_attempts_kind_check;
DROP TABLE foundation_passages;
ALTER TABLE foundation_items DROP COLUMN accepted, DROP COLUMN choice_key;
-- Before this migration every version was the Foundation course's: the other
-- courses' versions go, with their students' work.
DELETE FROM foundation_answers WHERE course <> 'math-foundation-v2';
DELETE FROM foundation_attempts WHERE course <> 'math-foundation-v2';
DELETE FROM foundation_due_dates WHERE course <> 'math-foundation-v2';
DELETE FROM foundation_group_position WHERE course <> 'math-foundation-v2';
DELETE FROM foundation_versions WHERE course_id <> 'math-foundation-v2';
DROP INDEX foundation_versions_course_idx;
ALTER TABLE foundation_versions DROP COLUMN course_id;
