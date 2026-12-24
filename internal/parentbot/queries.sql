-- The parents' Telegram bot (spec 43.4).

-- name: Offset :one
SELECT coalesce((SELECT update_offset FROM parent_bot_state WHERE id), 0)::bigint AS update_offset;

-- name: SaveOffset :exec
INSERT INTO parent_bot_state (id, update_offset) VALUES (true, @update_offset)
ON CONFLICT (id) DO UPDATE SET update_offset = EXCLUDED.update_offset;

-- name: Chat :one
SELECT chat_id, phone, lang, linked_at FROM parent_bot_chats WHERE chat_id = @chat_id;

-- name: SetLang :exec
INSERT INTO parent_bot_chats (chat_id, lang) VALUES (@chat_id, @lang)
ON CONFLICT (chat_id) DO UPDATE SET lang = EXCLUDED.lang, updated_at = now();

-- name: Link :exec
INSERT INTO parent_bot_chats (chat_id, phone, lang, linked_at) VALUES (@chat_id, @phone, @lang, now())
ON CONFLICT (chat_id) DO UPDATE SET phone = EXCLUDED.phone, linked_at = now(), updated_at = now();

-- name: Unlink :exec
DELETE FROM parent_bot_chats WHERE chat_id = @chat_id;

-- The active students whose parents' numbers have a phone (nobody when that
-- is more than max_students: a filler number, spec 12.5).
-- name: Children :many
SELECT st.client_id, st.first_name, st.last_name
FROM parent_contacts p JOIN students st ON st.client_id = p.student_client_id AND st.deactivated_at IS NULL
WHERE p.phone = @phone
  AND (SELECT count(*) FROM parent_contacts x JOIN students s ON s.client_id = x.student_client_id AND s.deactivated_at IS NULL
       WHERE x.phone = @phone) <= @max_students::int
ORDER BY st.first_name, st.client_id;
