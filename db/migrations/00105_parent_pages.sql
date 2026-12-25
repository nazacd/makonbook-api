-- +goose Up
-- The parents' pages (spec 12.6, 12.7): a teacher's Telegram username, which
-- parents of their students see, the school's phone, and what parents see of
-- a teacher.
-- lock_timeout: give up rather than make others wait; migrate up again
-- continues.
SET LOCAL lock_timeout = '5s';

-- Without the @, as the teacher typed it. Not the Telegram sign-in
-- (telegram_links): that one says nothing to anybody.
ALTER TABLE teachers ADD COLUMN telegram_username text
    CONSTRAINT teachers_telegram_username_check CHECK (telegram_username ~ '^[A-Za-z][A-Za-z0-9_]{2,30}[A-Za-z0-9]$');

-- The school's phone, which parents can call ('': none). One row.
CREATE TABLE parent_settings (
    one          boolean PRIMARY KEY DEFAULT true CHECK (one),
    school_phone text NOT NULL DEFAULT '' CHECK (school_phone = '' OR school_phone ~ '^\+[0-9]{7,15}$'), -- E.164
    updated_by   text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now()
);
INSERT INTO parent_settings DEFAULT VALUES;

-- What parents see of a teacher (spec 12.7), decided here alone: for the
-- parents, the teacher's own profile and the office's list of missing numbers.
-- Working HolliHop teachers only: never a support teacher's account.
-- The phone is HolliHop's when it is theirs alone (login_phone), else the staff
-- list's when nobody else has it: people have written a colleague's number.
-- The photo is the school's portrait (through merges), never the account's.
CREATE VIEW teacher_cards AS
SELECT t.id AS teacher_id, t.first_name, t.last_name, t.telegram_username, p.photo_id,
       coalesce(t.login_phone, (
           SELECT s.phone FROM staff s
           WHERE s.teacher_id = t.id AND s.left_at IS NULL AND s.phone ~ '^\+[0-9]{7,15}$'
             AND NOT EXISTS (SELECT 1 FROM staff o WHERE o.phone = s.phone AND o.id <> s.id AND o.left_at IS NULL)
             AND NOT EXISTS (SELECT 1 FROM teachers o WHERE o.login_phone = s.phone AND o.id <> t.id)
             AND NOT EXISTS (SELECT 1 FROM students o WHERE o.login_phone = s.phone))) AS phone
FROM teachers t
LEFT JOIN teacher_portraits p
       ON p.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = t.id), t.id)
WHERE t.source = 'hollihop' AND t.deactivated_at IS NULL AND NOT t.fired AND t.missing_at IS NULL;

-- +goose Down
DROP VIEW teacher_cards;
DROP TABLE parent_settings;
ALTER TABLE teachers DROP COLUMN telegram_username;
