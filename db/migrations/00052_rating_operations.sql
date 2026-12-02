-- +goose Up
-- The rating's operations (spec 29.6 on): the rules as settings, the groups
-- whose lessons must be rated, changes to their lesson days, what was due
-- and what was missed; and with them term grades and the days people used
-- the platform.

-- The rules, one row. The defaults are the old MakonBook's.
CREATE TABLE rating_settings (
    id                boolean PRIMARY KEY DEFAULT true CHECK (id),
    alpha             double precision NOT NULL DEFAULT 0.4 CHECK (alpha > 0 AND alpha <= 1), -- the newest rating's weight
    min_ratings       smallint NOT NULL DEFAULT 2 CHECK (min_ratings >= 1),    -- in a group in the month, for it to count
    min_groups        smallint NOT NULL DEFAULT 2 CHECK (min_groups >= 1),     -- that count, for a place on the board
    top               smallint NOT NULL DEFAULT 30 CHECK (top BETWEEN 3 AND 200),
    edit_days         smallint NOT NULL DEFAULT 0 CHECK (edit_days BETWEEN 0 AND 14), -- days after the lesson's own that it stays open
    required_per_week smallint NOT NULL DEFAULT 3 CHECK (required_per_week BETWEEN 1 AND 7), -- a group's first lessons of the week that must be rated
    fine_uzs          integer NOT NULL DEFAULT 5000 CHECK (fine_uzs >= 0),     -- for each rating that was due and not given
    reminder_hour     smallint NOT NULL DEFAULT 21 CHECK (reminder_hour BETWEEN 0 AND 23), -- school time
    updated_by        text NOT NULL DEFAULT '',
    updated_at        timestamptz NOT NULL DEFAULT now()
);
INSERT INTO rating_settings DEFAULT VALUES;

-- The groups whose lessons must be rated, switched on by an admin. A group
-- without a row can be rated, but nothing is due and nothing is fined.
CREATE TABLE rating_groups (
    group_id   integer PRIMARY KEY REFERENCES groups (id) ON DELETE CASCADE,
    required   boolean NOT NULL,
    updated_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- A group's lesson days are its schedule's (schedule_items), changed here: a
-- day cancelled (a holiday, the teacher away), or a lesson added.
CREATE TABLE rating_exceptions (
    id         bigserial PRIMARY KEY,
    group_id   integer NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    date       date NOT NULL,
    action     text NOT NULL CHECK (action IN ('cancelled', 'added')),
    reason     text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 220),
    created_by text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, date)
);

-- A rating that is due: one student of a required group's lesson, written on
-- the lesson's own day and never afterwards, so a day the worker didn't run
-- is never billed. teacher_ids are the teachers of that day's lesson.
CREATE TABLE rating_obligations (
    id                bigserial PRIMARY KEY,
    group_id          integer NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    lesson_date       date NOT NULL,
    teacher_ids       integer[] NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, student_client_id, lesson_date)
);
CREATE INDEX rating_obligations_date_idx ON rating_obligations (lesson_date);

-- A rating that was due and not given by the time its lesson closed.
CREATE TABLE rating_penalties (
    id            bigserial PRIMARY KEY,
    obligation_id bigint NOT NULL UNIQUE REFERENCES rating_obligations (id) ON DELETE CASCADE,
    amount_uzs    integer NOT NULL CHECK (amount_uzs >= 0),
    status        text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'waived')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    reviewed_by   text,
    reviewed_at   timestamptz,
    review_note   text NOT NULL DEFAULT '' CHECK (char_length(review_note) <= 500)
);

-- One evening reminder per teacher and day.
CREATE TABLE rating_reminders (
    teacher_id integer NOT NULL REFERENCES teachers (id) ON DELETE CASCADE,
    date       date NOT NULL,
    pending    integer NOT NULL,
    sent_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (teacher_id, date)
);

-- One summary to the admins per closed lesson date.
CREATE TABLE rating_daily_reports (
    date      date PRIMARY KEY,
    expected  integer NOT NULL,
    completed integer NOT NULL,
    missed    integer NOT NULL,
    sent_at   timestamptz NOT NULL DEFAULT now()
);

-- Students an admin keeps off the board. They still see their own figure.
CREATE TABLE rating_hidden (
    student_client_id integer PRIMARY KEY REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    hidden_by         text NOT NULL,
    hidden_at         timestamptz NOT NULL DEFAULT now()
);

-- Term grades (spec 30): the official mid-term and final results, entered by
-- hand. Never worked out from practice scores.
CREATE TABLE term_grades (
    id                bigserial PRIMARY KEY,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    group_id          integer NOT NULL REFERENCES groups (id) ON DELETE CASCADE,
    academic_year     text NOT NULL CHECK (academic_year ~ '^[0-9]{4}/[0-9]{4}$'),
    term              text NOT NULL CHECK (term IN ('midterm', 'final')),
    score             double precision NOT NULL CHECK (score >= 0),
    maximum           smallint NOT NULL DEFAULT 100 CHECK (maximum BETWEEN 1 AND 1600),
    awarded_on        date NOT NULL,
    updated_by        text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (score <= maximum),
    UNIQUE (student_client_id, group_id, academic_year, term)
);

-- The days a person used the platform (spec 31): one row per person and
-- school day. Who and when only: no address, no device, nothing they did.
CREATE TABLE activity_days (
    person_kind   text NOT NULL CHECK (person_kind IN ('student', 'teacher', 'parent')),
    person_id     integer NOT NULL,       -- a student's client id, a teacher's id; for a parent, the child's client id
    day           date NOT NULL,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (person_kind, person_id, day)
);
CREATE INDEX activity_days_day_idx ON activity_days (day);

-- +goose Down
DROP TABLE activity_days;
DROP TABLE term_grades;
DROP TABLE rating_hidden;
DROP TABLE rating_daily_reports;
DROP TABLE rating_reminders;
DROP TABLE rating_penalties;
DROP TABLE rating_obligations;
DROP TABLE rating_exceptions;
DROP TABLE rating_groups;
DROP TABLE rating_settings;
