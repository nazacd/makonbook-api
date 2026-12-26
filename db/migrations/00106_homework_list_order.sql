-- +goose Up
-- How the values of a list answer of a teacher's own question (00100, spec
-- 46.5) are compared: in any order, in the order written, or each by its name
-- (x = 2; y = 3). Null: as the question's words say. Decided when the PDF is
-- read, changed by the teacher.
SET LOCAL lock_timeout = '5s';
ALTER TABLE homework_set_questions ADD COLUMN list_order text CHECK (list_order IN ('any', 'ordered', 'named'));
-- The teacher chose it: another answer of the same kind keeps it.
ALTER TABLE homework_set_questions ADD COLUMN list_order_set boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE homework_set_questions DROP COLUMN list_order_set;
ALTER TABLE homework_set_questions DROP COLUMN list_order;
