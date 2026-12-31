-- Record the normalized client-facing request domain (Host / X-Forwarded-Host)
-- and bounded client<->site / site<->upstream transport timing breakdown on usage logs.
-- NULL preserves historical rows without fabricating values.
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS inbound_host VARCHAR(255),
    ADD COLUMN IF NOT EXISTS transport_timing JSONB;

COMMENT ON COLUMN usage_logs.inbound_host IS 'Normalized client-facing request host/domain (e.g. hk.example.com); NULL for historical rows';
COMMENT ON COLUMN usage_logs.transport_timing IS 'Bounded client-to-site and site-to-upstream transport timing summary (admin-only); NULL for historical rows';
