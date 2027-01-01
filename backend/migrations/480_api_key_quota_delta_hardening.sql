-- A physically removed key must leave a recognizable orphan, not silently
-- cascade away the only record of an unprocessed debit.
ALTER TABLE api_key_quota_delta_ledger
    DROP CONSTRAINT IF EXISTS api_key_quota_delta_ledger_api_key_id_fkey;

ALTER TABLE api_keys
    ADD COLUMN IF NOT EXISTS quota_reset_epoch BIGINT NOT NULL DEFAULT 0;

ALTER TABLE api_key_quota_delta_ledger
    DROP CONSTRAINT IF EXISTS api_key_quota_delta_ledger_status_check;
ALTER TABLE api_key_quota_delta_ledger
    ADD COLUMN IF NOT EXISTS quota_epoch BIGINT,
    ADD COLUMN IF NOT EXISTS source_kind TEXT NOT NULL DEFAULT 'legacy',
    ADD COLUMN IF NOT EXISTS source_ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS parent_ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT 'pending',
    ADD COLUMN IF NOT EXISTS discard_reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS error_message TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS attempts INT NOT NULL DEFAULT 0;

UPDATE api_key_quota_delta_ledger
SET status = CASE WHEN applied THEN 'applied' ELSE 'pending' END WHERE quota_epoch IS NULL;

ALTER TABLE api_key_quota_delta_ledger
    ADD CONSTRAINT api_key_quota_delta_ledger_status_check
    CHECK (status IN ('pending','applied','discarded_stale_epoch','orphaned_missing_key','deduped_manual'));

UPDATE api_key_quota_delta_ledger AS d
SET quota_epoch = COALESCE((SELECT k.quota_reset_epoch FROM api_keys AS k WHERE k.id = d.api_key_id), 0)
WHERE d.quota_epoch IS NULL;

ALTER TABLE api_key_quota_delta_ledger
    ALTER COLUMN quota_epoch SET DEFAULT 0,
    ALTER COLUMN quota_epoch SET NOT NULL;

CREATE INDEX IF NOT EXISTS api_key_quota_delta_status_pending
    ON api_key_quota_delta_ledger (id, api_key_id, quota_epoch)
    WHERE status = 'pending' AND applied = FALSE;
CREATE INDEX IF NOT EXISTS api_key_quota_delta_orphaned
    ON api_key_quota_delta_ledger (api_key_id, id)
    WHERE status = 'orphaned_missing_key';

UPDATE api_key_quota_delta_ledger
SET source_kind=source, source_ref=idempotency_key,
    parent_ref=CASE WHEN source='video_precharge_refund' THEN replace(idempotency_key,'video:refund:','video:hold:') ELSE '' END
WHERE source_ref='';
CREATE UNIQUE INDEX IF NOT EXISTS quota_delta_receipt
    ON api_key_quota_delta_ledger(api_key_id,source_kind,source_ref) WHERE source_ref<>'';
CREATE INDEX IF NOT EXISTS quota_pending_by_key
    ON api_key_quota_delta_ledger(api_key_id,quota_epoch) INCLUDE(delta) WHERE status='pending';
CREATE INDEX IF NOT EXISTS quota_refund_parent
    ON api_key_quota_delta_ledger(api_key_id,parent_ref) WHERE parent_ref<>'';

ALTER TABLE regional_budget_allocations ADD COLUMN IF NOT EXISTS quota_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE custom_api_task_holds ADD COLUMN IF NOT EXISTS quota_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE personal_transfer_leases ADD COLUMN IF NOT EXISTS quota_transferred boolean NOT NULL DEFAULT false;
ALTER TABLE personal_transfer_leases ADD COLUMN IF NOT EXISTS quota_epoch bigint NOT NULL DEFAULT 0;
ALTER TABLE team_request_leases ADD COLUMN IF NOT EXISTS quota_epoch bigint NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS quota_personal_lease ON personal_transfer_leases(origin_api_key_id);
CREATE INDEX IF NOT EXISTS quota_team_lease ON team_request_leases(api_key_id);

CREATE OR REPLACE FUNCTION quota_capture_lease_epoch() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE kid bigint;
BEGIN
    -- Explicit epochs are captured under the application key lock.
    IF NEW.quota_epoch IS NOT NULL THEN RETURN NEW; END IF;
    IF TG_TABLE_NAME='personal_transfer_leases' THEN kid:=NEW.origin_api_key_id;
    ELSE kid:=NEW.api_key_id;
    END IF;
    SELECT quota_reset_epoch INTO NEW.quota_epoch FROM api_keys WHERE id=kid FOR NO KEY UPDATE;
    NEW.quota_epoch:=coalesce(NEW.quota_epoch,0);
    RETURN NEW;
