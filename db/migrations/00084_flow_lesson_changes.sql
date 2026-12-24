-- +goose Up
-- Setting a group's lesson (spec 42.3): the "Where is your group?" setup at
-- rollout, and a teacher's later change to any lesson. A set action makes
-- the places before its lesson done (taught outside the app, when they were
-- not), its lesson learning, and the places after it not yet. It keeps where
-- the group was, by how many lessons it moved, an optional reason, the
-- course start it implies, and the planned and expected ends before and
-- after (the delays' record of the jump, never rewritten). A large jump
-- after the setup waits for a manager's review; an admin's own action (a
-- manager's undo) is by_admin.
ALTER TABLE foundation_flow_actions DROP CONSTRAINT foundation_flow_actions_action_check;
ALTER TABLE foundation_flow_actions ADD CONSTRAINT foundation_flow_actions_action_check
    CHECK (action IN ('start', 'done', 'extra_stop', 'undo', 'set'));
ALTER TABLE foundation_flow_actions
    ADD COLUMN setup           boolean NOT NULL DEFAULT false,
    ADD COLUMN from_place      text,
    ADD COLUMN jump            smallint,
    ADD COLUMN reason          text CHECK (char_length(reason) <= 500),
    ADD COLUMN est_start       date,
    ADD COLUMN planned_before  date,
    ADD COLUMN planned_after   date,
    ADD COLUMN expected_before date,
    ADD COLUMN expected_after  date,
    ADD COLUMN late_before     smallint,
    ADD COLUMN late_after      smallint,
    ADD COLUMN needs_review    boolean NOT NULL DEFAULT false,
    ADD COLUMN reviewed_at     timestamptz,
    ADD COLUMN reviewed_by     text,
    ADD COLUMN by_admin        text;
CREATE INDEX foundation_flow_actions_review_idx ON foundation_flow_actions (created_at) WHERE needs_review;

-- +goose Down
DROP INDEX foundation_flow_actions_review_idx;
-- A set's own undo goes with it.
DELETE FROM foundation_flow_actions WHERE action = 'undo' AND undoes IN (SELECT id FROM foundation_flow_actions WHERE action = 'set');
DELETE FROM foundation_flow_actions WHERE action = 'set';
ALTER TABLE foundation_flow_actions
    DROP COLUMN by_admin, DROP COLUMN reviewed_by, DROP COLUMN reviewed_at, DROP COLUMN needs_review,
    DROP COLUMN late_after, DROP COLUMN late_before, DROP COLUMN expected_after, DROP COLUMN expected_before,
    DROP COLUMN planned_after, DROP COLUMN planned_before, DROP COLUMN est_start, DROP COLUMN reason,
    DROP COLUMN jump, DROP COLUMN from_place, DROP COLUMN setup;
ALTER TABLE foundation_flow_actions DROP CONSTRAINT foundation_flow_actions_action_check;
ALTER TABLE foundation_flow_actions ADD CONSTRAINT foundation_flow_actions_action_check
    CHECK (action IN ('start', 'done', 'extra_stop', 'undo'));
