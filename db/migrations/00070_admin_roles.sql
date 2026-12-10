-- +goose Up
-- Roles in the admin panel (spec 13.1): one role a person, in place of the
-- super admin and editor flags. A role is a fixed set of rights the API
-- checks on every request; only admins are kept to branches.
--   ceo, it       every right (made on the server only)
--   manager       the school's running, all branches
--   admin         attendance, HolliHop, support, parents of their branches
--   methodist     practice content and support teachers
--   examiner      mid-term and final exams
-- Super admins become IT moderators (the same panel as before); branch
-- admins stay admins; editors without branches become methodists. A branch
-- admin who was also an editor stays an admin.
ALTER TABLE admin_access ADD COLUMN role text;
UPDATE admin_access SET role = CASE
    WHEN super THEN 'it'
    WHEN cardinality(office_ids) > 0 THEN 'admin'
    ELSE 'methodist'
END;
UPDATE admin_access SET office_ids = '{}' WHERE role <> 'admin';
ALTER TABLE admin_access ALTER COLUMN role SET NOT NULL;
ALTER TABLE admin_access DROP CONSTRAINT admin_access_check;
ALTER TABLE admin_access DROP COLUMN super;
ALTER TABLE admin_access DROP COLUMN editor;
ALTER TABLE admin_access ADD CONSTRAINT admin_access_role
    CHECK (role IN ('ceo', 'it', 'manager', 'admin', 'methodist', 'examiner'));
ALTER TABLE admin_access ADD CONSTRAINT admin_access_branches
    CHECK ((role = 'admin') = (cardinality(office_ids) > 0));

-- Every grant, change and removal: who did it (nobody, for the server
-- command), to whom, the role and branches before and after.
CREATE TABLE admin_access_changes (
    id             bigserial PRIMARY KEY,
    at             timestamptz NOT NULL DEFAULT now(),
    by_type        text NOT NULL DEFAULT '',     -- '' for the server command
    by_id          integer NOT NULL DEFAULT 0,
    by_name        text NOT NULL DEFAULT '',
    member_type    text NOT NULL,
    member_id      integer NOT NULL,
    name           text NOT NULL DEFAULT '',
    role_before    text,                         -- NULL: had no access
    role_after     text,                         -- NULL: access taken away
    offices_before integer[] NOT NULL DEFAULT '{}',
    offices_after  integer[] NOT NULL DEFAULT '{}'
);
CREATE INDEX admin_access_changes_at ON admin_access_changes (at DESC);

-- +goose Down
DROP TABLE admin_access_changes;
-- Managers and examiners had no equivalent: their access goes.
DELETE FROM admin_access WHERE role IN ('manager', 'examiner');
ALTER TABLE admin_access DROP CONSTRAINT admin_access_branches;
ALTER TABLE admin_access DROP CONSTRAINT admin_access_role;
ALTER TABLE admin_access ADD COLUMN super boolean NOT NULL DEFAULT false;
ALTER TABLE admin_access ADD COLUMN editor boolean NOT NULL DEFAULT false;
UPDATE admin_access SET super = role IN ('ceo', 'it'), editor = role = 'methodist';
ALTER TABLE admin_access DROP COLUMN role;
ALTER TABLE admin_access ADD CONSTRAINT admin_access_check CHECK (super OR editor OR cardinality(office_ids) > 0);
