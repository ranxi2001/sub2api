-- Remote metadata and observation state only. Secrets remain in account credentials.
CREATE TABLE IF NOT EXISTS upstream_pools (
    id BIGSERIAL PRIMARY KEY,
    revision BIGINT NOT NULL DEFAULT 1,
    name TEXT NOT NULL UNIQUE,
    config JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_accounts_upstream_pool
    ON accounts ((extra->>'upstream_pool_id')) WHERE deleted_at IS NULL AND extra ? 'upstream_pool_id';
