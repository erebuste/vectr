-- A split upload with the import purpose becomes a job, not a file; kept so a retried complete
-- gets the same job.
ALTER TABLE uploads ADD COLUMN job_id bigint;
