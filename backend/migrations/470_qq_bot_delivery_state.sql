-- Persist one no-replay boundary for each QQ msg_seq within a job.
CREATE TABLE IF NOT EXISTS qq_bot_job_deliveries (
    job_id TEXT NOT NULL REFERENCES qq_bot_jobs(id) ON DELETE CASCADE,
    msg_seq INTEGER NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    sent_at TIMESTAMPTZ,
    PRIMARY KEY (job_id, msg_seq)
);
