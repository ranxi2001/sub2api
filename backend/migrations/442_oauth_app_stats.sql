CREATE INDEX IF NOT EXISTS oauth_binding_history ON oauth_app_bindings(grant_id, api_key_id);
CREATE INDEX IF NOT EXISTS oauth_active_grants_by_app ON oauth_app_grants(app_id, id DESC)
    WHERE granted_at IS NOT NULL AND revoked_at IS NULL;
