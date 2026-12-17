-- Departments, regions and branches (spec 38.5).

-- name: Regions :many
SELECT id, name, position FROM regions ORDER BY position, name;

-- name: Placed :many
-- Each office placed, named as HolliHop names it now when offices has it.
SELECT p.office_id, coalesce(nullif(btrim(o.name), ''), p.name)::text AS name, p.department, p.region_id, p.set_by, p.updated_at
FROM office_places p
LEFT JOIN offices o ON o.id = p.office_id;

-- name: Offices :many
-- HolliHop's offices, as synced.
SELECT id, btrim(name)::text AS name FROM offices;

-- name: PlaceOffice :exec
INSERT INTO office_places (office_id, name, department, region_id, set_by)
VALUES (@office_id, @name, @department, sqlc.narg(region_id), @set_by)
ON CONFLICT (office_id) DO UPDATE
SET name = excluded.name, department = excluded.department, region_id = excluded.region_id,
    set_by = excluded.set_by, updated_at = now();

-- name: AddRegion :one
INSERT INTO regions (name, position)
VALUES (@name, coalesce((SELECT max(position) FROM regions), 0) + 1)
RETURNING id;

-- name: RenameRegion :execrows
UPDATE regions SET name = @name WHERE id = @id;

-- name: RegionOffices :one
SELECT count(*)::integer FROM office_places WHERE region_id = @region_id;

-- name: DeleteRegion :execrows
DELETE FROM regions WHERE id = @id;
