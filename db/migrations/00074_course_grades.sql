-- +goose Up
-- Courses and the course grade (spec 40, D61): monthly exams join the
-- mid-term and the final, a group sits as many exams as the examiners set,
-- and each result an exam writes is kept by exam, so two mid-terms in one
-- academic year don't replace each other. The grade itself is worked out on
-- read from these results, the ratings and the settings below.

ALTER TABLE exams DROP CONSTRAINT exams_kind_check;
ALTER TABLE exams ADD CONSTRAINT exams_kind_check CHECK (kind IN ('monthly', 'midterm', 'final'));

-- A result from an exam names it; one entered by hand (an exam sat outside
-- the platform) doesn't.
ALTER TABLE term_grades ADD COLUMN exam_id uuid REFERENCES exams ON DELETE CASCADE;
ALTER TABLE term_grades DROP CONSTRAINT term_grades_term_check;
ALTER TABLE term_grades ADD CONSTRAINT term_grades_term_check CHECK (term IN ('monthly', 'midterm', 'final'));
ALTER TABLE term_grades ADD CONSTRAINT term_grades_by_hand_check CHECK (exam_id IS NOT NULL OR term <> 'monthly');

-- Until now a group sat one exam of a kind a year, so the exam a result came
-- from is the group's exam of that kind and year, where the student has a
-- published, checked paper and the result still carries the exam's title
-- (one changed by hand since is the admin's).
UPDATE term_grades t SET exam_id = e.id
FROM exams e JOIN exam_groups eg ON eg.exam_id = e.id
WHERE eg.group_id = t.group_id AND e.kind = t.term AND e.academic_year = t.academic_year AND t.updated_by = e.title
  AND EXISTS (
    SELECT 1 FROM exam_seats st JOIN exam_sessions s ON s.id = st.session_id
    WHERE s.exam_id = e.id AND st.student_client_id = t.student_client_id AND st.group_id = t.group_id
      AND st.status = 'checked' AND s.published_at IS NOT NULL);

ALTER TABLE term_grades DROP CONSTRAINT term_grades_student_client_id_group_id_academic_year_term_key;
CREATE UNIQUE INDEX term_grades_by_hand ON term_grades (student_client_id, group_id, academic_year, term) WHERE exam_id IS NULL;
CREATE UNIQUE INDEX term_grades_by_exam ON term_grades (student_client_id, group_id, exam_id) WHERE exam_id IS NOT NULL;
CREATE INDEX term_grades_group ON term_grades (group_id);

-- How the course grade is made (spec 40.2), one row; the examiners change it.
-- The weights add up to 100. scale: [{"from": 93, "letter": "A", "points": 4}, …],
-- from the top, the last from 0.
CREATE TABLE grade_settings (
    id                  boolean PRIMARY KEY DEFAULT true CHECK (id),
    rating_weight       smallint NOT NULL DEFAULT 10 CHECK (rating_weight BETWEEN 0 AND 100),
    monthly_weight      smallint NOT NULL DEFAULT 20 CHECK (monthly_weight BETWEEN 0 AND 100),
    midterm_weight      smallint NOT NULL DEFAULT 30 CHECK (midterm_weight BETWEEN 0 AND 100),
    final_weight        smallint NOT NULL DEFAULT 40 CHECK (final_weight BETWEEN 0 AND 100),
    drop_lowest_monthly boolean NOT NULL DEFAULT false,
    scale               jsonb NOT NULL DEFAULT '[
        {"from": 93, "letter": "A", "points": 4.0}, {"from": 90, "letter": "A−", "points": 3.7},
        {"from": 87, "letter": "B+", "points": 3.3}, {"from": 83, "letter": "B", "points": 3.0},
        {"from": 80, "letter": "B−", "points": 2.7}, {"from": 77, "letter": "C+", "points": 2.3},
        {"from": 73, "letter": "C", "points": 2.0}, {"from": 70, "letter": "C−", "points": 1.7},
        {"from": 67, "letter": "D+", "points": 1.3}, {"from": 65, "letter": "D", "points": 1.0},
        {"from": 0, "letter": "F", "points": 0.0}]',
    updated_by          text,
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CHECK (rating_weight + monthly_weight + midterm_weight + final_weight = 100)
);
INSERT INTO grade_settings DEFAULT VALUES;

-- +goose Down
DROP TABLE grade_settings;
DROP INDEX term_grades_group;
-- Monthly results go, and of a student's results of one kind in a year the
-- newest stays, as before.
DELETE FROM term_grades WHERE term = 'monthly';
DELETE FROM term_grades t USING term_grades n
WHERE n.student_client_id = t.student_client_id AND n.group_id = t.group_id AND n.academic_year = t.academic_year
  AND n.term = t.term AND (n.awarded_on, n.id) > (t.awarded_on, t.id);
DROP INDEX term_grades_by_exam;
DROP INDEX term_grades_by_hand;
ALTER TABLE term_grades ADD CONSTRAINT term_grades_student_client_id_group_id_academic_year_term_key
    UNIQUE (student_client_id, group_id, academic_year, term);
ALTER TABLE term_grades DROP CONSTRAINT term_grades_by_hand_check;
ALTER TABLE term_grades DROP CONSTRAINT term_grades_term_check;
ALTER TABLE term_grades ADD CONSTRAINT term_grades_term_check CHECK (term IN ('midterm', 'final'));
ALTER TABLE term_grades DROP COLUMN exam_id;
DELETE FROM exams WHERE kind = 'monthly';
ALTER TABLE exams DROP CONSTRAINT exams_kind_check;
ALTER TABLE exams ADD CONSTRAINT exams_kind_check CHECK (kind IN ('midterm', 'final'));
