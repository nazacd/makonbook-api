-- Push notifications (spec 39).

-- Devices ---------------------------------------------------------------------------

-- A phone notifies for what it shows: when a person registers it, the same
-- token under any other session (another account, a parent's child) goes.
-- name: DropTokenElsewhere :exec
DELETE FROM push_devices WHERE token = @token AND auth_session_id IS DISTINCT FROM @auth_session_id::bigint;

-- name: UpsertPersonDevice :exec
INSERT INTO push_devices (token, auth_session_id, platform, lang, channels, app_version)
VALUES (@token, @auth_session_id::bigint, @platform, @lang, @channels, @app_version)
ON CONFLICT (auth_session_id) WHERE auth_session_id IS NOT NULL DO UPDATE
SET token = excluded.token, platform = excluded.platform, lang = excluded.lang, channels = excluded.channels,
    app_version = excluded.app_version, updated_at = now(), disabled_at = NULL, disabled_reason = NULL;

-- A parent's registration takes the phone from whoever was signed in on it;
-- the other children on the same phone stay.
-- name: DropTokenOfPeople :exec
DELETE FROM push_devices WHERE token = @token AND auth_session_id IS NOT NULL;

-- name: UpsertParentDevice :exec
INSERT INTO push_devices (token, parent_session_id, platform, lang, channels, app_version)
VALUES (@token, @parent_session_id::bigint, @platform, @lang, @channels, @app_version)
ON CONFLICT (parent_session_id) WHERE parent_session_id IS NOT NULL DO UPDATE
SET token = excluded.token, platform = excluded.platform, lang = excluded.lang, channels = excluded.channels,
    app_version = excluded.app_version, updated_at = now(), disabled_at = NULL, disabled_reason = NULL;

-- name: DeletePersonDevice :exec
DELETE FROM push_devices WHERE auth_session_id = @auth_session_id::bigint;

-- name: DeleteParentDevice :exec
DELETE FROM push_devices WHERE parent_session_id = @parent_session_id::bigint;

-- name: DisableDeviceOfDelivery :exec
UPDATE push_devices SET disabled_at = @at, disabled_reason = @reason
WHERE id = (SELECT o.device_id FROM push_deliveries o WHERE o.id = @delivery_id);

-- What a person switched off -------------------------------------------------------

-- name: Prefs :one
SELECT muted, quiet FROM push_prefs WHERE person_kind = @person_kind AND person_id = @person_id AND device_id = @device_id;

-- name: SavePrefs :exec
INSERT INTO push_prefs (person_kind, person_id, device_id, muted, quiet)
VALUES (@person_kind, @person_id, @device_id, @muted, @quiet)
ON CONFLICT (person_kind, person_id, device_id) DO UPDATE
SET muted = excluded.muted, quiet = excluded.quiet, updated_at = now();

-- A parent's list -------------------------------------------------------------------

-- name: ParentNotifications :many
SELECT id, kind, title, body, texts, link, created_at FROM notifications
WHERE person_kind = 'parent' AND person_id = @student_client_id AND inbox
  AND (device_id IS NULL OR device_id = @device_id::text)
ORDER BY created_at DESC, id DESC
LIMIT 100;

-- name: ParentReadUpto :one
SELECT coalesce((SELECT r.read_upto FROM parent_inbox_reads r
                 WHERE r.student_client_id = @student_client_id AND r.device_id = @device_id), 0)::bigint;

-- name: ParentUnread :one
SELECT count(*)::int FROM notifications
WHERE person_kind = 'parent' AND person_id = @student_client_id AND inbox
  AND (device_id IS NULL OR device_id = @device_id::text) AND id > @read_upto::bigint;

-- name: SetParentRead :exec
INSERT INTO parent_inbox_reads (student_client_id, device_id, read_upto)
VALUES (@student_client_id, @device_id,
        -- never further than what exists: a number from the future would hide what comes later
        least(@read_upto::bigint, (SELECT coalesce(max(n.id), 0) FROM notifications n
                                   WHERE n.person_kind = 'parent' AND n.person_id = @student_client_id)))
ON CONFLICT (student_client_id, device_id) DO UPDATE
SET read_upto = greatest(parent_inbox_reads.read_upto, excluded.read_upto);

-- Telling someone -------------------------------------------------------------------

-- One event is told once: a row whose dedup_key exists is not written again.
-- name: InsertNotification :execrows
INSERT INTO notifications (person_kind, person_id, kind, title, body, link, inbox, category, device_id, texts,
                           collapse_key, dedup_key, not_before, expires_at, assignment_id)
VALUES (@person_kind, @person_id, @kind, @title, @body, sqlc.narg('link'), @inbox, sqlc.narg('category'),
        sqlc.narg('device_id'), sqlc.narg('texts'), sqlc.narg('collapse_key'), sqlc.narg('dedup_key'),
        sqlc.narg('not_before'), sqlc.narg('expires_at'), sqlc.narg('assignment_id'))
ON CONFLICT (dedup_key) WHERE dedup_key IS NOT NULL DO NOTHING;

-- The pusher ------------------------------------------------------------------------

-- Takes rows nobody has taken: marked in the same transaction that gives them
-- their deliveries, so a pusher that dies in between leaves them untaken.
-- name: ClaimNotifications :many
UPDATE notifications n SET pushed_at = @now::timestamptz
WHERE n.id IN (
    SELECT i.id FROM notifications i
    WHERE i.pushed_at IS NULL AND (i.not_before IS NULL OR i.not_before <= @now::timestamptz)
    ORDER BY i.id
    LIMIT @batch_size
    FOR UPDATE SKIP LOCKED)
RETURNING n.id, n.person_kind, n.person_id, n.kind, n.category, n.device_id, n.created_at, n.expires_at;

-- With no sender configured nothing waits: rows are marked taken, so
-- switching push on later does not send what piled up.
-- name: SkipUnpushed :execrows
UPDATE notifications SET pushed_at = @now::timestamptz WHERE pushed_at IS NULL;

-- A delivery for each live phone of the person that has not switched the
-- category off. During the quiet hours a phone that keeps them gets it when
-- they end (quiet_until), or not at all (drop_at_night: what is only worth
-- knowing now).
-- name: FanOutPerson :execrows
INSERT INTO push_deliveries (notification_id, device_id, next_attempt_at, expires_at)
SELECT @notification_id::bigint, d.id,
       CASE WHEN sqlc.narg('quiet_until')::timestamptz IS NOT NULL AND coalesce(p.quiet, true)
            THEN sqlc.narg('quiet_until')::timestamptz ELSE @now::timestamptz END,
       @expires_at::timestamptz
FROM push_devices d
JOIN auth_sessions s ON s.id = d.auth_session_id
LEFT JOIN push_prefs p ON p.person_kind = s.person_kind AND p.person_id = s.person_id AND p.device_id = ''
WHERE s.person_kind = @person_kind AND s.person_id = @person_id
  AND s.revoked_at IS NULL AND s.expires_at > @now::timestamptz
  AND d.disabled_at IS NULL
  AND NOT (@category::text = ANY (coalesce(p.muted, '{}')))
  AND NOT (@drop_at_night::bool AND coalesce(p.quiet, true))
ON CONFLICT (notification_id, device_id) DO NOTHING;

-- The same for the phones of a child's parents (or one of them: device). A
-- phone that entered the child's code twice gets it once.
-- name: FanOutParent :execrows
INSERT INTO push_deliveries (notification_id, device_id, next_attempt_at, expires_at)
SELECT DISTINCT ON (d.token) @notification_id::bigint, d.id,
       CASE WHEN sqlc.narg('quiet_until')::timestamptz IS NOT NULL AND coalesce(p.quiet, true)
            THEN sqlc.narg('quiet_until')::timestamptz ELSE @now::timestamptz END,
       @expires_at::timestamptz
FROM push_devices d
JOIN parent_sessions s ON s.id = d.parent_session_id
LEFT JOIN push_prefs p ON p.person_kind = 'parent' AND p.person_id = s.student_client_id AND p.device_id = s.device_id
WHERE s.student_client_id = @student_client_id
  AND s.revoked_at IS NULL AND s.expires_at > @now::timestamptz
  AND (sqlc.narg('device')::text IS NULL OR s.device_id = sqlc.narg('device')::text)
  AND d.disabled_at IS NULL
  AND NOT (@category::text = ANY (coalesce(p.muted, '{}')))
  AND NOT (@drop_at_night::bool AND coalesce(p.quiet, true))
ORDER BY d.token, d.id DESC
ON CONFLICT (notification_id, device_id) DO NOTHING;

-- Takes due deliveries for one batch: they are leased (next_attempt_at pushed
-- to lease_until) so a crashed or concurrent pusher doesn't send them twice.
-- name: ClaimDeliveries :many
UPDATE push_deliveries o SET next_attempt_at = @lease_until::timestamptz, attempts = o.attempts + 1
WHERE o.id IN (
    SELECT i.id FROM push_deliveries i
    WHERE i.status = 'pending' AND i.next_attempt_at <= @due_before::timestamptz
    ORDER BY i.id
    LIMIT @batch_size
    FOR UPDATE SKIP LOCKED)
RETURNING o.id;

-- What to send for each claimed delivery. live: the session the phone was
-- registered by is still good (someone may have logged out since). unread is
-- the app icon's number: the person's unread list (a parent's: this child's,
-- on this phone).
-- name: DeliveryMessages :many
SELECT o.id, o.attempts, o.expires_at, d.token, d.lang, d.channels,
       (d.disabled_at IS NULL AND (
            (a.id IS NOT NULL AND a.revoked_at IS NULL AND a.expires_at > @now::timestamptz) OR
            (ps.id IS NOT NULL AND ps.revoked_at IS NULL AND ps.expires_at > @now::timestamptz)))::bool AS live,
       n.id AS notification_id, n.person_kind, n.person_id, n.kind, n.category, n.title, n.body, n.texts, n.link,
       n.collapse_key,
       (CASE WHEN n.person_kind = 'parent' THEN
            (SELECT count(*) FROM notifications u
             WHERE u.person_kind = 'parent' AND u.person_id = n.person_id AND u.inbox
               AND (u.device_id IS NULL OR u.device_id = ps.device_id)
               AND u.id > coalesce((SELECT r.read_upto FROM parent_inbox_reads r
                                    WHERE r.student_client_id = n.person_id AND r.device_id = ps.device_id), 0))
        ELSE
            (SELECT count(*) FROM notifications u
             WHERE u.person_kind = n.person_kind AND u.person_id = n.person_id AND u.inbox AND u.read_at IS NULL)
        END)::int AS unread
FROM push_deliveries o
JOIN push_devices d ON d.id = o.device_id
JOIN notifications n ON n.id = o.notification_id
LEFT JOIN auth_sessions a ON a.id = d.auth_session_id
LEFT JOIN parent_sessions ps ON ps.id = d.parent_session_id
WHERE o.id = ANY (@ids::bigint[])
ORDER BY o.id;

-- name: MarkSent :exec
UPDATE push_deliveries SET status = 'sent', ticket_id = @ticket_id, sent_at = @at, last_error = NULL
WHERE id = @id AND status = 'pending';

-- name: EndDelivery :exec
UPDATE push_deliveries SET status = @status, last_error = sqlc.narg('last_error'), checked_at = @at
WHERE id = @id AND status IN ('pending', 'sent');

-- name: RetryDelivery :exec
UPDATE push_deliveries SET next_attempt_at = @retry_at::timestamptz, last_error = @last_error
WHERE id = @id AND status = 'pending';

-- Sent long enough ago for Expo to have the receipt.
-- name: SentForReceipts :many
SELECT id, ticket_id FROM push_deliveries
WHERE status = 'sent' AND checked_at IS NULL AND ticket_id IS NOT NULL AND sent_at <= @sent_before::timestamptz
ORDER BY id
LIMIT @batch_size;

-- Expo keeps a receipt for a day: after that there is nothing to ask for.
-- name: GiveUpReceipts :execrows
UPDATE push_deliveries SET checked_at = @at
WHERE status = 'sent' AND checked_at IS NULL AND sent_at <= @sent_before::timestamptz;

-- name: PruneDeliveries :execrows
DELETE FROM push_deliveries WHERE created_at < @before::timestamptz;

-- What was pushed only (never in a list) has no use once it is old.
-- name: PrunePushOnly :execrows
DELETE FROM notifications WHERE NOT inbox AND created_at < @before::timestamptz;

-- Reminders: what is told on a clock (spec 39.8) -------------------------------------
-- Each reads another feature's tables and answers who to tell, leaving out
-- whoever was told already (the notification's dedup_key).

-- Work from a teacher that is open, due inside a window and not handed in:
-- homework and level checks by their finished assessment, an exam by a mock
-- test attempt finished since it opened with the sections asked (as the
-- assignments' own results count it).
-- name: AssignmentsDue :many
SELECT DISTINCT a.id, a.kind, a.title, a.due_at, g.name AS group_name, st.client_id AS student
FROM assignments a
JOIN groups g ON g.id = a.group_id
JOIN enrollments e ON e.group_id = a.group_id
JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
WHERE a.closed_at IS NULL AND a.opens_at <= @now::timestamptz
  AND a.due_at > @due_after::timestamptz AND a.due_at <= @due_before::timestamptz
  AND a.created_at <= @made_before::timestamptz
  AND (e.begin_date IS NULL OR e.begin_date <= @today::date) AND (e.end_date IS NULL OR e.end_date >= @today::date)
  AND NOT EXISTS (SELECT 1 FROM roadmap_assessments w
                  WHERE w.assignment_id = a.id AND w.student_client_id = st.client_id AND w.finished_at IS NOT NULL)
  AND NOT (a.kind = 'exam' AND EXISTS (
        SELECT 1 FROM practice_attempts p JOIN practice_tests t ON t.id = p.test_id
        WHERE t.code = a.test_code AND p.student_client_id = st.client_id
          AND p.finished_at >= a.opens_at AND p.sections @> a.sections))
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = @key_prefix::text || a.id::text || ':' || st.client_id::text)
ORDER BY a.due_at, a.id, st.client_id
LIMIT 5000;

-- Work that was scheduled for later and has opened by now.
-- name: AssignmentsOpened :many
SELECT DISTINCT a.id, a.kind, a.title, a.due_at, g.name AS group_name, st.client_id AS student
FROM assignments a
JOIN groups g ON g.id = a.group_id
JOIN enrollments e ON e.group_id = a.group_id
JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
WHERE a.closed_at IS NULL AND a.due_at > @now::timestamptz
  AND a.opens_at <= @now::timestamptz AND a.opens_at > @opened_after::timestamptz
  AND a.opens_at > a.created_at + interval '10 minutes'
  AND (e.begin_date IS NULL OR e.begin_date <= @today::date) AND (e.end_date IS NULL OR e.end_date >= @today::date)
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = 'assign-open:' || a.id::text || ':' || st.client_id::text)
ORDER BY a.due_at, a.id, st.client_id
LIMIT 5000;

-- Today's classes whose first period begins inside a window (the school's
-- clock), for each student whose days include today: once a group and day.
-- name: ClassesSoon :many
SELECT d.group_id, g.name AS group_name, st.client_id AS student,
       min(s.begin_time)::time AS begin_time,
       coalesce(string_agg(DISTINCT s.classroom, ', ') FILTER (WHERE s.classroom <> ''), '')::text AS classroom
