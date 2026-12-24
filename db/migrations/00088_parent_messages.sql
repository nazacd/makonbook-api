-- +goose Up
-- Parents are told of an absence as of homework not done (spec 43.4): the
-- same alerts (homework_alerts), with a kind. 00085 may already be in use,
-- its worker writing alerts: each row there is of a check, which is what the
-- defaults here say. lock_timeout: give up rather than make others wait.
SET LOCAL lock_timeout = '5s';

ALTER TABLE homework_alerts
    ADD COLUMN kind text NOT NULL DEFAULT 'homework',
    -- The lesson's attendance, of an absence; a homework alert has a check.
    ADD COLUMN session_id uuid REFERENCES attendance_sessions ON DELETE CASCADE,
    ALTER COLUMN check_id DROP NOT NULL,
    ADD CONSTRAINT homework_alerts_kind_check CHECK (
        (kind = 'homework' AND check_id IS NOT NULL AND session_id IS NULL)
        OR (kind = 'absence' AND session_id IS NOT NULL AND check_id IS NULL)),
    -- One that failed or ended unclear, until the admins' chat was told.
    ADD COLUMN to_report boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT homework_alerts_absence_key UNIQUE (session_id, student_client_id, channel, target);

-- The lessons whose absences were told (or whose time to tell them passed
-- through the worker): each once, whatever is corrected later.
CREATE TABLE absence_lessons (
    session_id uuid PRIMARY KEY REFERENCES attendance_sessions ON DELETE CASCADE,
    told_at    timestamptz NOT NULL DEFAULT now()
);
-- Until now the app told them 10 minutes after the attendance was finished:
-- those lessons are done with (the worker looks back a day).
INSERT INTO absence_lessons (session_id)
SELECT id FROM attendance_sessions
WHERE finished_at <= now() - interval '10 minutes' AND ends_at <= now() - interval '10 minutes'
  AND ends_at > now() - interval '2 days';

-- Since when a channel of the absence alerts is on: lessons that ended
-- before are never told there. The worker writes it when it finds the
-- channel on, and removes it when it finds it off.
CREATE TABLE absence_channels (
    channel  text PRIMARY KEY CHECK (channel IN ('sms', 'telegram')),
    on_since timestamptz NOT NULL
);

-- When the admins' chat was last told of alerts that failed (one row).
CREATE TABLE homework_alert_reports (
    one     boolean PRIMARY KEY DEFAULT true CHECK (one),
    told_at timestamptz NOT NULL
);
INSERT INTO homework_alert_reports (told_at) VALUES ('-infinity');

-- Parents' numbers a sync dropped, for the guard over a day (spec 12.5), and
-- when the admins were last told of a trouble that still holds.
CREATE TABLE parent_number_drops (
    id      bigserial PRIMARY KEY,
    at      timestamptz NOT NULL DEFAULT now(),
    dropped integer NOT NULL
);
CREATE TABLE parent_number_troubles (
    trouble text PRIMARY KEY CHECK (trouble IN ('not_sent', 'held')),
    told_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE parent_number_troubles;
DROP TABLE parent_number_drops;
DROP TABLE homework_alert_reports;
DROP TABLE absence_channels;
DROP TABLE absence_lessons;
DELETE FROM homework_alerts WHERE kind <> 'homework';
ALTER TABLE homework_alerts
    DROP CONSTRAINT homework_alerts_absence_key,
    DROP CONSTRAINT homework_alerts_kind_check,
    DROP COLUMN session_id,
    DROP COLUMN kind,
    DROP COLUMN to_report,
    ALTER COLUMN check_id SET NOT NULL;
