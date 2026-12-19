-- +goose Up
-- A subject's points split between teachers by a person (spec 37.8): two
-- teachers who taught one student the same subject one after the other.
-- The sat_credits row stays the subject's credit (manual, the biggest
-- share's teacher and place); its shares say who else and how much.
-- points: as the person typed them; the statistics count each share's part
-- of what the score earns under the table now (spec 37.1), so a later
-- change of the table keeps the split's proportions.
CREATE TABLE sat_credit_shares (
    result_id    bigint NOT NULL,
    subject      text NOT NULL,
    teacher_id   integer NOT NULL,
    teacher_name text NOT NULL DEFAULT '',
    group_id     integer,
    group_name   text NOT NULL DEFAULT '',
    office_id    integer,
    office_name  text NOT NULL DEFAULT '',
    points       numeric(6, 2) NOT NULL CHECK (points > 0),
    position     smallint NOT NULL DEFAULT 0,
    PRIMARY KEY (result_id, subject, teacher_id),
    FOREIGN KEY (result_id, subject) REFERENCES sat_credits ON DELETE CASCADE
);
CREATE INDEX sat_credit_shares_teacher ON sat_credit_shares (teacher_id);
CREATE INDEX sat_credit_shares_office ON sat_credit_shares (office_id);

-- +goose Down
DROP TABLE sat_credit_shares;
