-- The Foundation course (spec 41).

-- name: LatestVersion :one
SELECT version, package_hash, git_commit, commit_date, dirty, course, imported_at
FROM foundation_versions ORDER BY version DESC LIMIT 1;

-- name: LatestVersionNumber :one
SELECT coalesce(max(version), 0)::int AS version FROM foundation_versions;

-- name: Versions :many
SELECT v.version, v.package_hash, v.git_commit, v.commit_date, v.dirty, v.imported_at,
       (SELECT count(*) FROM foundation_lessons l WHERE l.version = v.version)::int AS lessons,
       (SELECT count(*) FROM foundation_items i WHERE i.version = v.version)::int AS items,
       (SELECT count(*) FROM foundation_figures f WHERE f.version = v.version)::int AS figures
FROM foundation_versions v ORDER BY v.version DESC;

-- name: InsertVersion :exec
INSERT INTO foundation_versions (version, package_hash, git_commit, commit_date, dirty, course)
VALUES (@version, @package_hash, @git_commit, @commit_date, @dirty, @course);

-- name: InsertLessons :copyfrom
INSERT INTO foundation_lessons (version, lesson_id, number, status, meta, content, reveal, teacher)
VALUES (@version, @lesson_id, @number, @status, @meta, @content, @reveal, @teacher);

-- name: InsertItems :copyfrom
INSERT INTO foundation_items (version, item_id, set_id, lesson_id, step, student, reveal, note, sym)
VALUES (@version, @item_id, @set_id, @lesson_id, @step, @student, @reveal, @note, @sym);

-- name: InsertSets :copyfrom
INSERT INTO foundation_sets (version, set_id, data) VALUES (@version, @set_id, @data);

-- name: InsertFigures :copyfrom
INSERT INTO foundation_figures (version, path, body) VALUES (@version, @path, @body);

-- name: Lesson :one
SELECT number, status, meta, content, reveal, teacher
FROM foundation_lessons WHERE version = @version AND lesson_id = @lesson_id;

-- name: Items :many
SELECT item_id, student, reveal, note
FROM foundation_items WHERE version = @version AND item_id = ANY (@ids::text[])
ORDER BY item_id;

-- name: Sets :many
SELECT set_id, data FROM foundation_sets WHERE version = @version AND set_id = ANY (@ids::text[])
ORDER BY set_id;

-- name: Figures :many
SELECT path, body FROM foundation_figures WHERE version = @version AND path = ANY (@paths::text[])
ORDER BY path;
