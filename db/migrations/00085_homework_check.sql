-- +goose Up
-- The homework rule, the support teacher's homework check and the parent
-- alerts (spec 43; the curriculum's docs/workflow-plan.md, sections 4, 5
-- and 7).

-- 1. Homework done in the app: each mistake of a lesson's core homework is
-- revised (its solution opened, gone over with Mako) and three similar
-- problems are right. A similar problem is an attempt of its own kind, one
-- exercise each, place "<lesson>/<mistake>". NOT VALID here, validated by
-- 00086 in its own transaction (as 00082 and 00083 did).
ALTER TABLE foundation_attempts DROP CONSTRAINT foundation_attempts_kind_check;
ALTER TABLE foundation_attempts ADD CONSTRAINT foundation_attempts_kind_check CHECK (kind IN (
    'warm_up', 'classwork', 'homework_core', 'homework_extra', 'level_check', 'extra_practice', 'checkpoint',
    'month_test', 'stop_review', 'stop_fresh', 'stop_level_check', 'homework_similar')) NOT VALID;

-- Mako on a course's exercise (spec 34, 43.1): a thread is about a bank
-- question (question_id) or a course exercise (course, course_item), never
-- both.
ALTER TABLE tutor_threads ALTER COLUMN question_id DROP NOT NULL;
ALTER TABLE tutor_threads ADD COLUMN course text, ADD COLUMN course_item text;
ALTER TABLE tutor_threads ADD CONSTRAINT tutor_threads_subject_check
    CHECK ((question_id IS NOT NULL) <> (course_item IS NOT NULL));

-- A mistake's revision: when the student opened its solution, Mako's
-- explanation (its thread), and when its similar problems ran out (no
-- unseen one of the same set and difficulty, none answered wrong to offer
-- again): the mistake then counts as done.
CREATE TABLE foundation_revisions (
    student_client_id  integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    course             text NOT NULL,
    lesson_id          text NOT NULL,
    item_id            text NOT NULL,
    solution_opened_at timestamptz,
    explained_at       timestamptz,
    thread_id          uuid REFERENCES tutor_threads ON DELETE SET NULL,
    exhausted_at       timestamptz,
    PRIMARY KEY (student_client_id, course, lesson_id, item_id)
);

-- 2. Support teachers attached to teachers: a teacher has at most one, a
-- support teacher serves several.
CREATE TABLE support_attachments (
    teacher_id         integer PRIMARY KEY REFERENCES teachers ON DELETE CASCADE,
    support_teacher_id integer NOT NULL REFERENCES support_teachers (teacher_id) ON DELETE CASCADE,
    attached_by        text NOT NULL,
    attached_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (teacher_id <> support_teacher_id)
);
CREATE INDEX support_attachments_support_idx ON support_attachments (support_teacher_id);

-- Two teachers of one support teacher whose lessons a schedule change made
-- start within 15 minutes of each other on a weekday (found after a HolliHop
-- sync): the managers are told once; resolved when it is gone.
CREATE TABLE support_clashes (
    id                 bigserial PRIMARY KEY,
    support_teacher_id integer NOT NULL REFERENCES support_teachers (teacher_id) ON DELETE CASCADE,
    teacher_a          integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    teacher_b          integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    detail             jsonb NOT NULL,          -- the lessons that overlap
    found_at           timestamptz NOT NULL DEFAULT now(),
    alerted_at         timestamptz,
    resolved_at        timestamptz,
    CHECK (teacher_a < teacher_b)
);
CREATE UNIQUE INDEX support_clashes_open_idx ON support_clashes (support_teacher_id, teacher_a, teacher_b)
    WHERE resolved_at IS NULL;

-- 3. The homework check: one per group and lesson day whose teacher has a
-- support teacher, opened at the lesson's start; each student enrolled is
-- marked done or not done. Left unfinished, it is closed after the day.
CREATE TABLE homework_checks (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    group_id           integer NOT NULL REFERENCES groups ON DELETE CASCADE,
    day                date NOT NULL,
    support_teacher_id integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    teacher_ids        integer[] NOT NULL,     -- the group's teachers on that day
    starts_at          timestamptz NOT NULL,
    ends_at            timestamptz NOT NULL,
    covers_from        timestamptz,            -- the group's previous check's start; null: the first
    status             text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'finished', 'closed')),
    finished_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    UNIQUE (group_id, day)
);
CREATE INDEX homework_checks_support_idx ON homework_checks (support_teacher_id, day);
CREATE INDEX homework_checks_day_idx ON homework_checks (day);

CREATE TABLE homework_marks (
    check_id          uuid NOT NULL REFERENCES homework_checks ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    done              boolean NOT NULL,
    marked_by         integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    marked_at         timestamptz NOT NULL DEFAULT now(),
    seq               bigserial NOT NULL,      -- the order of the marks (take back the last)
    PRIMARY KEY (check_id, student_client_id)
);
CREATE INDEX homework_marks_student_idx ON homework_marks (student_client_id);

