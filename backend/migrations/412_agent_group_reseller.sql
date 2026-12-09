ALTER TABLE user_affiliates
    ADD COLUMN IF NOT EXISTS is_agent BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS agent_group_rates (
    agent_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    purchase_multiplier DECIMAL(12,6) NOT NULL CHECK (purchase_multiplier >= 0 AND purchase_multiplier <= 100),
    sell_multiplier DECIMAL(12,6) NOT NULL CHECK (sell_multiplier >= purchase_multiplier AND sell_multiplier <= 100),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (agent_user_id, group_id)
);

CREATE INDEX IF NOT EXISTS idx_agent_group_rates_group_id
    ON agent_group_rates(group_id);

COMMENT ON TABLE agent_group_rates IS '代理商已有分组的进货倍率与卖出倍率';
COMMENT ON COLUMN agent_group_rates.purchase_multiplier IS '平台为代理商设置的分组进货倍率';
COMMENT ON COLUMN agent_group_rates.sell_multiplier IS '代理商对自己邀请客户设置的分组卖出倍率';

CREATE TABLE IF NOT EXISTS agent_usage_settlements (
    id BIGSERIAL PRIMARY KEY,
    request_id TEXT NOT NULL,
    api_key_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    agent_user_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    actual_cost DECIMAL(20,8) NOT NULL,
    purchase_multiplier DECIMAL(12,6) NOT NULL,
    sell_multiplier DECIMAL(12,6) NOT NULL,
    base_cost DECIMAL(20,8) NOT NULL,
    purchase_amount DECIMAL(20,8) NOT NULL,
    commission_amount DECIMAL(20,8) NOT NULL,
    kind VARCHAR(16) NOT NULL DEFAULT 'accrual',
    original_id BIGINT REFERENCES agent_usage_settlements(id),
    operation_id VARCHAR(128),
    settlement_status VARCHAR(16) NOT NULL DEFAULT 'pending',
    settled_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (request_id, api_key_id, kind),
    UNIQUE (operation_id),
    CHECK (kind IN ('accrual', 'refund')),
    CHECK(actual_cost = purchase_amount + commission_amount),
    CHECK((kind='accrual' AND original_id IS NULL) OR (kind='refund' AND original_id IS NOT NULL)),
    CHECK (purchase_multiplier >= 0 AND purchase_multiplier <= 100),
    CHECK (sell_multiplier >= purchase_multiplier AND sell_multiplier <= 100),
    CHECK (settlement_status IN ('pending','settled')),
    CHECK ((kind = 'accrual' AND actual_cost >= 0 AND purchase_amount >= 0 AND commission_amount >= 0) OR (kind = 'refund' AND actual_cost <= 0 AND purchase_amount <= 0 AND commission_amount <= 0))
);

CREATE INDEX IF NOT EXISTS idx_agent_usage_settlements_agent_created
    ON agent_usage_settlements(agent_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_agent_usage_settlements_user_created
    ON agent_usage_settlements(user_id, created_at DESC);

COMMENT ON TABLE agent_usage_settlements IS '按调用价格快照记录代理商进货额与分润';

CREATE TABLE IF NOT EXISTS agent_settlement_batches (
    id BIGSERIAL PRIMARY KEY,
    agent_user_id BIGINT NOT NULL,
    operation_id VARCHAR(128) NOT NULL UNIQUE,
    amount DECIMAL(20,8) NOT NULL,
    entry_count INTEGER NOT NULL,
    actor_user_id BIGINT NOT NULL,
    period_start TIMESTAMPTZ NOT NULL,
    period_end TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
ALTER TABLE agent_usage_settlements ADD COLUMN IF NOT EXISTS settlement_batch_id BIGINT REFERENCES agent_settlement_batches(id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_settlement_refund_original ON agent_usage_settlements(original_id) WHERE kind = 'refund';

CREATE INDEX IF NOT EXISTS idx_agent_usage_pending ON agent_usage_settlements(agent_user_id,created_at,id) WHERE settlement_status='pending';

CREATE INDEX IF NOT EXISTS idx_agent_ledger_cursor ON agent_usage_settlements(agent_user_id,id DESC);
