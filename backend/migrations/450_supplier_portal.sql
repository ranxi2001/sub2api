CREATE TABLE IF NOT EXISTS suppliers (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    contact_name VARCHAR(255) NOT NULL DEFAULT '',
    contact_info TEXT NOT NULL DEFAULT '',
    settlement_note TEXT NOT NULL DEFAULT '',
    status VARCHAR(32) NOT NULL DEFAULT 'active',
    mature_provider_id BIGINT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_suppliers_status ON suppliers(status) WHERE deleted_at IS NULL;

ALTER TABLE users ADD COLUMN IF NOT EXISTS supplier_id BIGINT NULL;
CREATE INDEX IF NOT EXISTS idx_users_supplier_id ON users(supplier_id) WHERE supplier_id IS NOT NULL;

ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_id BIGINT NULL;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_review_status VARCHAR(32) NOT NULL DEFAULT 'none';
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_reviewed_by BIGINT NULL;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_reviewed_at TIMESTAMPTZ NULL;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_declared_rate DOUBLE PRECISION NULL;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supply_allow_distillation_group BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supply_forbid_distillation BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supply_forbid_coding_annotation BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX IF NOT EXISTS idx_accounts_supplier_id ON accounts(supplier_id) WHERE supplier_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_accounts_supplier_review_status ON accounts(supplier_review_status) WHERE supplier_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS supplier_rate_changes (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    supplier_id BIGINT NOT NULL REFERENCES suppliers(id) ON DELETE CASCADE,
    old_rate DOUBLE PRECISION NOT NULL,
    new_rate DOUBLE PRECISION NOT NULL,
    changed_by BIGINT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_supplier_rate_changes_supplier_created
    ON supplier_rate_changes(supplier_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_supplier_rate_changes_account_created
    ON supplier_rate_changes(account_id, created_at DESC);
