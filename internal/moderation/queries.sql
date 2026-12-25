-- name: InsertCheck :exec
INSERT INTO moderation_checks (kind, subject, person_kind, person_id, outcome, category, severity, reason, body, model, ms)
VALUES (@kind, @subject, @person_kind, @person_id, @outcome, @category, @severity, @reason, @body, @model, @ms);

-- Old checks go: allowed ones after 30 days, the rest after a year.
-- name: PruneChecks :execrows
DELETE FROM moderation_checks
WHERE (outcome = 'allowed' AND created_at < now() - interval '30 days')
   OR created_at < now() - interval '1 year';

-- Texts waiting for a person (spec 44.2): their writer doesn't let the AI read them.

-- name: Wait :exec
INSERT INTO moderation_waiting (kind, subject, person_kind, person_id, body)
VALUES (@kind, @subject, @person_kind, @person_id, @body)
ON CONFLICT (person_kind, person_id, kind, subject) DO UPDATE SET body = excluded.body, created_at = now();

-- The text of something that waits was changed.
-- name: ChangeWaiting :exec
UPDATE moderation_waiting SET body = @body WHERE kind = @kind AND subject = @subject;

-- name: DropWaiting :exec
DELETE FROM moderation_waiting
WHERE person_kind = @person_kind AND person_id = @person_id AND kind = @kind AND subject = @subject;

-- name: DropWaitingSubject :exec
DELETE FROM moderation_waiting WHERE kind = @kind AND subject = @subject;

-- name: DropPersonWaiting :exec
DELETE FROM moderation_waiting WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: MoveWaiting :exec
UPDATE moderation_waiting w SET person_kind = @to_kind, person_id = @to_id
WHERE w.person_kind = @from_kind AND w.person_id = @from_id
  AND NOT EXISTS (SELECT 1 FROM moderation_waiting o
                  WHERE o.person_kind = @to_kind AND o.person_id = @to_id AND o.kind = w.kind AND o.subject = w.subject);

-- name: WaitingNames :many
SELECT kind, body FROM moderation_waiting
WHERE person_kind = @person_kind AND person_id = @person_id AND kind IN ('username', 'first_name', 'last_name');

-- name: ListWaiting :many
SELECT w.id, w.kind, w.subject, w.person_kind, w.person_id, w.body, w.created_at,
       coalesce(s.first_name, t.first_name, '')::text AS first_name, coalesce(s.last_name, t.last_name, '')::text AS last_name
FROM moderation_waiting w
LEFT JOIN students s ON w.person_kind = 'student' AND s.client_id = w.person_id
LEFT JOIN teachers t ON w.person_kind = 'teacher' AND t.id = w.person_id
ORDER BY w.created_at, w.id
LIMIT 200;

-- name: GetWaiting :one
SELECT * FROM moderation_waiting WHERE id = @id;

-- Decided: taken away, if the text is still the one that was read.
-- name: TakeWaiting :execrows
DELETE FROM moderation_waiting WHERE id = @id AND body = @body;

-- name: TellWriter :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body)
VALUES (@person_kind, @person_id, 'office', @title, @body);
