-- name: InsertCheck :exec
INSERT INTO moderation_checks (kind, subject, person_kind, person_id, outcome, category, severity, reason, body, model, ms)
VALUES (@kind, @subject, @person_kind, @person_id, @outcome, @category, @severity, @reason, @body, @model, @ms);

-- Old checks go: allowed ones after 30 days, the rest after a year.
-- name: PruneChecks :execrows
DELETE FROM moderation_checks
WHERE (outcome = 'allowed' AND created_at < now() - interval '30 days')
   OR created_at < now() - interval '1 year';
