-- At most one unfinished import upload per user: each one may hold up to its whole zip on disk.
-- Older duplicates (possible under 0007) go first, as the janitor drops abandoned split uploads:
-- the row is deleted, and its pieces folder, now without a row, is swept by the temp rules.
DELETE FROM uploads u
WHERE u.options->>'purpose' = 'import' AND u.job_id IS NULL AND u.file_name IS NULL
  AND EXISTS (SELECT 1 FROM uploads n
              WHERE n.user_id = u.user_id AND n.options->>'purpose' = 'import'
                AND n.job_id IS NULL AND n.file_name IS NULL
                AND (n.created_at, n.id) > (u.created_at, u.id));
CREATE UNIQUE INDEX uploads_one_import ON uploads (user_id)
    WHERE options->>'purpose' = 'import' AND job_id IS NULL AND file_name IS NULL;
