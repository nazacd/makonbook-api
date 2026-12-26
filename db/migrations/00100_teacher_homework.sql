-- +goose Up
-- Teachers' own homework from a PDF, their saved sets, and the reminder to
-- give homework (spec 46). New tables only; 00101 changes the live ones.

-- What the office sets (one row).
CREATE TABLE homework_settings (
    one             boolean PRIMARY KEY DEFAULT true CHECK (one),
    import_on       boolean NOT NULL DEFAULT false, -- until the apps are out
    max_mb          smallint NOT NULL DEFAULT 20 CHECK (max_mb BETWEEN 1 AND 40),
    max_pages       smallint NOT NULL DEFAULT 40 CHECK (max_pages BETWEEN 1 AND 100),
    per_day         smallint NOT NULL DEFAULT 5 CHECK (per_day BETWEEN 0 AND 100),    -- imports a teacher
    month_dollars   integer NOT NULL DEFAULT 50 CHECK (month_dollars BETWEEN 0 AND 1000), -- what reading may cost a month, the school's together
    reminders_on    boolean NOT NULL DEFAULT false,
    reminders_since timestamptz,                    -- when they were last switched on: earlier lessons are never asked for
    updated_by      text,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
INSERT INTO homework_settings DEFAULT VALUES;

-- Groups the office switched the reminder off for.
CREATE TABLE homework_reminders_off (
    group_id   integer PRIMARY KEY REFERENCES groups ON DELETE CASCADE,
    by         text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- A teacher's set of questions, read from a PDF of theirs. Private to them.
-- reading: the worker is at it; failed: it stopped (problem says why);
-- read: the questions are there ("to check" or "ready" follows from them).
CREATE TABLE homework_sets (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    teacher_id  integer NOT NULL REFERENCES teachers,
    title       text NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
    subject     text NOT NULL CHECK (subject IN ('math', 'english')),
    state       text NOT NULL CHECK (state IN ('reading', 'failed', 'read')),
    problem     text,                               -- a failed one's code
    note        text NOT NULL DEFAULT '',           -- what the teacher should know (fewer questions than the PDF seems to have)
    file        text,                               -- bucket keys
    file_name   text NOT NULL DEFAULT '',
    file_sha    bytea NOT NULL,                     -- the same file again is offered the set made before
    pages       integer,                            -- null until counted
    page_files  jsonb NOT NULL DEFAULT '{}',        -- {"1": key}: each page as a light picture
    old_files   text[] NOT NULL DEFAULT '{}',       -- pictures put out of use: they go with the set
    archived_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((state = 'failed') = (problem IS NOT NULL))
);
CREATE INDEX homework_sets_teacher ON homework_sets (teacher_id, created_at DESC);
CREATE INDEX homework_sets_file ON homework_sets (teacher_id, file_sha);

-- Their questions: the exam library's, with an id of their own (what an
-- assignment names), never in the question bank. left_out: not given any
-- more; a homework given before keeps it. version goes up with every change
-- of the content (what Mako keeps is made again).
CREATE TABLE homework_set_questions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    set_id      uuid NOT NULL REFERENCES homework_sets ON DELETE CASCADE,
    number      smallint NOT NULL CHECK (number > 0),
    label       text NOT NULL DEFAULT '',           -- its number as printed, with its letter (5, 3a)
    module      smallint NOT NULL DEFAULT 1,
    type        text NOT NULL CHECK (type IN ('mcq', 'grid_in')),
    passage     text,
    stem        text NOT NULL,
    choices     jsonb,
    figures     jsonb NOT NULL DEFAULT '[]',
    correct     text,
    accepted    text[],
    explanation text NOT NULL DEFAULT '',
    domain      text NOT NULL DEFAULT '',
    skill       text NOT NULL DEFAULT '',
    difficulty  text CHECK (difficulty IN ('easy', 'medium', 'hard')),
    source_key  text,
    solves      jsonb NOT NULL DEFAULT '[]',
    flags       text[] NOT NULL DEFAULT '{}',
    unclear     text NOT NULL DEFAULT '',           -- what couldn't be read, in the reader's words
    page        integer,
    cut         text,                               -- its picture out of the page (a bucket key)
    left_out    boolean NOT NULL DEFAULT false,
    checked_at  timestamptz,
    edited_at   timestamptz,
    version     integer NOT NULL DEFAULT 1,
    UNIQUE (set_id, number) DEFERRABLE INITIALLY IMMEDIATE,
    CHECK (type <> 'mcq' OR choices IS NOT NULL),
    CHECK (type <> 'grid_in' OR accepted IS NOT NULL)
);

