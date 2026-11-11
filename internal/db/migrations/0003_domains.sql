CREATE TABLE domains (origin text PRIMARY KEY, is_primary boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX domains_one_primary ON domains (is_primary) WHERE is_primary;
ALTER TABLE users ADD COLUMN default_domain text REFERENCES domains ON DELETE SET NULL;

INSERT INTO domains (origin, is_primary)
SELECT lower(rtrim(value, '/')), true FROM settings WHERE key = 'link_base_url';
DELETE FROM settings WHERE key = 'link_base_url';
