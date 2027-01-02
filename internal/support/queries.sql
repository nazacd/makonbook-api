-- Support lessons (spec 36).

-- Shared ------------------------------------------------------------------------

-- A session its teacher didn't close is closed as done a day after it ends,
-- and its booked students with it.
-- name: CloseOldSessions :exec
WITH s AS (
    UPDATE support_sessions SET status = 'done', open = false, updated_at = now()
    WHERE status = 'scheduled' AND ends_at < @before
    RETURNING id
)
UPDATE support_requests SET status = 'done', updated_at = now()
WHERE session_id IN (SELECT id FROM s) AND status = 'booked';

-- A support teacher's photo is the one they chose themselves, else the
-- school's portrait.
-- name: GetSupportTeacher :one
SELECT st.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name, coalesce(c.photo_id, tp.photo_id, '')::text AS photo_id,
       coalesce(tp.photo_id, '')::text AS portrait_id,
       st.office_id, o.name AS office_name, st.headline, st.bio, st.subjects, st.languages, st.room,
       st.meeting_link, st.notice_hours, st.active, st.added_by, st.created_at,
       (t.deactivated_at IS NULL AND NOT t.fired)::bool AS employed,
       (t.source = 'office')::bool AS made_here, t.first_name AS account_first, t.last_name AS account_last, t.phone_raw,
       ((st.ended_at IS NOT NULL AND NOT st.active) OR (t.source = 'office' AND t.deactivated_at IS NOT NULL))::bool AS ended,
       coalesce(st.ended_at, t.deactivated_at)::timestamptz AS ended_at, coalesce(st.ended_by, '')::text AS ended_by, t.fired, (t.missing_at IS NOT NULL)::bool AS deleted,
       EXISTS (SELECT 1 FROM support_log l WHERE l.teacher_id = st.teacher_id AND l.action = 'joined')::bool AS joined
FROM support_teachers st
JOIN teachers t ON t.id = st.teacher_id
JOIN offices o ON o.id = st.office_id
LEFT JOIN credentials c ON c.person_kind = 'teacher' AND c.person_id = st.teacher_id
LEFT JOIN teacher_portraits tp ON tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = st.teacher_id), st.teacher_id)
WHERE st.teacher_id = @teacher_id;

-- name: LockSupportTeacher :one
SELECT teacher_id, notice_hours, active, (ended_at IS NOT NULL AND NOT active)::bool AS ended
FROM support_teachers WHERE teacher_id = @teacher_id FOR UPDATE;

-- Chosen by the office, working, and not taken back (ended_at counts while
-- the role is off).
-- name: IsSupportTeacher :one
SELECT EXISTS (
    SELECT 1 FROM support_teachers st JOIN teachers t ON t.id = st.teacher_id
    WHERE st.teacher_id = @teacher_id AND t.deactivated_at IS NULL AND NOT t.fired AND (st.ended_at IS NULL OR st.active)
)::bool;

-- name: HoursOf :many
SELECT teacher_id, weekday, starts, ends FROM support_hours
WHERE teacher_id = ANY (@teacher_ids::int[])
ORDER BY teacher_id, weekday, starts;

-- name: DeleteHours :exec
DELETE FROM support_hours WHERE teacher_id = @teacher_id;

-- name: InsertHours :exec
INSERT INTO support_hours (teacher_id, weekday, starts, ends) VALUES (@teacher_id, @weekday, @starts, @ends);

-- name: ActiveTopics :many
SELECT id, subject, name, description, minutes, capacity FROM support_topics
WHERE active ORDER BY subject, position, lower(name);

-- name: GetTopic :one
SELECT id, subject, name, description, minutes, capacity, active, written FROM support_topics WHERE id = @id;

-- name: Notify :exec
INSERT INTO notifications (person_kind, person_id, kind, title, body, link)
VALUES (@person_kind, @person_id, 'support', @title, @body, @link);

-- name: StudentName :one
SELECT coalesce(first_name_custom, first_name)::text AS first_name, coalesce(last_name_custom, last_name)::text AS last_name
FROM students WHERE client_id = @client_id;

-- Students ----------------------------------------------------------------------

-- The branches a student belongs to: HolliHop's, and their groups' now.
-- name: StudentOffices :many
SELECT DISTINCT x.office_id::int AS office_id FROM (
    SELECT unnest(s.office_ids) AS office_id FROM students s WHERE s.client_id = @student_client_id
    UNION
    SELECT g.office_id FROM enrollments e JOIN groups g ON g.id = e.group_id AND g.removed_at IS NULL
    WHERE e.student_client_id = @student_client_id AND (e.end_date IS NULL OR e.end_date >= @today::date)
) x WHERE x.office_id IS NOT NULL;

-- name: TeachersIn :many
SELECT st.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name, coalesce(c.photo_id, tp.photo_id, '')::text AS photo_id,
       st.office_id, o.name AS office_name, st.headline, st.bio, st.subjects, st.languages, st.room,
       st.notice_hours, (st.teacher_id = ANY (@own_ids::int[]))::bool AS own,
       (SELECT count(*) FROM support_sessions s WHERE s.teacher_id = st.teacher_id AND s.status = 'done')::int AS lessons_done
FROM support_teachers st
JOIN teachers t ON t.id = st.teacher_id
JOIN offices o ON o.id = st.office_id
LEFT JOIN credentials c ON c.person_kind = 'teacher' AND c.person_id = st.teacher_id
LEFT JOIN teacher_portraits tp ON tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = st.teacher_id), st.teacher_id)
WHERE st.active AND t.deactivated_at IS NULL AND NOT t.fired AND (st.office_id = ANY (@office_ids::int[]) OR st.teacher_id = ANY (@own_ids::int[]))
ORDER BY (st.teacher_id = ANY (@own_ids::int[])) DESC, lower(coalesce(t.first_name_custom, t.first_name)), st.teacher_id;

