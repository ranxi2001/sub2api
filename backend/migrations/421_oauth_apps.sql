CREATE TABLE IF NOT EXISTS oauth_apps (
    id bigserial PRIMARY KEY,
    site_id bigint NOT NULL DEFAULT 0,
    client_id text NOT NULL,
    config jsonb NOT NULL,
    secret_hash text NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    deleted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(site_id,client_id)
);
CREATE TABLE IF NOT EXISTS oauth_app_grants (
    id bigserial PRIMARY KEY,
    app_id bigint NOT NULL REFERENCES oauth_apps,
    user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
    scopes text NOT NULL DEFAULT '',
    version bigint NOT NULL DEFAULT 1,
    granted_at timestamptz,
    revoked_at timestamptz,
    UNIQUE(app_id,user_id)
);
CREATE INDEX IF NOT EXISTS oauth_grant_user ON oauth_app_grants(user_id);
-- A retired binding remains the immutable attribution of historical usage_logs.
CREATE TABLE IF NOT EXISTS oauth_app_bindings (
    id bigserial PRIMARY KEY,
    grant_id bigint NOT NULL REFERENCES oauth_app_grants ON DELETE CASCADE,
    api_key_id bigint NOT NULL UNIQUE,
    group_id bigint NOT NULL,
    retired_at timestamptz
);
CREATE UNIQUE INDEX IF NOT EXISTS oauth_current_binding ON oauth_app_bindings(grant_id) WHERE retired_at IS NULL;
CREATE TABLE IF NOT EXISTS oauth_app_codes (
    digest text PRIMARY KEY,
    grant_id bigint NOT NULL REFERENCES oauth_app_grants ON DELETE CASCADE,
    grant_version bigint NOT NULL,
    app_version bigint NOT NULL,
    request jsonb NOT NULL,
    approved boolean NOT NULL DEFAULT false,
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS oauth_codes_expiry ON oauth_app_codes(expires_at);
CREATE TABLE IF NOT EXISTS oauth_app_sessions (
    id bigserial PRIMARY KEY,
    grant_id bigint NOT NULL REFERENCES oauth_app_grants ON DELETE CASCADE,
    grant_version bigint NOT NULL,
    scopes text NOT NULL,
    access_hash text NOT NULL UNIQUE,
    refresh_hash text UNIQUE,
    expires_at timestamptz NOT NULL,
    deadline timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at timestamptz
);
CREATE INDEX IF NOT EXISTS oauth_session_grant ON oauth_app_sessions(grant_id);
CREATE INDEX IF NOT EXISTS oauth_session_deadline ON oauth_app_sessions(deadline);

-- A suspension invalidates even pending codes and must survive later reactivation.
CREATE OR REPLACE FUNCTION oauth_suspend_user() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE oauth_app_grants SET revoked_at=now(),version=version+1 WHERE user_id=NEW.id;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS oauth_user_status ON users;
CREATE TRIGGER oauth_user_status AFTER UPDATE OF status,deleted_at ON users
FOR EACH ROW WHEN (NEW.status <> 'active' OR NEW.deleted_at IS NOT NULL)
EXECUTE FUNCTION oauth_suspend_user();

CREATE OR REPLACE FUNCTION oauth_protect_binding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM oauth_app_bindings WHERE api_key_id=OLD.id) THEN
        IF NEW.deleted_at IS NULL AND (NEW.key IS DISTINCT FROM OLD.key OR
           NEW.group_id IS DISTINCT FROM OLD.group_id OR NEW.user_id <> OLD.user_id) THEN
            RAISE EXCEPTION 'managed app binding';
        END IF;
        IF (NEW.status='disabled' AND OLD.status IS DISTINCT FROM NEW.status)
           OR (NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL) THEN
            UPDATE oauth_app_grants SET revoked_at=now(),version=version+1
              WHERE id IN (SELECT grant_id FROM oauth_app_bindings WHERE api_key_id=OLD.id AND retired_at IS NULL);
        END IF;
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS oauth_binding_guard ON api_keys;
CREATE TRIGGER oauth_binding_guard BEFORE UPDATE OF key,group_id,user_id,status,deleted_at ON api_keys
FOR EACH ROW WHEN (OLD.key LIKE 'app:%') EXECUTE FUNCTION oauth_protect_binding();

-- Retired keys must not consume a user's slot forever. Preserve the row for
-- historical settlement and leave already-deleted tombstones untouched.
CREATE OR REPLACE FUNCTION oauth_retire_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE api_keys SET status='disabled',deleted_at=now(),updated_at=now()
      WHERE id=NEW.api_key_id AND key LIKE 'app:%' AND deleted_at IS NULL;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS oauth_binding_retired ON oauth_app_bindings;
CREATE TRIGGER oauth_binding_retired AFTER UPDATE OF retired_at ON oauth_app_bindings
FOR EACH ROW WHEN (OLD.retired_at IS NULL AND NEW.retired_at IS NOT NULL)
EXECUTE FUNCTION oauth_retire_key();

-- A stream admitted before retirement can settle after replacement. The latest
-- key carries the cumulative quota, including while waiting for new consent.
CREATE OR REPLACE FUNCTION oauth_carry_late_quota() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner_grant bigint;
    latest bigint;
BEGIN
    SELECT g.id INTO owner_grant FROM oauth_app_grants g JOIN oauth_app_bindings b ON b.grant_id=g.id
      WHERE b.api_key_id=NEW.id FOR UPDATE OF g;
    SELECT api_key_id INTO latest FROM oauth_app_bindings WHERE grant_id=owner_grant ORDER BY id DESC LIMIT 1;
    IF latest <> NEW.id THEN
        UPDATE api_keys SET quota_used=quota_used+(NEW.quota_used-OLD.quota_used),
          status=CASE WHEN status='active' AND quota>0 AND quota_used+(NEW.quota_used-OLD.quota_used)>=quota
                      THEN 'quota_exhausted' ELSE status END, updated_at=now()
          WHERE id=latest;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER oauth_late_quota AFTER UPDATE OF quota_used ON api_keys
FOR EACH ROW WHEN (OLD.deleted_at IS NOT NULL AND OLD.key LIKE 'app:%' AND NEW.quota_used>OLD.quota_used)
EXECUTE FUNCTION oauth_carry_late_quota();