FROM lesson_days d
JOIN groups g ON g.id = d.group_id AND g.removed_at IS NULL
JOIN schedule_items s ON s.group_id = d.group_id AND s.id = ANY (d.schedule_item_ids)
JOIN enrollments e ON e.group_id = d.group_id
JOIN students st ON st.client_id = e.student_client_id AND st.deactivated_at IS NULL
WHERE d.date = @today::date
  AND (e.begin_date IS NULL OR e.begin_date <= d.date) AND (e.end_date IS NULL OR e.end_date >= d.date)
  AND (e.weekdays = 0 OR e.weekdays & (1 << (extract(isodow FROM d.date)::int - 1)) <> 0)
  AND NOT EXISTS (SELECT 1 FROM notifications n
                  WHERE n.dedup_key = 'class:' || d.group_id::text || ':' || d.date::text || ':' || st.client_id::text)
GROUP BY d.group_id, g.name, st.client_id
HAVING min(s.begin_time) > @begins_after::time AND min(s.begin_time) <= @begins_before::time
ORDER BY d.group_id, st.client_id
LIMIT 5000;

-- Support lessons that begin inside a window, with each student booked into
-- them (the teacher is told once a lesson).
-- name: SupportSoon :many
SELECT s.id, s.starts_at, s.room, s.meeting_link, s.teacher_id, tp.name AS topic,
       trim(t.first_name || ' ' || t.last_name)::text AS teacher, r.student_client_id AS student
