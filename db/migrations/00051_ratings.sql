-- +goose Up
-- The teachers' rating (spec 29): after a lesson a teacher rates each student
-- of the group on five things, 0 to 10 in halves. One row per group, student
-- and lesson date; whoever of the group's teachers saves last is its teacher.
-- The month's rating and the board are computed from these on read.
CREATE TABLE lesson_ratings (
    id                bigserial PRIMARY KEY,
    group_id          integer NOT NULL REFERENCES groups (id),
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    lesson_date       date NOT NULL,                    -- the school's date
    teacher_id        integer NOT NULL REFERENCES teachers (id),
    -- Scores in halves: 0 to 20 is 0 to 10.
    homework          smallint NOT NULL CHECK (homework BETWEEN 0 AND 20),
    progress          smallint NOT NULL CHECK (progress BETWEEN 0 AND 20),
    activity          smallint NOT NULL CHECK (activity BETWEEN 0 AND 20),
    attendance        smallint NOT NULL CHECK (attendance BETWEEN 0 AND 20),
    behavior          smallint NOT NULL CHECK (behavior BETWEEN 0 AND 20),
    comment           text NOT NULL DEFAULT '' CHECK (char_length(comment) <= 500),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, student_client_id, lesson_date)
);
CREATE INDEX lesson_ratings_date_idx ON lesson_ratings (lesson_date);
CREATE INDEX lesson_ratings_student_idx ON lesson_ratings (student_client_id, lesson_date);

-- A new rating tells its student (spec 23.5's notifications).
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment', 'rating'));

-- +goose Down
DELETE FROM notifications WHERE kind = 'rating';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment'));
DROP TABLE lesson_ratings;
