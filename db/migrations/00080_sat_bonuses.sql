-- +goose Up
-- Teachers' bonuses for their students' top scores (spec 37.11): what a
-- score pays its teacher in so'm, per subject, set in the Results settings.
-- A score pays the amount of the highest row at or below it; below the
-- first row it pays nothing.
ALTER TABLE sat_settings ADD COLUMN bonuses jsonb NOT NULL DEFAULT '{
  "english": [{"score": 700, "amount": 100000}, {"score": 710, "amount": 200000}, {"score": 720, "amount": 300000},
              {"score": 730, "amount": 400000}, {"score": 740, "amount": 500000}, {"score": 750, "amount": 600000},
              {"score": 760, "amount": 700000}, {"score": 770, "amount": 800000}, {"score": 780, "amount": 900000},
              {"score": 790, "amount": 1000000}, {"score": 800, "amount": 10000000}],
  "math": [{"score": 770, "amount": 100000}, {"score": 780, "amount": 200000}, {"score": 790, "amount": 300000},
           {"score": 800, "amount": 400000}]
}';

-- What HolliHop says about a credit (spec 37.4), for whether it earns
-- points and a bonus: studied_until is the student's last day in the
-- subject's groups (the test day while still in one), taught_days how many
-- days the credited teacher taught them the subject. NULL: HolliHop says
-- nothing (an online student, a teacher with no lessons with them), and
-- the credit earns.
ALTER TABLE sat_credits ADD COLUMN studied_until date, ADD COLUMN taught_days integer;

-- The same for each share of a split subject, and the one share that gets
-- the whole bonus (spec 37.8): a bonus is never split.
ALTER TABLE sat_credit_shares
    ADD COLUMN taught_days integer,
    ADD COLUMN last_day date,
    ADD COLUMN bonus boolean NOT NULL DEFAULT false;
UPDATE sat_credit_shares s SET bonus = true
FROM (SELECT DISTINCT ON (result_id, subject) result_id, subject, teacher_id
      FROM sat_credit_shares ORDER BY result_id, subject, points DESC, position, teacher_id) b
WHERE s.result_id = b.result_id AND s.subject = b.subject AND s.teacher_id = b.teacher_id;
CREATE UNIQUE INDEX sat_credit_shares_bonus ON sat_credit_shares (result_id, subject) WHERE bonus;

-- What Claude said about a certificate's name and a HolliHop student
-- (spec 37.3), asked once: name_key is NameKey of the certificate's name.
CREATE TABLE sat_name_checks (
    name_key   text NOT NULL,
    student_id integer NOT NULL,
    same       boolean NOT NULL,
    reason     text NOT NULL DEFAULT '',
    model      text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (name_key, student_id)
);

-- +goose Down
DROP TABLE sat_name_checks;
DROP INDEX sat_credit_shares_bonus;
ALTER TABLE sat_credit_shares DROP COLUMN taught_days, DROP COLUMN last_day, DROP COLUMN bonus;
ALTER TABLE sat_credits DROP COLUMN studied_until, DROP COLUMN taught_days;
ALTER TABLE sat_settings DROP COLUMN bonuses;
