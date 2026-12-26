-- +goose Up
-- A teacher books a support session for their own students with the support
-- teacher attached to them (spec 36.7). The session is an ordinary one of
-- 00064 and each student has an ordinary request in it; a booking says which
-- teacher brought them, with a note for the support teacher alone. Several
-- teachers' bookings may share a session. The new table only: 00104 changes
-- the tables in use.
SET LOCAL lock_timeout = '5s';

CREATE TABLE support_bookings (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    key           uuid NOT NULL,                  -- the app's, so sending again books once
    teacher_id    integer NOT NULL REFERENCES teachers ON DELETE CASCADE,  -- who booked
    session_id    uuid NOT NULL REFERENCES support_sessions,
    only_mine     boolean NOT NULL DEFAULT false, -- nobody else joins
    maybe_known   text[] NOT NULL DEFAULT '{}',   -- the lessons students may have then that the teacher saw when choosing the time
    note          text NOT NULL DEFAULT '',       -- the support teacher's to read, never the students'
    cancelled_at  timestamptz,
    cancelled_by  text CHECK (cancelled_by IN ('student', 'support_teacher', 'teacher', 'office')),
    cancel_reason text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((cancelled_at IS NULL) = (cancelled_by IS NULL)),
    UNIQUE (teacher_id, key)
);
CREATE INDEX support_bookings_session_idx ON support_bookings (session_id);

-- +goose Down
DROP TABLE support_bookings;
