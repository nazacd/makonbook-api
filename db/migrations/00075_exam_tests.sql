-- +goose Up
-- The examiners' test library (spec 40.5): the tests exam sittings are sat
-- on, read only with the exams right. Each has its questions (the practice
-- bank's content format), its PDFs in MakonBook's private bucket (the
-- original, the booklet with its answer sheet, the key) and where it came
-- from: an imported PDF Claude read, solved and laid out, or an old exam
-- variant (35.1), which all move in here. A sitting is sat on a library test.

CREATE SEQUENCE exam_test_number;

CREATE TABLE exam_tests (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    code             text NOT NULL UNIQUE CHECK (length(code) BETWEEN 1 AND 24),
    title            text NOT NULL CHECK (length(title) BETWEEN 1 AND 120),
    subject          text NOT NULL CHECK (subject IN ('english', 'math')),
    level            text NOT NULL DEFAULT '' CHECK (length(level) <= 40),
    kinds            text[] NOT NULL DEFAULT '{}' CHECK (kinds <@ ARRAY['monthly', 'midterm', 'final']),
    source           text NOT NULL CHECK (source IN ('import', 'variant')),
    practice_test_id uuid REFERENCES practice_tests,  -- the old variant it came from
    -- importing: Claude is reading it; failed: the import stopped (it can be
    -- tried again); review: an examiner looks and approves; ready: sittings
    -- can use it. "Used" is a ready test a sitting has.
    state            text NOT NULL CHECK (state IN ('importing', 'failed', 'review', 'ready')),
    modules          jsonb NOT NULL DEFAULT '[]',     -- [{title, minutes, directions}], module n at n-1
    note             text NOT NULL DEFAULT '' CHECK (length(note) <= 2000),
    original_file    text,                            -- bucket keys
    original_name    text,
    original_pages   integer,
    booklet_file     text,
    key_file         text,
    -- revision goes up with every change of the content; the PDFs were made
    -- from built_revision; tried_revision is the last one a build tried
    -- (the worker remakes the PDFs a little after an edit, once).
    revision         integer NOT NULL DEFAULT 1,
    built_revision   integer,
    tried_revision   integer,
    built_at         timestamptz,
    build_error      text,
    created_by       text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    approved_by      text,
    approved_at      timestamptz,
    CHECK ((state = 'ready') = (approved_at IS NOT NULL))
);

-- A test's questions, numbered as the examiners type them (module 1 first).
-- solves: the two solutions of an import, [{answer, solution, model, error}];
-- flags: what the examiner has to look at (solvers_disagree, key_differs,
-- not_solved, figure_cut, unclear); checked_*: an examiner looked at it.
CREATE TABLE exam_test_questions (
    test_id     uuid NOT NULL REFERENCES exam_tests ON DELETE CASCADE,
    number      smallint NOT NULL CHECK (number > 0),
    module      smallint NOT NULL CHECK (module BETWEEN 1 AND 9),
    type        text NOT NULL CHECK (type IN ('mcq', 'grid_in')),
    passage     text,
    stem        text NOT NULL,
    choices     jsonb,
    figures     jsonb NOT NULL DEFAULT '[]',
    correct     text,
    accepted    text[],
    explanation text NOT NULL DEFAULT '',
    domain      text NOT NULL DEFAULT '',
    skill       text NOT NULL DEFAULT '',
    difficulty  text CHECK (difficulty IN ('easy', 'medium', 'hard')),
    source_key  text,
    solves      jsonb NOT NULL DEFAULT '[]',
    flags       text[] NOT NULL DEFAULT '{}',
    checked_by  text,
    checked_at  timestamptz,
    page        integer,
    PRIMARY KEY (test_id, number),
    CHECK (type <> 'mcq' OR choices IS NOT NULL),
    CHECK (type <> 'grid_in' OR accepted IS NOT NULL)
);

-- The work done in the background (the worker): an import (Claude reads,
-- redraws, solves, then the PDFs are made) or making the PDFs again after an
-- edit. step is where it is, so a job picks up after a restart; data keeps
-- what earlier steps found. One open job a test.
CREATE TABLE exam_test_jobs (
    id           bigserial PRIMARY KEY,
    test_id      uuid NOT NULL REFERENCES exam_tests ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('import', 'build')),
    step         text NOT NULL DEFAULT 'queued',
    done         integer NOT NULL DEFAULT 0,
    total        integer NOT NULL DEFAULT 0,
    data         jsonb NOT NULL DEFAULT '{}',
    error        text,
    tokens_in    bigint NOT NULL DEFAULT 0,
    tokens_out   bigint NOT NULL DEFAULT 0,
    attempts     integer NOT NULL DEFAULT 0,
    created_by   text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    heartbeat_at timestamptz,
    finished_at  timestamptz
);
CREATE UNIQUE INDEX exam_test_jobs_open ON exam_test_jobs (test_id) WHERE finished_at IS NULL;

