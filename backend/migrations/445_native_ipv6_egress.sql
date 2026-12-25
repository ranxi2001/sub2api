-- Native IPv6 egress: proxies.protocol='ipv6' names a source address of the
-- server itself. An address is issued once and serves one account (a credential
-- shadow shares its parent's exit), including under concurrent writers.
CREATE UNIQUE INDEX IF NOT EXISTS idx_proxies_native_ipv6_host
    ON proxies ((host::inet)) WHERE protocol = 'ipv6';

CREATE OR REPLACE FUNCTION native_ipv6_account_owner() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    source proxies%ROWTYPE;
BEGIN
    IF NEW.deleted_at IS NOT NULL
        OR NOT EXISTS (SELECT 1 FROM proxies WHERE id = NEW.proxy_id AND protocol = 'ipv6') THEN
        RETURN NEW;
    END IF;
    -- Serializes competing bindings and a concurrent delete of the same address.
    SELECT * INTO source FROM proxies WHERE id = NEW.proxy_id FOR NO KEY UPDATE;
    IF NOT FOUND OR source.deleted_at IS NOT NULL OR source.status <> 'active' THEN
        RAISE EXCEPTION 'IPv6 egress address is no longer available' USING ERRCODE = '23514';
    END IF;
    IF NEW.parent_account_id IS NOT NULL THEN
        PERFORM 1 FROM accounts WHERE id = NEW.parent_account_id
            AND deleted_at IS NULL AND parent_account_id IS NULL AND proxy_id = NEW.proxy_id FOR SHARE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'IPv6 egress must match parent account' USING ERRCODE = '23514';
        END IF;
    END IF;
    -- An explicit binding supersedes any former expiry fallback.
    NEW.proxy_fallback_origin_id := NULL;
    IF EXISTS (
        SELECT 1 FROM accounts a
        WHERE a.proxy_id = NEW.proxy_id AND a.deleted_at IS NULL AND a.id <> NEW.id
          AND COALESCE(a.parent_account_id, a.id) <> COALESCE(NEW.parent_account_id, NEW.id)
    ) THEN
        RAISE EXCEPTION 'IPv6 egress address is already assigned to another account'
            USING ERRCODE = '23514', CONSTRAINT = 'native_ipv6_account_owner';
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS native_ipv6_account_owner_insert ON accounts;
CREATE TRIGGER native_ipv6_account_owner_insert BEFORE INSERT ON accounts
    FOR EACH ROW WHEN (NEW.proxy_id IS NOT NULL)
    EXECUTE FUNCTION native_ipv6_account_owner();

-- Ordinary account writes keep proxy_id unchanged and never enter the function.
DROP TRIGGER IF EXISTS native_ipv6_account_owner_update ON accounts;
CREATE TRIGGER native_ipv6_account_owner_update BEFORE UPDATE OF proxy_id, parent_account_id, deleted_at ON accounts
    FOR EACH ROW WHEN (NEW.proxy_id IS NOT NULL AND (
        NEW.proxy_id IS DISTINCT FROM OLD.proxy_id
        OR NEW.parent_account_id IS DISTINCT FROM OLD.parent_account_id
        OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at))
    EXECUTE FUNCTION native_ipv6_account_owner();

-- Move shadows in the same transaction, including writes outside adminService.
CREATE OR REPLACE FUNCTION native_ipv6_sync_shadows() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM proxies WHERE id IN (OLD.proxy_id, NEW.proxy_id) AND protocol = 'ipv6') THEN
        WITH moved AS (
            UPDATE accounts SET proxy_id = NEW.proxy_id, updated_at = NOW()
            WHERE parent_account_id = NEW.id AND deleted_at IS NULL
              AND proxy_id IS DISTINCT FROM NEW.proxy_id
            RETURNING id
        )
        INSERT INTO scheduler_outbox(event_type, account_id) SELECT 'account_changed', id FROM moved;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS native_ipv6_sync_shadows ON accounts;
CREATE TRIGGER native_ipv6_sync_shadows AFTER UPDATE OF proxy_id ON accounts
    FOR EACH ROW WHEN (NEW.parent_account_id IS NULL AND NEW.deleted_at IS NULL
        AND NEW.proxy_id IS DISTINCT FROM OLD.proxy_id)
    EXECUTE FUNCTION native_ipv6_sync_shadows();