FROM support_sessions s
JOIN support_topics tp ON tp.id = s.topic_id
JOIN teachers t ON t.id = s.teacher_id
JOIN support_requests r ON r.session_id = s.id AND r.status = 'booked'
WHERE s.status = 'scheduled' AND s.starts_at > @starts_after::timestamptz AND s.starts_at <= @starts_before::timestamptz
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = 'support-soon:' || s.id::text || ':s' || r.student_client_id::text)
ORDER BY s.starts_at, s.id, r.student_client_id
LIMIT 2000;

-- Students whose streak (two days or more, up to yesterday) has not been
-- continued today, and who have a phone to tell. A reminder for nobody's
-- phone is not written.
-- name: StreaksAtRisk :many
SELECT d.student_client_id AS student
FROM student_days d
WHERE d.day = @yesterday::date
  AND EXISTS (SELECT 1 FROM student_days y WHERE y.student_client_id = d.student_client_id AND y.day = @day_before::date)
  AND NOT EXISTS (SELECT 1 FROM student_days z WHERE z.student_client_id = d.student_client_id AND z.day = @today::date)
  AND EXISTS (SELECT 1 FROM push_devices pd JOIN auth_sessions a ON a.id = pd.auth_session_id
              WHERE a.person_kind = 'student' AND a.person_id = d.student_client_id
                AND a.revoked_at IS NULL AND a.expires_at > @now::timestamptz AND pd.disabled_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM notifications n
                  WHERE n.dedup_key = 'streak:' || d.student_client_id::text || ':' || @today_key::text)
