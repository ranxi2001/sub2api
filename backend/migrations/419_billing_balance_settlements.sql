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

-- Bound admission reads independently of queue length. A producer only takes
-- one stripe, immediately before commit. Never hold it across the usage INSERT.
CREATE TABLE IF NOT EXISTS billing_balance_pending (
    user_id BIGINT NOT NULL,
    stripe SMALLINT NOT NULL CHECK (stripe BETWEEN 0 AND 127),
    amount_usd NUMERIC NOT NULL CHECK (amount_usd >= 0 AND amount_usd < 'Infinity'::numeric),
    event_count BIGINT NOT NULL CHECK (event_count >= 0),
    PRIMARY KEY (user_id, stripe),
    CHECK ((event_count = 0) = (amount_usd = 0))
) WITH (fillfactor=70);
