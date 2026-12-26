INSERT INTO settings(key,value) VALUES ('commission_freeze_days','7'),('commission_platform_percent','4')
ON CONFLICT (key) DO NOTHING;

ALTER TABLE subsites ADD COLUMN IF NOT EXISTS rebate_mode TEXT NOT NULL DEFAULT 'resale'
    CHECK (rebate_mode IN ('resale','self'));
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS upstream_subsite_id BIGINT REFERENCES subsites(id);
ALTER TABLE groups ADD COLUMN IF NOT EXISTS upstream_subsite_id BIGINT REFERENCES subsites(id);
ALTER TABLE agent_usage_settlements ADD COLUMN IF NOT EXISTS wallet_managed BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE IF NOT EXISTS subsite_commission_ledger (
    id BIGSERIAL PRIMARY KEY,
    subsite_id BIGINT NOT NULL REFERENCES subsites(id),
    source TEXT NOT NULL CHECK (source IN ('usage','image','refund_reversal','unfreeze','transfer_balance','redeem_issue','admin_adjust')),
    settlement_id BIGINT REFERENCES agent_usage_settlements(id),
    request_id TEXT,
    original_id BIGINT REFERENCES subsite_commission_ledger(id),
    operation_id TEXT,
    actor_id BIGINT REFERENCES users(id),
    reason TEXT,
    amount DECIMAL(20,8) NOT NULL,
    collected DECIMAL(20,8),
    purchase DECIMAL(20,8),
    rebate_mode TEXT,
    platform_percent NUMERIC(9,6),
    frozen BOOLEAN NOT NULL DEFAULT false,
    unlock_at TIMESTAMPTZ,
    redeem_id BIGINT,
    idempotency_key TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (CASE WHEN source='refund_reversal' THEN amount<0 AND original_id IS NOT NULL AND operation_id IS NOT NULL
                WHEN source='admin_adjust' THEN amount<>0 AND actor_id IS NOT NULL AND COALESCE(btrim(reason),'')<>''
                ELSE amount>0 END),
    CHECK (source NOT IN ('usage','image') OR (frozen AND unlock_at IS NOT NULL AND settlement_id IS NOT NULL)),
    CHECK (source<>'unfreeze' OR original_id IS NOT NULL)
);
CREATE UNIQUE INDEX IF NOT EXISTS subsite_commission_sale ON subsite_commission_ledger(settlement_id) WHERE settlement_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS subsite_commission_transition ON subsite_commission_ledger(original_id,source) WHERE original_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS subsite_commission_page ON subsite_commission_ledger(subsite_id,created_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS subsite_commission_due ON subsite_commission_ledger(subsite_id,unlock_at) WHERE frozen;

CREATE OR REPLACE FUNCTION reject_subsite_commission_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'commission ledger is append only';
END;
$$;
DROP TRIGGER IF EXISTS subsite_commission_immutable ON subsite_commission_ledger;
CREATE TRIGGER subsite_commission_immutable BEFORE UPDATE OR DELETE ON subsite_commission_ledger
    FOR EACH ROW EXECUTE FUNCTION reject_subsite_commission_mutation();
