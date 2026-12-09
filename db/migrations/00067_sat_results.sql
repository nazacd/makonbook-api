-- +goose Up
-- Teachers' SAT results (spec 37): the certificates teachers post in the
-- school's Telegram group of results, collected by the results bot (and the
-- group's history, imported once), each matched to a HolliHop student and
-- credited to the teacher who taught them the subject before the sitting. The
-- CEO's statistics count a teacher's students at or above the thresholds.

-- The thresholds a subject's score must reach to count for its teacher.
CREATE TABLE sat_settings (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    math_min    smallint NOT NULL DEFAULT 770 CHECK (math_min BETWEEN 200 AND 800),
    english_min smallint NOT NULL DEFAULT 700 CHECK (english_min BETWEEN 200 AND 800),
    updated_by  text NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL DEFAULT now(),
    -- The results bot's place in Telegram's updates (the next update's id).
    update_offset bigint NOT NULL DEFAULT 0
);
INSERT INTO sat_settings DEFAULT VALUES;

-- A certificate as it was sent: a PDF, or a picture from the history. Kept
-- for checking; the same bytes are kept once.
CREATE TABLE sat_files (
    id         bigserial PRIMARY KEY,
    sha256     bytea NOT NULL UNIQUE,
    name       text NOT NULL,
    mime       text NOT NULL,
    data       bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One sitting of one student: what the certificate says, who it is and
-- whether it counts.
--   status counted: matched and valid, credited to its teachers;
--          review:  someone has to choose the student (or check the file);
--          not_ours: the student wasn't ours before the test (or isn't in
--                   HolliHop at all), never counted;
--          rejected: not a valid certificate (edited, not College Board's
--                   own file after the rule, unreadable), or set aside by
--                   a person.
CREATE TABLE sat_results (
    id              bigserial PRIMARY KEY,
    file_id         bigint REFERENCES sat_files ON DELETE SET NULL,
    -- College Board's record locator: one per sitting. NULL for a picture
    -- that doesn't show it.
    locator         text UNIQUE,
    kind            text NOT NULL CHECK (kind IN ('pdf', 'picture')),
    -- Where the file counted came from: the bot (College Board's own PDF
    -- only) or the history (pictures and files saved again count too).
    source          text NOT NULL CHECK (source IN ('telegram', 'import')),
    sender_id       bigint,                     -- the Telegram account that sent it
    validity        text NOT NULL CHECK (validity IN ('original', 'resaved', 'inconsistent', 'picture')),
    problems        text[] NOT NULL DEFAULT '{}',
    paper_name      text NOT NULL,              -- as the certificate has it ('' when it shows none)
    test_date       date NOT NULL,
    total           smallint NOT NULL,
    reading_writing smallint NOT NULL,
    math            smallint NOT NULL,
    student_id      integer,                    -- HolliHop ClientId
    student_name    text NOT NULL DEFAULT '',   -- as HolliHop has it
    match_outcome   text NOT NULL CHECK (match_outcome IN ('matched', 'unclear', 'later', 'unknown', 'person', 'sender')),
    match_why       text NOT NULL DEFAULT '',
    match_score     real,
    -- The students offered for review: [{id, name, score, studied}].
    candidates      jsonb NOT NULL DEFAULT '[]',
    status          text NOT NULL CHECK (status IN ('counted', 'review', 'not_ours', 'rejected')),
    note            text NOT NULL DEFAULT '',   -- why, in words
    reviewed_by     text NOT NULL DEFAULT '',
    reviewed_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sat_results_status ON sat_results (status, test_date DESC);
CREATE INDEX sat_results_student ON sat_results (student_id) WHERE student_id IS NOT NULL;
CREATE INDEX sat_results_sitting ON sat_results (test_date, math, reading_writing);

-- A result's teacher in each subject the student had a group in before the
-- sitting. teacher_id NULL: HolliHop names none.
CREATE TABLE sat_credits (
    result_id    bigint NOT NULL REFERENCES sat_results ON DELETE CASCADE,
    subject      text NOT NULL CHECK (subject IN ('english', 'math')),
    teacher_id   integer,
    teacher_name text NOT NULL DEFAULT '',
    group_id     integer,
    group_name   text NOT NULL DEFAULT '',
    office_id    integer,
    office_name  text NOT NULL DEFAULT '',
    manual       boolean NOT NULL DEFAULT false, -- set by a person, kept on a rematch
    PRIMARY KEY (result_id, subject)
);
CREATE INDEX sat_credits_teacher ON sat_credits (teacher_id);

-- Every time a certificate was sent: the Telegram message (or the history
-- import), and what came of it.
CREATE TABLE sat_posts (
    id          bigserial PRIMARY KEY,
    source      text NOT NULL CHECK (source IN ('telegram', 'import')),
    chat_id     bigint NOT NULL,
    message_id  bigint NOT NULL,
    topic       text NOT NULL DEFAULT '',
    sender_id   bigint,                         -- Telegram user id
    sender_name text NOT NULL DEFAULT '',
    caption     text NOT NULL DEFAULT '',
    posted_at   timestamptz NOT NULL,
    file_id     bigint REFERENCES sat_files ON DELETE SET NULL,
    result_id   bigint REFERENCES sat_results ON DELETE SET NULL,
    -- new: made the result; again: a sitting already in; better: replaced
    -- the result's file with College Board's own; unreadable: not an SAT
    -- certificate the reader understands.
    outcome     text NOT NULL CHECK (outcome IN ('new', 'again', 'better', 'unreadable')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (chat_id, message_id, file_id)
);
CREATE INDEX sat_posts_result ON sat_posts (result_id);

-- A name as a certificate writes it, linked by a person to a HolliHop
-- student: the next certificate with the same name finds them at once.
CREATE TABLE sat_name_links (
    name_key   text PRIMARY KEY,
    student_id integer NOT NULL,
    set_by     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One teacher with two HolliHop records (one offline, one online): results
-- of teacher_id count for into_id.
CREATE TABLE sat_teacher_merges (
    teacher_id integer PRIMARY KEY,
    into_id    integer NOT NULL CHECK (into_id <> teacher_id),
    set_by     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- The HolliHop teacher a Telegram account posts results for: learned from
-- the results it sent, or set by a person. Among students with the same
-- name, the one this teacher taught is the one.
CREATE TABLE sat_senders (
    telegram_id bigint PRIMARY KEY,
    name        text NOT NULL,
    teacher_id  integer,
    learned     boolean NOT NULL DEFAULT true,  -- false: set by a person
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE sat_senders;
DROP TABLE sat_teacher_merges;
DROP TABLE sat_name_links;
DROP TABLE sat_posts;
DROP TABLE sat_credits;
DROP TABLE sat_results;
DROP TABLE sat_files;
DROP TABLE sat_settings;
