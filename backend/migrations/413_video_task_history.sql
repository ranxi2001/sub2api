-- Accepted video task metadata is not a billing ledger. Historical Redis-only
-- tasks cannot be reconstructed reliably and are deliberately not backfilled.
-- Key/account references survive their deletion; owner deletion erases history.
CREATE TABLE IF NOT EXISTS video_tasks (
    id UUID PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id BIGINT NOT NULL,
    account_id BIGINT NOT NULL,
    task_id VARCHAR(512) NOT NULL,
    model VARCHAR(255) NOT NULL,
    protocol VARCHAR(64) NOT NULL,
    endpoint VARCHAR(255) NOT NULL,
    status VARCHAR(32) NOT NULL DEFAULT 'submitted',
    prompt_summary TEXT,
    requested_resolution VARCHAR(64),
    requested_duration_seconds INTEGER,
    created_at TIMESTAMPTZ NOT NULL,
    UNIQUE (user_id, api_key_id, task_id)
);

CREATE INDEX IF NOT EXISTS video_tasks_owner_created_idx
    ON video_tasks (user_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS video_tasks_owner_key_created_idx
    ON video_tasks (user_id, api_key_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS video_tasks_owner_status_created_idx
    ON video_tasks (user_id, status, created_at DESC, id DESC);
