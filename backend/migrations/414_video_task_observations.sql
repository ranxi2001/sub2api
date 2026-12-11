-- Only observed metadata. Media URLs and billing facts stay in their original
-- systems; no financial data is copied into this task table.
ALTER TABLE video_tasks
    ADD COLUMN IF NOT EXISTS group_id BIGINT,
    ADD COLUMN IF NOT EXISTS platform VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS refreshed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS refresh_requested_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS completed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS refresh_error VARCHAR(32) NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS outputs JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS output_count INTEGER,
    ADD COLUMN IF NOT EXISTS observed_resolution VARCHAR(64),
    ADD COLUMN IF NOT EXISTS video_duration_seconds DOUBLE PRECISION;

CREATE INDEX IF NOT EXISTS video_tasks_owner_model_created_idx
    ON video_tasks (user_id, model, created_at DESC, id DESC);
