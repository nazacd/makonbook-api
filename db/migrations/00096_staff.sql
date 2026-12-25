-- +goose Up
-- The school's employees (spec 44): everyone who works at SAT MAKON, from
-- the office's staff list, with their photo, position and branch, for the
-- Employees page of the admin panel. HolliHop lists only some of them (its
-- teachers and those of its employees who use it); a row is joined to the
-- person HolliHop or the panel knows, where there is one, so that person
-- finds their photo and details in the panel's profile.
CREATE TABLE staff (
    id          integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        text NOT NULL CHECK (btrim(name) <> ''),
    office_id   integer REFERENCES offices ON DELETE SET NULL,
    position    text NOT NULL DEFAULT '',   -- as the list has it
    phone       text NOT NULL DEFAULT '',   -- E.164 where it reads as a number
    note        text NOT NULL DEFAULT '',
    list_row    integer UNIQUE,             -- its number on the staff list, which a new load updates
    -- Who they are elsewhere, any of the three: a HolliHop teacher (whose
    -- portrait, spec 37.10, is then their photo), a HolliHop employee, a
    -- SATMAKON panel account (spec 13.2).
    teacher_id  integer UNIQUE REFERENCES teachers ON DELETE SET NULL,
    employee_id integer UNIQUE,
    account_id  integer UNIQUE REFERENCES admin_accounts ON DELETE SET NULL,
    -- The HolliHop employee's name and position when they were joined (or
    -- the list was loaded again): HolliHop keeps no employees here.
    employee_name     text NOT NULL DEFAULT '',
    employee_position text NOT NULL DEFAULT '',
    -- Their photo, unless they are a teacher with a portrait.
    photo_id    text UNIQUE REFERENCES photos ON DELETE SET NULL,
    left_at     timestamptz,                -- no longer works here: kept, shown apart
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  text NOT NULL DEFAULT ''
);

-- +goose Down
DELETE FROM photos WHERE id IN (SELECT photo_id FROM staff);
DROP TABLE staff;