-- The student's teachers (of their groups now) with the support teacher
-- attached to each (43.2).
-- name: OwnSupport :many
SELECT DISTINCT a.support_teacher_id, a.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name
FROM enrollments e
JOIN groups g ON g.id = e.group_id AND g.removed_at IS NULL
JOIN schedule_items si ON si.group_id = g.id AND (si.end_date IS NULL OR si.end_date >= @today::date)
JOIN support_attachments a ON a.teacher_id = ANY (si.teacher_ids)
JOIN teachers t ON t.id = a.teacher_id
WHERE e.student_client_id = @student_client_id AND (e.end_date IS NULL OR e.end_date >= @today::date)
ORDER BY first_name, last_name, a.teacher_id;

-- Planned sessions still taking requests: open, with seats, far enough
-- ahead, of a topic students choose (not one in a teacher's own words).
-- name: OpenSessions :many
SELECT s.id, s.teacher_id, s.topic_id, s.starts_at, s.ends_at, s.capacity,
       (SELECT count(*) FROM support_requests r WHERE r.session_id = s.id AND r.status <> 'cancelled')::int AS taken
FROM support_sessions s JOIN support_teachers st ON st.teacher_id = s.teacher_id
JOIN support_topics tp ON tp.id = s.topic_id AND NOT tp.written
WHERE s.teacher_id = ANY (@teacher_ids::int[]) AND s.status = 'scheduled' AND s.open
  AND s.starts_at - st.notice_hours * interval '1 hour' > sqlc.arg(now)::timestamptz
ORDER BY s.starts_at;

-- name: StudentRequests :many
SELECT r.id, r.status, r.note, r.cancelled_by, r.cancel_reason, r.rating, r.feedback, r.created_at,
       r.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS teacher_first,
       coalesce(t.last_name_custom, t.last_name)::text AS teacher_last, st.notice_hours,
       r.topic_id, tp.subject, tp.name AS topic_name,
       r.session_id, s.starts_at, s.ends_at, s.room, s.meeting_link, s.note AS session_note, s.status AS session_status,
       r.cancel_detail, b.teacher_id AS booked_by, coalesce(bt.first_name_custom, bt.first_name, '')::text AS booked_first,
       coalesce(bt.last_name_custom, bt.last_name, '')::text AS booked_last
FROM support_requests r
JOIN support_teachers st ON st.teacher_id = r.teacher_id
JOIN teachers t ON t.id = r.teacher_id
JOIN support_topics tp ON tp.id = r.topic_id
LEFT JOIN support_sessions s ON s.id = r.session_id
LEFT JOIN support_bookings b ON b.id = r.booking_id
LEFT JOIN teachers bt ON bt.id = b.teacher_id
WHERE r.student_client_id = @student_client_id
ORDER BY r.created_at DESC
LIMIT 100;

-- The student's own requests still to come: waiting, or booked into a
-- session not over yet. What teachers booked for them doesn't count.
-- name: OpenRequestCount :one
SELECT count(*)::int FROM support_requests r LEFT JOIN support_sessions s ON s.id = r.session_id
WHERE r.student_client_id = @student_client_id AND r.asked
  AND (r.status = 'waiting' OR (r.status = 'booked' AND s.ends_at > @now));

-- name: HasOpenRequest :one
SELECT EXISTS (
    SELECT 1 FROM support_requests r LEFT JOIN support_sessions s ON s.id = r.session_id
    WHERE r.student_client_id = @student_client_id AND r.teacher_id = @teacher_id AND r.topic_id = @topic_id
      AND (r.status = 'waiting' OR (r.status = 'booked' AND s.ends_at > @now))
)::bool;

-- A session the student could join now for this teacher and topic.
-- name: JoinableSessions :many
SELECT s.id, s.starts_at, s.ends_at, s.capacity,
       (SELECT count(*) FROM support_requests r WHERE r.session_id = s.id AND r.status <> 'cancelled')::int AS taken
FROM support_sessions s
WHERE s.teacher_id = @teacher_id AND s.topic_id = @topic_id AND s.status = 'scheduled' AND s.open
  AND s.starts_at > @after
ORDER BY s.starts_at
FOR UPDATE OF s;

-- The student is booked into another session at that time.
-- name: StudentClash :one
SELECT EXISTS (
    SELECT 1 FROM support_requests r JOIN support_sessions s ON s.id = r.session_id
    WHERE r.student_client_id = @student_client_id AND r.status = 'booked' AND s.status = 'scheduled'
      AND s.starts_at < @ends_at AND s.ends_at > @starts_at AND s.id IS DISTINCT FROM @session_id
)::bool;

-- name: InsertRequest :one
INSERT INTO support_requests (student_client_id, teacher_id, topic_id, note, session_id, status)
VALUES (@student_client_id, @teacher_id, @topic_id, @note, @session_id, @status)
RETURNING id;

-- A request's teacher and session, before anything is locked.
-- name: RequestPlace :one
SELECT student_client_id, teacher_id, session_id FROM support_requests WHERE id = @id;

-- name: GetRequest :one
SELECT r.id, r.student_client_id, r.teacher_id, r.topic_id, r.status, r.session_id, r.rating, r.note, r.booking_id, r.asked,
       tp.name AS topic_name, st.notice_hours, st.office_id,
       s.starts_at, s.ends_at, s.status AS session_status
FROM support_requests r
JOIN support_topics tp ON tp.id = r.topic_id
JOIN support_teachers st ON st.teacher_id = r.teacher_id
LEFT JOIN support_sessions s ON s.id = r.session_id
WHERE r.id = @id
FOR UPDATE OF r;

-- name: CancelRequest :exec
UPDATE support_requests SET status = 'cancelled', cancelled_by = @cancelled_by, cancel_reason = @cancel_reason,
       cancel_detail = @cancel_detail, updated_at = now()
WHERE id = @id;

-- name: RateRequest :exec
UPDATE support_requests SET rating = @rating, feedback = @feedback, rated_at = now(), updated_at = now() WHERE id = @id;

-- name: SetRequestStatus :exec
UPDATE support_requests SET status = @status, updated_at = now() WHERE id = @id;

-- Support teachers ----------------------------------------------------------------

-- name: UpdateOwnProfile :exec
UPDATE support_teachers SET headline = @headline, bio = @bio, languages = @languages, room = @room,
       meeting_link = @meeting_link, updated_at = now()
WHERE teacher_id = @teacher_id;

-- name: WaitingFor :many
SELECT r.id, r.student_client_id, coalesce(st.first_name_custom, st.first_name)::text AS first_name,
       coalesce(st.last_name_custom, st.last_name)::text AS last_name, r.topic_id, r.note, r.created_at
FROM support_requests r JOIN students st ON st.client_id = r.student_client_id
WHERE r.teacher_id = @teacher_id AND r.status = 'waiting'
ORDER BY r.created_at;

-- name: SessionsOf :many
SELECT s.id, s.teacher_id, s.topic_id, s.starts_at, s.ends_at, s.capacity, s.room, s.meeting_link, s.note,
       s.open, s.status, s.cancel_reason
FROM support_sessions s
WHERE s.teacher_id = @teacher_id AND (s.status = 'scheduled' OR s.starts_at >= @since)
ORDER BY (s.status = 'scheduled') DESC, CASE WHEN s.status = 'scheduled' THEN s.starts_at END, s.starts_at DESC
LIMIT 300;

-- name: SessionPeople :many
SELECT r.id, r.session_id, r.student_client_id, coalesce(st.first_name_custom, st.first_name)::text AS first_name,
       coalesce(st.last_name_custom, st.last_name)::text AS last_name, r.status, r.note, r.cancelled_by, r.booking_id
FROM support_requests r JOIN students st ON st.client_id = r.student_client_id
WHERE r.session_id = ANY (@session_ids::uuid[])
ORDER BY r.created_at;

-- name: ReviewsOf :many
SELECT r.rating::int AS rating, r.feedback, r.rated_at, tp.name AS topic_name,
       coalesce(st.first_name_custom, st.first_name)::text AS first_name,
       coalesce(st.last_name_custom, st.last_name)::text AS last_name
FROM support_requests r
JOIN support_topics tp ON tp.id = r.topic_id
JOIN students st ON st.client_id = r.student_client_id
WHERE r.teacher_id = @teacher_id AND r.rating IS NOT NULL
ORDER BY r.rated_at DESC;

-- name: TeacherClash :one
SELECT EXISTS (
    SELECT 1 FROM support_sessions s
    WHERE s.teacher_id = @teacher_id AND s.status = 'scheduled' AND s.starts_at < @ends_at AND s.ends_at > @starts_at
      AND s.id IS DISTINCT FROM @session_id
)::bool;

-- name: InsertSession :one
INSERT INTO support_sessions (teacher_id, topic_id, starts_at, ends_at, capacity, room, meeting_link, note, open, booked)
VALUES (@teacher_id, @topic_id, @starts_at, @ends_at, @capacity, @room, @meeting_link, @note, @open, @booked)
RETURNING id;

-- The requests waiting for a session's teacher and topic, oldest first, of
-- students who aren't in it.
-- name: WaitingForTopic :many
SELECT r.id, r.student_client_id FROM support_requests r
WHERE r.teacher_id = @teacher_id AND r.topic_id = @topic_id AND r.status = 'waiting'
  AND NOT EXISTS (SELECT 1 FROM support_requests o WHERE o.session_id = @session_id AND o.student_client_id = r.student_client_id AND o.status <> 'cancelled')
ORDER BY r.created_at
FOR UPDATE;

-- A waiting request joins a session; a booking it was once in has no part in
-- it any more.
-- name: BookRequest :exec
UPDATE support_requests SET status = 'booked', session_id = @session_id, booking_id = NULL, cancel_detail = NULL, updated_at = now() WHERE id = @id;

-- name: GetSession :one
SELECT s.id, s.teacher_id, s.topic_id, s.starts_at, s.ends_at, s.capacity, s.room, s.meeting_link, s.note,
       s.open, s.status, s.booked, tp.name AS topic_name, st.office_id
FROM support_sessions s
JOIN support_topics tp ON tp.id = s.topic_id
JOIN support_teachers st ON st.teacher_id = s.teacher_id
WHERE s.id = @id
FOR UPDATE OF s;

-- name: SessionTeacher :one
SELECT teacher_id FROM support_sessions WHERE id = @id;

-- name: SessionTaken :one
SELECT count(*)::int FROM support_requests WHERE session_id = @session_id AND status <> 'cancelled';

-- name: UpdateSession :exec
UPDATE support_sessions SET capacity = @capacity, room = @room, meeting_link = @meeting_link, note = @note,
       open = @open, updated_at = now()
WHERE id = @id;

-- name: SetSessionStatus :exec
UPDATE support_sessions SET status = @status, cancel_reason = @cancel_reason, open = false, updated_at = now()
WHERE id = @id;

-- name: BookedIn :many
SELECT id, student_client_id, teacher_id, topic_id, booking_id, asked FROM support_requests
WHERE session_id = @session_id AND status = 'booked'
FOR UPDATE;

-- name: FinishBooked :exec
UPDATE support_requests SET status = 'done', updated_at = now() WHERE session_id = @session_id AND status = 'booked';

-- A place becomes a request that waits for the topic the student asked for.
-- (A booking keeps it, unless told to let go: its teacher may choose another
-- time first.)
-- name: BackToWaiting :exec
UPDATE support_requests SET status = 'waiting', session_id = NULL, topic_id = coalesce(asked_topic_id, topic_id), asked_topic_id = NULL,
       booking_id = CASE WHEN @let_go::bool THEN NULL ELSE booking_id END, cancelled_by = NULL, cancel_reason = '', cancel_detail = NULL, updated_at = now()
WHERE id = @id;

-- Whether the student's request can wait again for what they asked: they made
-- it, have nothing else open for that topic with that support teacher (a
-- waiting request, or a place to come), and that teacher gives the subject.
-- name: CanWait :one
SELECT (r.asked AND (st.subjects = '{}' OR tp.subject = ANY (st.subjects)) AND NOT EXISTS (
    SELECT 1 FROM support_requests o LEFT JOIN support_sessions s ON s.id = o.session_id
    WHERE o.id <> r.id AND o.student_client_id = r.student_client_id AND o.teacher_id = r.teacher_id AND o.topic_id = tp.id
      AND (o.status = 'waiting' OR (o.status = 'booked' AND s.status = 'scheduled' AND s.ends_at > sqlc.arg(now)::timestamptz))
))::bool
FROM support_requests r
JOIN support_topics tp ON tp.id = coalesce(r.asked_topic_id, r.topic_id)
JOIN support_teachers st ON st.teacher_id = r.teacher_id
WHERE r.id = @id;

-- name: DeleteRequest :exec
DELETE FROM support_requests WHERE id = @id;

-- Admins --------------------------------------------------------------------------

-- name: AdminTeachers :many
SELECT st.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name, coalesce(c.photo_id, tp.photo_id, '')::text AS photo_id,
       (tp.photo_id IS NOT NULL)::bool AS has_portrait,
       st.office_id, o.name AS office_name, st.subjects, st.headline, st.active,
       (t.deactivated_at IS NULL AND NOT t.fired)::bool AS employed,
       (t.source = 'office')::bool AS made_here,
       ((st.ended_at IS NOT NULL AND NOT st.active) OR (t.source = 'office' AND t.deactivated_at IS NOT NULL))::bool AS ended,
       (SELECT count(*) FROM support_requests r WHERE r.teacher_id = st.teacher_id AND r.status = 'waiting')::int AS waiting,
       (SELECT count(*) FROM support_sessions s WHERE s.teacher_id = st.teacher_id AND s.status = 'scheduled')::int AS planned,
       (SELECT count(*) FROM support_sessions s WHERE s.teacher_id = st.teacher_id AND s.status = 'done')::int AS done,
       (SELECT count(r.rating) FROM support_requests r WHERE r.teacher_id = st.teacher_id)::int AS ratings,
       (SELECT coalesce(avg(r.rating), 0) FROM support_requests r WHERE r.teacher_id = st.teacher_id)::float8 AS average
FROM support_teachers st
JOIN teachers t ON t.id = st.teacher_id
JOIN offices o ON o.id = st.office_id
LEFT JOIN credentials c ON c.person_kind = 'teacher' AND c.person_id = st.teacher_id
LEFT JOIN teacher_portraits tp ON tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = st.teacher_id), st.teacher_id)
WHERE st.office_id > 0 -- not the demo's (internal/demo), here and below
  AND (@all_offices::bool OR st.office_id = ANY (@office_ids::int[]))