ORDER BY d.student_client_id
LIMIT 5000;

-- A student's days with XP up to a day, newest first: the streak's length is
-- how many of them follow each other.
-- name: StudentDaysBack :many
SELECT day FROM student_days
WHERE student_client_id = @student AND day <= @upto::date
ORDER BY day DESC
LIMIT 400;

-- Competitions that start inside a window, for every student with a phone to
-- tell (a competition is anyone's).
-- name: CompetitionsSoon :many
SELECT c.id, c.title, c.starts_at, a.person_id AS student
FROM competitions c
JOIN (SELECT DISTINCT s.person_id FROM push_devices pd JOIN auth_sessions s ON s.id = pd.auth_session_id
      WHERE s.person_kind = 'student' AND s.revoked_at IS NULL AND s.expires_at > @now::timestamptz AND pd.disabled_at IS NULL) a ON true
WHERE c.published_at IS NOT NULL AND c.deleted_at IS NULL
  AND c.starts_at > @starts_after::timestamptz AND c.starts_at <= @starts_before::timestamptz
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = 'comp-soon:' || c.id::text || ':' || a.person_id::text)
ORDER BY c.starts_at, c.id, a.person_id
LIMIT 5000;

-- News: what was added a little while ago (spec 39.8) ---------------------------------

-- Seats of term exams still to come that their student has not been told of.
-- name: ExamSeatsToTell :many
SELECT st.id AS seat, st.student_client_id AS student, e.kind, s.subject, s.retake, s.starts_at, s.minutes, s.room
FROM exam_seats st
JOIN exam_sessions s ON s.id = st.session_id
JOIN exams e ON e.id = s.exam_id
WHERE st.status = 'pending' AND s.published_at IS NULL AND s.starts_at > @starts_after::timestamptz
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = 'exam-seat:' || st.id::text)
ORDER BY s.starts_at, st.id
LIMIT 5000;

