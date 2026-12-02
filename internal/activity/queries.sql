-- The days people used the platform (spec 31).

-- name: MarkActive :exec
INSERT INTO activity_days (person_kind, person_id, day) VALUES (@person_kind, @person_id, @day)
ON CONFLICT DO NOTHING;

-- How many people of each kind were there on each day of a span.
-- name: ByDay :many
SELECT day, person_kind, count(*)::int AS people FROM activity_days
WHERE day >= @since::date AND day <= @until::date
GROUP BY day, person_kind ORDER BY day DESC, person_kind;

-- How many different people were there in a span.
-- name: Distinct :one
SELECT count(*)::int FROM (SELECT DISTINCT person_kind, person_id FROM activity_days WHERE day >= @since::date AND day <= @until::date) x;
