-- +goose Up
-- Weekly ratings and their fines (spec 29.12): from the Monday the office
-- sets (rating_settings.weekly_from; none: a rating per lesson, as before) a
-- teacher rates each student once a week, and a week missed is fined once.
-- lock_timeout: give up rather than make others wait; migrate up again
-- continues.
SET LOCAL lock_timeout = '5s';

ALTER TABLE rating_settings ADD COLUMN weekly_from date CHECK (extract(isodow FROM weekly_from) = 1);

-- A week's rating of a student in a group. Scores in halves out of 10, as
-- lesson_ratings (the teacher gives 0 to 5: a point is 4 of them). The ids
-- are lesson_ratings' own sequence: a student's history has both.
CREATE TABLE week_ratings (
    id                bigint PRIMARY KEY DEFAULT nextval('lesson_ratings_id_seq'),
    group_id          integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    week              date NOT NULL CHECK (extract(isodow FROM week) = 1), -- its Monday
    teacher_id        integer NOT NULL REFERENCES teachers,                -- who saved it last
    homework          smallint NOT NULL CHECK (homework BETWEEN 0 AND 20),
    progress          smallint NOT NULL CHECK (progress BETWEEN 0 AND 20),
    activity          smallint NOT NULL CHECK (activity BETWEEN 0 AND 20),
    attendance        smallint NOT NULL CHECK (attendance BETWEEN 0 AND 20),
    behavior          smallint NOT NULL CHECK (behavior BETWEEN 0 AND 20),
    comment           text NOT NULL DEFAULT '' CHECK (char_length(comment) <= 500),
    given_at          timestamptz NOT NULL,                                -- when the teacher made it (a phone may send it later)
    created_at        timestamptz NOT NULL DEFAULT now(),                  -- when it came
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, student_client_id, week)
);
CREATE INDEX week_ratings_week_idx ON week_ratings (week);
CREATE INDEX week_ratings_student_idx ON week_ratings (student_client_id, week);

-- A weekly rating that is due: one student of a required group's week. Kept
-- up to date while the week is open and never written afterwards, so a week
-- the worker didn't run is never billed. Settled once, when the week has
-- closed: rated, missed (a fine) or excused (no longer due).
CREATE TABLE week_obligations (
    id                bigserial PRIMARY KEY,
    group_id          integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    week              date NOT NULL CHECK (extract(isodow FROM week) = 1),
    last_lesson       date NOT NULL,                    -- the group's last lesson of the week
    teacher_ids       integer[] NOT NULL,               -- who share a fine
    outcome           text CHECK (outcome IN ('rated', 'missed', 'excused')),
    settled_at        timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, student_client_id, week),
    CHECK ((outcome IS NULL) = (settled_at IS NULL))
);
CREATE INDEX week_obligations_week_idx ON week_obligations (week);

-- A fine is of a lesson's rating or of a week's, each at most once.
ALTER TABLE rating_penalties ALTER COLUMN obligation_id DROP NOT NULL;
ALTER TABLE rating_penalties ADD COLUMN week_obligation_id bigint UNIQUE REFERENCES week_obligations ON DELETE CASCADE;
ALTER TABLE rating_penalties ADD CONSTRAINT rating_penalties_of_one CHECK (num_nonnulls(obligation_id, week_obligation_id) = 1);

-- When the worker last looked at an open week. One it didn't look at in its
-- last hours (an outage, an older version put back) is not billed.
CREATE TABLE rating_week_runs (
    week     date PRIMARY KEY,
    last_run timestamptz NOT NULL
);

-- One summary to the admins per closed week.
CREATE TABLE rating_week_reports (
    week      date PRIMARY KEY,
    expected  integer NOT NULL,
    completed integer NOT NULL,
    missed    integer NOT NULL,
    sent_at   timestamptz NOT NULL DEFAULT now()
);

-- Never both rules: no lesson of a week that is rated weekly becomes due by
-- itself, whichever version of the worker runs (one rolled back too).
-- +goose StatementBegin
CREATE FUNCTION rating_no_lesson_due_in_weeks() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM rating_settings WHERE weekly_from <= NEW.lesson_date) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER rating_no_lesson_due_in_weeks BEFORE INSERT ON rating_obligations
    FOR EACH ROW EXECUTE FUNCTION rating_no_lesson_due_in_weeks();

-- What the month's rating (29) and the course grade (40.2) are worked out
-- from: a value per lesson rated, and from weekly_from on one value per week:
-- the weekly rating, else the mean of the week's lesson ratings. day: the
-- lesson's, or the week's Monday; counts_on: the lesson's, or the week's
-- Sunday (a week belongs to the month it ends in).
CREATE VIEW rating_values AS
SELECT r.id, r.student_client_id, r.group_id, r.lesson_date AS day, r.lesson_date AS counts_on, false AS weekly,
       r.homework::float8 AS homework, r.progress::float8 AS progress, r.activity::float8 AS activity,
       r.attendance::float8 AS attendance, r.behavior::float8 AS behavior
FROM lesson_ratings r
WHERE NOT EXISTS (SELECT 1 FROM rating_settings s WHERE s.weekly_from <= r.lesson_date)
UNION ALL
SELECT w.id, w.student_client_id, w.group_id, w.week, w.week + 6, true,
       w.homework::float8, w.progress::float8, w.activity::float8, w.attendance::float8, w.behavior::float8
FROM week_ratings w
UNION ALL
SELECT min(r.id), r.student_client_id, r.group_id, date_trunc('week', r.lesson_date)::date, date_trunc('week', r.lesson_date)::date + 6, true,
       avg(r.homework)::float8, avg(r.progress)::float8, avg(r.activity)::float8, avg(r.attendance)::float8, avg(r.behavior)::float8
FROM lesson_ratings r
WHERE EXISTS (SELECT 1 FROM rating_settings s WHERE s.weekly_from <= r.lesson_date)
  AND NOT EXISTS (SELECT 1 FROM week_ratings w WHERE w.group_id = r.group_id AND w.student_client_id = r.student_client_id
                  AND w.week = date_trunc('week', r.lesson_date)::date)
GROUP BY r.student_client_id, r.group_id, date_trunc('week', r.lesson_date)::date;

-- +goose Down
DROP VIEW rating_values;
DROP TRIGGER rating_no_lesson_due_in_weeks ON rating_obligations;
DROP FUNCTION rating_no_lesson_due_in_weeks();
DROP TABLE rating_week_reports;
DROP TABLE rating_week_runs;
DELETE FROM rating_penalties WHERE week_obligation_id IS NOT NULL;
ALTER TABLE rating_penalties DROP CONSTRAINT rating_penalties_of_one;
ALTER TABLE rating_penalties DROP COLUMN week_obligation_id;
ALTER TABLE rating_penalties ALTER COLUMN obligation_id SET NOT NULL;
DROP TABLE week_obligations;
DROP TABLE week_ratings;
ALTER TABLE rating_settings DROP COLUMN weekly_from;