CREATE OR REPLACE FUNCTION native_ipv6_proxy_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF EXISTS (SELECT 1 FROM accounts WHERE proxy_id = OLD.id AND deleted_at IS NULL) THEN
            RAISE EXCEPTION 'IPv6 egress address is in use' USING ERRCODE = '23514';
        END IF;
        RETURN OLD;
    END IF;
    IF NEW.backup_proxy_id IS NOT NULL AND EXISTS (
        SELECT 1 FROM proxies WHERE id = NEW.backup_proxy_id AND protocol = 'ipv6'
    ) THEN
        RAISE EXCEPTION 'IPv6 egress cannot be a backup proxy' USING ERRCODE = '23514';
    END IF;
    IF NEW.protocol = 'ipv6' AND (NEW.port <> 0 OR NEW.backup_proxy_id IS NOT NULL
        OR NEW.fallback_mode <> 'none' OR NEW.expires_at IS NOT NULL
        OR family(NEW.host::inet) <> 6 OR masklen(NEW.host::inet) <> 128) THEN
        RAISE EXCEPTION 'Invalid IPv6 egress configuration' USING ERRCODE = '23514';
    END IF;
    IF TG_OP = 'INSERT' THEN
        RETURN NEW;
    END IF;
    IF OLD.protocol = 'ipv6' AND OLD.deleted_at IS NOT NULL AND NEW.deleted_at IS NULL THEN
        RAISE EXCEPTION 'Retired IPv6 egress cannot be restored' USING ERRCODE = '23514';
    END IF;
    IF OLD.protocol = 'ipv6' AND (NEW.protocol <> OLD.protocol OR NEW.host <> OLD.host) THEN
        RAISE EXCEPTION 'IPv6 egress address cannot be changed' USING ERRCODE = '23514';
    END IF;
    IF OLD.protocol <> 'ipv6' AND NEW.protocol = 'ipv6' THEN
        RAISE EXCEPTION 'IPv6 egress address must be allocated by the server' USING ERRCODE = '23514';
    END IF;
    -- A removed exit would leave its account connecting directly.
    IF NEW.protocol = 'ipv6' AND OLD.deleted_at IS NULL AND NEW.deleted_at IS NOT NULL
        AND EXISTS (SELECT 1 FROM accounts WHERE proxy_id = OLD.id AND deleted_at IS NULL) THEN
        RAISE EXCEPTION 'IPv6 egress address is in use' USING ERRCODE = '23514';
    END IF;
    IF NEW.protocol = 'ipv6' AND OLD.status IS DISTINCT FROM NEW.status THEN
        INSERT INTO scheduler_outbox(event_type, account_id)
            SELECT 'account_changed', id FROM accounts WHERE proxy_id = NEW.id AND deleted_at IS NULL;
    END IF;
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS native_ipv6_proxy_guard_insert ON proxies;
CREATE TRIGGER native_ipv6_proxy_guard_insert BEFORE INSERT ON proxies
    FOR EACH ROW WHEN (NEW.protocol = 'ipv6' OR NEW.backup_proxy_id IS NOT NULL)
    EXECUTE FUNCTION native_ipv6_proxy_guard();

DROP TRIGGER IF EXISTS native_ipv6_proxy_guard_delete ON proxies;
CREATE TRIGGER native_ipv6_proxy_guard_delete BEFORE DELETE ON proxies
    FOR EACH ROW WHEN (OLD.protocol = 'ipv6') EXECUTE FUNCTION native_ipv6_proxy_guard();

DROP TRIGGER IF EXISTS native_ipv6_proxy_guard ON proxies;
CREATE TRIGGER native_ipv6_proxy_guard BEFORE UPDATE OF protocol, host, port, status, deleted_at, expires_at, fallback_mode, backup_proxy_id ON proxies
    FOR EACH ROW WHEN (OLD.protocol = 'ipv6' OR NEW.protocol = 'ipv6' OR NEW.backup_proxy_id IS NOT NULL)
    EXECUTE FUNCTION native_ipv6_proxy_guard();
