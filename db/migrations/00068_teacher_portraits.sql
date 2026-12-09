-- +goose Up
-- Teachers' portraits (spec 37.10): the school's own picture of a teacher,
-- chosen by the office, for the SAT results and the app's teachers. Kept in
-- photos and served at /v1/photos/{id} with no token, like a profile photo;
-- a new portrait gets a new id. It is not the teacher's account photo
-- (credentials.photo_id), which the teacher chooses.
ALTER TABLE teachers ADD COLUMN portrait_id text REFERENCES photos ON DELETE SET NULL;

-- +goose Down
DELETE FROM photos WHERE id IN (SELECT portrait_id FROM teachers WHERE portrait_id IS NOT NULL);
ALTER TABLE teachers DROP COLUMN portrait_id;
