-- One row per normalized static IP, shared across proxy entries and instances.
-- Keep only the latest Beijing calendar day; never store credentials or accounts.
CREATE TABLE IF NOT EXISTS oauth_initial_proxy_daily_usage (
    ip inet PRIMARY KEY,
    usage_date date NOT NULL,
    usage_count bigint NOT NULL CHECK (usage_count > 0)
);
