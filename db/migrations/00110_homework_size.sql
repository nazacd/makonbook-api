-- +goose Up
-- How many questions an assignment has is the teacher's to decide (spec
-- 23.1). 500 only stops a slip of the finger. The check from 00038 has no
-- name of its own, so it is found by what it says.
-- +goose StatementBegin
DO $$
DECLARE c text;
BEGIN
    SELECT conname INTO STRICT c FROM pg_constraint
    WHERE conrelid = 'assignments'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%cardinality(question_ids)%';
    EXECUTE format('ALTER TABLE assignments DROP CONSTRAINT %I', c);
END $$;
-- +goose StatementEnd
ALTER TABLE assignments ADD CONSTRAINT assignments_questions_check
    CHECK (kind = 'exam' OR cardinality(question_ids) BETWEEN 1 AND 500);

-- +goose Down
ALTER TABLE assignments DROP CONSTRAINT assignments_questions_check;
ALTER TABLE assignments ADD CONSTRAINT assignments_questions_check
    CHECK (kind = 'exam' OR cardinality(question_ids) BETWEEN 1 AND 60) NOT VALID;
