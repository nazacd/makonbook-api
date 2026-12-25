-- +goose Up
-- The changes to tables in use for 00096, each lock for a moment (they stop
-- writing, not reading), the busiest last.
SET LOCAL lock_timeout = '5s';

-- What Apple gave for a sign-in when the server has the key (spec 21.9): the
-- token that revokes it when the account is deleted, and the app it is for.
ALTER TABLE apple_links ADD COLUMN refresh_token text, ADD COLUMN client_id text;

-- What people answered follows them by the database itself, so that an image
-- from before 00096, which doesn't know the answers, can't lose somebody's no
-- (spec 44.1). An office account joined to its HolliHop card:
-- +goose StatementBegin
CREATE FUNCTION answers_join() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM move_answers('teacher', (NEW.detail ->> 'account_id')::integer, 'teacher', NEW.teacher_id);
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER answers_join AFTER INSERT ON support_log
    FOR EACH ROW WHEN (NEW.action = 'joined' AND NEW.detail ->> 'account_id' IS NOT NULL) EXECUTE FUNCTION answers_join();

-- A web account that enrols becomes the HolliHop student: its row gets their id.
-- +goose StatementBegin
CREATE FUNCTION answers_enrol() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM move_answers('student', OLD.client_id, 'student', NEW.client_id);
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER answers_enrol AFTER UPDATE OF client_id ON students
    FOR EACH ROW WHEN (OLD.client_id <> NEW.client_id) EXECUTE FUNCTION answers_enrol();

-- A web account folded into another person, or deleted: nothing of it stays.
-- The API moves the answers first; an older image doesn't, and the row that
-- goes doesn't say into whom. Its no is then remembered until the end of the
-- transaction, and given to the person the merge goes on with: the one it
-- signs in, or whose HolliHop issue it settles.
-- +goose StatementBegin
CREATE FUNCTION answers_leave() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF ai_refused('student', OLD.client_id) THEN
        PERFORM set_config('makonbook.left_with_no', '1', true);
    END IF;
    DELETE FROM person_permissions WHERE person_kind = 'student' AND person_id = OLD.client_id;
    DELETE FROM moderation_waiting WHERE person_kind = 'student' AND person_id = OLD.client_id;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION answers_arrive() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM set_config('makonbook.left_with_no', '', true);
    INSERT INTO person_permissions (person_kind, person_id, what, allowed) VALUES (NEW.person_kind, NEW.person_id, 'ai', false)
    ON CONFLICT (person_kind, person_id, what) DO UPDATE SET allowed = false, answered_at = now();
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER answers_leave AFTER DELETE ON students
    FOR EACH ROW WHEN (OLD.source = 'self') EXECUTE FUNCTION answers_leave();
CREATE TRIGGER answers_arrive AFTER UPDATE OF resolved_at ON data_quality_issues
    FOR EACH ROW WHEN (current_setting('makonbook.left_with_no', true) = '1' AND NEW.kind = 'self_account_conflict') EXECUTE FUNCTION answers_arrive();
CREATE TRIGGER answers_arrive AFTER INSERT ON auth_sessions
    FOR EACH ROW WHEN (current_setting('makonbook.left_with_no', true) = '1') EXECUTE FUNCTION answers_arrive();

-- +goose Down
DROP TRIGGER answers_arrive ON auth_sessions;
DROP TRIGGER answers_arrive ON data_quality_issues;
DROP TRIGGER answers_leave ON students;
DROP TRIGGER answers_enrol ON students;
DROP TRIGGER answers_join ON support_log;
DROP FUNCTION answers_arrive();
DROP FUNCTION answers_leave();
DROP FUNCTION answers_enrol();
DROP FUNCTION answers_join();
ALTER TABLE apple_links DROP COLUMN client_id, DROP COLUMN refresh_token;
