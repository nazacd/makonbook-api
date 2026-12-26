-- The school's employees (spec 44).

-- name: ListStaff :many
-- Everyone, or one (id). A teacher's photo is their portrait (spec 37.10;
-- one merged into another has it on that one) when they have one.
SELECT s.id, s.name, s.office_id, coalesce(btrim(o.name), '')::text AS office_name, s.position, s.phone, s.note, s.list_row,
       s.teacher_id, coalesce(btrim(t.first_name || ' ' || t.last_name), '')::text AS teacher_name, coalesce(t.fired, false)::boolean AS teacher_fired,
       coalesce(t.source = 'office', false)::boolean AS teacher_office,
       coalesce(t.telegram_username, '')::text AS telegram_username, (t.telegram_confirmed_at IS NOT NULL)::boolean AS telegram_confirmed,
       s.employee_id, s.employee_name, s.employee_position,
       s.account_id, coalesce(a.name, '')::text AS account_name,
       coalesce(tp.photo_id, s.photo_id, '')::text AS photo_id, (tp.photo_id IS NOT NULL)::boolean AS portrait,
       s.left_at, s.updated_at, s.updated_by
FROM staff s
LEFT JOIN offices o ON o.id = s.office_id
LEFT JOIN teachers t ON t.id = s.teacher_id
LEFT JOIN admin_accounts a ON a.id = s.account_id
LEFT JOIN teacher_portraits tp
       ON tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = s.teacher_id), s.teacher_id)
WHERE sqlc.narg(id)::integer IS NULL OR s.id = sqlc.narg(id)::integer
ORDER BY s.left_at IS NOT NULL, s.list_row IS NULL, s.list_row, s.name;

-- name: InsertStaff :one
INSERT INTO staff (name, office_id, position, phone, note, list_row, teacher_id, employee_id, account_id,
                   employee_name, employee_position, left_at, updated_by)
VALUES (@name, sqlc.narg(office_id), @position, @phone, @note, sqlc.narg(list_row), sqlc.narg(teacher_id), sqlc.narg(employee_id),
        sqlc.narg(account_id), @employee_name, @employee_position, sqlc.narg(left_at), @updated_by)
RETURNING id;

-- name: UpdateStaff :execrows
UPDATE staff
SET name = @name, office_id = sqlc.narg(office_id), position = @position, phone = @phone, note = @note,
    teacher_id = sqlc.narg(teacher_id), employee_id = sqlc.narg(employee_id), account_id = sqlc.narg(account_id),
    employee_name = @employee_name, employee_position = @employee_position,
    left_at = CASE WHEN sqlc.arg(gone)::boolean THEN coalesce(left_at, now()) END,
    updated_at = now(), updated_by = @updated_by
WHERE id = @id;

-- name: LockStaff :one
SELECT id, teacher_id, employee_id, photo_id, list_row FROM staff WHERE id = @id FOR UPDATE;

-- name: StaffByRow :one
SELECT id, name, teacher_id, employee_id, account_id, employee_name, employee_position, left_at FROM staff WHERE list_row = @list_row;

-- name: DeleteStaff :one
DELETE FROM staff WHERE id = @id RETURNING photo_id;

-- name: DeletePhoto :exec
DELETE FROM photos WHERE id = @id;

-- name: InsertPhoto :exec
INSERT INTO photos (id, content_type, data) VALUES (@id, @content_type, @data);

-- name: SetStaffPhoto :exec
UPDATE staff SET photo_id = sqlc.narg(photo_id), updated_at = now(), updated_by = @updated_by WHERE id = @id;

-- name: TeacherHasPortrait :one
SELECT EXISTS (
    SELECT 1 FROM teacher_portraits
    WHERE teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = @teacher_id), @teacher_id)
)::boolean;

-- name: GivePortrait :execrows
-- A teacher with no portrait takes the photo of the employee they are joined
-- to as their portrait.
INSERT INTO teacher_portraits (teacher_id, photo_id)
VALUES (coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = @teacher_id), @teacher_id), @photo_id)
ON CONFLICT DO NOTHING;

-- name: Offices :many
-- HolliHop's offices, not the demo's (internal/demo).
SELECT id, btrim(name)::text AS name FROM offices WHERE id > 0 ORDER BY name;

-- name: Teachers :many
-- Every teacher HolliHop lists now and every office account (spec 36.6),
-- for joining the list to them.
SELECT id, first_name, last_name, phone_raw, login_phone, fired, source FROM teachers WHERE deactivated_at IS NULL ORDER BY id;

-- name: FindTeachers :many
SELECT id, btrim(first_name || ' ' || last_name)::text AS name, fired, (source = 'office')::boolean AS office
FROM teachers
WHERE deactivated_at IS NULL
  AND ((first_name || ' ' || last_name) ILIKE '%' || @term::text || '%'
       OR (last_name || ' ' || first_name) ILIKE '%' || @term::text || '%')
ORDER BY fired, last_name, first_name
LIMIT 20;

-- name: FindAccounts :many
SELECT id, name, username FROM admin_accounts
WHERE name ILIKE '%' || @term::text || '%' OR username ILIKE '%' || @term::text || '%'
ORDER BY name LIMIT 10;

-- name: Linked :many
-- Who is joined to an employee already, for the search.
SELECT id, teacher_id, employee_id, account_id FROM staff
WHERE teacher_id IS NOT NULL OR employee_id IS NOT NULL OR account_id IS NOT NULL;

-- name: RefreshEmployee :exec
UPDATE staff SET employee_name = @employee_name, employee_position = @employee_position WHERE employee_id = @employee_id;

-- name: Photo :one
SELECT content_type, data FROM photos WHERE id = @id;

-- name: SetStaffTeacher :exec
UPDATE staff SET teacher_id = @teacher_id, updated_at = now(), updated_by = @updated_by WHERE id = @id;

-- name: TeacherLoginPhone :one
SELECT coalesce(login_phone, '')::text FROM teachers WHERE id = @id;

-- name: Telegrams :many
-- The Telegram usernames teachers gave for parents (spec 12.7), also of those
-- who are joined to no employee.
SELECT t.id, btrim(t.first_name || ' ' || t.last_name)::text AS name, t.telegram_username::text AS telegram_username,
       (t.telegram_confirmed_at IS NOT NULL)::boolean AS telegram_confirmed
FROM teachers t WHERE t.telegram_username IS NOT NULL AND t.id > 0
ORDER BY name, t.id;

-- name: RemoveTelegram :execrows
UPDATE teachers SET telegram_username = NULL, telegram_confirmed_at = NULL, updated_at = now()
WHERE id = @teacher_id AND telegram_username IS NOT NULL;
