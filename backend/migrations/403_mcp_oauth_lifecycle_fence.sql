-- Consent uses users.updated_at as an optimistic revision, then rechecks it
-- under the owner row lock. Only actual lifecycle/security transitions advance
-- it here; ordinary balance/settings writers retain their timestamp semantics.
-- Do not change browser/JWT fingerprint semantics or previously applied SQL.
CREATE OR REPLACE FUNCTION mcp_oauth_user_lifecycle_fence() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := GREATEST(NEW.updated_at, clock_timestamp(), OLD.updated_at + INTERVAL '1 microsecond');

    -- The users UPDATE already owns the same row lock as grant creation. Revoke
    -- within this transaction, including direct SQL moderation disables, so a
    -- later restore cannot resurrect any earlier code or credential family.
    IF (NEW.status IS DISTINCT FROM OLD.status AND NEW.status <> 'active')
       OR (NEW.deleted_at IS DISTINCT FROM OLD.deleted_at AND NEW.deleted_at IS NOT NULL)
       OR NEW.email IS DISTINCT FROM OLD.email
       OR NEW.password_hash IS DISTINCT FROM OLD.password_hash THEN
        UPDATE mcp_oauth_grants SET revoked_at=COALESCE(revoked_at,clock_timestamp())
        WHERE user_id=OLD.id AND revoked_at IS NULL;
    ELSIF NEW.role IS DISTINCT FROM OLD.role AND NEW.role <> 'admin' THEN
        UPDATE mcp_oauth_grants SET revoked_at=COALESCE(revoked_at,clock_timestamp())
        WHERE user_id=OLD.id AND scope='admin' AND revoked_at IS NULL;
    END IF;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS mcp_oauth_user_lifecycle_fence ON users;
CREATE TRIGGER mcp_oauth_user_lifecycle_fence
BEFORE UPDATE OF status,role,email,password_hash,deleted_at ON users
FOR EACH ROW
WHEN (NEW.status IS DISTINCT FROM OLD.status
      OR NEW.role IS DISTINCT FROM OLD.role
      OR NEW.email IS DISTINCT FROM OLD.email
      OR NEW.password_hash IS DISTINCT FROM OLD.password_hash
      OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at)
EXECUTE FUNCTION mcp_oauth_user_lifecycle_fence();

-- Seal already-ineligible families before a later account/role restoration.
UPDATE mcp_oauth_grants g SET revoked_at=clock_timestamp()
FROM users u
WHERE g.user_id=u.id AND g.revoked_at IS NULL
  AND (u.status <> 'active' OR u.deleted_at IS NOT NULL
       OR (g.scope='admin' AND u.role <> 'admin'));