END $$;
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['regional_budget_allocations','custom_api_task_holds','personal_transfer_leases','team_request_leases'] LOOP
        -- An omitted epoch must reach BEFORE INSERT as NULL, including on re-entry.
        EXECUTE format('ALTER TABLE %I ALTER COLUMN quota_epoch DROP DEFAULT',t);
        EXECUTE format('DROP TRIGGER IF EXISTS quota_capture_epoch ON %I',t);
        EXECUTE format('CREATE TRIGGER quota_capture_epoch BEFORE INSERT ON %I FOR EACH ROW EXECUTE FUNCTION quota_capture_lease_epoch()',t);
    END LOOP;
END $$;

CREATE TABLE IF NOT EXISTS api_key_quota_reservations (
    request_id text PRIMARY KEY,
    api_key_id bigint NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
    quota_epoch bigint NOT NULL,
    amount numeric(20,8) NOT NULL CHECK (amount>0),
    expires_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS quota_reservation_live ON api_key_quota_reservations(api_key_id,quota_epoch,expires_at);
CREATE INDEX IF NOT EXISTS quota_reservation_expiry ON api_key_quota_reservations(expires_at);

-- Call after acquiring the key lock in a separate statement for reservations.
CREATE OR REPLACE FUNCTION quota_committed_and_held(kid bigint, epoch bigint, used numeric)
RETURNS numeric LANGUAGE sql STABLE AS $$
    SELECT greatest(0, used + coalesce((SELECT sum(delta) FROM api_key_quota_delta_ledger
            WHERE api_key_id=kid AND quota_epoch=epoch AND status='pending'),0))
        + coalesce((SELECT sum(amount) FROM api_key_quota_reservations
            WHERE api_key_id=kid AND quota_epoch=epoch AND expires_at>statement_timestamp()),0)
        + coalesce((SELECT sum(amount) FROM custom_api_task_holds
            WHERE api_key_id=kid AND quota_epoch=epoch AND state='held'),0)
        + coalesce((SELECT sum(maximum-spent)::numeric/1000000000 FROM regional_budget_allocations
            WHERE api_key_id=kid AND quota_epoch=epoch AND state='held'),0)
        + coalesce((SELECT sum(coalesce(reserved_amount,estimated_amount)) FROM personal_transfer_leases
            WHERE origin_api_key_id=kid AND quota_epoch=epoch AND NOT quota_transferred),0)
        + coalesce((SELECT sum(reserved_amount) FROM team_request_leases
            WHERE api_key_id=kid AND quota_epoch=epoch),0)
$$;

CREATE OR REPLACE FUNCTION quota_discard_before_reset() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE api_key_quota_delta_ledger SET status='discarded_stale_epoch',
        discard_reason='reset',applied=true,applied_at=clock_timestamp()
        WHERE api_key_id=NEW.id AND quota_epoch<NEW.quota_reset_epoch AND status='pending';
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS quota_reset_pending ON api_keys;
CREATE TRIGGER quota_reset_pending AFTER UPDATE OF quota_reset_epoch ON api_keys
    FOR EACH ROW WHEN (NEW.quota_reset_epoch>OLD.quota_reset_epoch)
    EXECUTE FUNCTION quota_discard_before_reset();

-- VOLATILE obtains a fresh statement snapshot after waiting for a competing
-- reservation. No Redis read/modify/write window between check and admission.
CREATE OR REPLACE FUNCTION reserve_key_quota(kid bigint, epoch bigint, ref text, cost numeric, lifetime integer)
RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$
DECLARE current_key api_keys%ROWTYPE;
BEGIN
    SELECT * INTO current_key FROM api_keys WHERE id=kid AND deleted_at IS NULL AND status='active' FOR NO KEY UPDATE;
    IF NOT FOUND OR current_key.quota_reset_epoch<>epoch THEN RETURN false; END IF;
    IF current_key.quota>0 AND quota_committed_and_held(kid,epoch,current_key.quota_used)+cost>current_key.quota THEN
        RETURN false;
    END IF;
    INSERT INTO api_key_quota_reservations(request_id,api_key_id,quota_epoch,amount,expires_at)
        VALUES(ref,kid,epoch,cost,clock_timestamp()+make_interval(secs=>lifetime));
    RETURN true;
END $$;

-- Preserve invalidation across a crash after commit and catch quota changes
-- forwarded by an application binding trigger. The status trigger already
-- enqueues threshold crossings.
CREATE OR REPLACE FUNCTION quota_invalidate_auth() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM enqueue_auth_cache_invalidation(NEW.key);
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS quota_auth_changed ON api_keys;
CREATE TRIGGER quota_auth_changed AFTER UPDATE OF quota_used,quota_reset_epoch ON api_keys
    FOR EACH ROW WHEN (NEW.status IS NOT DISTINCT FROM OLD.status AND
        (NEW.quota_used IS DISTINCT FROM OLD.quota_used OR NEW.quota_reset_epoch<>OLD.quota_reset_epoch))
    EXECUTE FUNCTION quota_invalidate_auth();
