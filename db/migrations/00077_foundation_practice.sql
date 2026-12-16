-- +goose Up
-- The Foundation course's practice, marking and progress (spec 41.6–41.11,
-- D63): students' attempts at a lesson's practice and at the checkpoints and
-- month tests, every answer they check, each group's place in the course,
-- and the due dates teachers set. Only adds.

-- The machine check's fast path: per answer part the expected value as an
-- exact rational ("-3/4") or null. Server only, like sym; null for packages
-- made before it.
ALTER TABLE foundation_items ADD COLUMN fast jsonb;

-- A due date a teacher sets for a group: a lesson's core homework, a unit's
-- checkpoint or a month test. Students do it in their own attempt; the
-- teacher sees who finished by the date. One per group and thing.
CREATE TABLE foundation_due_dates (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    group_id   integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    course     text NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('homework_core', 'checkpoint', 'month_test')),
    place      text NOT NULL,                         -- the lesson, unit or test id
    due_at     timestamptz NOT NULL,
    teacher_id integer NOT NULL REFERENCES teachers,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, course, kind, place)
);

-- A student's attempt at one practice of a place: a lesson's warm-up, class
-- work, core or extra homework, level check or extra practice; a unit's
-- checkpoint; a month test. item_ids are fixed when it starts (a level
-- check's retake has swapped items). state holds, per item id, what the
-- student typed (parts), wrong tries, the last result, whether the item is
-- final, the marker's reading, the seconds spent. One open attempt per
-- student, place and kind; a finished one stays as it is.
CREATE TABLE foundation_attempts (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    course            text NOT NULL,
    place             text NOT NULL,
    kind              text NOT NULL CHECK (kind IN ('warm_up', 'classwork', 'homework_core', 'homework_extra',
                                                    'level_check', 'extra_practice', 'checkpoint', 'month_test')),
    version           integer NOT NULL REFERENCES foundation_versions,
    item_ids          text[] NOT NULL,
    state             jsonb NOT NULL DEFAULT '{}',
    pass              real,                           -- the pass mark of a test, from the package
    deadline_at       timestamptz,                    -- a timed test's time limit
    due_id            uuid REFERENCES foundation_due_dates ON DELETE SET NULL,
    started_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    finished_at       timestamptz,
    late              boolean NOT NULL DEFAULT false, -- submitted after deadline_at
    correct           smallint CHECK (correct >= 0),
    total             smallint CHECK (total >= 0),
    percent           smallint CHECK (percent BETWEEN 0 AND 100),
    passed            boolean
);
CREATE UNIQUE INDEX foundation_attempts_open_idx ON foundation_attempts (student_client_id, course, place, kind)
    WHERE finished_at IS NULL;
CREATE INDEX foundation_attempts_student_idx ON foundation_attempts (student_client_id, course, started_at);

-- Every answer checked: "your turn" (attempt null, kind try), an own-pace
-- check, a self-check, each item of a submitted test. Read by teachers;
-- never changed.
CREATE TABLE foundation_answers (
    id                bigserial PRIMARY KEY,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    course            text NOT NULL,
    attempt_id        uuid REFERENCES foundation_attempts ON DELETE CASCADE,
    lesson_id         text,
    item_id           text NOT NULL,
    kind              text NOT NULL,
    parts             text[] NOT NULL,
    result            text NOT NULL CHECK (result IN ('right', 'form', 'wrong', 'unreadable', 'blank')),
    marks             jsonb NOT NULL DEFAULT '[]',     -- per part: result, read, message
    fast              boolean NOT NULL DEFAULT false, -- marked in Go, not by the marker
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX foundation_answers_student_idx ON foundation_answers (student_client_id, course, created_at DESC);
CREATE INDEX foundation_answers_attempt_idx ON foundation_answers (attempt_id) WHERE attempt_id IS NOT NULL;

-- A group's place in the course ("follow the class", D62/D63): on `since`
-- the group was at lesson `lesson`; every lesson day held after it moves the
-- group one lesson on. set_by_teacher is null when the API set it from the
-- schedule (the default anchor), else the teacher who tapped "Today: lesson N".
CREATE TABLE foundation_group_position (
    group_id       integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    course         text NOT NULL,
    lesson         smallint NOT NULL CHECK (lesson > 0),
    since          date NOT NULL,
    set_by_teacher integer REFERENCES teachers ON DELETE SET NULL,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, course)
);

-- A group's attendance by day: what moves its place on (HeldDays). The
-- table's keys start with the student, so this lookup had none.
CREATE INDEX attendance_records_group_date_idx ON attendance_records (group_id, date);

-- +goose Down
DROP INDEX attendance_records_group_date_idx;
DROP TABLE foundation_group_position;
DROP TABLE foundation_answers;
DROP TABLE foundation_attempts;
DROP TABLE foundation_due_dates;
ALTER TABLE foundation_items DROP COLUMN fast;
