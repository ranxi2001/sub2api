-- One pre-dispatch intent per task. No prompt, credential or media URL here.
CREATE TABLE video_precharges (
    task_uuid UUID PRIMARY KEY REFERENCES video_tasks(id) ON DELETE RESTRICT,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    idempotency_hash TEXT,
    upstream_id VARCHAR(512),
    state TEXT NOT NULL CHECK (state IN ('reserved','sending','review','submitted','capture','refund','settled','refunded')),
    amount NUMERIC(20,8) NOT NULL CHECK (amount >= 0),
    event JSONB NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    due_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    key_windows TIMESTAMPTZ[],
    subscription_windows TIMESTAMPTZ[],
    platform_quota_id BIGINT,
    platform_windows TIMESTAMPTZ[],
    cache_dirty BOOLEAN NOT NULL DEFAULT true,
    final_at TIMESTAMPTZ,
    UNIQUE(user_id,api_key_id,idempotency_hash)
);
CREATE INDEX video_precharges_due ON video_precharges(due_at,task_uuid)
    WHERE state IN ('reserved','sending','submitted','capture','refund');

CREATE INDEX video_precharges_cache ON video_precharges(due_at,task_uuid) WHERE cache_dirty;
