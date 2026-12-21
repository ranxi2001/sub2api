-- Unreleased channel recharge feature: no changes to routing or profit accounting.
-- channel_id identifies the existing account-ops group, not an upstream catalog ID.
-- Names are event-time snapshots. Keep records after a channel is removed.
CREATE TABLE channel_cost_records (
    id BIGSERIAL PRIMARY KEY,
    request_id UUID NOT NULL UNIQUE,
    channel_id TEXT NOT NULL CHECK (length(channel_id) BETWEEN 1 AND 128),
    channel_name TEXT NOT NULL,
    amount NUMERIC(14,2) NOT NULL CHECK (amount > 0 AND amount < 1000000000000),
    currency TEXT NOT NULL CHECK (currency IN ('CNY', 'USD')),
    payment_method TEXT NOT NULL CHECK (payment_method IN ('wechat', 'alipay', 'binance', 'okx')),
    recharged_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_by BIGINT NOT NULL
);
CREATE INDEX channel_cost_records_time ON channel_cost_records(recharged_at DESC, id DESC);
CREATE INDEX channel_cost_records_channel_time ON channel_cost_records(channel_id, recharged_at DESC, id DESC);
CREATE INDEX channel_cost_records_method_time ON channel_cost_records(payment_method, recharged_at DESC, id DESC);
