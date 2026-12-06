-- +goose Up
-- Support lessons (spec 36): extra lessons in small groups with a branch's
-- support teachers. HolliHop has no mark for a support teacher, so admins
-- choose them among the synced teachers, each for one branch (a branch admin
-- only for theirs). Students ask for a topic; the support teacher plans a
-- session for it and the waiting requests join it.

CREATE TABLE support_teachers (
    teacher_id   integer PRIMARY KEY REFERENCES teachers (id),
    office_id    integer NOT NULL REFERENCES offices (id),   -- the branch whose students they help
    headline     text NOT NULL DEFAULT '',
    bio          text NOT NULL DEFAULT '',
    subjects     text[] NOT NULL DEFAULT '{}',               -- english, math; none = both
    languages    text NOT NULL DEFAULT '',                   -- "Uzbek, Russian, English"
    room         text NOT NULL DEFAULT '',                   -- where their lessons usually are
    meeting_link text NOT NULL DEFAULT '',                   -- for lessons online
    -- Students cancel online, and join a planned session, until this many
    -- hours before it starts.
    notice_hours smallint NOT NULL DEFAULT 2 CHECK (notice_hours BETWEEN 0 AND 72),
    active       boolean NOT NULL DEFAULT true,
    added_by     text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_teachers_office_idx ON support_teachers (office_id);

-- The weeks' hours a support teacher gives, in school time; sessions are
-- planned inside them.
CREATE TABLE support_hours (
    id         bigserial PRIMARY KEY,
    teacher_id integer NOT NULL REFERENCES support_teachers ON DELETE CASCADE,
    weekday    smallint NOT NULL CHECK (weekday BETWEEN 1 AND 7),   -- Monday = 1
    starts     time NOT NULL,
    ends       time NOT NULL,
    CHECK (ends > starts)
);
CREATE INDEX support_hours_teacher_idx ON support_hours (teacher_id);

-- What students can ask for, one list for every branch.
CREATE TABLE support_topics (
    id          bigserial PRIMARY KEY,
    subject     text NOT NULL CHECK (subject IN ('english', 'math')),
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    minutes     smallint NOT NULL DEFAULT 60 CHECK (minutes BETWEEN 15 AND 180),
    capacity    smallint NOT NULL DEFAULT 10 CHECK (capacity BETWEEN 1 AND 50),
    position    integer NOT NULL DEFAULT 0,
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX support_topics_name_idx ON support_topics (subject, lower(name));

-- A lesson a support teacher planned for a topic.
CREATE TABLE support_sessions (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    teacher_id    integer NOT NULL REFERENCES support_teachers,
    topic_id      bigint NOT NULL REFERENCES support_topics,
    starts_at     timestamptz NOT NULL,
    ends_at       timestamptz NOT NULL CHECK (ends_at > starts_at),
    capacity      smallint NOT NULL CHECK (capacity BETWEEN 1 AND 50),
    room          text NOT NULL DEFAULT '',
    meeting_link  text NOT NULL DEFAULT '',
    note          text NOT NULL DEFAULT '',
    open          boolean NOT NULL DEFAULT true,   -- new requests for the topic join it while seats are left
    status        text NOT NULL DEFAULT 'scheduled' CHECK (status IN ('scheduled', 'done', 'cancelled')),
    cancel_reason text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX support_sessions_teacher_idx ON support_sessions (teacher_id, starts_at);

-- A student's request: waiting for a time, then booked into a session, then
-- done or missed; or cancelled. The student's private rating of the lesson
-- (1 to 5) is kept on it.
CREATE TABLE support_requests (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    student_client_id integer NOT NULL REFERENCES students (client_id) ON DELETE CASCADE,
    teacher_id        integer NOT NULL REFERENCES support_teachers,
    topic_id          bigint NOT NULL REFERENCES support_topics,
    note              text NOT NULL DEFAULT '',
    session_id        uuid REFERENCES support_sessions,
    status            text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting', 'booked', 'done', 'missed', 'cancelled')),
    cancelled_by      text CHECK (cancelled_by IN ('student', 'teacher', 'admin')),
    cancel_reason     text NOT NULL DEFAULT '',
    rating            smallint CHECK (rating BETWEEN 1 AND 5),
    feedback          text NOT NULL DEFAULT '',
    rated_at          timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'waiting') = (session_id IS NULL) OR status = 'cancelled')
);
CREATE UNIQUE INDEX support_requests_waiting_idx ON support_requests (student_client_id, teacher_id, topic_id) WHERE status = 'waiting';
CREATE UNIQUE INDEX support_requests_seat_idx ON support_requests (session_id, student_client_id) WHERE session_id IS NOT NULL AND status <> 'cancelled';
CREATE INDEX support_requests_student_idx ON support_requests (student_client_id, created_at DESC);
CREATE INDEX support_requests_teacher_idx ON support_requests (teacher_id, status);

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment', 'rating', 'exam', 'support'));

-- +goose Down
DELETE FROM notifications WHERE kind = 'support';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN ('assignment', 'rating', 'exam'));
DROP TABLE support_requests;
DROP TABLE support_sessions;
DROP TABLE support_topics;
DROP TABLE support_hours;
DROP TABLE support_teachers;
