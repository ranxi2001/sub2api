-- Pending only. The dedup key and quoted usage outlive the queue. A worker
-- removes an event only in the transaction that debits its wallet and records
-- wallet_debit. Retries change scheduling metadata, never the monetary payload.
CREATE TABLE IF NOT EXISTS billing_balance_settlements (
    id BIGSERIAL PRIMARY KEY,
    request_id VARCHAR(255) NOT NULL CHECK (btrim(request_id) <> ''),
    api_key_id BIGINT NOT NULL CHECK (api_key_id > 0),
    request_fingerprint VARCHAR(64) NOT NULL,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    amount_usd NUMERIC(20,8) NOT NULL CHECK (amount_usd > 0 AND amount_usd < 'Infinity'::numeric),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    UNIQUE (request_id, api_key_id)
);
CREATE INDEX IF NOT EXISTS idx_billing_balance_settlements_ready
    ON billing_balance_settlements (available_at, id);
CREATE INDEX IF NOT EXISTS idx_billing_balance_settlements_user
    ON billing_balance_settlements (user_id, created_at) INCLUDE (amount_usd);
