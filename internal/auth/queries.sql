-- name: GetCredential :one
SELECT person_kind, person_id, username, password_hash, password_changed_at, failed_attempts, locked_until, email, photo_id,
       photo_chosen
FROM credentials
WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: GetCredentialByUsername :one
SELECT person_kind, person_id, username, password_hash, password_changed_at, failed_attempts, locked_until, email, photo_id,
       photo_chosen
FROM credentials
WHERE username = @username;

-- Counts a failed login and, on every 5th consecutive failure, locks the
-- account for 15 min × 2^(lockouts-1), capped at 24 h (spec 7). Escalation is
-- what makes a 4-digit default password impractical to guess.
-- name: RecordLoginFailure :one
INSERT INTO credentials (person_kind, person_id, failed_attempts)
VALUES (@person_kind, @person_id, 1)
ON CONFLICT (person_kind, person_id) DO UPDATE
SET failed_attempts = credentials.failed_attempts + 1,
    locked_until = CASE
        WHEN (credentials.failed_attempts + 1) % 5 = 0 THEN now() + least(
            interval '15 minutes' * power(2, (credentials.failed_attempts + 1) / 5 - 1),
            interval '24 hours')
        ELSE credentials.locked_until
    END
RETURNING failed_attempts, locked_until;

-- name: ResetLoginFailures :exec
UPDATE credentials
SET failed_attempts = 0, locked_until = NULL
WHERE person_kind = @person_kind AND person_id = @person_id AND (failed_attempts <> 0 OR locked_until IS NOT NULL);

-- name: SetPassword :exec
INSERT INTO credentials (person_kind, person_id, password_hash, password_changed_at)
VALUES (@person_kind, @person_id, @password_hash, now())
ON CONFLICT (person_kind, person_id) DO UPDATE
SET password_hash = EXCLUDED.password_hash,
    password_changed_at = EXCLUDED.password_changed_at,
    failed_attempts = 0,
    locked_until = NULL;

-- name: ResetPasswordToDefault :execrows
UPDATE credentials
SET password_hash = NULL, password_changed_at = NULL, failed_attempts = 0, locked_until = NULL
WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: SetUsername :exec
INSERT INTO credentials (person_kind, person_id, username)
VALUES (@person_kind, @person_id, @username)
ON CONFLICT (person_kind, person_id) DO UPDATE
SET username = EXCLUDED.username;

-- name: UsernameTaken :one
SELECT EXISTS (SELECT 1 FROM credentials
               WHERE username = @username::text AND NOT (person_kind = @person_kind AND person_id = @person_id));

-- The answer's person is the card's teacher for an account joined to it at
-- this moment (00095).
-- name: CreateSession :one
INSERT INTO auth_sessions (token_hash, person_kind, person_id, device_id, expires_at)
VALUES (@token_hash, @person_kind, @person_id, @device_id, @expires_at)
RETURNING id, person_id, created_at;

-- A live session together with the person's credentials row (if any), so a
-- request needs one auth query.
-- name: GetLiveSession :one
SELECT s.id, s.person_kind, s.person_id, s.created_at, s.last_seen_at,
       c.password_hash, c.password_changed_at, c.username
FROM auth_sessions s
LEFT JOIN credentials c ON c.person_kind = s.person_kind AND c.person_id = s.person_id
WHERE s.token_hash = @token_hash AND s.revoked_at IS NULL AND s.expires_at > now();

-- Sliding expiry: called at most once an hour per session.
-- name: TouchSession :exec
UPDATE auth_sessions
SET last_seen_at = now(), expires_at = @expires_at
WHERE id = @id;

-- name: RevokeSession :exec
UPDATE auth_sessions SET revoked_at = now()
WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeOtherSessions :execrows
UPDATE auth_sessions SET revoked_at = now()
WHERE person_kind = @person_kind AND person_id = @person_id AND id <> @keep_id AND revoked_at IS NULL;

-- name: RevokeAllSessions :execrows
UPDATE auth_sessions SET revoked_at = now()
WHERE person_kind = @person_kind AND person_id = @person_id AND revoked_at IS NULL;

-- Enrolment (spec 21): a self-registered student re-keyed to their HolliHop
-- ClientId keeps their password, username, lockout and sessions.
-- name: MoveStudentCredentials :exec
UPDATE credentials SET person_id = @to_id
WHERE person_kind = 'student' AND person_id = @from_id;

