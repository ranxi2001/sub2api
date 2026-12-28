CREATE INDEX IF NOT EXISTS api_key_quota_delta_ledger_retention
    ON api_key_quota_delta_ledger (applied_at, id) WHERE applied;
