-- Only personal holds can explain users.frozen_balance.
CREATE INDEX CONCURRENTLY IF NOT EXISTS batch_image_held_personal_user
    ON batch_image_money_holds(user_id) WHERE state = 'held' AND team_id IS NULL;

CREATE INDEX CONCURRENTLY IF NOT EXISTS usage_billing_pending_personal_user
    ON usage_billing_events (((payload->'command'->>'UserID')::bigint))
    WHERE state = 'pending' AND payload->'command'->>'team_id' IS NULL;

-- Keep receipt reconciliation scoped to lease-bearing events.
CREATE INDEX CONCURRENTLY IF NOT EXISTS usage_billing_funding_lease
    ON usage_billing_events ((payload->'command'->>'funding_lease_id'))
    WHERE payload->'command'->>'funding_lease_id' IS NOT NULL;
