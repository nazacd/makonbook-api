-- +goose Up
-- The exam papers are typed and re-checked by the examiners in the admin
-- panel (spec 35.3, D59), no longer by teachers in the web app: the teachers'
-- exam notifications lead to pages that are gone.
DELETE FROM notifications WHERE person_kind = 'teacher' AND kind = 'exam';

-- +goose Down
-- The deleted notifications don't come back.
SELECT 1;