ORDER BY o.name, lower(coalesce(t.first_name_custom, t.first_name)), st.teacher_id;

-- HolliHop's teachers who could become support teachers: working, not one
-- already, with the branches of the groups they teach now. A branch admin
-- sees those who teach in their branches and those who teach no group. (The
-- accounts the office made are support teachers already.)
-- name: Candidates :many
WITH taught AS (
    SELECT DISTINCT unnest(si.teacher_ids) AS teacher_id, g.office_id
    FROM schedule_items si JOIN groups g ON g.id = si.group_id AND g.removed_at IS NULL
    WHERE (si.end_date IS NULL OR si.end_date >= @today::date) AND g.office_id IS NOT NULL
)
SELECT t.id, coalesce(t.first_name_custom, t.first_name)::text AS first_name,
       coalesce(t.last_name_custom, t.last_name)::text AS last_name,
       coalesce(array_agg(DISTINCT tg.office_id) FILTER (WHERE tg.office_id IS NOT NULL), '{}')::int[] AS office_ids
FROM teachers t
LEFT JOIN taught tg ON tg.teacher_id = t.id
WHERE t.deactivated_at IS NULL AND NOT t.fired AND t.source = 'hollihop' AND t.id > 0
  AND NOT EXISTS (SELECT 1 FROM support_teachers st WHERE st.teacher_id = t.id)
  AND (@query::text = '' OR (coalesce(t.first_name_custom, t.first_name) || ' ' || coalesce(t.last_name_custom, t.last_name)) ILIKE '%' || @query::text || '%'
       OR (coalesce(t.last_name_custom, t.last_name) || ' ' || coalesce(t.first_name_custom, t.first_name)) ILIKE '%' || @query::text || '%')
