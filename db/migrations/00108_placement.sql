-- +goose Up
ALTER TABLE auth_sessions ADD COLUMN verified_login_phone text;
CREATE TABLE placement_attempts (
 id bigserial PRIMARY KEY,
 ticket_hash bytea UNIQUE NOT NULL,
 subject text NOT NULL CHECK(subject IN ('math','english')),
 started_at timestamptz NOT NULL DEFAULT now(),
 finished_at timestamptz,
 first_name text, last_name text, phone text,
 answers jsonb,
 score smallint CHECK(score BETWEEN 200 AND 800),
 level text CHECK(level IN ('foundation','pre-sat','advanced')),
 student integer REFERENCES students(client_id) ON UPDATE CASCADE ON DELETE CASCADE
);
CREATE INDEX placement_student ON placement_attempts(student,finished_at DESC) WHERE student IS NOT NULL;
CREATE INDEX placement_contacts ON placement_attempts(id DESC) WHERE phone IS NOT NULL;
-- +goose Down
DROP TABLE placement_attempts;
ALTER TABLE auth_sessions DROP COLUMN verified_login_phone;
