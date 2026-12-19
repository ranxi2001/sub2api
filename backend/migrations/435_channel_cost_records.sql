-- Manual top-up ledger. Names are snapshots, so account/channel removal cannot
-- erase historical spending. This ledger does not participate in usage billing.
CREATE TABLE channel_cost_records (
    id BIGSERIAL PRIMARY KEY,
    request_id UUID NOT NULL UNIQUE,
    channel_key TEXT NOT NULL CHECK (length(channel_key) BETWEEN 1 AND 2048),
    channel_name TEXT NOT NULL,
    amount NUMERIC(14,2) NOT NULL CHECK (amount > 0 AND amount < 1000000000000),
    currency TEXT NOT NULL CHECK (currency IN ('CNY', 'USD')),
    recharged_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by BIGINT NOT NULL
);
CREATE INDEX channel_cost_records_time ON channel_cost_records(recharged_at DESC, id DESC);
CREATE INDEX channel_cost_records_channel_time ON channel_cost_records(channel_key, recharged_at DESC, id DESC);
