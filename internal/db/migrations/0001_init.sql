CREATE TABLE users (id bigserial PRIMARY KEY, username text NOT NULL UNIQUE, password_hash text NOT NULL,
  role text NOT NULL CHECK (role IN ('admin','user')), token_hash bytea UNIQUE, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE sessions (token_hash bytea PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE, expires_at timestamptz NOT NULL);
CREATE TABLE invites (code text PRIMARY KEY, created_by bigint NOT NULL REFERENCES users ON DELETE CASCADE, expires_at timestamptz,
  used_by bigint REFERENCES users ON DELETE SET NULL, used_at timestamptz, created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE files (id bigserial PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE, name text NOT NULL UNIQUE,
  original_name text NOT NULL DEFAULT '', mime text NOT NULL, kind text NOT NULL CHECK (kind IN ('image','gif','video','text','other')),
  size bigint NOT NULL, application text, password_hash text, max_views int, views int NOT NULL DEFAULT 0, expires_at timestamptz,
  duration_ms int, thumb_state text NOT NULL DEFAULT 'pending' CHECK (thumb_state IN ('pending','done','failed','none')),
  created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX files_user_created ON files (user_id, created_at DESC, id DESC);
CREATE INDEX files_user_app ON files (user_id, application, created_at DESC, id DESC);
CREATE TABLE uploads (id uuid PRIMARY KEY, user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE, filename text NOT NULL,
  size bigint NOT NULL, chunk_bytes bigint NOT NULL, options jsonb NOT NULL DEFAULT '{}', created_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE settings (key text PRIMARY KEY, value text NOT NULL);
