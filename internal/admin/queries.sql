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

-- HolliHop's teachers by name, to give one access: the panel's sign-in asks
-- HolliHop, which doesn't know the support teachers the office added (spec
-- 36.6); they get a SATMAKON account (13.2).
-- name: FindTeachers :many
SELECT id, (first_name || ' ' || last_name)::text AS name, fired
FROM teachers
WHERE source = 'hollihop'
  AND ((first_name || ' ' || last_name) ILIKE '%' || @term::text || '%'
       OR (last_name || ' ' || first_name) ILIKE '%' || @term::text || '%')
ORDER BY fired, last_name, first_name
LIMIT 20;

-- name: Offices :many
SELECT id, name FROM offices WHERE id > 0 ORDER BY name; -- not the demo's (internal/demo)

-- SATMAKON's own accounts (spec 13.2).
-- name: CreateAccount :one
INSERT INTO admin_accounts (username, name, setup_hash, setup_expires_at, created_at)
VALUES (@username, @name, @setup_hash, @setup_expires_at, @created_at)
RETURNING *;

-- name: GetAccount :one
SELECT * FROM admin_accounts WHERE id = @id;

-- name: AccountByUsername :one
SELECT * FROM admin_accounts WHERE username = @username;

-- name: AccountBySetup :one
SELECT * FROM admin_accounts WHERE setup_hash = @setup_hash FOR UPDATE;

-- name: ListAccounts :many
SELECT * FROM admin_accounts ORDER BY id;

-- name: SetSetup :one
UPDATE admin_accounts SET setup_hash = @setup_hash, setup_expires_at = @setup_expires_at
WHERE id = @id
RETURNING *;

-- name: SetPassword :exec
UPDATE admin_accounts
SET password_hash = @password_hash, password_set_at = @at, setup_hash = NULL, setup_expires_at = NULL
WHERE id = @id;

-- name: DeleteAccount :exec
DELETE FROM admin_accounts WHERE id = @id;

-- Ends every session of someone (a new password ends the old ones).
-- name: EndSessions :exec
UPDATE admin_sessions SET revoked_at = @at
WHERE member_type = @member_type AND member_id = @member_id AND revoked_at IS NULL;

-- name: StaffProfile :one
-- The employee (spec 44) a panel member is: by their HolliHop teacher or
-- employee card, or their SATMAKON account. A teacher's photo is their
-- portrait when they have one.
SELECT s.name, s.position, s.employee_position, coalesce(btrim(o.name), '')::text AS office_name, s.phone,
       coalesce(tp.photo_id, s.photo_id, '')::text AS photo_id
FROM staff s
LEFT JOIN offices o ON o.id = s.office_id
LEFT JOIN teacher_portraits tp
       ON tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = s.teacher_id), s.teacher_id)
WHERE (@member_type::text = 'Teacher' AND s.teacher_id = @member_id::integer)
   OR (@member_type::text = 'Employee' AND s.employee_id = @member_id::integer)
   OR (@member_type::text = 'Account' AND s.account_id = @member_id::integer)
ORDER BY s.left_at IS NOT NULL, s.id
LIMIT 1;

-- name: OwnPortrait :one
-- A teacher's portrait (spec 37.10), for a teacher who isn't on the
-- employees' list.
SELECT photo_id FROM teacher_portraits
WHERE teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = @teacher_id::integer), @teacher_id::integer);
