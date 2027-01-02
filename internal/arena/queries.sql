-- The Arena (spec 32).

-- Players ---------------------------------------------------------------------

-- name: EnsurePlayer :one
INSERT INTO arena_players (person_kind, person_id) VALUES (@person_kind, @person_id)
ON CONFLICT (person_kind, person_id) DO UPDATE SET person_kind = EXCLUDED.person_kind
RETURNING *;

-- name: GetPlayer :one
SELECT * FROM arena_players WHERE id = @id;

-- name: UpdateSettings :one
UPDATE arena_players SET challenge = @challenge, show_live = @show_live WHERE id = @id
RETURNING *;

-- Who the players are: their names as they chose them (21.6), their username
-- and photo (a teacher without one of their own: the school's portrait).
-- present is false once the person is gone.
-- name: PlayerCards :many
SELECT p.id, p.person_kind, p.person_id,
       coalesce(s.first_name_custom, s.first_name, t.first_name_custom, t.first_name, '')::text AS first_name,
       coalesce(s.last_name_custom, s.last_name, t.last_name_custom, t.last_name, '')::text AS last_name,
       c.username, coalesce(c.photo_id, tp.photo_id, '')::text AS photo_id,
       (s.client_id IS NOT NULL AND s.deactivated_at IS NULL OR t.id IS NOT NULL AND t.deactivated_at IS NULL)::bool AS present
FROM arena_players p
LEFT JOIN students s ON p.person_kind = 'student' AND s.client_id = p.person_id
LEFT JOIN teachers t ON p.person_kind = 'teacher' AND t.id = p.person_id
LEFT JOIN credentials c ON c.person_kind = p.person_kind AND c.person_id = p.person_id
LEFT JOIN teacher_portraits tp ON p.person_kind = 'teacher'
      AND tp.teacher_id = coalesce((SELECT m.into_id FROM sat_teacher_merges m WHERE m.teacher_id = p.person_id), p.person_id)
WHERE p.id = ANY (@ids::bigint[]);

-- name: EnsureRating :exec
INSERT INTO arena_ratings (player_id, subject) VALUES (@player_id, @subject)
ON CONFLICT DO NOTHING;

-- name: Ratings :many
SELECT * FROM arena_ratings WHERE player_id = ANY (@ids::bigint[]);

-- name: LockRating :one
SELECT * FROM arena_ratings WHERE player_id = @player_id AND subject = @subject FOR UPDATE;

-- name: SaveRating :exec
UPDATE arena_ratings
SET rating = @rating, best = greatest(best, @rating), games = games + 1,
    wins = wins + @win, losses = losses + @loss, draws = draws + @draw, updated_at = now()
WHERE player_id = @player_id AND subject = @subject;

-- Ranked players come in order of rating, then more games, then who got there
-- first; a place counts those ahead.
-- name: Rank :one
SELECT (count(*) FILTER (WHERE r.rating > @rating::int
          OR r.rating = @rating::int AND (r.games > @games::int OR r.games = @games::int AND r.player_id < @player_id::bigint)) + 1)::int AS rank,
       count(*)::int AS total
FROM arena_ratings r JOIN arena_players p ON p.id = r.player_id
WHERE r.subject = @subject AND r.games > 0 AND p.person_id NOT BETWEEN -999999 AND -1;

-- The leaderboard, without the demo accounts (internal/demo): ranked players (only), optionally those whose name or
-- username has q, or only these ids (friends).
-- name: Board :many
SELECT r.player_id, r.rating, r.games, r.wins, r.losses, r.draws,
       (SELECT count(*) FROM arena_ratings x JOIN arena_players xp ON xp.id = x.player_id
        WHERE x.subject = r.subject AND x.games > 0 AND xp.person_id NOT BETWEEN -999999 AND -1
          AND (x.rating > r.rating OR x.rating = r.rating AND (x.games > r.games OR x.games = r.games AND x.player_id < r.player_id)))::int + 1 AS rank
FROM arena_ratings r
JOIN arena_players p ON p.id = r.player_id
LEFT JOIN students s ON p.person_kind = 'student' AND s.client_id = p.person_id
LEFT JOIN teachers t ON p.person_kind = 'teacher' AND t.id = p.person_id
LEFT JOIN credentials c ON c.person_kind = p.person_kind AND c.person_id = p.person_id
WHERE r.subject = @subject AND r.games > 0 AND p.person_id NOT BETWEEN -999999 AND -1
  AND (s.client_id IS NOT NULL AND s.deactivated_at IS NULL OR t.id IS NOT NULL AND t.deactivated_at IS NULL)
  AND (cardinality(@only_ids::bigint[]) = 0 OR r.player_id = ANY (@only_ids::bigint[]))
  AND (@q::text = '' OR
       concat_ws(' ', coalesce(s.first_name_custom, s.first_name, t.first_name_custom, t.first_name),
                      coalesce(s.last_name_custom, s.last_name, t.last_name_custom, t.last_name), c.username) ILIKE @q::text)
ORDER BY r.rating DESC, r.games DESC, r.player_id
LIMIT @lim OFFSET @off;

-- name: BoardCount :one
SELECT count(*)::int FROM arena_ratings r JOIN arena_players p ON p.id = r.player_id
WHERE r.subject = @subject AND r.games > 0 AND p.person_id NOT BETWEEN -999999 AND -1 AND (cardinality(@only_ids::bigint[]) = 0 OR r.player_id = ANY (@only_ids::bigint[]));

-- Matches of a player ---------------------------------------------------------

-- Finished matches, newest first, before a time (paging).
-- name: PlayerMatches :many
SELECT m.id, m.subject, m.format, m.kind, m.best_of, m.result, m.finished_at, me.seat
FROM arena_match_players me JOIN arena_matches m ON m.id = me.match_id
WHERE me.player_id = @player_id AND m.status = 'finished' AND m.finished_at < @before
ORDER BY m.finished_at DESC
LIMIT @lim;

-- Every finished match's outcome for the player, newest first: their record
-- and their run of wins.
-- name: Outcomes :many
SELECT m.result, me.seat, m.finished_at, m.kind
FROM arena_match_players me JOIN arena_matches m ON m.id = me.match_id
WHERE me.player_id = @player_id AND m.status = 'finished'
ORDER BY m.finished_at DESC;

-- name: RatingHistory :many
SELECT m.subject, m.finished_at, me.rating_after::int AS rating
FROM arena_match_players me JOIN arena_matches m ON m.id = me.match_id
WHERE me.player_id = @player_id AND m.status = 'finished' AND m.kind = 'ranked' AND me.rating_after IS NOT NULL
ORDER BY m.finished_at;

-- Finished matches per school day since a day.
-- name: Activity :many
SELECT (m.finished_at AT TIME ZONE @tz::text)::date AS day, count(*)::int AS n
FROM arena_match_players me JOIN arena_matches m ON m.id = me.match_id
WHERE me.player_id = @player_id AND m.status = 'finished' AND m.finished_at >= @since
GROUP BY 1 ORDER BY 1;

-- The player's match still being played, if any.
-- name: PlayingMatchOf :one
SELECT m.id FROM arena_match_players me JOIN arena_matches m ON m.id = me.match_id
WHERE me.player_id = @player_id AND m.status = 'playing'
ORDER BY m.created_at DESC LIMIT 1;

-- Matches ---------------------------------------------------------------------

-- name: InsertMatch :one
INSERT INTO arena_matches (subject, format, questions, seconds, best_of, kind, topics, public, state)
VALUES (@subject, @format, @questions, @seconds, @best_of, @kind, @topics, @public, @state)
RETURNING *;

-- name: InsertMatchPlayer :exec
INSERT INTO arena_match_players (match_id, seat, player_id, bot, rating_before)
VALUES (@match_id, @seat, @player_id, @bot, @rating_before);

-- name: InsertGame :exec
INSERT INTO arena_games (match_id, game, question_ids, started_at) VALUES (@match_id, @game, @question_ids, @started_at)
ON CONFLICT (match_id, game) DO UPDATE SET question_ids = EXCLUDED.question_ids, started_at = EXCLUDED.started_at;

-- name: InsertAnswer :execrows
INSERT INTO arena_answers (match_id, game, idx, seat, question_id, choice, correct, ms, points, answered_at)
VALUES (@match_id, @game, @idx, @seat, @question_id, @choice, @correct, @ms, @points, @answered_at)
ON CONFLICT DO NOTHING;

-- name: DeleteAnswers :exec
DELETE FROM arena_answers WHERE match_id = @match_id AND game = @game AND idx >= @idx;

-- name: SaveState :exec
UPDATE arena_matches SET state = @state WHERE id = @id AND status = 'playing';

-- name: FinishGame :exec
UPDATE arena_games SET points1 = @points1, points2 = @points2, finished_at = @finished_at
WHERE match_id = @match_id AND game = @game;

-- name: SaveSeat :exec
UPDATE arena_match_players
SET points = @points, games_won = @games_won, rating_after = @rating_after, resigned = @resigned
WHERE match_id = @match_id AND seat = @seat;

-- name: FinishMatch :execrows
UPDATE arena_matches SET status = 'finished', result = @result, finished_at = @finished_at, state = @state
WHERE id = @id AND status = 'playing';

-- name: AbortMatch :exec
UPDATE arena_matches SET status = 'aborted', finished_at = now() WHERE id = @id AND status = 'playing';

-- name: GetMatch :one
SELECT * FROM arena_matches WHERE id = @id;

-- name: PlayingMatches :many
SELECT * FROM arena_matches WHERE status = 'playing' ORDER BY created_at;

-- name: MatchSeats :many
SELECT * FROM arena_match_players WHERE match_id = ANY (@ids::uuid[]) ORDER BY match_id, seat;

-- name: MatchGames :many
SELECT * FROM arena_games WHERE match_id = @match_id ORDER BY game;

-- name: MatchAnswers :many
SELECT * FROM arena_answers WHERE match_id = @match_id ORDER BY game, idx, seat;

-- Questions -------------------------------------------------------------------

-- The duel's pool: approved multiple-choice questions of the bank (what the
-- question bank offers, 22.8), out of any competition that holds them.
-- name: Candidates :many
SELECT id, coalesce(difficulty, '')::text AS difficulty FROM questions
WHERE status = 'approved' AND type = 'mcq' AND subject = @subject
  AND (cardinality(@skills::text[]) = 0 OR lower(skill) = ANY (@skills::text[]))
  AND id NOT IN (SELECT question_id FROM held_questions);

