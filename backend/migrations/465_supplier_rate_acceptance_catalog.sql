CREATE TABLE IF NOT EXISTS supplier_rate_products (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(120) NOT NULL UNIQUE,
    platform VARCHAR(64) NOT NULL DEFAULT '',
    account_type VARCHAR(64) NOT NULL DEFAULT '',
    plan_key VARCHAR(120) NOT NULL DEFAULT '',
    plan_value VARCHAR(120) NOT NULL DEFAULT '',
    rate NUMERIC(10,4) NOT NULL CHECK (rate >= 0),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_product_id BIGINT REFERENCES supplier_rate_products(id) ON DELETE SET NULL;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_rate_accepted BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_rate_previous DOUBLE PRECISION NULL CHECK (supplier_rate_previous >= 0);

ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_rate_source TEXT NOT NULL DEFAULT 'none';
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_matched_product BIGINT;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_rate_version BIGINT NOT NULL DEFAULT 0;

CREATE OR REPLACE FUNCTION supplier_rate_acceptance_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE price numeric(10,4); origin text; matched bigint;
BEGIN
    IF NEW.supplier_id IS NULL THEN RETURN NEW; END IF;
    IF TG_OP='UPDATE' AND OLD.supplier_id IS NOT NULL AND NEW.rate_multiplier IS DISTINCT FROM OLD.rate_multiplier THEN
        NEW.supplier_rate_override := TRUE;
    END IF;
    IF NEW.supplier_rate_override THEN
        price := NEW.rate_multiplier;
        origin := 'account_custom';
    ELSE
        SELECT default_settlement_rate INTO price FROM suppliers WHERE id=NEW.supplier_id;
        origin := 'supplier_custom';
        IF price IS NULL THEN
            SELECT id,rate INTO matched,price FROM supplier_rate_products
            WHERE enabled AND (id=NEW.supplier_product_id OR (NEW.supplier_product_id IS NULL
              AND (platform='' OR platform=NEW.platform) AND (account_type='' OR account_type=NEW.type)
              AND (plan_key='' OR NEW.credentials->>plan_key=plan_value)))
            ORDER BY (plan_key<>'') DESC,(platform<>'') DESC,(account_type<>'') DESC,id LIMIT 1;
            origin := CASE WHEN matched IS NULL THEN 'none' ELSE 'standard_product' END;
        END IF;
    END IF;
    IF TG_OP='INSERT' OR OLD.supplier_id IS DISTINCT FROM NEW.supplier_id OR OLD.supplier_rate_source<>origin
       OR OLD.supplier_matched_product IS DISTINCT FROM matched OR (price IS NOT NULL AND OLD.rate_multiplier IS DISTINCT FROM price) THEN
        IF OLD.supplier_id=NEW.supplier_id AND OLD.supplier_rate_source<>'none' THEN NEW.supplier_rate_previous := OLD.rate_multiplier; END IF;
        NEW.supplier_rate_version := NEW.supplier_rate_version+1;
        NEW.supplier_rate_accepted := FALSE;
        NEW.schedulable := FALSE;
        NEW.updated_at := NOW();
    END IF;
    NEW.supplier_rate_source := origin;
    NEW.supplier_matched_product := matched;
    NEW.rate_multiplier := COALESCE(price,NEW.rate_multiplier);
    IF NEW.supplier_review_status='rejected' OR price IS NULL THEN NEW.supplier_rate_accepted := FALSE; END IF;
    IF NEW.supplier_review_status<>'rejected' THEN
        NEW.supplier_review_status := CASE WHEN NEW.supplier_rate_accepted THEN 'approved' ELSE 'pending' END;
    END IF;
    IF NEW.schedulable AND NOT NEW.supplier_rate_accepted THEN
        RAISE EXCEPTION 'supplier account unavailable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS supplier_rate_acceptance_guard ON accounts;
CREATE TRIGGER supplier_rate_acceptance_guard BEFORE INSERT OR UPDATE OF schedulable,supplier_id,supplier_rate_accepted,supplier_review_status,rate_multiplier,supplier_rate_override,supplier_product_id,platform,type,credentials ON accounts
FOR EACH ROW EXECUTE FUNCTION supplier_rate_acceptance_guard();

CREATE OR REPLACE FUNCTION supplier_price_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    WITH removed AS (DELETE FROM account_groups WHERE account_id=NEW.id RETURNING group_id)
    INSERT INTO scheduler_outbox(event_type,account_id,payload)
    SELECT 'account_changed',NEW.id,jsonb_build_object('group_ids',COALESCE(jsonb_agg(group_id),'[]')) FROM removed;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS supplier_price_notify ON accounts;
CREATE TRIGGER supplier_price_notify AFTER UPDATE ON accounts FOR EACH ROW
WHEN (NEW.supplier_id IS NOT NULL AND NOT NEW.supplier_rate_accepted AND (OLD.supplier_rate_version<>NEW.supplier_rate_version OR OLD.supplier_rate_accepted OR OLD.supplier_review_status='approved')) EXECUTE FUNCTION supplier_price_notify();

CREATE OR REPLACE FUNCTION supplier_require_acceptance() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM accounts WHERE id=NEW.account_id AND supplier_id IS NOT NULL AND NOT supplier_rate_accepted FOR SHARE;
    IF FOUND THEN RAISE EXCEPTION 'supplier account unavailable' USING ERRCODE='23514'; END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS supplier_require_acceptance ON account_groups;
CREATE TRIGGER supplier_require_acceptance BEFORE INSERT OR UPDATE OF account_id,group_id ON account_groups FOR EACH ROW EXECUTE FUNCTION supplier_require_acceptance();

UPDATE accounts SET schedulable=false,supplier_rate_accepted=false WHERE supplier_id IS NOT NULL AND supplier_rate_version=0;
DELETE FROM account_groups USING accounts WHERE account_groups.account_id=accounts.id AND accounts.supplier_id IS NOT NULL AND NOT accounts.supplier_rate_accepted;

CREATE INDEX IF NOT EXISTS idx_supplier_rate_products_enabled ON supplier_rate_products(enabled, platform, account_type);
