-- +goose Up
-- Teachers take the mock tests and practise from the question bank too (spec
-- 9.8). An attempt, a set, an answer or a saved question is a student's or a
-- teacher's: exactly one of the two is filled, so nothing a teacher does is
-- read by what asks for students. A teacher's sets are practice sets only.
SET LOCAL lock_timeout = '5s';

ALTER TABLE practice_attempts
    ALTER COLUMN student_client_id DROP NOT NULL,
    ADD COLUMN teacher_id integer REFERENCES teachers ON DELETE CASCADE ON UPDATE CASCADE,
    ADD CONSTRAINT practice_attempts_person_check CHECK (num_nonnulls(student_client_id, teacher_id) = 1);
CREATE INDEX practice_attempts_teacher ON practice_attempts (teacher_id, finished_at DESC) WHERE teacher_id IS NOT NULL;

ALTER TABLE roadmap_assessments
    ALTER COLUMN student_client_id DROP NOT NULL,
    ADD COLUMN teacher_id integer REFERENCES teachers ON DELETE CASCADE ON UPDATE CASCADE,
    ADD CONSTRAINT roadmap_assessments_person_check CHECK (num_nonnulls(student_client_id, teacher_id) = 1),
    ADD CONSTRAINT roadmap_assessments_teacher_check CHECK (teacher_id IS NULL OR kind = 'practice');
CREATE INDEX roadmap_assessments_teacher_idx ON roadmap_assessments (teacher_id, created_at DESC) WHERE teacher_id IS NOT NULL;
-- One unfinished set each, as students have.
CREATE UNIQUE INDEX roadmap_assessments_teacher_open_idx ON roadmap_assessments (teacher_id)
    WHERE teacher_id IS NOT NULL AND finished_at IS NULL;

ALTER TABLE question_answers
    ALTER COLUMN student_client_id DROP NOT NULL,
    ADD COLUMN teacher_id integer REFERENCES teachers ON DELETE CASCADE ON UPDATE CASCADE,
    ADD CONSTRAINT question_answers_person_check CHECK (num_nonnulls(student_client_id, teacher_id) = 1);
CREATE INDEX question_answers_teacher ON question_answers (teacher_id, answered_at) WHERE teacher_id IS NOT NULL;

ALTER TABLE saved_questions
    DROP CONSTRAINT saved_questions_pkey,
    ALTER COLUMN student_client_id DROP NOT NULL,
    ADD COLUMN teacher_id integer REFERENCES teachers ON DELETE CASCADE ON UPDATE CASCADE,
    ADD CONSTRAINT saved_questions_person_check CHECK (num_nonnulls(student_client_id, teacher_id) = 1),
    ADD CONSTRAINT saved_questions_student_key UNIQUE (student_client_id, question_id),
    ADD CONSTRAINT saved_questions_teacher_key UNIQUE (teacher_id, question_id);

-- +goose Down
DELETE FROM saved_questions WHERE teacher_id IS NOT NULL;
DELETE FROM question_answers WHERE teacher_id IS NOT NULL;
DELETE FROM roadmap_assessments WHERE teacher_id IS NOT NULL;
DELETE FROM practice_attempts WHERE teacher_id IS NOT NULL;
ALTER TABLE saved_questions
    DROP CONSTRAINT saved_questions_teacher_key, DROP CONSTRAINT saved_questions_student_key,
    DROP COLUMN teacher_id, ALTER COLUMN student_client_id SET NOT NULL,
    ADD CONSTRAINT saved_questions_pkey PRIMARY KEY (student_client_id, question_id);
ALTER TABLE question_answers DROP COLUMN teacher_id, ALTER COLUMN student_client_id SET NOT NULL;
ALTER TABLE roadmap_assessments DROP CONSTRAINT roadmap_assessments_teacher_check, DROP COLUMN teacher_id, ALTER COLUMN student_client_id SET NOT NULL;
ALTER TABLE practice_attempts DROP COLUMN teacher_id, ALTER COLUMN student_client_id SET NOT NULL;
