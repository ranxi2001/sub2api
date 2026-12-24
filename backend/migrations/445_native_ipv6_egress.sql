-- Native IPv6 egress: proxies.protocol='ipv6' names a source address of the
-- server itself. An address is issued once and serves one account (a credential
-- shadow shares its parent's exit), including under concurrent writers.
CREATE UNIQUE INDEX IF NOT EXISTS idx_proxies_native_ipv6_host
    ON proxies (host) WHERE protocol = 'ipv6';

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
    IF source.deleted_at IS NOT NULL THEN
        RAISE EXCEPTION 'IPv6 egress address is no longer available' USING ERRCODE = '23514';
    END IF;
    IF EXISTS (
        SELECT 1 FROM accounts a
        WHERE a.proxy_id = NEW.proxy_id AND a.deleted_at IS NULL AND a.id <> NEW.id
          AND COALESCE(a.parent_account_id, a.id) <> COALESCE(NEW.parent_account_id, NEW.id)
    ) THEN
        RAISE EXCEPTION 'IPv6 egress address is already assigned to another account' USING ERRCODE = '23514';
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

CREATE OR REPLACE FUNCTION native_ipv6_proxy_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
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
    RETURN NEW;
END $$;

DROP TRIGGER IF EXISTS native_ipv6_proxy_guard ON proxies;
CREATE TRIGGER native_ipv6_proxy_guard BEFORE UPDATE OF protocol, host, deleted_at ON proxies
    FOR EACH ROW WHEN (OLD.protocol = 'ipv6' OR NEW.protocol = 'ipv6')
    EXECUTE FUNCTION native_ipv6_proxy_guard();