-- Questions these players met in the Arena lately.
-- name: SeenQuestions :many
SELECT DISTINCT a.question_id
FROM arena_answers a JOIN arena_match_players p ON p.match_id = a.match_id AND p.seat = a.seat
WHERE p.player_id = ANY (@players::bigint[]) AND a.answered_at > @since;

-- name: Topics :many
SELECT domain, skill, count(*)::int AS n FROM questions
WHERE status = 'approved' AND type = 'mcq' AND subject = @subject
  AND id NOT IN (SELECT question_id FROM held_questions)
GROUP BY domain, skill ORDER BY domain, skill;

-- Friends and blocks (32.6) ------------------------------------------------

-- Every friendship row a player is in, either way, accepted or not.
-- name: FriendRows :many
SELECT requester, addressee, accepted_at, created_at FROM arena_friends
WHERE requester = @player_id OR addressee = @player_id
ORDER BY created_at;

-- name: RequestFriend :execrows
INSERT INTO arena_friends (requester, addressee) VALUES (@requester, @addressee)
ON CONFLICT DO NOTHING;

-- name: AcceptFriend :execrows
UPDATE arena_friends SET accepted_at = now()
WHERE requester = @requester AND addressee = @addressee AND accepted_at IS NULL;

-- name: RemoveFriend :execrows
DELETE FROM arena_friends
WHERE requester = @a AND addressee = @b OR requester = @b AND addressee = @a;