-- The old variants move in: one library test for each subject a variant has
-- questions of, its questions copied in the paper's order (module, then
-- position), ready when every question was approved.
INSERT INTO exam_tests (code, title, subject, source, practice_test_id, state, modules, created_by, approved_by, approved_at)
SELECT t.code || CASE s.subject WHEN 'math' THEN '-M' ELSE '-RW' END,
       left(t.title || CASE s.subject WHEN 'math' THEN ', Math' ELSE ', Reading and Writing' END, 120),
       s.subject, 'variant', t.id,
       CASE WHEN s.unapproved = 0 THEN 'ready' ELSE 'review' END,
       (SELECT jsonb_agg(jsonb_build_object('title', 'Module ' || m, 'minutes', 0, 'directions', '') ORDER BY m)
        FROM generate_series(1, s.modules) m),
       'exam variant',
       CASE WHEN s.unapproved = 0 THEN 'exam variant' END,
       CASE WHEN s.unapproved = 0 THEN now() END
FROM practice_tests t
JOIN (SELECT tq.test_id, tq.subject, max(tq.module)::int AS modules,
             count(*) FILTER (WHERE q.status <> 'approved') AS unapproved
      FROM practice_test_questions tq JOIN questions q ON q.id = tq.question_id
      GROUP BY tq.test_id, tq.subject) s ON s.test_id = t.id
WHERE t.exam;

INSERT INTO exam_test_questions (test_id, number, module, type, passage, stem, choices, figures, correct, accepted,
                                 explanation, domain, skill, difficulty)
SELECT et.id, row_number() OVER (PARTITION BY et.id ORDER BY tq.module, tq.position), tq.module, q.type, q.passage,
       q.stem, q.choices,
       (SELECT coalesce(jsonb_agg(jsonb_build_object('name', f->>'key', 'alt', coalesce(f->>'alt', ''), 'key', f->>'key',
                                                     'kind', coalesce(f->>'kind', ''), 'bank', true)), '[]')
        FROM jsonb_array_elements(q.figures) f),
       q.correct, q.accepted, q.explanation, q.domain, q.skill, q.difficulty
FROM exam_tests et
JOIN practice_test_questions tq ON tq.test_id = et.practice_test_id AND tq.subject = et.subject
JOIN questions q ON q.id = tq.question_id
WHERE et.source = 'variant';

-- A sitting is sat on a library test; the variant it named stays recorded.
ALTER TABLE exam_sessions ADD COLUMN paper_id uuid UNIQUE REFERENCES exam_tests;
UPDATE exam_sessions s SET paper_id = et.id
FROM exam_tests et WHERE et.practice_test_id = s.test_id AND et.subject = s.subject;
ALTER TABLE exam_sessions ALTER COLUMN paper_id SET NOT NULL;
ALTER TABLE exam_sessions ALTER COLUMN test_id DROP NOT NULL;

-- +goose Down
ALTER TABLE exam_sessions DROP COLUMN paper_id;
DELETE FROM exam_sessions WHERE test_id IS NULL;
ALTER TABLE exam_sessions ALTER COLUMN test_id SET NOT NULL;
DROP TABLE exam_test_jobs;
DROP TABLE exam_test_questions;
DROP TABLE exam_tests;
DROP SEQUENCE exam_test_number;
