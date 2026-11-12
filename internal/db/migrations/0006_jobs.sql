CREATE TABLE jobs (
    id bigserial PRIMARY KEY,
    user_id bigint REFERENCES users ON DELETE CASCADE,
    kind text NOT NULL,
    state text NOT NULL CHECK (state IN ('queued','running','done','failed')),
    params jsonb NOT NULL DEFAULT '{}',
    result jsonb NOT NULL DEFAULT '{}',
    error text,
    file text,
    size bigint,
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);

-- NULL users represent server jobs, with the same per-kind exclusion as user jobs.
CREATE UNIQUE INDEX jobs_active_user_kind ON jobs (user_id, kind)
    WHERE user_id IS NOT NULL AND state IN ('queued','running');
CREATE UNIQUE INDEX jobs_active_server_kind ON jobs (kind)
    WHERE user_id IS NULL AND state IN ('queued','running');
CREATE INDEX jobs_user_kind ON jobs (user_id, kind, id DESC);
CREATE INDEX jobs_finished_exports ON jobs (finished_at)
    WHERE kind = 'export' AND state IN ('done','failed');