-- name: FriendIDs :many
SELECT CASE WHEN requester = @player_id THEN addressee ELSE requester END::bigint AS id
FROM arena_friends
WHERE (requester = @player_id OR addressee = @player_id) AND accepted_at IS NOT NULL;

-- name: AreFriends :one
SELECT EXISTS (SELECT 1 FROM arena_friends
  WHERE (requester = @a AND addressee = @b OR requester = @b AND addressee = @a) AND accepted_at IS NOT NULL)::bool;

-- name: Block :exec
INSERT INTO arena_blocks (player_id, blocked_id) VALUES (@player_id, @blocked_id)
ON CONFLICT DO NOTHING;

-- name: Unblock :execrows
DELETE FROM arena_blocks WHERE player_id = @player_id AND blocked_id = @blocked_id;

-- Whom the player blocked.
-- name: Blocked :many
SELECT blocked_id FROM arena_blocks WHERE player_id = @player_id ORDER BY created_at DESC;

-- Everyone between whom and the player there is a block, either way.
-- name: BlockedEitherWay :many
SELECT b.blocked_id AS id FROM arena_blocks b WHERE b.player_id = @player::bigint
UNION
SELECT x.player_id AS id FROM arena_blocks x WHERE x.blocked_id = @player::bigint;

-- Players by part of their name or username (those who opened the Arena).
-- name: SearchPlayers :many
SELECT p.id FROM arena_players p
LEFT JOIN students s ON p.person_kind = 'student' AND s.client_id = p.person_id
LEFT JOIN teachers t ON p.person_kind = 'teacher' AND t.id = p.person_id
LEFT JOIN credentials c ON c.person_kind = p.person_kind AND c.person_id = p.person_id
WHERE (s.client_id IS NOT NULL AND s.deactivated_at IS NULL OR t.id IS NOT NULL AND t.deactivated_at IS NULL)
  AND p.id <> @viewer
  -- A demo account finds the other ones, and nobody else finds it.
  AND (p.person_id BETWEEN -999999 AND -1) = (SELECT v.person_id BETWEEN -999999 AND -1 FROM arena_players v WHERE v.id = @viewer)
  AND concat_ws(' ', coalesce(s.first_name_custom, s.first_name, t.first_name_custom, t.first_name),
                     coalesce(s.last_name_custom, s.last_name, t.last_name_custom, t.last_name), c.username) ILIKE @q::text