-- Each reading of a PDF, with what it used. Kept when its set is deleted:
-- the limits and the costs by month and teacher are counted from here.
CREATE TABLE homework_imports (
    id           bigserial PRIMARY KEY,
    set_id       uuid REFERENCES homework_sets ON DELETE SET NULL,
    teacher_id   integer NOT NULL REFERENCES teachers,
    pages        integer NOT NULL DEFAULT 0,
    questions    integer NOT NULL DEFAULT 0,
    step         text NOT NULL DEFAULT 'queued',
    done         integer NOT NULL DEFAULT 0,
    total        integer NOT NULL DEFAULT 0,
    data         jsonb NOT NULL DEFAULT '{}',
    error        text,
    model        text NOT NULL DEFAULT '',
    attempts     integer NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    heartbeat_at timestamptz,
    finished_at  timestamptz
);
CREATE UNIQUE INDEX homework_imports_open ON homework_imports (set_id) WHERE finished_at IS NULL;
CREATE INDEX homework_imports_teacher ON homework_imports (teacher_id, created_at);
CREATE INDEX homework_imports_month ON homework_imports (created_at);

-- What its requests used, by step and by the month they were made in (a
-- reading tried again next month is that month's cost). cost_micro:
-- millionths of a dollar, at the prices of the day it was asked.
CREATE TABLE homework_costs (
    import_id  bigint NOT NULL REFERENCES homework_imports ON DELETE CASCADE,
    month      date NOT NULL CHECK (extract(day FROM month) = 1),
    step       text NOT NULL CHECK (step IN ('outline', 'read', 'count', 'key', 'pictures', 'solve', 'again')),
    requests   integer NOT NULL DEFAULT 0,
    tokens_in  bigint NOT NULL DEFAULT 0,
    tokens_out bigint NOT NULL DEFAULT 0,
    cost_micro bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (import_id, month, step)
);
CREATE INDEX homework_costs_month ON homework_costs (month);

-- An upload in parts, under the key the app made: sent again, it goes on
-- from the parts that are here, and it makes one set at most. The worker
-- clears parts left for a day.
CREATE TABLE homework_uploads (
    id         bigserial PRIMARY KEY,
    teacher_id integer NOT NULL REFERENCES teachers,
    key        uuid NOT NULL,
    size       integer NOT NULL CHECK (size > 0),
    name       text NOT NULL,
    subject    text NOT NULL CHECK (subject IN ('math', 'english')),
    title      text NOT NULL,
    set_id     uuid REFERENCES homework_sets ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (teacher_id, key)
);
CREATE INDEX homework_uploads_age ON homework_uploads (created_at);
CREATE TABLE homework_upload_parts (
    upload_id bigint NOT NULL REFERENCES homework_uploads ON DELETE CASCADE,
    n         smallint NOT NULL CHECK (n >= 0),
    body      bytea NOT NULL,
    PRIMARY KEY (upload_id, n)
);

-- "Give" under the key the app made: sent again, it gives nothing twice.
CREATE TABLE homework_gives (
    teacher_id    integer NOT NULL REFERENCES teachers,
    key           uuid NOT NULL,
    group_id      integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    assignment_id uuid NOT NULL REFERENCES assignments ON DELETE CASCADE,
    had_before_at timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (teacher_id, key, group_id)
);
CREATE INDEX homework_gives_assignment ON homework_gives (assignment_id);

-- What a teacher said of a lesson's homework: given on paper, or none this
-- time. It stops the reminder for that lesson.
CREATE TABLE homework_lesson_answers (
    group_id   integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    day        date NOT NULL,
    answer     text NOT NULL CHECK (answer IN ('paper', 'skipped')),
    teacher_id integer NOT NULL REFERENCES teachers,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, day)
);

-- Which lessons' reminders a teacher has had: the first, and again the next
-- day.
CREATE TABLE homework_told (
    teacher_id integer NOT NULL REFERENCES teachers,
    group_id   integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    day        date NOT NULL,
    again      boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (teacher_id, group_id, day, again)
);

-- +goose Down
DROP TABLE homework_told;
DROP TABLE homework_lesson_answers;
DROP TABLE homework_gives;
DROP TABLE homework_upload_parts;
DROP TABLE homework_uploads;
DROP TABLE homework_costs;
DROP TABLE homework_imports;
DROP TABLE homework_set_questions;
DROP TABLE homework_sets;
DROP TABLE homework_reminders_off;
DROP TABLE homework_settings;