GROUP BY t.id
HAVING @all_offices::bool OR bool_or(tg.office_id = ANY (@office_ids::int[])) OR count(tg.office_id) = 0
ORDER BY lower(coalesce(t.first_name_custom, t.first_name)), t.id
LIMIT 50;

-- name: CandidateOffices :many
SELECT DISTINCT g.office_id::int AS office_id
FROM schedule_items si JOIN groups g ON g.id = si.group_id AND g.removed_at IS NULL
WHERE @teacher_id::int = ANY (si.teacher_ids) AND (si.end_date IS NULL OR si.end_date >= @today::date) AND g.office_id IS NOT NULL;

-- name: TeacherState :one
SELECT (deactivated_at IS NULL AND NOT fired)::bool AS employed FROM teachers WHERE id = @id AND source = 'hollihop';

-- name: Offices :many
SELECT id, name FROM offices WHERE id > 0 AND (@all_offices::bool OR id = ANY (@office_ids::int[])) ORDER BY name;

-- name: InsertSupportTeacher :exec
INSERT INTO support_teachers (teacher_id, office_id, headline, bio, subjects, languages, room, meeting_link, notice_hours, active, added_by)
VALUES (@teacher_id, @office_id, @headline, @bio, @subjects, @languages, @room, @meeting_link, @notice_hours, @active, @added_by);