-- Mock tests published for the first time a little while ago, counted for
-- every student who has used the platform lately and may open them (one for
-- the school's students is not told to an account made in the app). A student
-- waits while their newest one was published after settled_before, so that
-- tests published one after another are told together. A test is told already
-- when a notice bears its own key, or when a summary of several has passed it:
-- the summary's key ends in the second its newest test was published.
-- name: NewTestsToTell :many
WITH news AS MATERIALIZED (
    SELECT t.code, t.title, t.open_to_all, v.published_at,
           floor(extract(epoch FROM v.published_at))::bigint AS second
    FROM practice_tests t
    JOIN practice_test_versions v ON v.test_id = t.id
    WHERE NOT t.exam
      AND v.published_at > @published_after::timestamptz AND v.published_at <= @now::timestamptz
      AND NOT EXISTS (SELECT 1 FROM practice_test_versions o WHERE o.test_id = t.id AND o.version < v.version)
), readers AS MATERIALIZED (
    SELECT a.person_id, st.source,
           (SELECT max(CASE WHEN n.dedup_key LIKE 'tests:%' THEN split_part(n.dedup_key, ':', 3)::bigint END)
            FROM notifications n
            WHERE n.person_kind = 'student' AND n.person_id = a.person_id
              AND n.created_at > @published_after::timestamptz) AS summed_up_to
    FROM (SELECT DISTINCT s.person_id FROM auth_sessions s
          WHERE s.person_kind = 'student' AND s.revoked_at IS NULL AND s.last_seen_at > @seen_after::timestamptz) a
    JOIN students st ON st.client_id = a.person_id AND st.deactivated_at IS NULL
    WHERE EXISTS (SELECT 1 FROM news)
)
SELECT r.person_id AS student, count(*)::int AS tests,
       min(w.code)::text AS code, min(w.title)::text AS title,
       max(w.second)::bigint AS newest
FROM readers r
JOIN news w ON w.open_to_all OR r.source <> 'self'
WHERE w.second > coalesce(r.summed_up_to, 0)
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = 'test:' || w.code || ':' || r.person_id::text)
GROUP BY r.person_id
HAVING max(w.published_at) <= @settled_before::timestamptz
ORDER BY r.person_id
LIMIT 5000;