ORDER BY p.id DESC
LIMIT 20;

-- Chat (32.7) ----------------------------------------------------------------

-- name: InsertMessage :one
INSERT INTO arena_messages (channel, player_id, body, data, review) VALUES (@channel, @player_id, @body, @data, @review)
RETURNING *;

-- A channel's messages before an id, newest first: what others may read
-- (none, ok), and the reader's own still being checked or taken down.
-- name: Messages :many
SELECT * FROM arena_messages
WHERE channel = @channel AND id < @before AND deleted_at IS NULL
  AND (review IN ('none', 'ok') OR player_id = @reader::bigint)
ORDER BY id DESC
LIMIT @lim;

-- The messages before one that others could read, newest first (what a
-- message replies to, for the check).
-- name: MessagesBefore :many
SELECT player_id, body FROM arena_messages m
WHERE m.channel = @channel AND m.id < @before AND m.deleted_at IS NULL AND m.player_id IS NOT NULL
  AND m.review IN ('none', 'ok')
  AND NOT EXISTS (SELECT 1 FROM arena_players p WHERE p.id = m.player_id AND ai_refused(p.person_kind, p.person_id))
ORDER BY m.id DESC
LIMIT @lim;

-- A player's latest messages others could read, newest first, in the chats
-- another player could see: the global one, matches, and their direct one.
-- name: RecentByPlayer :many
SELECT channel, body FROM arena_messages
WHERE player_id = @player_id AND deleted_at IS NULL AND review IN ('none', 'ok')
  AND (channel = 'global' OR channel LIKE 'match:%' OR channel = @direct::text)
ORDER BY id DESC
LIMIT @lim;

-- The check's answer on a message still being checked, if its text is
-- still the one checked.
-- name: SetReview :one
UPDATE arena_messages
SET review = @review, review_category = sqlc.narg('category'), review_reason = sqlc.narg('reason'),
    removed_by = sqlc.narg('removed_by'), reviewed_at = now()
