-- +goose Up
-- Level checks set before the wording changed read "Ratios · Level check";
-- new ones read "Level check: Ratios". The old ones, and the notifications
-- about them, are reworded to match (no middle dots in what people read).
UPDATE assignments
SET title = 'Level check: ' || left(title, char_length(title) - char_length(' · Level check'))
WHERE title LIKE '% · Level check';

UPDATE notifications
SET title = 'New level check: ' || substr(title, char_length('New level check: ') + 1, char_length(title) - char_length('New level check: ') - char_length(' · Level check'))
WHERE title LIKE 'New level check: % · Level check';

UPDATE notifications
SET body = replace(replace(body, ' · Opens ', ', opens '), ' · Due ', ', due ')
WHERE body LIKE '% · Due %' OR body LIKE '% · Opens %';

-- +goose Down
UPDATE assignments
SET title = substr(title, char_length('Level check: ') + 1) || ' · Level check'
WHERE kind = 'level_check' AND title LIKE 'Level check: %';
