-- +goose Up
-- What teachers' own homework (00100, spec 46) changes in tables in use.
-- Each change is short; lock_timeout: give up rather than make others wait.
SET LOCAL lock_timeout = '5s';

-- The set an assignment was made from: its questions are the set's, not the
-- bank's. Such a set can't be deleted.
ALTER TABLE assignments ADD COLUMN set_id uuid REFERENCES homework_sets;
CREATE INDEX assignments_set ON assignments (set_id) WHERE set_id IS NOT NULL;

-- Whether each answer to a teacher's own question was right, {question id:
-- bool}: typed maths is marked once, when the work is handed in (or the
-- answer corrected), not each time it is shown.
ALTER TABLE roadmap_assessments ADD COLUMN marks jsonb;
-- What the student is told of an answer equal to the right one, but not
-- worked out: {question id: text}.
ALTER TABLE roadmap_assessments ADD COLUMN mark_notes jsonb;

-- Mako's guides and remixes are kept for a teacher's own question as for one
-- of the bank's, so their question_id names either: the foreign keys go, and
-- a deleted question takes them with it by a trigger.
ALTER TABLE tutor_guides DROP CONSTRAINT tutor_guides_question_id_fkey;
ALTER TABLE tutor_remixes DROP CONSTRAINT tutor_remixes_question_id_fkey;
-- +goose StatementBegin
CREATE FUNCTION forget_tutor_question() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM tutor_guides WHERE question_id = OLD.id;
    DELETE FROM tutor_remixes WHERE question_id = OLD.id;
    RETURN OLD;
END $$;
-- +goose StatementEnd
CREATE TRIGGER questions_forget_tutor AFTER DELETE ON questions FOR EACH ROW EXECUTE FUNCTION forget_tutor_question();
CREATE TRIGGER homework_questions_forget_tutor AFTER DELETE ON homework_set_questions FOR EACH ROW EXECUTE FUNCTION forget_tutor_question();

-- +goose Down
-- The assignments made from teachers' sets go, with their students' work:
-- without the sets their questions are nowhere.
DELETE FROM roadmap_assessments WHERE assignment_id IN (SELECT id FROM assignments WHERE set_id IS NOT NULL);
DELETE FROM assignments WHERE set_id IS NOT NULL;
DROP TRIGGER homework_questions_forget_tutor ON homework_set_questions;
DROP TRIGGER questions_forget_tutor ON questions;
DROP FUNCTION forget_tutor_question();
DELETE FROM tutor_threads t WHERE t.question_id IS NOT NULL AND EXISTS (SELECT 1 FROM homework_set_questions q WHERE q.id = t.question_id);
DELETE FROM tutor_guides g WHERE NOT EXISTS (SELECT 1 FROM questions q WHERE q.id = g.question_id);
DELETE FROM tutor_remixes r WHERE NOT EXISTS (SELECT 1 FROM questions q WHERE q.id = r.question_id);
ALTER TABLE tutor_remixes ADD CONSTRAINT tutor_remixes_question_id_fkey FOREIGN KEY (question_id) REFERENCES questions ON DELETE CASCADE;
ALTER TABLE tutor_guides ADD CONSTRAINT tutor_guides_question_id_fkey FOREIGN KEY (question_id) REFERENCES questions ON DELETE CASCADE;
ALTER TABLE roadmap_assessments DROP COLUMN mark_notes;
ALTER TABLE roadmap_assessments DROP COLUMN marks;
ALTER TABLE assignments DROP COLUMN set_id;
