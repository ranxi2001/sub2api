-- No credentials: a durable proxy binding exists before an accountless OAuth
-- request can authenticate or probe. Expired reservations do not affect load.
CREATE TABLE IF NOT EXISTS oauth_initial_proxy_reservations (
    id bigserial PRIMARY KEY,
    proxy_id bigint NOT NULL REFERENCES proxies(id),
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oauth_initial_proxy_reservations_expiry
    ON oauth_initial_proxy_reservations (expires_at);
CREATE INDEX IF NOT EXISTS idx_oauth_initial_proxy_reservations_proxy
    ON oauth_initial_proxy_reservations (proxy_id, expires_at);
