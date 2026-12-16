-- +goose Up
-- The Foundation Math course (spec 41, D62): 36 lessons in 12 units, with
-- their exercises and figures, from SAT MAKON's private curriculum
-- repository (nazacd/satmakon-curriculum). It is loaded from one course
-- package (`makonbook foundation import`), never committed: it is SAT
-- MAKON's own material and quotes copyrighted books.

-- Each import of a different package is a new version; the latest is live.
-- `course` holds the course, its countries, units, month tests and maths
-- macros (everything a student may see of the route).
CREATE TABLE foundation_versions (
    version      integer PRIMARY KEY CHECK (version > 0),
    package_hash text NOT NULL,
    git_commit   text NOT NULL,
    commit_date  timestamptz,
    dirty        boolean NOT NULL DEFAULT false,
    course       jsonb NOT NULL,
    imported_at  timestamptz NOT NULL DEFAULT now()
);

-- A lesson of a version. `meta` is the outline's lesson (steps, practice
-- lists: item ids); `content` the written lesson as students see it;
-- `reveal` the hints and solutions of its "your turn" items; `teacher` the
-- teacher's notes (only for teachers).
CREATE TABLE foundation_lessons (
    version   integer NOT NULL REFERENCES foundation_versions ON DELETE CASCADE,
    lesson_id text NOT NULL,
    number    smallint NOT NULL CHECK (number > 0),
    status    text NOT NULL CHECK (status IN ('draft', 'review', 'final')),
    meta      jsonb NOT NULL,
    content   jsonb NOT NULL,
    reveal    jsonb NOT NULL,
    teacher   jsonb NOT NULL,
    PRIMARY KEY (version, lesson_id),
    UNIQUE (version, number)
);

-- An exercise of a version. `student` is what a student may see (the
-- exercise as printed); `reveal` its answer; `note` is for teachers; `sym`
-- is the machine check, never sent to an app.
CREATE TABLE foundation_items (
    version   integer NOT NULL REFERENCES foundation_versions ON DELETE CASCADE,
    item_id   text NOT NULL,
    set_id    text NOT NULL,
    lesson_id text,
    step      smallint,
    student   jsonb NOT NULL,
    reveal    jsonb NOT NULL,
    note      text,
    sym       jsonb,
    PRIMARY KEY (version, item_id)
);

-- A set of exercises: the book's instruction (English and Russian) and chapter.
CREATE TABLE foundation_sets (
    version integer NOT NULL REFERENCES foundation_versions ON DELETE CASCADE,
    set_id  text NOT NULL,
    data    jsonb NOT NULL,
    PRIMARY KEY (version, set_id)
);

-- The SVG figures of a version, by the path that lessons and items name.
CREATE TABLE foundation_figures (
    version integer NOT NULL REFERENCES foundation_versions ON DELETE CASCADE,
    path    text NOT NULL,
    body    text NOT NULL,
    PRIMARY KEY (version, path)
);

-- +goose Down
DROP TABLE foundation_figures;
DROP TABLE foundation_sets;
DROP TABLE foundation_items;
DROP TABLE foundation_lessons;
DROP TABLE foundation_versions;
