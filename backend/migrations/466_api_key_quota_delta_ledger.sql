CREATE TABLE IF NOT EXISTS api_key_quota_delta_ledger (
    id BIGSERIAL PRIMARY KEY,
    api_key_id BIGINT NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    delta NUMERIC(30,12) NOT NULL CHECK (delta <> 0),
    idempotency_key TEXT NOT NULL,
    source TEXT NOT NULL,
    applied BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    applied_at TIMESTAMPTZ,
    UNIQUE (api_key_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS api_key_quota_delta_ledger_pending
    ON api_key_quota_delta_ledger (id, api_key_id)
    WHERE applied = FALSE;
