-- +goose Up
-- Departments, regions and branches (spec 38.5): where each of HolliHop's
-- offices belongs in the statistics. The Online department has no region;
-- an offline branch is in a region; an office left out counts in no figure.
-- And the SAT results' points (spec 37.7): what each score earns its
-- teacher, which replaces the two thresholds.

CREATE TABLE regions (
    id         serial PRIMARY KEY,
    name       text NOT NULL UNIQUE CHECK (btrim(name) <> ''),
    position   integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO regions (name, position) VALUES ('Tashkent', 1), ('Bukhara', 2), ('Gulistan', 3);

-- An office's place, by HolliHop's office id. Not a reference to offices:
-- an office seen only in old groups or on SAT credits can be placed too.
-- name: the office's name when it was placed (offices has it now, when it
-- has the office). An office with no row is an offline branch with no
-- region until someone places it.
CREATE TABLE office_places (
    office_id  integer PRIMARY KEY,
    name       text NOT NULL DEFAULT '',
    department text NOT NULL CHECK (department IN ('online', 'offline', 'excluded')),
    region_id  integer REFERENCES regions ON DELETE SET NULL,
    set_by     text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    CHECK (department = 'offline' OR region_id IS NULL)
);

-- The offices the school named, by HolliHop's names (offices first, else the
-- name on SAT credits). The rest wait for a person.
INSERT INTO office_places (office_id, name, department, region_id, set_by)
SELECT k.id, k.name,
       CASE WHEN k.key = 'online' THEN 'online'
            WHEN k.key IN ('drujba', 'ap', 'texnopark', 'yoshlar markazi') THEN 'excluded'
            ELSE 'offline' END,
       (SELECT r.id FROM regions r WHERE r.name = CASE k.key WHEN 'minor' THEN 'Tashkent' WHEN 'novza' THEN 'Tashkent'
                                                             WHEN 'buxoro' THEN 'Bukhara' WHEN 'guliston' THEN 'Gulistan' END),
       'seed'
FROM (SELECT DISTINCT ON (a.id) a.id, btrim(a.name) AS name, lower(btrim(a.name)) AS key
      FROM (SELECT id, name, 0 AS pref FROM offices
            UNION ALL
            SELECT office_id, office_name, 1 FROM sat_credits WHERE office_id IS NOT NULL AND btrim(office_name) <> '') a
      ORDER BY a.id, a.pref) k
WHERE k.key IN ('minor', 'novza', 'buxoro', 'guliston', 'online', 'drujba', 'ap', 'texnopark', 'yoshlar markazi');

-- The points each score earns (spec 37.7): per subject, rows of a score and
-- its points, a score taking the row at or below it. A score below the
-- first row earns nothing and doesn't count; math_min and english_min are
-- kept as each table's first score.
ALTER TABLE sat_settings ADD COLUMN points jsonb NOT NULL DEFAULT '{
  "english": [{"score": 700, "points": 1}, {"score": 710, "points": 1.5}, {"score": 720, "points": 2},
              {"score": 730, "points": 2.5}, {"score": 740, "points": 3}, {"score": 750, "points": 3.5},
              {"score": 760, "points": 4}, {"score": 770, "points": 4.5}, {"score": 780, "points": 5},
              {"score": 790, "points": 5.5}, {"score": 800, "points": 6}],
  "math": [{"score": 770, "points": 1}, {"score": 780, "points": 1.5}, {"score": 790, "points": 2},
           {"score": 800, "points": 2.5}]
}';
UPDATE sat_settings SET math_min = 770, english_min = 700;

-- +goose Down
ALTER TABLE sat_settings DROP COLUMN points;
DROP TABLE office_places;
DROP TABLE regions;
