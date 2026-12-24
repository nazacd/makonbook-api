-- +goose Up
-- A parent is never told "absent" of a child who was there, nor "homework not
-- done" before the attendance says whether they were (spec 43.4). New tables
-- and a function only: the version before works on beside them. lock_timeout:
-- give up rather than make others wait.
SET LOCAL lock_timeout = '5s';

-- Lessons whose absences are not told as the marks are: when they last
-- changed (marks_at) and why. A later change has them looked at again.
CREATE TABLE absence_held (
    session_id uuid PRIMARY KEY REFERENCES attendance_sessions ON DELETE CASCADE,
    marks_at   timestamptz NOT NULL,
    why        text NOT NULL
);

-- Students marked not done in a finished check whose parents are told once the
-- attendance says whether they were at the lesson.
CREATE TABLE homework_waits (
    check_id          uuid NOT NULL REFERENCES homework_checks ON DELETE CASCADE,
    student_client_id integer NOT NULL REFERENCES students ON DELETE CASCADE ON UPDATE CASCADE,
    PRIMARY KEY (check_id, student_client_id)
);

-- Whether an active student was on a group's list on a lesson's day (as the
-- attendance's roster) and hasn't left the group since (a renewal counts).
-- +goose StatementBegin
CREATE FUNCTION still_in_group(student integer, grp integer, day date, today date) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM students s WHERE s.client_id = student AND s.deactivated_at IS NULL)
       AND EXISTS (SELECT 1 FROM enrollments e
                   WHERE e.student_client_id = student AND e.group_id = grp
                     AND (e.begin_date IS NULL OR e.begin_date <= day) AND (e.end_date IS NULL OR e.end_date >= day)
                     AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM day)::int - 1)) <> 0))
       AND EXISTS (SELECT 1 FROM enrollments e
                   WHERE e.student_client_id = student AND e.group_id = grp AND (e.end_date IS NULL OR e.end_date >= today))
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION still_in_group(integer, integer, date, date);
DROP TABLE homework_waits;
DROP TABLE absence_held;
