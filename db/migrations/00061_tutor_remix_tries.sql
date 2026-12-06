-- +goose Up
-- Mako's remixes (spec 34.4): every time one is made for a student, kept or
-- not, so a student's allowance (new remixes in a stretch of days) and the
-- tries that failed (a few a day) can be counted. The pool's remixes are
-- free and aren't written here.
CREATE TABLE tutor_remix_tries (
    id                bigserial PRIMARY KEY,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    question_id       uuid NOT NULL,
    ok                boolean NOT NULL,      -- a remix came out and was kept
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX tutor_remix_tries_student ON tutor_remix_tries (student_client_id, created_at);

-- The remixes made so far count as kept tries.
INSERT INTO tutor_remix_tries (student_client_id, question_id, ok, created_at)
SELECT made_for, question_id, true, created_at FROM tutor_remixes
WHERE made_for IS NOT NULL AND EXISTS (SELECT 1 FROM students s WHERE s.client_id = made_for);

-- +goose Down
DROP TABLE tutor_remix_tries;
