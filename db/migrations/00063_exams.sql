-- +goose Up
-- Mid-term and final exams (spec 35): the office sets an exam for groups,
-- each group in its subject; a session is one sitting of a subject on paper
-- (the main one, then retakes), on a test variant kept for exams; teachers
-- type each student's answers from the paper and check them; publishing a
-- session writes its results into the term grades (spec 30); a student may
-- ask once for a re-check.

-- A test variant kept for exams: never published to students, and its
-- questions stay out of the bank, draws and the Arena for good.
ALTER TABLE practice_tests ADD COLUMN exam boolean NOT NULL DEFAULT false;

CREATE OR REPLACE VIEW held_questions AS
SELECT DISTINCT unnest(question_ids)::uuid AS question_id FROM competitions
WHERE deleted_at IS NULL AND ends_at > now() AND (published_at IS NOT NULL OR source = 'reserved')
UNION
SELECT tq.question_id FROM practice_test_questions tq JOIN practice_tests t ON t.id = tq.test_id WHERE t.exam;

CREATE TABLE exams (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind          text NOT NULL CHECK (kind IN ('midterm', 'final')),
    academic_year text NOT NULL CHECK (academic_year ~ '^[0-9]{4}/[0-9]{4}$'),
    title         text NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
    created_by    text NOT NULL,                 -- the admin's name
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

-- The groups that sit an exam, each in one subject (a group learns one).
CREATE TABLE exam_groups (
    exam_id  uuid NOT NULL REFERENCES exams ON DELETE CASCADE,
    group_id integer NOT NULL REFERENCES groups,
    subject  text NOT NULL CHECK (subject IN ('english', 'math')),
    PRIMARY KEY (exam_id, group_id)
);
CREATE INDEX exam_groups_group ON exam_groups (group_id);

-- A sitting of one subject: the main one (one per exam and subject), then
-- retakes, each on a variant no other sitting uses.
CREATE TABLE exam_sessions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    exam_id      uuid NOT NULL REFERENCES exams ON DELETE CASCADE,
    subject      text NOT NULL CHECK (subject IN ('english', 'math')),
    retake       boolean NOT NULL DEFAULT false,
    test_id      uuid NOT NULL UNIQUE REFERENCES practice_tests,
    starts_at    timestamptz NOT NULL,
    minutes      integer NOT NULL CHECK (minutes BETWEEN 10 AND 300),
    room         text NOT NULL DEFAULT '' CHECK (length(room) <= 80),
    teacher_id   integer REFERENCES teachers,    -- keeps the room and may check every paper; null: none named
    publish_at   timestamptz,                    -- published by the worker then, once it is ready
    published_at timestamptz,
    published_by text,                           -- the admin's name; null when the worker published it
    created_by   text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX exam_sessions_main ON exam_sessions (exam_id, subject) WHERE NOT retake;
CREATE INDEX exam_sessions_due ON exam_sessions (publish_at) WHERE published_at IS NULL AND publish_at IS NOT NULL;

-- A student's paper in a sitting. answers: {"1": "B", "23": "3/4"}, by the
-- question's number in the subject (module 1, then module 2). pending: not
-- checked yet (entered_at says the answers were typed); checked: counted;
-- absent and late: no result, a retake is for them; annulled: no result,
-- with the reason.
CREATE TABLE exam_seats (
    id                bigserial PRIMARY KEY,
    session_id        uuid NOT NULL REFERENCES exam_sessions ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students (client_id),
    group_id          integer NOT NULL REFERENCES groups,
    answers           jsonb NOT NULL DEFAULT '{}',
    correct           smallint,
    total             smallint,
    status            text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'checked', 'absent', 'late', 'annulled')),
    reason            text NOT NULL DEFAULT '' CHECK (length(reason) <= 300),
    entered_by        text,                      -- "teacher:12" or an admin's name
    entered_at        timestamptz,
    checked_by        text,
    checked_at        timestamptz,
    reminded_day_at   timestamptz,
    reminded_hour_at  timestamptz,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (session_id, student_client_id),
    CHECK ((status = 'annulled') = (reason <> ''))
);
CREATE INDEX exam_seats_student ON exam_seats (student_client_id);

-- Every change to typed answers and every status change: who, when, why.
CREATE TABLE exam_changes (
    id         bigserial PRIMARY KEY,
    seat_id    bigint NOT NULL REFERENCES exam_seats ON DELETE CASCADE,
    field      text NOT NULL,                   -- a question's number, or "status"
    old_value  text NOT NULL,
    new_value  text NOT NULL,
    reason     text NOT NULL DEFAULT '',
    changed_by text NOT NULL,                   -- "teacher:12" or an admin's name
    changed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX exam_changes_seat ON exam_changes (seat_id, changed_at);

-- A student's request to check a published result again: once per seat,
-- within three days; a teacher keeps the result or corrects it, with an answer.
CREATE TABLE exam_appeals (
    id          bigserial PRIMARY KEY,
    seat_id     bigint NOT NULL UNIQUE REFERENCES exam_seats ON DELETE CASCADE,
    reason      text NOT NULL CHECK (length(reason) BETWEEN 1 AND 1000),
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'accepted', 'rejected')),
    response    text NOT NULL DEFAULT '' CHECK (length(response) <= 1000),
    resolved_by text,
    resolved_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'open') = (resolved_at IS NULL))
);

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment', 'rating', 'exam'));

-- +goose Down
DELETE FROM notifications WHERE kind = 'exam';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment', 'rating'));
DROP TABLE exam_appeals;
DROP TABLE exam_changes;
DROP TABLE exam_seats;
DROP TABLE exam_sessions;
DROP TABLE exam_groups;
DROP TABLE exams;
CREATE OR REPLACE VIEW held_questions AS
SELECT DISTINCT unnest(question_ids)::uuid AS question_id FROM competitions
WHERE deleted_at IS NULL AND ends_at > now() AND (published_at IS NOT NULL OR source = 'reserved');
ALTER TABLE practice_tests DROP COLUMN exam;