WHERE id = @id AND body = @body AND review = 'pending' AND deleted_at IS NULL
RETURNING *;

-- Takes a message down (after a report, or by the office).
-- name: RemoveMessage :one
UPDATE arena_messages
SET review = 'removed', review_category = @category, review_reason = @reason, removed_by = @removed_by, reviewed_at = now()
WHERE id = @id AND player_id IS NOT NULL AND review <> 'removed' AND deleted_at IS NULL
RETURNING *;

-- Puts a message taken down back (the office).
-- name: RestoreMessage :one
UPDATE arena_messages
SET review = 'ok', review_category = NULL, review_reason = NULL, removed_by = NULL, reviewed_at = now()
WHERE id = @id AND review = 'removed' AND deleted_at IS NULL
RETURNING *;

-- How many of a player's messages were taken down since a moment (a
-- message about self-harm doesn't count against them).
-- name: RemovedSince :one
SELECT count(*)::int FROM arena_messages
WHERE player_id = @player_id AND review = 'removed' AND reviewed_at > @since
  AND review_category IS DISTINCT FROM 'self_harm';

-- name: MutePlayer :exec
UPDATE arena_players SET muted_until = greatest(coalesce(muted_until, @until::timestamptz), @until::timestamptz)
WHERE id = @id;

-- name: UnmutePlayer :exec
UPDATE arena_players SET muted_until = NULL WHERE id = @id;

-- name: MutedPlayers :many
SELECT id, muted_until FROM arena_players WHERE muted_until > now() ORDER BY muted_until DESC;

