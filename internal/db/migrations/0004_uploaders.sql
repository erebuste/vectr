CREATE TABLE uploaders (id bigserial PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE, name text NOT NULL, token_hash bytea NOT NULL UNIQUE, settings jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now(), last_used_at timestamptz);
INSERT INTO uploaders (user_id, name, token_hash) SELECT id, 'Default', token_hash FROM users WHERE token_hash IS NOT NULL;
ALTER TABLE users DROP COLUMN token_hash;
