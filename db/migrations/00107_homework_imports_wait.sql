-- +goose Up
-- A teacher's PDF whose reading can't go on now waits, and goes on by itself
-- (00100, spec 46.3): the AI is busy, or the office has to look at something.
SET LOCAL lock_timeout = '5s';
ALTER TABLE homework_imports
    ADD COLUMN waiting      text,                       -- why: busy, or an office problem's code; kept until the AI answers again
    ADD COLUMN busy_waits   integer NOT NULL DEFAULT 0, -- pauses in a row because nobody answered
    ADD COLUMN office_waits integer NOT NULL DEFAULT 0, -- and those for the office
    ADD COLUMN office_since timestamptz,                -- when the first of these began
    ADD COLUMN wait_until   timestamptz;                -- not taken before; null: not in a pause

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

-- What the reading of PDFs needs the office for: one row for each kind, and
-- each model the account may not use. Told once in the alerts chat.
CREATE TABLE homework_office_problems (
    code    text NOT NULL CHECK (code IN ('ai_key', 'ai_money', 'ai_model', 'ai_account', 'storage', 'month_limit')),
    model   text NOT NULL DEFAULT '',            -- ai_model's
    message text NOT NULL DEFAULT '',            -- the provider's words
    since   timestamptz NOT NULL DEFAULT now(),
    seen_at timestamptz NOT NULL DEFAULT now(),
    told_at timestamptz,
    over_at timestamptz,                         -- null: it still is
    PRIMARY KEY (code, model)
);

-- +goose Down
DROP TABLE homework_office_problems;
DROP TABLE homework_failures;
ALTER TABLE homework_imports DROP COLUMN waiting, DROP COLUMN busy_waits, DROP COLUMN office_waits, DROP COLUMN office_since, DROP COLUMN wait_until;