-- Messages taken down since a moment, newest first (the office's list).
-- name: RemovedMessages :many
SELECT * FROM arena_messages
WHERE review = 'removed' AND reviewed_at > @since
ORDER BY reviewed_at DESC
LIMIT @lim;

-- name: GetMessage :one
SELECT * FROM arena_messages WHERE id = @id;

-- An edited message is checked again (review pending) when the check is on.
-- name: EditMessage :one
UPDATE arena_messages
SET body = @body, edited_at = now(), review = @review, review_category = NULL, review_reason = NULL, removed_by = NULL
WHERE id = @id AND player_id = @player_id AND deleted_at IS NULL AND review <> 'removed'
RETURNING *;

-- name: DeleteMessage :one
UPDATE arena_messages SET deleted_at = now()
WHERE id = @id AND player_id = @player_id AND deleted_at IS NULL
RETURNING *;

-- How many messages a player wrote since a moment (the pace limit).
-- name: MessagesSince :one
SELECT count(*)::int FROM arena_messages WHERE player_id = @player_id AND created_at > @since;

-- The direct channels a player is in, newest message first.
-- name: DirectChannels :many
SELECT DISTINCT ON (channel) channel, id, player_id, body, created_at
FROM arena_messages
WHERE (channel LIKE 'dm:' || @who::text || ':%' OR channel LIKE 'dm:%:' || @who::text)
  AND deleted_at IS NULL AND (review IN ('none', 'ok') OR (review = 'pending' AND player_id = @who_id::bigint))
ORDER BY channel, id DESC;

-- The latest message of a channel that everyone may read.
-- name: LastMessage :one
SELECT * FROM arena_messages
WHERE channel = @channel AND deleted_at IS NULL AND review IN ('none', 'ok')
ORDER BY id DESC LIMIT 1;

-- Messages from others the player hasn't read, per channel.
-- name: Unread :many
SELECT m.channel, count(*)::int AS n
FROM arena_messages m
LEFT JOIN arena_reads r ON r.player_id = @player_id AND r.channel = m.channel
WHERE m.channel = ANY (@channels::text[]) AND m.id > coalesce(r.last_id, 0)
  AND m.player_id IS DISTINCT FROM @player_id AND m.deleted_at IS NULL AND m.review IN ('none', 'ok')
GROUP BY m.channel;

-- name: MarkRead :exec
INSERT INTO arena_reads (player_id, channel, last_id) VALUES (@player_id, @channel, @last_id)
ON CONFLICT (player_id, channel) DO UPDATE SET last_id = greatest(arena_reads.last_id, EXCLUDED.last_id);

-- name: InsertReport :one
INSERT INTO arena_reports (reporter, kind, target, reason, note) VALUES (@reporter, @kind, @target, @reason, @note)
RETURNING id;

-- What the check made of a report; resolved_by 'ai' closes it.
-- name: SetReportAI :exec
UPDATE arena_reports
SET ai = @ai,
    resolved_by = coalesce(sqlc.narg('resolved_by'), resolved_by),
    resolved_at = CASE WHEN sqlc.narg('resolved_by')::text IS NOT NULL THEN now() ELSE resolved_at END
WHERE id = @id;

-- name: GetReport :one
SELECT * FROM arena_reports WHERE id = @id;

-- Reports for the office: the open ones oldest first, or the closed ones
-- newest first.
-- name: OpenReports :many
SELECT * FROM arena_reports WHERE resolved_at IS NULL ORDER BY created_at LIMIT @lim;

-- name: ClosedReports :many
SELECT * FROM arena_reports WHERE resolved_at IS NOT NULL ORDER BY resolved_at DESC LIMIT @lim;

-- name: CountOpenReports :one
SELECT count(*)::int FROM arena_reports WHERE resolved_at IS NULL;

-- name: CloseReport :one
UPDATE arena_reports SET resolved_at = now(), resolved_by = @resolved_by, ai = coalesce(sqlc.narg('ai'), ai)
WHERE id = @id
RETURNING *;

-- A cup's name changed (a reported name taken down), with the cards about
-- it in the global chat.
-- name: RenameCup :one
UPDATE arena_cups SET name = @name, public = @public WHERE id = @id
RETURNING *;

-- name: RenameCupCards :exec
UPDATE arena_messages SET data = jsonb_set(data, '{title}', to_jsonb(@title::text))
WHERE player_id IS NULL AND data->>'link' = @link::text;

-- Cups (spec 32.12) -----------------------------------------------------------

-- name: InsertCup :one
INSERT INTO arena_cups (code, name, official, public, subject, format, best_of, size, password_hash, creator, starts_at)
VALUES (@code, @name, @official, @public, @subject, @format, @best_of, @size, @password_hash, @creator, @starts_at)
RETURNING *;

-- name: GetCup :one
SELECT * FROM arena_cups WHERE id = @id;

-- name: LockCup :one
SELECT * FROM arena_cups WHERE id = @id FOR UPDATE;

-- name: CupByCode :one
SELECT * FROM arena_cups WHERE code = @code;

-- How many cups a player made that haven't started.
-- name: OpenCupsBy :one
SELECT count(*)::int FROM arena_cups WHERE creator = @creator AND status = 'registration';

-- name: CupsToStart :many
SELECT id FROM arena_cups WHERE status = 'registration' AND starts_at <= @now ORDER BY starts_at;

-- Cups about to start, to tell their players who aren't in the Arena (spec 37.9).
-- name: CupsSoon :many
SELECT * FROM arena_cups WHERE status = 'registration' AND starts_at > @now AND starts_at <= @until ORDER BY starts_at;

-- name: RunningCups :many
SELECT * FROM arena_cups WHERE status IN ('groups', 'knockout') ORDER BY starts_at;

-- The list: listed cups not finished (or finished in the last week), and
-- the reader's own (made or joined), newest first.
-- name: ListCups :many
SELECT c.*, (SELECT count(*) FROM arena_cup_players p WHERE p.cup_id = c.id)::int AS players,
       EXISTS (SELECT 1 FROM arena_cup_players p WHERE p.cup_id = c.id AND p.player_id = @player)::bool AS joined,
       coalesce((SELECT p.player_id FROM arena_cup_players p WHERE p.cup_id = c.id AND p.place = 1), 0)::bigint AS winner
FROM arena_cups c
WHERE (c.public OR c.creator = @player OR EXISTS (SELECT 1 FROM arena_cup_players p WHERE p.cup_id = c.id AND p.player_id = @player))
  AND (c.status IN ('registration', 'groups', 'knockout') OR coalesce(c.finished_at, c.starts_at) > @since)
ORDER BY CASE c.status WHEN 'groups' THEN 0 WHEN 'knockout' THEN 0 WHEN 'registration' THEN 1 ELSE 2 END,
         CASE WHEN c.status = 'registration' THEN extract(epoch FROM c.starts_at) ELSE -extract(epoch FROM coalesce(c.finished_at, c.starts_at)) END
LIMIT 100;

-- name: CupPlayers :many
SELECT * FROM arena_cup_players WHERE cup_id = @cup_id ORDER BY seed NULLS LAST, joined_at;

-- name: CupPlayerCount :one
SELECT count(*)::int FROM arena_cup_players WHERE cup_id = @cup_id;

-- name: JoinCup :execrows
INSERT INTO arena_cup_players (cup_id, player_id) VALUES (@cup_id, @player_id) ON CONFLICT DO NOTHING;

-- name: LeaveCup :execrows
DELETE FROM arena_cup_players WHERE cup_id = @cup_id AND player_id = @player_id;

-- name: SeedCupPlayer :exec
UPDATE arena_cup_players SET seed = @seed, grp = @grp WHERE cup_id = @cup_id AND player_id = @player_id;

-- name: PlaceCupPlayer :exec
UPDATE arena_cup_players SET place = @place WHERE cup_id = @cup_id AND player_id = @player_id;

-- name: SetCupStatus :exec
UPDATE arena_cups
SET status = @status, round = @round, round_at = @round_at, knockout_from = coalesce(@knockout_from, knockout_from),
    finished_at = CASE WHEN @status IN ('finished', 'cancelled') THEN now() END
WHERE id = @id;

-- name: StartCupNow :exec
UPDATE arena_cups SET starts_at = @now WHERE id = @id AND status = 'registration';

-- name: InsertTie :one
INSERT INTO arena_cup_ties (cup_id, stage, round, grp, slot, p1, p2, status, winner)
VALUES (@cup_id, @stage, @round, @grp, @slot, @p1, @p2, @status, @winner)
RETURNING *;

-- name: CupTies :many
SELECT * FROM arena_cup_ties WHERE cup_id = @cup_id ORDER BY round, slot;

-- name: TieStarted :exec
UPDATE arena_cup_ties SET match_id = @match_id, status = 'playing' WHERE id = @id AND status = 'waiting';

-- name: TieDone :execrows
UPDATE arena_cup_ties SET status = 'done', winner = @winner, score1 = @score1, score2 = @score2, forfeit = @forfeit
WHERE id = @id AND status <> 'done';

-- name: TieSeat :exec
UPDATE arena_cup_ties SET p1 = CASE WHEN @first::bool THEN @player ELSE p1 END,
                          p2 = CASE WHEN @first::bool THEN p2 ELSE @player END
WHERE cup_id = @cup_id AND round = @round AND slot = @slot;

-- How a cup's match ended: its status, result and the two seats' points.
-- name: MatchOutcome :one
SELECT m.status, m.result,
       coalesce((SELECT points FROM arena_match_players WHERE match_id = m.id AND seat = 1), 0)::int AS points1,
       coalesce((SELECT points FROM arena_match_players WHERE match_id = m.id AND seat = 2), 0)::int AS points2
FROM arena_matches m WHERE m.id = @id;

-- The cup a player is still in, nearest first: one not started, or running
-- and not knocked out.
-- name: MyActiveCup :one
SELECT c.* FROM arena_cups c JOIN arena_cup_players p ON p.cup_id = c.id AND p.player_id = @player
WHERE c.status = 'registration'
   OR c.status = 'groups'
   OR c.status = 'knockout'
      AND EXISTS (SELECT 1 FROM arena_cup_ties t WHERE t.cup_id = c.id AND t.stage = 'knockout' AND (t.p1 = @player OR t.p2 = @player))
      AND NOT EXISTS (SELECT 1 FROM arena_cup_ties t WHERE t.cup_id = c.id AND t.stage = 'knockout' AND t.status = 'done'
                        AND (t.p1 = @player OR t.p2 = @player) AND t.winner IS DISTINCT FROM @player)
ORDER BY CASE WHEN c.status = 'registration' THEN 1 ELSE 0 END, c.starts_at
LIMIT 1;
