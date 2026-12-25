-- +goose Up
-- What the app stores ask for (spec 44): a person's permission for AI and the
-- Arena chat's rules they accepted, the texts of those who said no waiting
-- for a person, reports on Mako's answers, and Apple's sign-ins to revoke.
-- New tables only; 00097 has the change to a table in use.

-- What a person answered, the latest answer only. No row: not asked.
CREATE TABLE person_permissions (
    person_kind text NOT NULL CHECK (person_kind IN ('student', 'teacher')),
    person_id   integer NOT NULL,
    what        text NOT NULL CHECK (what IN ('ai', 'chat_rules')),
    allowed     boolean NOT NULL,            -- chat_rules: always true
    version     integer NOT NULL DEFAULT 0,  -- chat_rules: which edition
    answered_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_kind, person_id, what)
);

-- Whether a person said no to AI: the one place that knows.
-- +goose StatementBegin
CREATE FUNCTION ai_refused(kind text, id integer) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM person_permissions p
                   WHERE p.person_kind = kind AND p.person_id = id AND p.what = 'ai' AND NOT p.allowed)
$$;
-- +goose StatementEnd

-- A checked text of someone who said no waits here for a person in the panel,
-- the latest of its kind and subject only; decided, the row goes.
CREATE TABLE moderation_waiting (
    id          bigserial PRIMARY KEY,
    kind        text NOT NULL CHECK (kind IN ('username', 'first_name', 'last_name', 'cup_name', 'deck')),
    subject     text NOT NULL DEFAULT '',    -- the cup's or the deck's id
    person_kind text NOT NULL CHECK (person_kind IN ('student', 'teacher')),
    person_id   integer NOT NULL,
    body        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (person_kind, person_id, kind, subject)
);

-- "Report this answer": a wrong or bad answer of Mako, for the panel. target
-- names the answer ("message:12", "hint:<question>:2", "remix:<id>"): one
-- report a person each. The words are kept as they were.
CREATE TABLE tutor_reports (
    id                bigserial PRIMARY KEY,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    target            text NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('message', 'explanation', 'hint', 'remix')),
    question_id       uuid,                     -- the bank's question; null: a course's exercise
    course            text,
    course_item       text,
    question          text NOT NULL,            -- the question as the student saw it, with its choices
    asked             text NOT NULL DEFAULT '', -- what the student asked, for an answer in a conversation
    answer            text NOT NULL,
    model             text NOT NULL DEFAULT '',
    reason            text NOT NULL CHECK (reason IN ('wrong', 'unclear', 'offensive', 'other')),
    note              text NOT NULL DEFAULT '' CHECK (char_length(note) <= 500),
    status            text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    created_at        timestamptz NOT NULL DEFAULT now(),
    resolved_at       timestamptz,
    resolved_by       text,                     -- the admin's name
    UNIQUE (student_client_id, target),
    CHECK ((status = 'resolved') = (resolved_at IS NOT NULL)),
    CHECK ((resolved_at IS NULL) = (resolved_by IS NULL))
);
CREATE INDEX tutor_reports_status ON tutor_reports (status, created_at DESC);

-- Sign in with Apple of deleted accounts, still to be revoked at Apple (spec
-- 21.9): a token, or the code to trade for one. Nothing says whose it was.
CREATE TABLE apple_revocations (
    id            bigserial PRIMARY KEY,
    client_id     text NOT NULL,             -- the app it was given to
    refresh_token text,
    auth_code     text,
    tries         integer NOT NULL DEFAULT 0,
    next_at       timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((refresh_token IS NULL) <> (auth_code IS NULL))
);
CREATE INDEX apple_revocations_next ON apple_revocations (next_at);

-- As 00095: what is written for an office account that is being joined to its
-- HolliHop card goes to the card.
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON person_permissions
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON moderation_waiting
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();

-- +goose Down
-- The people's answers go with it: everyone counts as not asked again.
DROP TABLE apple_revocations;
DROP TABLE tutor_reports;
DROP TABLE moderation_waiting;
DROP FUNCTION ai_refused(text, integer);
DROP TABLE person_permissions;
