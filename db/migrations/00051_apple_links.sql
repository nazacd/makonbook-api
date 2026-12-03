-- +goose Up
-- Sign in with Apple (spec 21.11): which person an Apple account signs in.
-- The phone app gets Apple's identity token on the phone and sends it; `sub`
-- is Apple's id for the account (per developer team, never reused). The
-- email is what Apple shared: the person's own, a private relay address, or
-- none. A person may have several Apple accounts.
CREATE TABLE apple_links (
    sub         text PRIMARY KEY,
    person_kind text NOT NULL CHECK (person_kind IN ('student', 'teacher')),
    person_id   integer NOT NULL,
    email       text,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX apple_links_person ON apple_links (person_kind, person_id);

-- +goose Down
DROP TABLE apple_links;
