-- +goose Up
-- Signing in, a page of a library book or a push setting while an office account is being joined to its HolliHop card
-- (00093, people.JoinTeacher): the join locks the account's row, so a write
-- under the account's id finishes first and is moved, or waits here and goes
-- to the card. These tables have no foreign key that would do it; what else
-- is written for a teacher takes the lock in the code (people.HoldTeacher).
-- Apart from 00093, because the tables are busy: each lock is for a moment.
SET LOCAL lock_timeout = '5s';

-- +goose StatementBegin
CREATE FUNCTION follow_joined_teacher() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    card integer;
BEGIN
    PERFORM 1 FROM teachers WHERE id = NEW.person_id FOR KEY SHARE;
    IF NOT FOUND THEN
        SELECT l.teacher_id INTO card FROM support_log l
        WHERE l.action = 'joined' AND l.detail ->> 'account_id' = NEW.person_id::text
        ORDER BY l.id DESC LIMIT 1;
        IF FOUND THEN
            NEW.person_id := card;
        END IF;
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON credentials
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON google_links
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON apple_links
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON telegram_links
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON auth_sessions
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON library_progress
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();
CREATE TRIGGER follow_joined_teacher BEFORE INSERT ON push_prefs
    FOR EACH ROW WHEN (NEW.person_kind = 'teacher' AND NEW.person_id <= -1000001) EXECUTE FUNCTION follow_joined_teacher();

-- +goose Down
DROP TRIGGER follow_joined_teacher ON push_prefs;
DROP TRIGGER follow_joined_teacher ON library_progress;
DROP TRIGGER follow_joined_teacher ON auth_sessions;
DROP TRIGGER follow_joined_teacher ON telegram_links;
DROP TRIGGER follow_joined_teacher ON apple_links;
DROP TRIGGER follow_joined_teacher ON google_links;
DROP TRIGGER follow_joined_teacher ON credentials;
DROP FUNCTION follow_joined_teacher();
