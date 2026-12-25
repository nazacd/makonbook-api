-- What a person answered once in the app (spec 44.1, 44.3).

-- name: Answers :many
SELECT what, allowed, version, answered_at FROM person_permissions
WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: SetAI :exec
INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES (@person_kind, @person_id, 'ai', @allowed)
ON CONFLICT (person_kind, person_id, what) DO UPDATE SET allowed = excluded.allowed, answered_at = now()
WHERE person_permissions.allowed <> excluded.allowed;

-- An older edition never replaces a newer one.
-- name: AcceptChatRules :exec
INSERT INTO person_permissions (person_kind, person_id, what, allowed, version)
VALUES (@person_kind, @person_id, 'chat_rules', true, @version)
ON CONFLICT (person_kind, person_id, what) DO UPDATE SET version = excluded.version, answered_at = now()
WHERE person_permissions.version < excluded.version;

-- name: AIRefused :one
SELECT ai_refused(@person_kind::text, @person_id::int)::boolean;

-- Which of these people said no to AI.
-- name: AIRefusedAmong :many
SELECT person_id FROM person_permissions
WHERE person_kind = @person_kind AND person_id = ANY (@ids::int[]) AND what = 'ai' AND NOT allowed;

-- One account becomes another's (spec 21.4): of two answers the later one stays.
-- name: MoveAnswers :exec
INSERT INTO person_permissions (person_kind, person_id, what, allowed, version, answered_at)
SELECT @to_kind::text, @to_id::int, p.what, p.allowed, p.version, p.answered_at FROM person_permissions p
WHERE p.person_kind = @from_kind AND p.person_id = @from_id
ON CONFLICT (person_kind, person_id, what) DO UPDATE
SET allowed = excluded.allowed, version = excluded.version, answered_at = excluded.answered_at
WHERE person_permissions.answered_at < excluded.answered_at;

-- name: DeleteAnswers :exec
DELETE FROM person_permissions WHERE person_kind = @person_kind AND person_id = @person_id;
