-- +goose Up
-- A renewal's row starts when the renewal does, and the ended one goes with the
-- next sync: whether a student was in the group on a lesson's day goes by the
-- day their stay began (joined), else a message waiting for the morning is lost
-- to a renewal overnight (spec 43.4).
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION still_in_group(student integer, grp integer, day date, today date) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM students s WHERE s.client_id = student AND s.deactivated_at IS NULL)
       AND EXISTS (SELECT 1 FROM enrollments e
                   WHERE e.student_client_id = student AND e.group_id = grp
                     AND (e.begin_date IS NULL OR coalesce(e.joined, e.begin_date) <= day) AND (e.end_date IS NULL OR e.end_date >= day)
                     AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM day)::int - 1)) <> 0))
       AND EXISTS (SELECT 1 FROM enrollments e
                   WHERE e.student_client_id = student AND e.group_id = grp AND (e.end_date IS NULL OR e.end_date >= today))
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION still_in_group(student integer, grp integer, day date, today date) RETURNS boolean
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
