-- Bind each application to a membership, not only a user. Rejoining does not
-- restore an old grant. Only the resulting key ID may be retained here.
CREATE TABLE IF NOT EXISTS team_access_requests (
    id bigserial PRIMARY KEY,
    team_id bigint NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    member_id bigint NOT NULL REFERENCES team_members(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('quota','key')),
    reason text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
    base_quota numeric(20,8) NOT NULL DEFAULT 0,
    quota_period text NOT NULL CHECK (quota_period IN ('lifetime','monthly')),
    requested_quota numeric(20,8) NOT NULL DEFAULT 0,
    key_name text NOT NULL DEFAULT '',
    group_id bigint,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','cancelled','expired','claimed')),
    reviewer_id bigint REFERENCES users(id) ON DELETE SET NULL,
    review_note text NOT NULL DEFAULT '',
    key_id bigint REFERENCES api_keys(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '7 days',
    reviewed_at timestamptz,
    closed_at timestamptz,
    CHECK ((kind='quota' AND base_quota>0 AND requested_quota>base_quota AND group_id IS NULL)
        OR (kind='key' AND group_id IS NOT NULL AND length(key_name) BETWEEN 1 AND 100))
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_team_access_requests_open
    ON team_access_requests(member_id,kind)
    WHERE status='pending' OR (kind='key' AND status='approved');
CREATE INDEX IF NOT EXISTS idx_team_access_requests_team ON team_access_requests(team_id,id DESC);
CREATE INDEX IF NOT EXISTS idx_team_access_requests_member ON team_access_requests(member_id,id DESC);

-- Revoke unused approvals when the underlying policy changes. A quota review
-- marks the current request approved before applying the limit in the same tx.
CREATE OR REPLACE FUNCTION team_cancel_stale_requests() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status IS DISTINCT FROM OLD.status OR NEW.deleted_at IS DISTINCT FROM OLD.deleted_at
       OR NEW.role IS DISTINCT FROM OLD.role OR NEW.quota_period IS DISTINCT FROM OLD.quota_period
       OR NEW.quota_limit IS DISTINCT FROM OLD.quota_limit OR NEW.allowed_group_ids IS DISTINCT FROM OLD.allowed_group_ids THEN
        UPDATE team_access_requests SET status='cancelled', closed_at=now()
        WHERE member_id=NEW.id AND (status='pending' OR (kind='key' AND status='approved'))
          AND (NEW.status <> 'active' OR NEW.deleted_at IS NOT NULL OR NEW.role <> OLD.role
           OR (kind='quota' AND (NEW.quota_limit <> OLD.quota_limit OR NEW.quota_period <> OLD.quota_period))
           OR (kind='key' AND cardinality(NEW.allowed_group_ids)>0 AND NOT group_id=ANY(NEW.allowed_group_ids)));
    END IF;
    RETURN NEW;
END
$$;
DROP TRIGGER IF EXISTS team_cancel_stale_requests ON team_members;
CREATE TRIGGER team_cancel_stale_requests AFTER UPDATE OF status, deleted_at, role, quota_limit, quota_period, allowed_group_ids
    ON team_members FOR EACH ROW EXECUTE FUNCTION team_cancel_stale_requests();