-- Who wrote an account's name and number may speak for these branches.
-- name: Vouch :exec
UPDATE support_teachers SET vouched_type = @member_type, vouched_id = @member_id, vouched_all = @every, vouched_offices = @office_ids::int[]
WHERE teacher_id = @teacher_id;

-- name: UpdateSupportTeacher :exec
UPDATE support_teachers SET office_id = @office_id, headline = @headline, bio = @bio, subjects = @subjects,
       languages = @languages, room = @room, meeting_link = @meeting_link, notice_hours = @notice_hours,
       active = @active, updated_at = now()
WHERE teacher_id = @teacher_id;

-- name: SupportTeacherUsed :one
SELECT (EXISTS (SELECT 1 FROM support_requests r WHERE r.teacher_id = @teacher_id::int)
     OR EXISTS (SELECT 1 FROM support_sessions s WHERE s.teacher_id = @teacher_id::int))::bool;

-- name: DeleteSupportTeacher :exec
DELETE FROM support_teachers WHERE teacher_id = @teacher_id;

-- name: AllTopics :many
SELECT t.id, t.subject, t.name, t.description, t.minutes, t.capacity, t.position, t.active, t.written,
       (SELECT count(*) FROM support_requests r WHERE r.topic_id = t.id)::int AS requests
FROM support_topics t
ORDER BY t.subject, t.position, lower(t.name);

-- name: InsertTopic :one
INSERT INTO support_topics (subject, name, description, minutes, capacity, position, active)
VALUES (@subject, @name, @description, @minutes, @capacity, @position, @active)
RETURNING id;

-- name: UpdateTopic :execrows
UPDATE support_topics SET subject = @subject, name = @name, description = @description, minutes = @minutes,
       capacity = @capacity, position = @position, active = @active
WHERE id = @id;

-- name: AdminSessions :many
SELECT s.id, s.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS teacher_first,
       coalesce(t.last_name_custom, t.last_name)::text AS teacher_last, st.office_id, o.name AS office_name,
       s.topic_id, tp.subject, tp.name AS topic_name, s.starts_at, s.ends_at, s.capacity, s.room, s.meeting_link,
       s.note, s.open, s.status, s.cancel_reason
FROM support_sessions s
JOIN support_teachers st ON st.teacher_id = s.teacher_id
JOIN teachers t ON t.id = s.teacher_id
JOIN offices o ON o.id = st.office_id
JOIN support_topics tp ON tp.id = s.topic_id
WHERE st.office_id > 0 AND (@all_offices::bool OR st.office_id = ANY (@office_ids::int[]))
  AND s.starts_at >= @since AND s.starts_at < @until
  AND (@teacher_id::int = 0 OR s.teacher_id = @teacher_id::int)
ORDER BY s.starts_at
LIMIT 500;

-- name: AdminWaiting :many
SELECT r.id, r.teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS teacher_first,
       coalesce(t.last_name_custom, t.last_name)::text AS teacher_last, st.office_id,
       r.student_client_id, coalesce(s.first_name_custom, s.first_name)::text AS first_name,
       coalesce(s.last_name_custom, s.last_name)::text AS last_name,
       r.topic_id, tp.subject, tp.name AS topic_name, r.note, r.created_at
FROM support_requests r
JOIN support_teachers st ON st.teacher_id = r.teacher_id
JOIN teachers t ON t.id = r.teacher_id
JOIN students s ON s.client_id = r.student_client_id
JOIN support_topics tp ON tp.id = r.topic_id
WHERE r.status = 'waiting' AND st.office_id > 0 AND (@all_offices::bool OR st.office_id = ANY (@office_ids::int[]))
  AND (@teacher_id::int = 0 OR r.teacher_id = @teacher_id::int)
ORDER BY r.created_at
LIMIT 500;

-- Accounts the office makes, switching off and on (36.6) --------------------------

-- name: Log :exec
INSERT INTO support_log (teacher_id, by_name, action, detail) VALUES (@teacher_id, @by_name, @action, @detail);

-- name: LogOf :many
SELECT at, by_name, action, detail FROM support_log WHERE teacher_id = @teacher_id ORDER BY at DESC, id DESC LIMIT 200;

-- What switching off would take away.
-- name: OpenWork :one
SELECT (SELECT count(*) FROM support_sessions s WHERE s.teacher_id = @teacher_id::int AND s.status = 'scheduled' AND s.starts_at > sqlc.arg(now)::timestamptz)::int AS sessions,
       (SELECT count(*) FROM support_requests r WHERE r.teacher_id = @teacher_id::int AND r.status = 'waiting')::int AS waiting,
       (SELECT count(*) FROM support_attachments a WHERE a.support_teacher_id = @teacher_id::int)::int AS teachers;

-- name: ScheduledIDs :many
SELECT id FROM support_sessions WHERE teacher_id = @teacher_id AND status = 'scheduled' ORDER BY starts_at;

-- name: WaitingRequests :many
SELECT r.id, r.student_client_id, tp.name AS topic_name
FROM support_requests r JOIN support_topics tp ON tp.id = r.topic_id
WHERE r.teacher_id = @teacher_id AND r.status = 'waiting'
ORDER BY r.created_at
FOR UPDATE OF r;

-- name: DetachAll :many
DELETE FROM support_attachments a USING teachers t
WHERE a.support_teacher_id = @teacher_id AND t.id = a.teacher_id
RETURNING (t.first_name || ' ' || t.last_name)::text AS name;

-- name: EndRole :exec
UPDATE support_teachers SET active = false, ended_at = now(), ended_by = @ended_by, updated_at = now() WHERE teacher_id = @teacher_id;

-- name: BeginRole :exec
UPDATE support_teachers SET active = true, ended_at = NULL, ended_by = NULL, updated_at = now() WHERE teacher_id = @teacher_id;

