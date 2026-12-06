-- The opt-in guard sweep must not scan all accounts when the feature is off.
CREATE INDEX IF NOT EXISTS idx_accounts_upstream_cost_guard_scan ON accounts(id)
WHERE deleted_at IS NULL AND status='active'
AND (extra#>>'{upstream_cost_guard,enabled}'='true'
 OR extra#>>'{upstream_cost_guard_state,held}'='true');