-- name: MoveStudentSessions :exec
UPDATE auth_sessions SET person_id = @to_id
WHERE person_kind = 'student' AND person_id = @from_id;

-- name: MoveStudentGoogle :exec
UPDATE google_links SET person_id = @to_id
WHERE person_kind = 'student' AND person_id = @from_id;

-- name: MoveStudentApple :exec
UPDATE apple_links SET person_id = @to_id
WHERE person_kind = 'student' AND person_id = @from_id;

-- Accounts (spec 21) ------------------------------------------------------------
-- Times come from the service's clock (@now), so tests can move it.

-- Taken for the limit checks and the insert of a phone's code, so two
-- requests at once can't both pass the limits.
-- name: LockPhone :exec
SELECT pg_advisory_xact_lock(hashtextextended('phone_codes:' || @phone::text, 0));

-- The phone's codes since a moment, oldest first (per-phone limits).
-- name: PhoneCodesSince :many
SELECT created_at FROM phone_codes
WHERE phone = @phone AND created_at > @since::timestamptz
ORDER BY created_at;

-- A network's codes since a moment, oldest first (per-network limit).
-- name: NetworkCodesSince :many
SELECT created_at FROM phone_codes
WHERE ip = @ip AND created_at > @since::timestamptz
ORDER BY created_at;

-- name: InsertPhoneCode :exec
INSERT INTO phone_codes (phone, purpose, salt, code_hash, ip, created_at, expires_at)
VALUES (@phone, @purpose, @salt, @code_hash, @ip, @created_at, @expires_at);

-- Only the latest code for a phone and purpose counts.
-- name: LatestPhoneCode :one
SELECT id, salt, code_hash, tries, created_at, expires_at, used_at
FROM phone_codes
WHERE phone = @phone AND purpose = @purpose
ORDER BY id DESC
LIMIT 1;

-- Counts a try before the code is compared; no row once all 5 are used.
-- name: CountPhoneCodeTry :one
UPDATE phone_codes SET tries = tries + 1
WHERE id = @id AND tries < 5 AND used_at IS NULL
RETURNING tries;

-- name: UsePhoneCode :execrows
UPDATE phone_codes SET used_at = @now::timestamptz
WHERE id = @id AND used_at IS NULL;

-- name: InsertTicket :exec
INSERT INTO auth_tickets (token_hash, purpose, phone, google_sub, email, first_name, last_name,
                          telegram_id, telegram_username, shared_phone, photo_url, person_kind, person_id, created_at, expires_at)
VALUES (@token_hash, @purpose, @phone, @google_sub, @email, @first_name, @last_name,
        @telegram_id, @telegram_username, @shared_phone, @photo_url, @person_kind, @person_id, @created_at, @expires_at);

-- A ticket that can still be used, without using it (to check a request
-- before changing anything).
-- name: PeekTicket :one
SELECT phone, google_sub, email, first_name, last_name, telegram_id, telegram_username, shared_phone, photo_url,
       person_kind, person_id
FROM auth_tickets
WHERE token_hash = @token_hash AND purpose = @purpose AND used_at IS NULL AND expires_at > @now::timestamptz;

-- name: UseTicket :one
UPDATE auth_tickets SET used_at = @now::timestamptz
WHERE token_hash = @token_hash AND purpose = @purpose AND used_at IS NULL AND expires_at > @now::timestamptz
RETURNING phone, google_sub, email, first_name, last_name, telegram_id, telegram_username, shared_phone, photo_url,
          person_kind, person_id;

-- name: DeleteOldPhoneCodes :execrows
DELETE FROM phone_codes WHERE created_at < @before::timestamptz;

-- name: DeleteOldTickets :execrows
DELETE FROM auth_tickets WHERE expires_at < @before::timestamptz;

-- name: GoogleLinkBySub :one
SELECT person_kind, person_id, email FROM google_links WHERE sub = @sub;

-- name: HasGoogleLink :one
SELECT EXISTS (SELECT 1 FROM google_links WHERE person_kind = @person_kind AND person_id = @person_id);

-- name: DeleteGoogleLink :exec
DELETE FROM google_links WHERE sub = @sub;

-- name: InsertGoogleLink :exec
INSERT INTO google_links (sub, person_kind, person_id, email)
VALUES (@sub, @person_kind, @person_id, @email);

