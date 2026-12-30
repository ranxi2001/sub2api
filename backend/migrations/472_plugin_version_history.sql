CREATE TABLE IF NOT EXISTS sub2api_plugin_version_history (
    id BIGSERIAL PRIMARY KEY,
    plugin_id BIGINT NOT NULL UNIQUE REFERENCES sub2api_plugin_installations(id) ON DELETE CASCADE,
    version VARCHAR(64) NOT NULL,
    artifact_data BYTEA NOT NULL,
    signature_status VARCHAR(32) NOT NULL,
    installed_at TIMESTAMPTZ NOT NULL
);
