-- One database retains its existing main site; existing users remain main-site users.
CREATE TABLE subsites (
 id BIGSERIAL PRIMARY KEY,
 owner_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','active','suspended','closed')),
 site_name VARCHAR(100) NOT NULL,
 site_subtitle VARCHAR(200) NOT NULL DEFAULT '',
 logo_url TEXT NOT NULL DEFAULT '',
 contact_url TEXT NOT NULL DEFAULT '',
 footer_text VARCHAR(500) NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uq_subsites_owner ON subsites(owner_user_id) WHERE status <> 'closed';
CREATE TABLE subsite_domains (
 id BIGSERIAL PRIMARY KEY,
 subsite_id BIGINT NOT NULL REFERENCES subsites(id),
 domain VARCHAR(253) NOT NULL UNIQUE,
 verification_token VARCHAR(64) NOT NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','verified','active','revoked')),
 verified_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE users ADD COLUMN subsite_id BIGINT REFERENCES subsites(id) ON DELETE RESTRICT;
CREATE INDEX idx_users_subsite ON users(subsite_id) WHERE subsite_id IS NOT NULL;
CREATE TABLE subsite_groups (
 subsite_id BIGINT NOT NULL REFERENCES subsites(id),
 group_id BIGINT NOT NULL REFERENCES groups(id),
 enabled BOOLEAN NOT NULL DEFAULT true,
 display_name VARCHAR(100) NOT NULL DEFAULT '',
 purchase_multiplier NUMERIC(12,6) NOT NULL CHECK(purchase_multiplier>=0 AND purchase_multiplier<=100),
 sell_multiplier NUMERIC(12,6) NOT NULL CHECK(sell_multiplier>=purchase_multiplier AND sell_multiplier<=100),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 PRIMARY KEY(subsite_id,group_id)
);
ALTER TABLE agent_usage_settlements ADD COLUMN subsite_id BIGINT REFERENCES subsites(id);
CREATE INDEX idx_agent_usage_subsite ON agent_usage_settlements(subsite_id,created_at,id) WHERE subsite_id IS NOT NULL;
INSERT INTO settings(key,value) VALUES ('subsites_enabled','false') ON CONFLICT(key) DO NOTHING;

ALTER TABLE agent_settlement_batches ADD COLUMN subsite_id BIGINT REFERENCES subsites(id);