-- A student is one the admin may see: theirs in HolliHop, or in a group of
-- their branches.
-- name: StudentInOffices :one
SELECT EXISTS (
    SELECT 1 FROM students s WHERE s.client_id = @student_client_id
      AND (s.office_ids && @office_ids::int[] OR EXISTS (
          SELECT 1 FROM enrollments e JOIN groups g ON g.id = e.group_id
          WHERE e.student_client_id = s.client_id AND g.office_id = ANY (@office_ids::int[])))
)::bool;

-- The office's accounts of the admin's branches whose number a HolliHop
-- person has too, those to decide first.
-- name: SamePhone :many
SELECT j.id, j.account_id, a.first_name AS account_first, a.last_name AS account_last, a.phone_raw,
       (a.deactivated_at IS NOT NULL)::bool AS switched_off, st.office_id, o.name AS office_name,
       j.person_kind, j.person_id, coalesce(t.first_name, s.first_name, '')::text AS first_name,
       coalesce(t.last_name, s.last_name, '')::text AS last_name, j.reason, j.found_at, j.left_by, j.left_at
FROM support_joins j
JOIN teachers a ON a.id = j.account_id
JOIN support_teachers st ON st.teacher_id = j.account_id
JOIN offices o ON o.id = st.office_id
LEFT JOIN teachers t ON j.person_kind = 'teacher' AND t.id = j.person_id
LEFT JOIN students s ON j.person_kind = 'student' AND s.client_id = j.person_id
WHERE j.resolved_at IS NULL AND (@all_offices::bool OR st.office_id = ANY (@office_ids::int[]))
ORDER BY (j.left_at IS NOT NULL), j.found_at, j.id;

-- name: SamePhonePair :one
SELECT j.id, j.account_id, j.person_kind, j.person_id, j.reason, st.office_id
FROM support_joins j JOIN support_teachers st ON st.teacher_id = j.account_id
WHERE j.id = @id AND j.resolved_at IS NULL;

-- name: LeaveApart :execrows
UPDATE support_joins SET left_by = @left_by, left_at = now() WHERE id = @id AND resolved_at IS NULL AND left_at IS NULL;

-- The account's number was corrected: nothing to decide any more.
-- name: SettlePairsOf :exec
UPDATE support_joins SET resolved_at = now() WHERE account_id = @account_id AND resolved_at IS NULL;

-- Teachers' bookings (36.7) ----------------------------------------------------------

-- The support teacher attached to a teacher.
-- name: AttachedTo :one
SELECT support_teacher_id FROM support_attachments WHERE teacher_id = @teacher_id;

-- Every attachment of a support teacher who works and is on (as the homework
-- checks are laid out: internal/homework).
-- name: LiveAttachments :many
SELECT a.teacher_id, a.support_teacher_id
FROM support_attachments a
JOIN support_teachers st ON st.teacher_id = a.support_teacher_id AND st.active
JOIN teachers t ON t.id = a.support_teacher_id AND t.deactivated_at IS NULL AND NOT t.fired;

-- The students of a teacher's groups now, a row for each group.
-- name: OwnStudents :many
SELECT DISTINCT e.student_client_id, g.id AS group_id, g.name AS group_name,
       coalesce(st.first_name_custom, st.first_name)::text AS first_name, coalesce(st.last_name_custom, st.last_name)::text AS last_name, c.photo_id
FROM enrollments e
JOIN groups g ON g.id = e.group_id AND g.removed_at IS NULL
JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
LEFT JOIN credentials c ON c.person_kind = 'student' AND c.person_id = e.student_client_id
WHERE (e.end_date IS NULL OR e.end_date >= @today::date)
  AND EXISTS (SELECT 1 FROM schedule_items s WHERE s.group_id = g.id AND @teacher_id::int = ANY (s.teacher_ids)
                AND (s.end_date IS NULL OR s.end_date >= @today::date))
ORDER BY first_name, last_name, e.student_client_id, g.id;

-- name: Names :many
SELECT client_id, coalesce(first_name_custom, first_name)::text AS first_name, coalesce(last_name_custom, last_name)::text AS last_name
FROM students WHERE client_id = ANY (@ids::int[]);

-- One at a time per student, so nobody is booked twice for one hour.
-- name: LockStudent :exec
SELECT pg_advisory_xact_lock(@space::int, @student_client_id::int);

-- name: EnrollmentsOf :many
SELECT e.student_client_id, e.group_id, e.begin_date, e.end_date, e.weekdays
FROM enrollments e JOIN groups g ON g.id = e.group_id AND g.removed_at IS NULL
WHERE e.student_client_id = ANY (@student_ids::int[]) AND (e.end_date IS NULL OR e.end_date >= @since::date);

-- name: GroupsTaughtBy :many
SELECT DISTINCT s.group_id FROM schedule_items s JOIN groups g ON g.id = s.group_id AND g.removed_at IS NULL
WHERE s.teacher_ids && @teacher_ids::int[] AND (s.end_date IS NULL OR s.end_date >= @since::date);

-- The lessons of groups between two days, a row for each period: the lesson
-- days HolliHop listed (moved and cancelled ones as they are), and after the
-- last of those the weekly schedule.
-- name: LessonPeriods :many
WITH known AS (
    SELECT coalesce(max(date), '-infinity'::date) AS upto FROM lesson_days WHERE group_id > 0
), periods AS (
    SELECT d.group_id, d.date, unnest(d.schedule_item_ids) AS item_id FROM lesson_days d
    WHERE d.group_id = ANY (@group_ids::int[]) AND d.date BETWEEN @since::date AND @until::date
    UNION
    SELECT s.group_id, x.day::date, s.id
    FROM schedule_items s CROSS JOIN known CROSS JOIN generate_series(@since::date, @until::date, interval '1 day') AS x(day)
    WHERE s.group_id = ANY (@group_ids::int[]) AND x.day::date > known.upto
      AND s.weekdays & (1 << (extract(isodow FROM x.day)::int - 1)) <> 0
      AND (s.begin_date IS NULL OR s.begin_date <= x.day::date) AND (s.end_date IS NULL OR s.end_date >= x.day::date)
)
SELECT p.group_id, p.date::date AS day, g.name AS group_name, g.learning_type, coalesce(o.name, '')::text AS office,
       s.begin_time, s.end_time, s.weekdays, s.teacher_ids