-- Competitions published a little while ago and not over, for every student
-- who has used the platform lately.
-- name: CompetitionsToTell :many
SELECT c.id, c.title, c.starts_at, c.minutes, a.person_id AS student
FROM competitions c
JOIN (SELECT DISTINCT s.person_id FROM auth_sessions s
      WHERE s.person_kind = 'student' AND s.revoked_at IS NULL AND s.last_seen_at > @seen_after::timestamptz) a ON true
JOIN students st ON st.client_id = a.person_id AND st.deactivated_at IS NULL
WHERE c.deleted_at IS NULL AND c.published_at > @published_after::timestamptz AND c.published_at <= @now::timestamptz
  AND c.ends_at > @now::timestamptz
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.dedup_key = 'comp:' || c.id::text || ':' || a.person_id::text)
ORDER BY c.starts_at, c.id, a.person_id
LIMIT 5000;

-- Parents (spec 39.6) -----------------------------------------------------------------

-- A child's first name, when some phone holds their code now: a parent's
-- notification is written only for children someone watches.
-- name: WatchedChild :one
SELECT st.first_name FROM students st
WHERE st.client_id = @student
  AND EXISTS (SELECT 1 FROM parent_sessions p
              WHERE p.student_client_id = st.client_id AND p.revoked_at IS NULL AND p.expires_at > @now::timestamptz);

-- Lessons that finished a little while ago (the teacher has had time to set
-- a mark right), with who was late for them, for the children someone
-- watches. (An absence is internal/homework's to tell, spec 43.4.)
-- name: LateToTell :many
SELECT s.id, s.group_id, g.name AS group_name, s.date, m.student_client_id AS student, st.first_name
FROM attendance_sessions s
JOIN groups g ON g.id = s.group_id
JOIN attendance_marks m ON m.session_id = s.id AND m.state = 'late'
JOIN students st ON st.client_id = m.student_client_id
WHERE s.group_id > 0
  AND s.finished_at > @finished_after::timestamptz AND s.finished_at <= @finished_before::timestamptz
  AND EXISTS (SELECT 1 FROM parent_sessions p
              WHERE p.student_client_id = m.student_client_id AND p.revoked_at IS NULL AND p.expires_at > @now::timestamptz)
  AND NOT EXISTS (SELECT 1 FROM notifications n
                  WHERE n.dedup_key = 'att:' || s.id::text || ':' || m.student_client_id::text || ':late')
ORDER BY s.finished_at, s.id, m.student_client_id
LIMIT 5000;

-- Whose report it is and from which phone, once the office has handled it.
-- name: HandledReport :one
SELECT r.student_client_id, r.device_id, coalesce(r.reply, '')::text AS reply
FROM parent_reports r WHERE r.id = @id AND r.handled_at IS NOT NULL;

