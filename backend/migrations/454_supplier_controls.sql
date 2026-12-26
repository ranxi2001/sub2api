ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_review_note TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS supplier_paused BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS supply_distillation BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE groups ADD COLUMN IF NOT EXISTS supply_coding_annotation BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN accounts.supply_forbid_distillation IS 'Group-binding enforcement now; a future request-level traffic classifier can enforce designated traffic here.';

CREATE OR REPLACE FUNCTION supplier_binding_forbidden(a accounts, g groups) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
 SELECT a.supplier_id IS NOT NULL AND (
   (g.supply_distillation AND (NOT a.supply_allow_distillation_group OR a.supply_forbid_distillation))
   OR (g.supply_coding_annotation AND a.supply_forbid_coding_annotation))
$$;

CREATE OR REPLACE FUNCTION supplier_check_binding() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target_group groups; target_account accounts;
BEGIN
 SELECT * INTO target_group FROM groups WHERE id=NEW.group_id FOR SHARE;
 SELECT * INTO target_account FROM accounts WHERE id=NEW.account_id FOR SHARE;
 IF supplier_binding_forbidden(target_account,target_group) THEN
   RAISE EXCEPTION 'supplier policy forbids group binding' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS supplier_check_binding ON account_groups;
CREATE TRIGGER supplier_check_binding BEFORE INSERT OR UPDATE OF account_id,group_id ON account_groups
 FOR EACH ROW EXECUTE FUNCTION supplier_check_binding();

CREATE OR REPLACE FUNCTION supplier_unbind(account_filter bigint, group_filter bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE removed record;
BEGIN
 FOR removed IN DELETE FROM account_groups ag USING accounts a, groups g
   WHERE ag.account_id=a.id AND ag.group_id=g.id AND (account_filter IS NULL OR a.id=account_filter)
   AND (group_filter IS NULL OR g.id=group_filter) AND supplier_binding_forbidden(a,g)
   RETURNING ag.account_id,ag.group_id LOOP
   INSERT INTO scheduler_outbox(event_type,account_id,payload) VALUES
     ('account_bulk_changed',NULL,jsonb_build_object('account_ids',jsonb_build_array(removed.account_id),'group_ids',jsonb_build_array(removed.group_id)));
   RAISE LOG 'supplier policy unbound account % from group %',removed.account_id,removed.group_id;
 END LOOP;
END $$;

CREATE OR REPLACE FUNCTION supplier_guard_schedule() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.supplier_id IS NOT NULL AND NEW.schedulable THEN
   PERFORM 1 FROM suppliers WHERE id=NEW.supplier_id AND status='active' AND deleted_at IS NULL FOR SHARE;
   IF NOT FOUND OR NEW.supplier_review_status <> 'approved' OR NEW.supplier_paused THEN
     RAISE EXCEPTION 'supplier account unavailable' USING ERRCODE='23514';
   END IF;
 END IF;
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS supplier_guard_schedule ON accounts;
CREATE TRIGGER supplier_guard_schedule BEFORE INSERT OR UPDATE OF schedulable,supplier_id,supplier_review_status,supplier_paused ON accounts
 FOR EACH ROW EXECUTE FUNCTION supplier_guard_schedule();

CREATE OR REPLACE FUNCTION supplier_record_rate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO supplier_rate_changes(account_id,supplier_id,old_rate,new_rate,changed_by)
 VALUES(NEW.id,OLD.supplier_id,OLD.rate_multiplier,NEW.rate_multiplier,NULLIF(current_setting('app.supplier_actor',true),'')::bigint);
 RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS supplier_record_rate ON accounts;
CREATE TRIGGER supplier_record_rate AFTER UPDATE OF rate_multiplier ON accounts FOR EACH ROW
 WHEN (OLD.supplier_id IS NOT NULL AND OLD.supplier_review_status='approved' AND OLD.rate_multiplier IS DISTINCT FROM NEW.rate_multiplier)
 EXECUTE FUNCTION supplier_record_rate();
