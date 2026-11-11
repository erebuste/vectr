ALTER TABLE users ADD COLUMN upload_defaults jsonb NOT NULL DEFAULT '{}';
ALTER TABLE files ADD COLUMN keep_name boolean NOT NULL DEFAULT false;
