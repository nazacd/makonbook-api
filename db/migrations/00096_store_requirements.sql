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

-- The days the admins were told how many texts wait: once a day.
CREATE TABLE moderation_waiting_told (
    day date PRIMARY KEY
);

-- One account becomes another (they are merged, or the person is in HolliHop
-- now): what was answered and what waits goes along. A no stays a no,
-- whichever of the two said it and when; the newest edition of the chat's
-- rules counts; of two waiting texts the later one stays. First and last names
-- that wait are dropped: the other account has the school's.
-- +goose StatementBegin
CREATE FUNCTION move_answers(from_kind text, from_id integer, to_kind text, to_id integer) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO person_permissions AS o (person_kind, person_id, what, allowed, version, answered_at)
    SELECT to_kind, to_id, p.what, p.allowed, p.version, p.answered_at FROM person_permissions p
    WHERE p.person_kind = from_kind AND p.person_id = from_id
    ON CONFLICT (person_kind, person_id, what) DO UPDATE SET
        answered_at = CASE WHEN o.allowed = excluded.allowed THEN greatest(o.answered_at, excluded.answered_at)
                           WHEN o.allowed THEN excluded.answered_at ELSE o.answered_at END,
        allowed = o.allowed AND excluded.allowed,
        version = greatest(o.version, excluded.version);
    DELETE FROM person_permissions WHERE person_kind = from_kind AND person_id = from_id;

    DELETE FROM moderation_waiting WHERE person_kind = from_kind AND person_id = from_id AND kind IN ('first_name', 'last_name');
    DELETE FROM moderation_waiting t USING moderation_waiting f
    WHERE t.person_kind = to_kind AND t.person_id = to_id AND f.person_kind = from_kind AND f.person_id = from_id
      AND t.kind = f.kind AND t.subject = f.subject AND t.created_at <= f.created_at;
    UPDATE moderation_waiting f SET person_kind = to_kind, person_id = to_id
    WHERE f.person_kind = from_kind AND f.person_id = from_id
      AND NOT EXISTS (SELECT 1 FROM moderation_waiting t WHERE t.person_kind = to_kind AND t.person_id = to_id
                      AND t.kind = f.kind AND t.subject = f.subject);
    DELETE FROM moderation_waiting WHERE person_kind = from_kind AND person_id = from_id;
END
$$;
-- +goose StatementEnd

-- Homework done while someone's no stood is done: once the no is gone,
-- whichever way, the mistakes revised by their solution alone count as those
-- Mako was asked about and couldn't answer (spec 43.1).
-- +goose StatementBegin
CREATE FUNCTION keep_revised() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE foundation_revisions SET asked_at = now()
    WHERE student_client_id = OLD.person_id AND solution_opened_at IS NOT NULL AND explained_at IS NULL AND asked_at IS NULL;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER keep_revised AFTER UPDATE OF allowed ON person_permissions
    FOR EACH ROW WHEN (OLD.person_kind = 'student' AND OLD.what = 'ai' AND NOT OLD.allowed AND NEW.allowed) EXECUTE FUNCTION keep_revised();
CREATE TRIGGER keep_revised_forgotten AFTER DELETE ON person_permissions
    FOR EACH ROW WHEN (OLD.person_kind = 'student' AND OLD.what = 'ai' AND NOT OLD.allowed) EXECUTE FUNCTION keep_revised();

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
-- 21.9): a token, or the code to trade for one. account is the SHA-256 of
-- Apple's own id for the account: nobody can be named by it, but the same
-- person signing in anew with Apple is known, and the note then goes.
CREATE TABLE apple_revocations (
    id            bigserial PRIMARY KEY,
    account       bytea NOT NULL,
    client_id     text NOT NULL,             -- the app it was given to
    refresh_token text,
    auth_code     text,
    tries         integer NOT NULL DEFAULT 0,
    next_at       timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((refresh_token IS NULL) <> (auth_code IS NULL))
);
CREATE INDEX apple_revocations_next ON apple_revocations (next_at);
CREATE INDEX apple_revocations_account ON apple_revocations (account);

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
DROP TABLE person_permissions;
DROP FUNCTION keep_revised();
DROP FUNCTION move_answers(text, integer, text, integer);
DROP TABLE moderation_waiting_told;
DROP TABLE moderation_waiting;
DROP FUNCTION ai_refused(text, integer);