-- name: SetGoogleEmail :exec
UPDATE google_links SET email = @email WHERE sub = @sub AND email <> @email;

-- name: DeletePersonGoogle :exec
DELETE FROM google_links WHERE person_kind = @person_kind AND person_id = @person_id;

-- Apple (spec 21.9)  ---------------------------------------------------------------

-- name: AppleLinkBySub :one
SELECT person_kind, person_id FROM apple_links WHERE sub = @sub;

-- name: DeleteAppleLink :exec
DELETE FROM apple_links WHERE sub = @sub;

-- name: InsertAppleLink :exec
INSERT INTO apple_links (sub, person_kind, person_id, email)
VALUES (@sub, @person_kind, @person_id, @email);

-- What Apple gave for a person's latest sign-in with it (spec 21.9).
-- name: KeepAppleToken :execrows
UPDATE apple_links SET refresh_token = @refresh_token, client_id = @client_id WHERE sub = @sub;

-- name: PersonApple :many
SELECT sub, refresh_token, client_id FROM apple_links WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: QueueAppleToken :exec
INSERT INTO apple_revocations (account, client_id, refresh_token) VALUES (@account, @client_id, @refresh_token);

-- name: QueueAppleCode :exec
INSERT INTO apple_revocations (account, client_id, auth_code) VALUES (@account, @client_id, @auth_code);

-- The person signs in with Apple anew: what they had before isn't revoked any
-- more, because at Apple it is the same permission as the new one.
-- name: ForgetAppleRevocations :exec
DELETE FROM apple_revocations WHERE account = @account;

-- Whether a note is still there, right before it is acted on.
-- name: AppleRevocationStands :one
SELECT EXISTS (SELECT 1 FROM apple_revocations WHERE id = @id);

-- name: DueAppleRevocations :many
SELECT * FROM apple_revocations WHERE next_at <= @now ORDER BY next_at, id LIMIT 50;

-- name: TriedAppleRevocation :exec
UPDATE apple_revocations SET tries = tries + 1, next_at = @next_at WHERE id = @id;

-- name: TradedAppleCode :exec
UPDATE apple_revocations SET refresh_token = @refresh_token, auth_code = NULL WHERE id = @id;

-- name: DeleteAppleRevocation :exec
DELETE FROM apple_revocations WHERE id = @id;

-- name: DeletePersonApple :exec
DELETE FROM apple_links WHERE person_kind = @person_kind AND person_id = @person_id;

-- Emails ------------------------------------------------------------------------

-- name: LockEmail :exec
SELECT pg_advisory_xact_lock(hashtextextended('email_codes:' || @email::text, 0));

-- name: EmailCodesSince :many
SELECT created_at FROM email_codes
WHERE email = @email AND created_at > @since::timestamptz
ORDER BY created_at;

-- name: NetworkEmailCodesSince :many
SELECT created_at FROM email_codes
WHERE ip = @ip AND created_at > @since::timestamptz
ORDER BY created_at;

-- name: InsertEmailCode :exec
INSERT INTO email_codes (email, salt, code_hash, ip, created_at, expires_at, person_kind, person_id)
VALUES (@email, @salt, @code_hash, @ip, @created_at, @expires_at, sqlc.narg('person_kind'), sqlc.narg('person_id'));

-- The latest code to sign in or up with; those sent to change an email aren't.
-- name: LatestEmailCode :one
SELECT id, salt, code_hash, tries, created_at, expires_at, used_at
FROM email_codes WHERE email = @email AND person_id IS NULL
ORDER BY id DESC LIMIT 1;

-- The latest code this person asked for, to make the address theirs.
-- name: LatestEmailChange :one
SELECT id, salt, code_hash, tries, created_at, expires_at, used_at
FROM email_codes WHERE email = @email AND person_kind = @person_kind::text AND person_id = @person_id::int
ORDER BY id DESC LIMIT 1;

-- name: CountEmailCodeTry :one
UPDATE email_codes SET tries = tries + 1
WHERE id = @id AND tries < 5 AND used_at IS NULL
RETURNING tries;

-- name: UseEmailCode :execrows
UPDATE email_codes SET used_at = @now::timestamptz
WHERE id = @id AND used_at IS NULL;

-- name: DeleteOldEmailCodes :execrows
DELETE FROM email_codes WHERE created_at < @before::timestamptz;