-- 4. Parents' numbers, copied from HolliHop's contact persons of a student
-- (GetStudents' Agents: Mobile and Phone, with WhoIs), each valid number in
-- E.164 (owner, 24 December; changes spec 12 and 16). parent_contacts_read
-- says the sync has read a student's contact persons (and how many numbers
-- it dropped), so a student never read is not "missing a number".
CREATE TABLE parent_contacts (
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    phone             text NOT NULL,
    who_is            text NOT NULL DEFAULT '',
    position          smallint NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (student_client_id, phone)
);
CREATE INDEX parent_contacts_phone_idx ON parent_contacts (phone);
CREATE TABLE parent_contacts_read (
    student_client_id integer PRIMARY KEY REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    agents            smallint NOT NULL,       -- contact persons in HolliHop
    numbers           smallint NOT NULL,       -- numbers they had
    valid             smallint NOT NULL,       -- valid numbers kept
    read_at           timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE data_quality_issues DROP CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE data_quality_issues ADD CONSTRAINT data_quality_issues_kind_check
    CHECK (kind IN ('phone_missing', 'phone_invalid', 'phone_duplicate', 'self_account_conflict', 'parent_phone_missing'));

-- 5. The parents' Telegram bot: a chat is linked once the parent shares
-- their contact (phone); their children are the students whose parents'
-- numbers have it. lang: the bot's language there.
CREATE TABLE parent_bot_chats (
    chat_id    bigint PRIMARY KEY,
    phone      text,
    lang       text NOT NULL DEFAULT 'uz' CHECK (lang IN ('uz', 'ru')),
    linked_at  timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX parent_bot_chats_phone_idx ON parent_bot_chats (phone) WHERE phone IS NOT NULL;
CREATE TABLE parent_bot_state (
    id            boolean PRIMARY KEY DEFAULT true CHECK (id),
    update_offset bigint NOT NULL DEFAULT 0
);

-- 6. The alerts: a student marked not done in a finished check, once per
-- check (a group's lesson day), channel and target: an SMS per number, a
-- Telegram message per linked chat, the app's notice; "none" when there was
-- nobody to tell. Retried a few times; sent stays sent.
CREATE TABLE homework_alerts (
    id                bigserial PRIMARY KEY,
    check_id          uuid NOT NULL REFERENCES homework_checks ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    channel           text NOT NULL CHECK (channel IN ('sms', 'telegram', 'app', 'none')),
    target            text NOT NULL,
    status            text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
    tries             smallint NOT NULL DEFAULT 0,
    error             text NOT NULL DEFAULT '',
    next_at           timestamptz NOT NULL DEFAULT now(),
    created_at        timestamptz NOT NULL DEFAULT now(),
    sent_at           timestamptz,
    UNIQUE (check_id, student_client_id, channel, target)
);
CREATE INDEX homework_alerts_pending_idx ON homework_alerts (next_at) WHERE status = 'pending';

-- The app's notice to a parent: its own kind (and the parent's category
-- "homework", spec 39.5).
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'assignment', 'rating', 'exam', 'support',
    'arena', 'practice', 'competition', 'reminder', 'attendance', 'office', 'homework'));

-- +goose Down
DELETE FROM notifications WHERE kind = 'homework';
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
    'assignment', 'rating', 'exam', 'support',
    'arena', 'practice', 'competition', 'reminder', 'attendance', 'office'));
DROP TABLE homework_alerts;
DROP TABLE parent_bot_state;
DROP TABLE parent_bot_chats;
DELETE FROM data_quality_issues WHERE kind = 'parent_phone_missing';
ALTER TABLE data_quality_issues DROP CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE data_quality_issues ADD CONSTRAINT data_quality_issues_kind_check
    CHECK (kind IN ('phone_missing', 'phone_invalid', 'phone_duplicate', 'self_account_conflict'));
DROP TABLE parent_contacts_read;
DROP TABLE parent_contacts;
DROP TABLE homework_marks;
DROP TABLE homework_checks;
DROP TABLE support_clashes;
DROP TABLE support_attachments;
DROP TABLE foundation_revisions;
DELETE FROM tutor_threads WHERE course_item IS NOT NULL;
ALTER TABLE tutor_threads DROP CONSTRAINT tutor_threads_subject_check;
ALTER TABLE tutor_threads DROP COLUMN course_item, DROP COLUMN course;
ALTER TABLE tutor_threads ALTER COLUMN question_id SET NOT NULL;
DELETE FROM foundation_answers WHERE kind = 'homework_similar';
DELETE FROM foundation_attempts WHERE kind = 'homework_similar';
ALTER TABLE foundation_attempts DROP CONSTRAINT foundation_attempts_kind_check;
ALTER TABLE foundation_attempts ADD CONSTRAINT foundation_attempts_kind_check CHECK (kind IN (
    'warm_up', 'classwork', 'homework_core', 'homework_extra', 'level_check', 'extra_practice', 'checkpoint',
    'month_test', 'stop_review', 'stop_fresh', 'stop_level_check')) NOT VALID;
ALTER TABLE foundation_attempts VALIDATE CONSTRAINT foundation_attempts_kind_check;