FROM periods p
JOIN schedule_items s ON s.id = p.item_id AND s.group_id = p.group_id
JOIN groups g ON g.id = p.group_id AND g.removed_at IS NULL
LEFT JOIN offices o ON o.id = g.office_id
ORDER BY p.group_id, p.date, s.begin_time;

-- name: SessionsBetween :many
SELECT s.id, s.teacher_id, s.starts_at, s.ends_at, tp.name AS topic_name
FROM support_sessions s JOIN support_topics tp ON tp.id = s.topic_id
WHERE s.teacher_id = ANY (@teacher_ids::int[]) AND s.status = 'scheduled' AND s.starts_at < @until AND s.ends_at > @since;

-- name: StudentSessionsBetween :many
SELECT r.student_client_id, s.id, s.starts_at, s.ends_at, tp.name AS topic_name
FROM support_requests r JOIN support_sessions s ON s.id = r.session_id JOIN support_topics tp ON tp.id = s.topic_id
WHERE r.student_client_id = ANY (@student_ids::int[]) AND r.status = 'booked' AND s.status = 'scheduled'
  AND s.starts_at < @until AND s.ends_at > @since;

-- The topics a teacher booked last.
-- name: RecentTopics :many
SELECT tp.id, tp.subject, tp.name, tp.description, tp.minutes, tp.capacity
FROM support_topics tp
JOIN (SELECT s.topic_id, max(b.created_at) AS at FROM support_bookings b JOIN support_sessions s ON s.id = b.session_id
      WHERE b.teacher_id = @teacher_id GROUP BY s.topic_id) l ON l.topic_id = tp.id
WHERE tp.active OR tp.written
ORDER BY l.at DESC LIMIT 20;

-- A topic in a teacher's own words, once a name.
-- name: WriteTopic :exec
INSERT INTO support_topics (subject, name, minutes, capacity, active, written)
VALUES (@subject, @name, @minutes, @capacity, false, true)
ON CONFLICT (subject, lower(name)) WHERE written DO NOTHING;

-- The office's topic of a name first.
-- name: TopicByName :one
SELECT id, subject, name, description, minutes, capacity, active, written FROM support_topics
WHERE subject = @subject AND lower(name) = lower(@name) AND (active OR written)
ORDER BY written LIMIT 1;

-- The planned sessions of a support teacher a teacher may join.
-- name: SessionsToJoin :many
SELECT s.id, s.topic_id, tp.subject, tp.name AS topic_name, s.starts_at, s.ends_at, s.capacity, s.room,
       (SELECT count(*) FROM support_requests r WHERE r.session_id = s.id AND r.status <> 'cancelled')::int AS taken
FROM support_sessions s JOIN support_topics tp ON tp.id = s.topic_id
WHERE s.teacher_id = @teacher_id AND s.status = 'scheduled' AND s.open AND s.starts_at > @after AND s.starts_at < @until
ORDER BY s.starts_at;

-- name: InsertBooking :one
INSERT INTO support_bookings (key, teacher_id, session_id, only_mine, maybe_known, note)
VALUES (@key, @teacher_id, @session_id, @only_mine, @maybe_known::text[], @note)
RETURNING id;

-- name: BookingByKey :one
SELECT id FROM support_bookings WHERE teacher_id = @teacher_id AND key = @key;

-- A booking's session and support teacher, before anything is locked.
-- name: BookingPlace :one
SELECT b.teacher_id, b.session_id, s.teacher_id AS support_teacher_id
FROM support_bookings b JOIN support_sessions s ON s.id = b.session_id WHERE b.id = @id;

-- name: LockBooking :one
SELECT * FROM support_bookings WHERE id = @id FOR UPDATE;

-- name: MoveBooking :exec
UPDATE support_bookings SET session_id = @session_id, cancelled_at = NULL,
       cancelled_by = NULL, cancel_reason = '', updated_at = now()
WHERE id = @id;

-- name: NoteBooking :exec
UPDATE support_bookings SET note = @note, updated_at = now() WHERE id = @id;

-- name: CancelBooking :exec
UPDATE support_bookings SET cancelled_at = now(), cancelled_by = @cancelled_by, cancel_reason = @cancel_reason, updated_at = now()
WHERE id = @id AND cancelled_at IS NULL;

-- The bookings in sessions, the first made first.
-- name: BookingsIn :many
SELECT b.id, b.session_id, b.teacher_id, b.note, b.maybe_known, b.cancelled_at, b.cancelled_by,
       coalesce(t.first_name_custom, t.first_name)::text AS first_name, coalesce(t.last_name_custom, t.last_name)::text AS last_name
FROM support_bookings b JOIN teachers t ON t.id = b.teacher_id
WHERE b.session_id = ANY (@session_ids::uuid[])
ORDER BY b.created_at, b.id;

-- name: BookingStudents :many
SELECT r.id, r.booking_id, r.student_client_id, r.status, r.asked, r.cancelled_by, r.cancel_reason, r.cancel_detail,
       coalesce(st.first_name_custom, st.first_name)::text AS first_name, coalesce(st.last_name_custom, st.last_name)::text AS last_name
FROM support_requests r JOIN students st ON st.client_id = r.student_client_id
WHERE r.booking_id = ANY (@booking_ids::uuid[])
ORDER BY first_name, last_name, r.created_at;

