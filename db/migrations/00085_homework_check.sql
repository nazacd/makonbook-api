-- +goose Up
-- The homework rule, the support teacher's homework check and the parent
-- alerts (spec 43; the curriculum's docs/workflow-plan.md, sections 4, 5
-- and 7).
--
-- The new tables only: 00086 changes the live ones, apart, so no lock on
-- foundation_attempts is held while this one waits for students (its foreign
-- keys wait for a running sync's transaction). lock_timeout: give up rather
-- than make others wait; migrate up again continues.
SET LOCAL lock_timeout = '5s';

-- 1. Homework done in the app: each mistake of a lesson's core homework is
-- revised (its solution opened, gone over with Mako) and three similar
-- problems are right.
-- A mistake's revision: when the student opened its solution, Mako's
-- explanation (its thread), when they asked him and he couldn't answer (out
-- of reach, or the school's day used up: the solution is the revision then),
-- and when its similar problems ran out: the mistake then counts as done.
CREATE TABLE foundation_revisions (
    student_client_id  integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    course             text NOT NULL,
    lesson_id          text NOT NULL,
    item_id            text NOT NULL,
    solution_opened_at timestamptz,
    explained_at       timestamptz,
    asked_at           timestamptz,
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
-- sync): the managers are told once, and again when a new overlap joins it;
-- resolved when it is gone.
CREATE TABLE support_clashes (
    id                 bigserial PRIMARY KEY,
    support_teacher_id integer NOT NULL REFERENCES support_teachers (teacher_id) ON DELETE CASCADE,
    teacher_a          integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    teacher_b          integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    detail             jsonb NOT NULL,          -- the lessons that overlap
    told               text[] NOT NULL DEFAULT '{}', -- the overlaps told (group/group/weekday)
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
    covers_from        date,                   -- the day of the group's previous finished check; null: the first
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
    use_by_system     boolean,                 -- HolliHop's UseMobileBySystem (null: not said); not used yet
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
-- nobody to tell. Claimed ones are "sending"; a clear refusal is tried a
-- few times; an unclear result (a timeout, a worker stopped mid-send) is
-- "unknown" and never tried again; sent stays sent.
CREATE TABLE homework_alerts (
    id                bigserial PRIMARY KEY,
    check_id          uuid NOT NULL REFERENCES homework_checks ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    channel           text NOT NULL CHECK (channel IN ('sms', 'telegram', 'app', 'none')),
    target            text NOT NULL,
    status            text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sending', 'sent', 'failed', 'skipped', 'unknown')),
    tries             smallint NOT NULL DEFAULT 0,
    error             text NOT NULL DEFAULT '',
    next_at           timestamptz NOT NULL DEFAULT now(),
    created_at        timestamptz NOT NULL DEFAULT now(),
    sent_at           timestamptz,
    UNIQUE (check_id, student_client_id, channel, target)
);
CREATE INDEX homework_alerts_pending_idx ON homework_alerts (next_at) WHERE status IN ('pending', 'sending');

-- +goose Down
DROP TABLE homework_alerts;
DROP TABLE parent_bot_state;
DROP TABLE parent_bot_chats;
DROP TABLE parent_contacts_read;
DROP TABLE parent_contacts;
DROP TABLE homework_marks;
DROP TABLE homework_checks;
DROP TABLE support_clashes;
DROP TABLE support_attachments;
DROP TABLE foundation_revisions;
