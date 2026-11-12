-- At most one unfinished import upload per user: each one may hold up to its whole zip on disk.
CREATE UNIQUE INDEX uploads_one_import ON uploads (user_id)
    WHERE options->>'purpose' = 'import' AND job_id IS NULL AND file_name IS NULL;
