-- Admin access list and sessions (spec 13).

-- name: GetAccess :one
SELECT * FROM admin_access WHERE member_type = @member_type AND member_id = @member_id;

-- name: ListAccess :many
SELECT * FROM admin_access
ORDER BY array_position(ARRAY['ceo', 'it', 'manager', 'admin', 'methodist', 'examiner'], role), name, member_id;

-- The row as it stands, held until the change commits.
-- name: LockAccess :one
SELECT * FROM admin_access WHERE member_type = @member_type AND member_id = @member_id FOR UPDATE;

-- name: UpsertAccess :one
INSERT INTO admin_access (member_type, member_id, name, role, office_ids)
VALUES (@member_type, @member_id, @name, @role, @office_ids::int[])
ON CONFLICT (member_type, member_id) DO UPDATE
SET role = excluded.role, office_ids = excluded.office_ids,
    name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE admin_access.name END
RETURNING *;

-- name: DeleteAccess :execrows
DELETE FROM admin_access WHERE member_type = @member_type AND member_id = @member_id;

-- name: RecordChange :exec
INSERT INTO admin_access_changes (at, by_type, by_id, by_name, member_type, member_id, name,
                                  role_before, role_after, offices_before, offices_after)
VALUES (@at, @by_type, @by_id, @by_name, @member_type, @member_id, @name,
        sqlc.narg('role_before'), sqlc.narg('role_after'), @offices_before::int[], @offices_after::int[]);

-- name: ListChanges :many
SELECT * FROM admin_access_changes ORDER BY at DESC, id DESC LIMIT @lim;

-- name: RecordLogin :exec
UPDATE admin_access SET name = @name, last_login_at = @at
WHERE member_type = @member_type AND member_id = @member_id;

-- name: CreateSession :exec
INSERT INTO admin_sessions (token_hash, member_type, member_id, created_at, expires_at)
VALUES (@token_hash, @member_type, @member_id, @created_at, @expires_at);

-- A live session of someone still on the access list.
-- name: SessionAccess :one
SELECT a.*
FROM admin_sessions s
JOIN admin_access a ON a.member_type = s.member_type AND a.member_id = s.member_id
WHERE s.token_hash = @token_hash AND s.revoked_at IS NULL AND s.expires_at > @now;

-- name: RevokeSession :exec
UPDATE admin_sessions SET revoked_at = @at WHERE token_hash = @token_hash AND revoked_at IS NULL;

-- name: GetTeacher :one
SELECT fired, (first_name || ' ' || last_name)::text AS name FROM teachers WHERE id = @id;

-- Locks the CEOs and IT moderators, so two changes can't both remove "the
-- other" one.
-- name: LockTop :many
SELECT member_type, member_id FROM admin_access WHERE role IN ('ceo', 'it') FOR UPDATE;

-- Teachers by name, to give one access.
-- name: FindTeachers :many
SELECT id, (first_name || ' ' || last_name)::text AS name, fired
FROM teachers
WHERE (first_name || ' ' || last_name) ILIKE '%' || @term::text || '%'
   OR (last_name || ' ' || first_name) ILIKE '%' || @term::text || '%'
ORDER BY fired, last_name, first_name
LIMIT 20;

-- name: Offices :many
SELECT id, name FROM offices WHERE id > 0 ORDER BY name; -- not the demo's (internal/demo)
