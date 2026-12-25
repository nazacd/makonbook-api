-- +goose Up
-- Support teachers without a HolliHop card (spec 36.6, D74): the office makes
-- their account in the panel.
--
-- Like students who signed up themselves (00028), they live in the mirror
-- table with a source of their own and ids of their own (-1000001 and down,
-- clear of HolliHop's positive ids and of the demo's -1 … -999999), so every
-- foreign key, session and page works unchanged. When HolliHop gets a card
-- with the same phone and name, the sync moves everything they have to it
-- (people.JoinTeacher) and this row goes.
--
-- lock_timeout: give up rather than make others wait; migrate up again
-- continues.
SET LOCAL lock_timeout = '5s';

CREATE SEQUENCE office_teacher_ids AS integer
    INCREMENT BY -1 MINVALUE -2147483648 MAXVALUE -1000001 START WITH -1000001;

ALTER TABLE teachers
    ADD COLUMN source text NOT NULL DEFAULT 'hollihop',
    -- Since when HolliHop doesn't list a teacher of its own any more (the card
    -- was deleted there; not the same as fired, or as having no lessons).
    ADD COLUMN missing_at timestamptz;
-- Accounts left by an earlier Down (it keeps the people): theirs again.
UPDATE teachers SET source = 'office' WHERE id <= -1000001;
SELECT setval('office_teacher_ids', min(id)) FROM teachers WHERE id <= -1000001 HAVING count(*) > 0;
ALTER TABLE teachers
    ADD CONSTRAINT teachers_source_check CHECK (source IN ('hollihop', 'office')),
    ADD CONSTRAINT teachers_source_id_check CHECK ((source = 'office') = (id <= -1000001));

-- The office's accounts are people, and only a join removes one. The demo's
-- command of the images before this one deletes every teacher below zero:
-- these rows stay (the delete goes on without them), whatever image runs.
-- +goose StatementBegin
CREATE FUNCTION keep_office_teacher() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('makonbook.joining_teacher', true) = OLD.id::text THEN
        RETURN OLD;
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER keep_office_teacher BEFORE DELETE ON teachers
    FOR EACH ROW WHEN (OLD.source = 'office') EXECUTE FUNCTION keep_office_teacher();

-- An office account keeps the number it signs in with. The sync of this image
-- and later never gives it to a HolliHop card; an earlier image's would, and
-- its whole run would fail on the unique number: the card goes without one.
-- +goose StatementBegin
CREATE FUNCTION keep_office_login_phone() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM teachers t WHERE t.login_phone = NEW.login_phone AND t.source = 'office' AND t.id <> NEW.id) THEN
        NEW.login_phone := NULL;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER keep_office_login_phone BEFORE UPDATE OF login_phone ON teachers
    FOR EACH ROW WHEN (NEW.source = 'hollihop' AND NEW.login_phone IS NOT NULL) EXECUTE FUNCTION keep_office_login_phone();

-- The support role taken back (a HolliHop teacher's), or the whole account
-- switched off (the office's: teachers.deactivated_at too). The row stays for
-- the history, with active false; it counts only while active is false (an
-- earlier image may turn one on without knowing of it).
ALTER TABLE support_teachers
    ADD COLUMN ended_at timestamptz,
    ADD COLUMN ended_by text,
    -- An account's: who last wrote its name and number (as in admin_access),
    -- and their branches then (all: every branch). The sync joins it by itself
    -- to a card that teaches elsewhere only in those they still have.
    ADD COLUMN vouched_type text NOT NULL DEFAULT '',
    ADD COLUMN vouched_id integer NOT NULL DEFAULT 0,
    ADD COLUMN vouched_all boolean NOT NULL DEFAULT false,
    ADD COLUMN vouched_offices integer[] NOT NULL DEFAULT '{}';
-- Accounts an earlier Down left switched off: off still, so they can be
-- switched on.
UPDATE support_teachers st SET active = false, ended_at = t.deactivated_at, ended_by = ''
FROM teachers t WHERE t.id = st.teacher_id AND t.source = 'office' AND t.deactivated_at IS NOT NULL;

-- What the office did with each support teacher: who and when.
CREATE TABLE support_log (
    id         bigserial PRIMARY KEY,
    teacher_id integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    at         timestamptz NOT NULL DEFAULT now(),
    by_name    text NOT NULL,              -- the admin, or the sync
    action     text NOT NULL CHECK (action IN ('added', 'changed', 'hours', 'off', 'on', 'removed', 'attached', 'detached',
                                               'joined', 'left_apart')),
    detail     jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX support_log_teacher_idx ON support_log (teacher_id, at DESC);

-- An office account whose number a HolliHop person has too, whom the sync
-- didn't join by itself: someone with the support right decides. One row per
-- pair, kept once settled (a decision to leave them apart holds).
CREATE TABLE support_joins (
    id          bigserial PRIMARY KEY,
    account_id  integer NOT NULL REFERENCES teachers ON DELETE CASCADE,
    person_kind text NOT NULL CHECK (person_kind IN ('student', 'teacher')),
    person_id   integer NOT NULL,          -- HolliHop's
    -- name: another name; branch: the same name, but the card teaches only in
    -- branches nobody vouched for the account in; student: a student's number; shared: several people
    -- in HolliHop have the number; failed: joining them went wrong.
    reason      text NOT NULL CHECK (reason IN ('name', 'branch', 'student', 'shared', 'failed')),
    found_at    timestamptz NOT NULL DEFAULT now(),
    left_by     text,
    left_at     timestamptz,
    resolved_at timestamptz,               -- they no longer share a number
    UNIQUE (account_id, person_kind, person_id)
);

-- HolliHop's issues: a card whose number is an office account's (it can't
-- sign in until they are joined or the number is corrected). NOT VALID here,
-- validated apart (00094), as 00086 and 00087 did.
ALTER TABLE data_quality_issues DROP CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE data_quality_issues ADD CONSTRAINT data_quality_issues_kind_check
    CHECK (kind IN ('phone_missing', 'phone_invalid', 'phone_duplicate', 'self_account_conflict',
                    'parent_phone_missing', 'parent_phone_shared', 'support_account_conflict')) NOT VALID;

-- +goose Down
-- The people stay (their lessons, checks and passwords hang on them); Up
-- marks them as the office's again. Without the guard an earlier image's
-- "demo remove" fails on them instead of skipping them: don't run it.
DELETE FROM data_quality_issues WHERE kind = 'support_account_conflict';
ALTER TABLE data_quality_issues DROP CONSTRAINT data_quality_issues_kind_check;
ALTER TABLE data_quality_issues ADD CONSTRAINT data_quality_issues_kind_check
    CHECK (kind IN ('phone_missing', 'phone_invalid', 'phone_duplicate', 'self_account_conflict',
                    'parent_phone_missing', 'parent_phone_shared'));
DROP TABLE support_joins;
DROP TABLE support_log;
ALTER TABLE support_teachers DROP COLUMN vouched_offices, DROP COLUMN vouched_all, DROP COLUMN vouched_id, DROP COLUMN vouched_type,
    DROP COLUMN ended_by, DROP COLUMN ended_at;
DROP TRIGGER keep_office_login_phone ON teachers;
DROP FUNCTION keep_office_login_phone();
DROP TRIGGER keep_office_teacher ON teachers;
DROP FUNCTION keep_office_teacher();
ALTER TABLE teachers DROP COLUMN missing_at, DROP COLUMN source;
DROP SEQUENCE office_teacher_ids;