-- Who has an email (active or not: the caller checks).
-- name: EmailOwner :one
SELECT person_kind, person_id FROM credentials WHERE email = @email;

-- name: ClearEmail :exec
UPDATE credentials SET email = NULL WHERE email = @email;

-- A person's email (one each: a new one replaces theirs).
-- name: SetEmail :exec
INSERT INTO credentials (person_kind, person_id, email)
VALUES (@person_kind, @person_id, @email)
ON CONFLICT (person_kind, person_id) DO UPDATE SET email = EXCLUDED.email;

-- Telegram ------------------------------------------------------------------------

-- name: MoveStudentTelegram :exec
UPDATE telegram_links SET person_id = @to_id
WHERE person_kind = 'student' AND person_id = @from_id;

-- name: TelegramLinkByID :one
SELECT person_kind, person_id FROM telegram_links WHERE telegram_id = @telegram_id;

-- name: HasTelegramLink :one
SELECT EXISTS (SELECT 1 FROM telegram_links WHERE person_kind = @person_kind AND person_id = @person_id);

-- name: DeleteTelegramLink :exec
DELETE FROM telegram_links WHERE telegram_id = @telegram_id;

-- name: UnlinkTelegramPerson :exec
DELETE FROM telegram_links WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: InsertTelegramLink :exec
INSERT INTO telegram_links (telegram_id, person_kind, person_id, username)
VALUES (@telegram_id, @person_kind, @person_id, @username);

-- name: SetTelegramUsername :exec
UPDATE telegram_links SET username = @username WHERE telegram_id = @telegram_id;


-- name: TelegramLinkOf :one
SELECT telegram_id FROM telegram_links WHERE person_kind = @person_kind AND person_id = @person_id;

-- Telegram's OpenID Connect flow ---------------------------------------------------

-- name: InsertOAuthState :exec
INSERT INTO oauth_states (state_hash, purpose, verifier, person_kind, person_id, return_path, created_at, expires_at)
VALUES (@state_hash, @purpose, @verifier, @person_kind, @person_id, @return_path, @created_at, @expires_at);

-- name: UseOAuthState :one
UPDATE oauth_states SET used_at = @now::timestamptz
WHERE state_hash = @state_hash AND used_at IS NULL AND expires_at > @now::timestamptz
RETURNING purpose, verifier, person_kind, person_id, return_path;

-- name: DeleteOldOAuthStates :execrows
DELETE FROM oauth_states WHERE expires_at < @before::timestamptz;

-- Photos ---------------------------------------------------------------------------

-- name: InsertPhoto :exec
INSERT INTO photos (id, content_type, data) VALUES (@id, @content_type, @data);

-- name: GetPhoto :one
SELECT content_type, data FROM photos WHERE id = @id;

-- name: SetPhoto :exec
INSERT INTO credentials (person_kind, person_id, photo_id)
VALUES (@person_kind, @person_id, @photo_id)
ON CONFLICT (person_kind, person_id) DO UPDATE SET photo_id = EXCLUDED.photo_id;

-- Merging an account into another (spec 21.4) ------------------------------------

-- name: MoveGoogleLinks :exec
UPDATE google_links SET person_kind = @to_kind, person_id = @to_id
WHERE person_kind = @from_kind AND person_id = @from_id;

-- name: MoveAppleLinks :exec
UPDATE apple_links SET person_kind = @to_kind, person_id = @to_id
WHERE person_kind = @from_kind AND person_id = @from_id;

-- name: MoveTelegramLink :exec
UPDATE telegram_links SET person_kind = @to_kind, person_id = @to_id
WHERE person_kind = @from_kind AND person_id = @from_id;

-- name: DeletePersonTelegram :exec
DELETE FROM telegram_links WHERE person_kind = @person_kind AND person_id = @person_id;

-- name: DeleteCredential :exec
DELETE FROM credentials WHERE person_kind = @person_kind AND person_id = @person_id;

-- The person's own choice (an upload, or none): the automatic copy stops.
-- name: ChoosePhoto :exec
INSERT INTO credentials (person_kind, person_id, photo_id, photo_chosen)
VALUES (@person_kind, @person_id, @photo_id, true)
ON CONFLICT (person_kind, person_id) DO UPDATE SET photo_id = EXCLUDED.photo_id, photo_chosen = true;

-- name: DeletePhoto :exec
DELETE FROM photos WHERE id = @id;
