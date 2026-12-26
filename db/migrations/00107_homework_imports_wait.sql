-- +goose Up
-- A teacher's PDF whose reading can't go on now waits, and goes on by itself
-- (00100, spec 46.3): the AI is busy, or the office has to look at something.
SET LOCAL lock_timeout = '5s';
ALTER TABLE homework_imports
    ADD COLUMN waiting     text,                       -- why: busy, or an office problem's code; kept until the AI answers again
    ADD COLUMN waits       integer NOT NULL DEFAULT 0, -- pauses in a row
    ADD COLUMN waits_since timestamptz,                -- when the first of them began
    ADD COLUMN wait_until  timestamptz;                -- not taken before; null: not in a pause

-- Each request of a reading that failed, for the office to see the cause:
-- never what a page says.
CREATE TABLE homework_failures (
    id         bigserial PRIMARY KEY,
    import_id  bigint NOT NULL REFERENCES homework_imports ON DELETE CASCADE,
    at         timestamptz NOT NULL DEFAULT now(),
    step       text NOT NULL,
    page       integer,                  -- of the PDF; null: more than one
    model      text NOT NULL DEFAULT '',
    status     integer,                  -- of the answer; null: there was none
    kind       text NOT NULL DEFAULT '', -- the provider's name for it, or the reason the answer stopped
    request_id text NOT NULL DEFAULT '',
    message    text NOT NULL DEFAULT '',
    tokens_out bigint NOT NULL DEFAULT 0
);
CREATE INDEX homework_failures_import ON homework_failures (import_id, id);
CREATE INDEX homework_failures_age ON homework_failures (at);

-- What stops the reading of PDFs until the office does something: one row for
-- each kind, told once in the alerts chat.
CREATE TABLE homework_office_problems (
    code    text PRIMARY KEY CHECK (code IN ('ai_key', 'ai_money', 'ai_model', 'ai_account', 'storage', 'month_limit')),
    message text NOT NULL DEFAULT '',            -- the provider's words
    since   timestamptz NOT NULL DEFAULT now(),
    told_at timestamptz,
    over_at timestamptz                          -- null: it still is
);

-- +goose Down
DROP TABLE homework_office_problems;
DROP TABLE homework_failures;
ALTER TABLE homework_imports DROP COLUMN waiting, DROP COLUMN waits, DROP COLUMN waits_since, DROP COLUMN wait_until;
