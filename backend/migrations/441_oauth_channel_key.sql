-- Retire only the ordinary key owned by this grant. Retain billing attribution.
CREATE FUNCTION oauth_revoke_channel() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE oauth_app_bindings b SET retired_at=now() FROM api_keys k
      WHERE b.grant_id=NEW.id AND b.retired_at IS NULL AND k.id=b.api_key_id AND k.key LIKE 'sk-app.%';
    RETURN NEW;
END $$;
CREATE TRIGGER oauth_channel_revoked AFTER UPDATE OF revoked_at ON oauth_app_grants
FOR EACH ROW WHEN (NEW.revoked_at IS NOT NULL) EXECUTE FUNCTION oauth_revoke_channel();

CREATE OR REPLACE FUNCTION oauth_retire_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE api_keys SET status='disabled',deleted_at=now(),updated_at=now()
      WHERE id=NEW.api_key_id AND (key LIKE 'app:%' OR key LIKE 'sk-app.%') AND deleted_at IS NULL;
    RETURN NEW;
END $$;
CREATE TRIGGER oauth_channel_guard AFTER UPDATE OF key,group_id,user_id,status,deleted_at ON api_keys
FOR EACH ROW WHEN (OLD.key LIKE 'sk-app.%') EXECUTE FUNCTION oauth_protect_binding();
CREATE TRIGGER oauth_channel_late_quota AFTER UPDATE OF quota_used ON api_keys
FOR EACH ROW WHEN (OLD.deleted_at IS NOT NULL AND OLD.key LIKE 'sk-app.%' AND NEW.quota_used>OLD.quota_used)
EXECUTE FUNCTION oauth_carry_late_quota();