-- Puts a student's place of a booking into a session (back in, when it was
-- cancelled with its session). A request of their own remembers its topic.
-- name: PlaceRequest :exec
UPDATE support_requests SET status = 'booked', session_id = @session_id, booking_id = @booking_id, teacher_id = @teacher_id, topic_id = @topic_id,
       asked_topic_id = CASE WHEN asked AND coalesce(asked_topic_id, topic_id) <> @topic_id THEN coalesce(asked_topic_id, topic_id) END,
       cancelled_by = NULL, cancel_reason = '', cancel_detail = NULL, updated_at = now()
WHERE id = @id;

-- name: InsertBooked :exec
INSERT INTO support_requests (student_client_id, teacher_id, topic_id, session_id, status, booking_id, asked)
VALUES (@student_client_id, @teacher_id, @topic_id, @session_id, 'booked', @booking_id, false);

-- The student's own request that waits for this teacher and topic.
-- name: WaitingRequestOf :one
SELECT id FROM support_requests
WHERE student_client_id = @student_client_id AND teacher_id = @teacher_id AND topic_id = @topic_id AND status = 'waiting' FOR UPDATE;

-- name: MoveSession :exec
UPDATE support_sessions SET topic_id = @topic_id, starts_at = @starts_at, ends_at = @ends_at, capacity = @capacity, open = @open, updated_at = now()
WHERE id = @id;

-- name: SetCapacity :exec
UPDATE support_sessions SET capacity = @capacity, updated_at = now() WHERE id = @id;

-- name: SetOpen :exec
UPDATE support_sessions SET open = @open, updated_at = now() WHERE id = @id;

-- name: SetOnlyMine :exec
UPDATE support_bookings SET only_mine = @only_mine, updated_at = now() WHERE id = @id;

-- The lessons students may have then that the teacher saw (more: beside those
-- they saw before).
-- name: SetMaybeKnown :exec
UPDATE support_bookings SET maybe_known = CASE WHEN @more::bool THEN maybe_known ELSE '{}' END || @known::text[] WHERE id = @id;

-- A session that moved is reminded of again.
-- name: ForgetReminders :exec
UPDATE notifications SET dedup_key = NULL WHERE dedup_key LIKE 'support-soon:' || @session_id::text || ':%';

-- name: BookedLeft :one
SELECT count(*) FILTER (WHERE booking_id = @booking_id)::int AS mine, count(*)::int AS everybody
FROM support_requests WHERE session_id = @session_id AND status = 'booked';

-- One booking (id), or a teacher's: those to come, by time (booked, or
-- cancelled by the support teacher or the office and to be booked again), or
-- the others, the latest first. total counts them without the page.
-- name: BookingsOf :many
WITH mine AS (
    SELECT b.*, (s.ends_at > sqlc.arg(now)::timestamptz AND (
            (b.cancelled_at IS NULL AND s.status = 'scheduled')
            OR ((b.cancelled_by IN ('support_teacher', 'office') OR (b.cancelled_at IS NULL AND s.status = 'cancelled'))
                AND EXISTS (SELECT 1 FROM support_requests r WHERE r.booking_id = b.id AND (r.status = 'waiting' OR r.cancel_detail = 'session')))
        ))::bool AS coming
    FROM support_bookings b JOIN support_sessions s ON s.id = b.session_id
    WHERE b.teacher_id = @teacher_id OR b.id = @id
)
SELECT b.id, b.teacher_id, b.session_id, b.note, (b.only_mine AND NOT s.open)::bool AS only_mine, b.cancelled_at, b.cancelled_by, b.cancel_reason, b.created_at,
       s.teacher_id AS support_teacher_id, coalesce(t.first_name_custom, t.first_name)::text AS support_first,
       coalesce(t.last_name_custom, t.last_name)::text AS support_last, s.topic_id, tp.subject, tp.name AS topic_name,
       s.starts_at, s.ends_at, s.room, s.meeting_link, s.note AS session_note, s.status AS session_status, s.cancel_reason AS session_reason, s.booked,
       (SELECT count(*) FROM support_requests r WHERE r.session_id = s.id AND r.status <> 'cancelled' AND r.booking_id IS DISTINCT FROM b.id)::int AS others,
       (count(*) OVER ())::int AS total
FROM mine b
JOIN support_sessions s ON s.id = b.session_id
JOIN support_topics tp ON tp.id = s.topic_id
JOIN teachers t ON t.id = s.teacher_id
WHERE b.id = @id OR b.coming = @coming::bool
ORDER BY CASE WHEN b.coming THEN s.starts_at END, s.starts_at DESC, b.created_at, b.id
LIMIT sqlc.arg(page)::int OFFSET sqlc.arg(skip)::int;

-- The planned sessions still to come that teachers booked: looked at again
-- for what has changed since (hours, lessons, the support teacher).
-- name: BookedAhead :many
SELECT DISTINCT s.id, s.teacher_id, s.starts_at, s.ends_at, tp.name AS topic_name
FROM support_sessions s JOIN support_topics tp ON tp.id = s.topic_id
JOIN support_bookings b ON b.session_id = s.id AND b.cancelled_at IS NULL
WHERE s.status = 'scheduled' AND s.starts_at > sqlc.arg(now)::timestamptz
ORDER BY s.starts_at, s.id
LIMIT 2000;

-- Whether support teachers work and are on, and whom they serve.
-- name: SupportStates :many
SELECT st.teacher_id, (st.active AND t.deactivated_at IS NULL AND NOT t.fired)::bool AS working,
       coalesce(t.first_name_custom, t.first_name)::text AS first_name, coalesce(t.last_name_custom, t.last_name)::text AS last_name
FROM support_teachers st JOIN teachers t ON t.id = st.teacher_id
WHERE st.teacher_id = ANY (@teacher_ids::int[]);

-- name: AttachmentsOf :many
SELECT teacher_id, support_teacher_id FROM support_attachments WHERE teacher_id = ANY (@teacher_ids::int[]);
