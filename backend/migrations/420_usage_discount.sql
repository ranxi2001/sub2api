-- Published rules and dated grants are independent of the editable settings draft.
CREATE TABLE IF NOT EXISTS usage_discount_policy (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    revision bigint NOT NULL DEFAULT 0,
    enabled boolean NOT NULL DEFAULT false,
    rules jsonb,
    starts_at timestamptz,
    ends_at timestamptz,
    grants_count integer NOT NULL DEFAULT 0
);
INSERT INTO usage_discount_policy(singleton) VALUES(true) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS usage_discount_grants (
    user_id bigint NOT NULL,
    group_id bigint NOT NULL,
    starts_at timestamptz NOT NULL,
    ends_at timestamptz NOT NULL,
    base_rate numeric NOT NULL,
    rate numeric NOT NULL CHECK (rate > 0 AND rate < base_rate),
    PRIMARY KEY(user_id, group_id, starts_at)
);
CREATE INDEX IF NOT EXISTS usage_discount_grants_expiry ON usage_discount_grants(ends_at);
