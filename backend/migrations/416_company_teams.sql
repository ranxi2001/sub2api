SET LOCAL lock_timeout = '5s';
-- 团队功能核心表（纯新增独立表，不修改既有热表）：
--   1. teams: 团队主体、独立钱包（balance / frozen_balance）、预算窗口与不可变分站锚点（subsite_id）；
--   2. team_members: 成员角色（owner/admin/member）、状态与个人配额；
--   3. team_invitations: 团队直邀与链接邀请（SHA-256 哈希令牌、使用次数与过期控制）；
--   4. team_wallet_ledger: 幂等团队钱包划转不可变账本（deposit / withdraw / admin_adjust）；
--   5. team_usage_daily: 团队按成员日维度增量用量汇总表。

CREATE TABLE IF NOT EXISTS teams (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(100) NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    owner_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    subsite_id BIGINT NULL REFERENCES subsites(id) ON DELETE RESTRICT,
    status VARCHAR(20) NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'disabled')),
    balance NUMERIC(20,8) NOT NULL DEFAULT 0,
    frozen_balance NUMERIC(20,8) NOT NULL DEFAULT 0
        CHECK (frozen_balance >= 0),
    max_members INTEGER NOT NULL DEFAULT 20
        CHECK (max_members >= 1 AND max_members <= 10000),
    max_api_keys INTEGER NOT NULL DEFAULT 50
        CHECK (max_api_keys >= 1 AND max_api_keys <= 10000),
    allow_member_key_creation BOOLEAN NOT NULL DEFAULT TRUE,
    daily_limit_usd NUMERIC(20,8) NULL
        CHECK (daily_limit_usd IS NULL OR daily_limit_usd >= 0),
    daily_usage_usd NUMERIC(20,8) NOT NULL DEFAULT 0
        CHECK (daily_usage_usd >= 0),
    daily_window_start TIMESTAMPTZ NULL,
    monthly_limit_usd NUMERIC(20,8) NULL
        CHECK (monthly_limit_usd IS NULL OR monthly_limit_usd >= 0),
    monthly_usage_usd NUMERIC(20,8) NOT NULL DEFAULT 0
        CHECK (monthly_usage_usd >= 0),
    monthly_window_start TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_teams_owner_user_id
    ON teams (owner_user_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_teams_subsite_status
    ON teams (subsite_id, status)
    WHERE deleted_at IS NULL;

CREATE OR REPLACE FUNCTION prevent_team_subsite_reassignment()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.subsite_id IS DISTINCT FROM NEW.subsite_id THEN
        RAISE EXCEPTION 'teams.subsite_id cannot be reassigned from % to %', OLD.subsite_id, NEW.subsite_id
            USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_teams_subsite_id_immutable ON teams;
CREATE TRIGGER trg_teams_subsite_id_immutable
    BEFORE UPDATE OF subsite_id ON teams
    FOR EACH ROW
    EXECUTE FUNCTION prevent_team_subsite_reassignment();

CREATE TABLE IF NOT EXISTS team_members (
    id BIGSERIAL PRIMARY KEY,
    team_id BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role VARCHAR(20) NOT NULL DEFAULT 'member'
        CHECK (role IN ('owner', 'admin', 'member')),
    status VARCHAR(20) NOT NULL DEFAULT 'active'
        CHECK (status IN ('active', 'suspended', 'removed')),
    quota_limit NUMERIC(20,8) NOT NULL DEFAULT 0
        CHECK (quota_limit >= 0),
    quota_used NUMERIC(20,8) NOT NULL DEFAULT 0
        CHECK (quota_used >= 0),
    invited_by BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_team_members_active_pair
    ON team_members (team_id, user_id)
    WHERE deleted_at IS NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_team_members_owner
    ON team_members (team_id)
    WHERE role = 'owner' AND status = 'active' AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_team_members_user_status
    ON team_members (user_id, status)
    WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS team_invitations (
    id BIGSERIAL PRIMARY KEY,
    team_id BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    inviter_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    invitee_user_id BIGINT NULL REFERENCES users(id) ON DELETE CASCADE,
    invitee_email VARCHAR(255) NOT NULL DEFAULT '',
    invite_type VARCHAR(16) NOT NULL
        CHECK (invite_type IN ('direct', 'link')),
    role VARCHAR(20) NOT NULL DEFAULT 'member'
        CHECK (role IN ('admin', 'member')),
    token_hash CHAR(64) NOT NULL UNIQUE,
    token_prefix VARCHAR(16) NOT NULL,
    max_uses INTEGER NOT NULL DEFAULT 1
        CHECK (max_uses >= 1),
    used_count INTEGER NOT NULL DEFAULT 0
        CHECK (used_count >= 0),
    status VARCHAR(20) NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'accepted', 'declined', 'revoked', 'expired')),
    expires_at TIMESTAMPTZ NOT NULL,
    accepted_by BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    accepted_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_team_invitations_team_status
    ON team_invitations (team_id, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_team_invitations_invitee_user
    ON team_invitations (invitee_user_id, status)
    WHERE invitee_user_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_team_invitations_invitee_email
    ON team_invitations (LOWER(invitee_email), status)
    WHERE invitee_email <> '';

CREATE TABLE IF NOT EXISTS team_wallet_ledger (
    id BIGSERIAL PRIMARY KEY,
    team_id BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    actor_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    action VARCHAR(32) NOT NULL
        CHECK (action IN ('deposit', 'withdraw', 'admin_adjust')),
    amount NUMERIC(20,8) NOT NULL,
    team_balance_after NUMERIC(20,8) NOT NULL,
    user_balance_after NUMERIC(20,8) NULL,
    ref_id VARCHAR(128) NOT NULL,
    note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT uq_team_wallet_ledger_ref UNIQUE (team_id, ref_id)
);

CREATE INDEX IF NOT EXISTS idx_team_wallet_ledger_team_created
    ON team_wallet_ledger (team_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS team_usage_daily (
    team_id BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL,
    bucket_date DATE NOT NULL,
    requests BIGINT NOT NULL DEFAULT 0,
    input_tokens BIGINT NOT NULL DEFAULT 0,
    output_tokens BIGINT NOT NULL DEFAULT 0,
    cache_tokens BIGINT NOT NULL DEFAULT 0,
    total_cost NUMERIC(20,8) NOT NULL DEFAULT 0,
    actual_cost NUMERIC(20,8) NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (team_id, user_id, bucket_date)
);

ALTER TABLE api_keys ADD COLUMN team_id BIGINT REFERENCES teams(id) ON DELETE RESTRICT;
CREATE INDEX idx_api_keys_team_user ON api_keys(team_id,user_id) WHERE team_id IS NOT NULL;
CREATE FUNCTION prevent_api_key_team_reassignment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.team_id IS DISTINCT FROM NEW.team_id THEN RAISE EXCEPTION 'api key funding scope is immutable'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER api_key_team_immutable BEFORE UPDATE OF team_id ON api_keys FOR EACH ROW EXECUTE FUNCTION prevent_api_key_team_reassignment();
-- Durable request fences prevent wallet withdrawal while work or billing is pending.
-- Unknown/crashed requests are retained for reconciliation, never silently expired.
CREATE TABLE team_request_leases (
 id TEXT PRIMARY KEY,
 team_id BIGINT NOT NULL REFERENCES teams(id),
 user_id BIGINT NOT NULL REFERENCES users(id),
 api_key_id BIGINT NOT NULL REFERENCES api_keys(id),
 reserved_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK(reserved_amount>=0),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_team_request_leases_team ON team_request_leases(team_id);
ALTER TABLE usage_billing_quotes ADD COLUMN debited_team_id BIGINT REFERENCES teams(id);
INSERT INTO settings(key,value) VALUES ('teams_enabled','false') ON CONFLICT(key) DO NOTHING;

ALTER TABLE usage_billing_quotes DROP CONSTRAINT usage_quote_wallet_debit_valid;
ALTER TABLE usage_billing_quotes ADD CONSTRAINT usage_quote_wallet_debit_valid CHECK (
 (debited_user_id IS NULL AND debited_team_id IS NULL AND wallet_debit IS NULL) OR
 ((debited_user_id IS NULL) <> (debited_team_id IS NULL)) AND wallet_debit IS NOT NULL AND wallet_debit>0 AND wallet_debit<'Infinity'::numeric
);

CREATE TABLE personal_transfer_leases (
 id TEXT PRIMARY KEY,
 user_id BIGINT NOT NULL REFERENCES users(id),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_personal_transfer_leases_user ON personal_transfer_leases(user_id);

ALTER TABLE batch_image_jobs ADD COLUMN team_id BIGINT REFERENCES teams(id),ADD COLUMN agent_pricing JSONB;
ALTER TABLE batch_image_money_holds ADD COLUMN team_id BIGINT REFERENCES teams(id);
