CREATE TABLE IF NOT EXISTS ai_ops_fallback_policies (
 id BIGSERIAL PRIMARY KEY,
 group_id BIGINT NOT NULL REFERENCES groups(id), model TEXT NOT NULL,
 revision BIGINT NOT NULL DEFAULT 1, config JSONB NOT NULL,
 actor_id BIGINT NOT NULL, updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 UNIQUE(group_id,model)
);
CREATE TABLE IF NOT EXISTS ai_ops_capacity_incidents (
 id UUID PRIMARY KEY, policy_id BIGINT NOT NULL REFERENCES ai_ops_fallback_policies(id),
 status TEXT NOT NULL, data JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX IF NOT EXISTS ai_ops_capacity_incident_active ON ai_ops_capacity_incidents(policy_id)
 WHERE status IN ('observing','blocked','propagation_pending','observing_recovery','inconclusive');
CREATE INDEX IF NOT EXISTS ai_ops_capacity_incident_recent ON ai_ops_capacity_incidents(updated_at DESC);
