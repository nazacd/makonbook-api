-- +goose Up
-- Mako the tutor (spec 34): help on a question for enrolled students, from
-- Claude. What costs nothing to give again is made once per question and
-- kept: the guide (hints from gentle to strong, the steps of Solve together,
-- why each choice is right or wrong) and the remixes (new questions on the
-- same skill, each checked by a blind solve).

-- The guide of a question's version.
CREATE TABLE tutor_guides (
    question_id uuid NOT NULL REFERENCES questions ON DELETE CASCADE,
    version     integer NOT NULL,
    guide       jsonb NOT NULL,              -- {hints: [], steps: [{ask, expect, explain}], choices: [{choice, why}], solution}
    model       text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (question_id, version)
);

-- A conversation with Mako about one question.
CREATE TABLE tutor_threads (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    question_id       uuid NOT NULL,          -- a question, or a remix (remix_id set)
    remix_id          uuid,
    assessment_id     uuid REFERENCES roadmap_assessments ON DELETE SET NULL,
    mode              text NOT NULL CHECK (mode IN ('ask', 'solve')),
    step              smallint NOT NULL DEFAULT 0, -- Solve together: the guide's step being worked on
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tutor_threads_student ON tutor_threads (student_client_id, question_id, updated_at DESC);

CREATE TABLE tutor_messages (
    id          bigserial PRIMARY KEY,
    thread_id   uuid NOT NULL REFERENCES tutor_threads ON DELETE CASCADE,
    role        text NOT NULL CHECK (role IN ('student', 'mako')),
    body        text NOT NULL,
    model       text NOT NULL DEFAULT '',     -- Mako's: which model answered ('' when from the guide)
    tokens_in   integer NOT NULL DEFAULT 0,
    tokens_out  integer NOT NULL DEFAULT 0,
    counted     boolean NOT NULL DEFAULT false, -- a student's message that used the day's allowance
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tutor_messages_thread ON tutor_messages (thread_id, id);

-- The day's allowance is counted from what students sent that a model had to
-- answer (hints and kept answers are free).
CREATE INDEX tutor_messages_counted ON tutor_messages (created_at) WHERE counted;

-- What a teacher sees of it: per assessment and question, how many hints a
-- student opened and how many times they asked Mako. Never the words.
CREATE TABLE tutor_help (
    assessment_id     uuid NOT NULL REFERENCES roadmap_assessments ON DELETE CASCADE,
    question_id       uuid NOT NULL,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    hints             smallint NOT NULL DEFAULT 0,
    asks              smallint NOT NULL DEFAULT 0,
    solved_together   boolean NOT NULL DEFAULT false,
    PRIMARY KEY (assessment_id, question_id)
);

-- Remixes: a new question on the same skill as one of the bank's, with its
-- key and explanation, kept for every student once a blind solve agreed.
CREATE TABLE tutor_remixes (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    question_id uuid NOT NULL REFERENCES questions ON DELETE CASCADE,
    version     integer NOT NULL,
    content     jsonb NOT NULL,               -- {passage, stem, choices, correct, accepted, explanation}
    model       text NOT NULL,
    made_for    integer,                      -- the student it was first made for (the day's cap)
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tutor_remixes_question ON tutor_remixes (question_id, version);
CREATE INDEX tutor_remixes_made ON tutor_remixes (made_for, created_at);

-- Which remixes a student got, so the next one is new to them.
CREATE TABLE tutor_remix_seen (
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    remix_id          uuid NOT NULL REFERENCES tutor_remixes ON DELETE CASCADE,
    answer            text,
    correct           boolean,
    seen_at           timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (student_client_id, remix_id)
);

-- +goose Down
DROP TABLE tutor_remix_seen;
DROP TABLE tutor_remixes;
DROP TABLE tutor_help;
DROP TABLE tutor_messages;
DROP TABLE tutor_threads;
DROP TABLE tutor_guides;
