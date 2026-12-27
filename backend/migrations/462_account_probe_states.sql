CREATE UNIQUE INDEX IF NOT EXISTS scheduled_test_probe_account_unique
 ON scheduled_test_plans(account_id) WHERE pelican_config->>'probe_monitor' = 'true';

CREATE TABLE IF NOT EXISTS account_probe_states (
 account_id BIGINT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
 plan_id BIGINT NOT NULL UNIQUE REFERENCES scheduled_test_plans(id) ON DELETE CASCADE,
 caliber TEXT NOT NULL DEFAULT 'direct_serial' CHECK (caliber = 'direct_serial'),
 run_count BIGINT NOT NULL DEFAULT 0,
 last_started_at TIMESTAMPTZ,
 last_ciallo_attempt TIMESTAMPTZ,
 score DOUBLE PRECISION NOT NULL DEFAULT 0,
 grade TEXT NOT NULL DEFAULT '',
 dog_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
 dog_valid_samples INTEGER NOT NULL DEFAULT 0,
 ciallo_verdict TEXT NOT NULL DEFAULT '',
 ciallo_at TIMESTAMPTZ,
 avg_latency_ms DOUBLE PRECISION NOT NULL DEFAULT 0,
 success_rate DOUBLE PRECISION NOT NULL DEFAULT 0,
 score_history JSONB NOT NULL DEFAULT '[]',
 last_deep_at TIMESTAMPTZ,
 last_deep_verdict TEXT NOT NULL DEFAULT '',
 last_deep_score DOUBLE PRECISION NOT NULL DEFAULT 0,
 last_deep_reason TEXT NOT NULL DEFAULT '',
 deep_history JSONB NOT NULL DEFAULT '[]',
 updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
COMMENT ON COLUMN account_probe_states.caliber IS 'direct_serial only; gateway_pool_concurrent needs separate group/key identity and must never be averaged with account scores';
