-- New accounts opting into automatic static proxy allocation retain a permanent
-- fail-closed requirement. Ordinary extra updates and backup imports cannot
-- remove it. Old accounts are not modified or automatically opted in.
CREATE OR REPLACE FUNCTION oauth_initial_proxy_account_fence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    required boolean;
BEGIN
    IF TG_OP = 'UPDATE' AND OLD.extra->>'oauth_initial_proxy_required' = 'true' THEN
        NEW.extra := jsonb_set(COALESCE(NEW.extra, '{}'::jsonb), '{oauth_initial_proxy_required}', 'true'::jsonb);
    END IF;
    required := COALESCE(NEW.extra->>'oauth_initial_proxy_required' = 'true', false);
    IF NOT required OR NEW.deleted_at IS NOT NULL THEN
        RETURN NEW;
    END IF;
    IF NEW.proxy_id IS NULL THEN
        RAISE EXCEPTION 'Required static proxy cannot be removed; direct fallback is disabled';
    END IF;
    -- Only creation, rebinding and explicit scheduling activation need a fresh
    -- usable proxy. Expiry must still allow maintenance/status writes and pause.
    IF TG_OP = 'INSERT' THEN
        PERFORM id FROM proxies WHERE id=NEW.proxy_id AND deleted_at IS NULL
            AND status='active' AND (expires_at IS NULL OR expires_at>clock_timestamp())
            AND COALESCE(fallback_mode,'none') IN ('','none') AND backup_proxy_id IS NULL
            AND COALESCE(mihomo_node_id,'')='' FOR SHARE;
        IF NOT FOUND THEN RAISE EXCEPTION 'Required static proxy is unavailable; direct fallback is disabled'; END IF;
    ELSIF NEW.proxy_id IS DISTINCT FROM OLD.proxy_id OR (NEW.schedulable AND NOT OLD.schedulable) THEN
        PERFORM id FROM proxies WHERE id=NEW.proxy_id AND deleted_at IS NULL
            AND status='active' AND (expires_at IS NULL OR expires_at>clock_timestamp())
            AND COALESCE(fallback_mode,'none') IN ('','none') AND backup_proxy_id IS NULL
            AND COALESCE(mihomo_node_id,'')='' FOR SHARE;
        IF NOT FOUND THEN RAISE EXCEPTION 'Required static proxy is unavailable; direct fallback is disabled'; END IF;
    END IF;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS oauth_initial_proxy_account_fence ON accounts;
CREATE TRIGGER oauth_initial_proxy_account_fence
BEFORE INSERT OR UPDATE OF proxy_id,extra,schedulable,deleted_at ON accounts
FOR EACH ROW EXECUTE FUNCTION oauth_initial_proxy_account_fence();

CREATE OR REPLACE FUNCTION oauth_initial_proxy_fallback_fence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- The allocated static endpoint must not turn into an internal relay under
    -- cached accounts. Create another proxy and explicitly rebind to change it.
    IF (NEW.host IS DISTINCT FROM OLD.host OR NEW.port IS DISTINCT FROM OLD.port
        OR NEW.protocol IS DISTINCT FROM OLD.protocol OR NEW.mihomo_node_id IS DISTINCT FROM OLD.mihomo_node_id)
        AND EXISTS (SELECT 1 FROM accounts WHERE proxy_id=NEW.id AND deleted_at IS NULL
                    AND extra->>'oauth_initial_proxy_required'='true') THEN
        RAISE EXCEPTION 'Required static proxy endpoint is pinned; create another proxy and rebind the account';
    END IF;
    IF (COALESCE(NEW.fallback_mode,'none') NOT IN ('','none') OR NEW.backup_proxy_id IS NOT NULL)
        AND EXISTS (SELECT 1 FROM accounts WHERE proxy_id=NEW.id AND deleted_at IS NULL
                    AND extra->>'oauth_initial_proxy_required'='true') THEN
        RAISE EXCEPTION 'This proxy protects automatically initialized accounts; fallback must remain disabled';
    END IF;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS oauth_initial_proxy_fallback_fence ON proxies;
CREATE TRIGGER oauth_initial_proxy_fallback_fence
BEFORE UPDATE OF fallback_mode,backup_proxy_id,host,port,protocol,mihomo_node_id ON proxies
FOR EACH ROW EXECUTE FUNCTION oauth_initial_proxy_fallback_fence();

-- Publish proxy lifecycle changes for protected accounts. Already-running calls
-- may retain their pinned proxy, but can never acquire a direct fallback.
CREATE OR REPLACE FUNCTION oauth_initial_proxy_publish_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO scheduler_outbox(event_type,account_id)
        SELECT 'account_changed',id FROM accounts
        WHERE proxy_id=NEW.id AND deleted_at IS NULL
          AND extra->>'oauth_initial_proxy_required'='true';
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS oauth_initial_proxy_publish_change ON proxies;
CREATE TRIGGER oauth_initial_proxy_publish_change
AFTER UPDATE OF status,expires_at,deleted_at,host,port,protocol,username,password,fallback_mode,backup_proxy_id ON proxies
FOR EACH ROW EXECUTE FUNCTION oauth_initial_proxy_publish_change();
