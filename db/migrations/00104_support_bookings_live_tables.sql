-- +goose Up
-- What teachers' bookings (00103, spec 36.7) add to the support tables in
-- use. lock_timeout: give up rather than make others wait; migrate up again
-- continues.
SET LOCAL lock_timeout = '5s';

ALTER TABLE support_requests
    -- The booking that brought the student in (null: they asked themselves).
    ADD COLUMN booking_id uuid REFERENCES support_bookings ON DELETE SET NULL,
    -- The student asked for it: when its session is cancelled it waits for a
    -- new time. False: a teacher's booking alone.
    ADD COLUMN asked boolean NOT NULL DEFAULT true,
    -- The topic they asked for, when the booking's is another now: what they
    -- wait for again when it is cancelled.
    ADD COLUMN asked_topic_id bigint REFERENCES support_topics,
    -- More about a cancelled one of a booking: the teacher who booked took it
    -- back ('booker'), or the support teacher or the office ended the whole
    -- booking ('session'), so it comes along when that teacher chooses another
    -- time.
    ADD COLUMN cancel_detail text CHECK (cancel_detail IN ('booker', 'session'));
CREATE INDEX support_requests_booking_idx ON support_requests (booking_id) WHERE booking_id IS NOT NULL;

-- A session made for a teacher's booking ends when its last student leaves.
ALTER TABLE support_sessions ADD COLUMN booked boolean NOT NULL DEFAULT false;

-- A topic a teacher wrote in their own words for a booking: never in the
-- lists to choose from, and not in the panel's. The office may still have one
-- of that name.
ALTER TABLE support_topics ADD COLUMN written boolean NOT NULL DEFAULT false;
DROP INDEX support_topics_name_idx;
CREATE UNIQUE INDEX support_topics_name_idx ON support_topics (subject, lower(name)) WHERE NOT written;
CREATE UNIQUE INDEX support_topics_written_idx ON support_topics (subject, lower(name)) WHERE written;

-- +goose Down
-- The sessions and the students' places in them stay, as ordinary ones; the
-- teachers' own words stay as retired topics, with a number where the office
-- has one of that name (a name is once per subject again).
UPDATE support_topics w SET name = left(w.name, 60) || ' (' || w.id || ')'
WHERE w.written AND EXISTS (SELECT 1 FROM support_topics o WHERE NOT o.written AND o.subject = w.subject AND lower(o.name) = lower(w.name));
DROP INDEX support_topics_written_idx;
DROP INDEX support_topics_name_idx;
CREATE UNIQUE INDEX support_topics_name_idx ON support_topics (subject, lower(name));
ALTER TABLE support_topics DROP COLUMN written;
ALTER TABLE support_sessions DROP COLUMN booked;
DROP INDEX support_requests_booking_idx;
ALTER TABLE support_requests DROP COLUMN cancel_detail, DROP COLUMN asked_topic_id, DROP COLUMN asked, DROP COLUMN booking_id;
