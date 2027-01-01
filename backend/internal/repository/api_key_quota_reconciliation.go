package repository

import (
	"context"
	"database/sql"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Reset is an explicit operation, even when the last persisted value is
// already zero. A refund that brings usage to zero must never reset the epoch.
func (r *apiKeyRepository) resetQuota(ctx context.Context, key *service.APIKey, fields service.APIKeyUpdateFields) error {
	client := clientFromContext(ctx, r.client)
	if dbent.TxFromContext(ctx) == nil {
		tx, err := client.Tx(ctx)
		if err == nil {
			defer func() { _ = tx.Rollback() }()
			if err = r.update(dbent.NewTxContext(ctx, tx), key, fields); err != nil {
				return err
			}
			return tx.Commit()
		}
		if !errors.Is(err, dbent.ErrTxStarted) {
			return err
		}
	}
	res, err := client.ExecContext(ctx, `UPDATE api_keys SET quota_reset_epoch=quota_reset_epoch+1,quota_used=0,
 status=CASE WHEN status='quota_exhausted' THEN 'active' ELSE status END, updated_at=now()
 WHERE id=$1 AND deleted_at IS NULL`, key.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return service.ErrAPIKeyNotFound
	}
	fields.QuotaUsed = false
	return r.update(ctx, key, fields)
}

func (r *apiKeyRepository) LiveQuota(ctx context.Context, k *service.APIKey) error {
	var epoch int64
	var status string
	if err := scanSingleRow(ctx, r.sql, `SELECT quota_reset_epoch,quota,
 quota_committed_and_held(id,quota_reset_epoch,quota_used),status FROM api_keys
 WHERE id=$1 AND deleted_at IS NULL`, []any{k.ID}, &epoch, &k.Quota, &k.QuotaUsed, &status); errors.Is(err, sql.ErrNoRows) {
		return service.ErrAPIKeyNotFound
	} else if err != nil {
		return err
	}
	k.QuotaEpoch = &epoch
	if k.Status == service.StatusAPIKeyQuotaExhausted || k.Status == service.StatusAPIKeyActive {
		k.Status = status
	}
	return nil
}

func checkLeaseQuota(ctx context.Context, tx *sql.Tx, id string, team bool) error {
	query := "SELECT origin_api_key_id FROM personal_transfer_leases WHERE id=$1"
	if team {
		query = "SELECT api_key_id FROM team_request_leases WHERE id=$1"
	}
	var key sql.NullInt64
	if err := tx.QueryRowContext(ctx, query, id).Scan(&key); err != nil {
		return err
	}
	if !key.Valid {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "SELECT id FROM api_keys WHERE id=$1 FOR NO KEY UPDATE", key.Int64); err != nil {
		return err
	}
	var ok bool
	if err := tx.QueryRowContext(ctx, `SELECT quota<=0 OR quota_committed_and_held(id,quota_reset_epoch,quota_used)<=quota FROM api_keys WHERE id=$1`, key.Int64).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return service.ErrAPIKeyQuotaExhausted
	}
	return nil
}

// A refund uses the epoch of its own debit. Serialize concurrent partial
// callbacks before reading their total, including refunds not yet flushed.
func refundQuota(ctx context.Context, tx *sql.Tx, key int64, amount float64, parent, ref string) error {
	if amount <= 0 || ref == "" || parent == "" {
		return service.ErrUsageBillingRequestConflict
	}
	if _, err := tx.ExecContext(ctx, "SELECT id FROM api_keys WHERE id=$1 FOR NO KEY UPDATE", key); err != nil {
		return err
	}
	var epoch int64
	err := tx.QueryRowContext(ctx, `SELECT quota_epoch FROM api_key_quota_delta_ledger
 WHERE api_key_id=$1 AND source_kind='video_precharge' AND source_ref=$2 AND delta>0 FOR UPDATE`, key, parent).Scan(&epoch)
	if err != nil {
		return err
	}
	var seen, replay, allowed bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM api_key_quota_delta_ledger WHERE api_key_id=$1 AND idempotency_key=$3),
 EXISTS(SELECT FROM api_key_quota_delta_ledger
 WHERE api_key_id=$1 AND source_ref=$3 AND parent_ref=$2 AND delta=-$4::numeric),
 (SELECT sum(delta) FROM api_key_quota_delta_ledger WHERE api_key_id=$1 AND (source_ref=$2 OR parent_ref=$2)) >= $4::numeric`, key, parent, ref, amount).Scan(&seen, &replay, &allowed)
	if err != nil || replay {
		return err
	}
	if seen || !allowed {
		return service.ErrUsageBillingRequestConflict
	}
	return writeQuotaDelta(ctx, tx, key, -amount, ref, "video_precharge_refund", &epoch, parent)
}

type QuotaInspection struct {
	Used, Applied, Pending, Verified float64
	Unknown, Orphans                 int
	Isolate                          bool
}

// InspectQuotaReconciliation never infers a compensating debit from a
// difference. Legacy usage, ledger retention and operator edits look alike.
func (r *usageBillingRepository) InspectQuotaReconciliation(ctx context.Context, key int64) (QuotaInspection, error) {
	var x QuotaInspection
	err := r.db.QueryRowContext(ctx, `SELECT coalesce(max(k.quota_used),0),
 coalesce(sum(d.delta) FILTER(WHERE d.status IN ('applied','deduped_manual')),0),
 coalesce(sum(d.delta) FILTER(WHERE d.status='pending'),0),
 coalesce(sum(d.delta) FILTER(WHERE v.verified),0),
 count(d.id) FILTER(WHERE NOT v.verified),count(d.id) FILTER(WHERE d.status='orphaned_missing_key')
 FROM api_keys k FULL JOIN api_key_quota_delta_ledger d ON d.api_key_id=k.id AND k.quota_reset_epoch=d.quota_epoch
 CROSS JOIN LATERAL (SELECT `+verifiedDeltaSQL+` AS verified) v
 WHERE k.id=$1 OR (d.api_key_id=$1 AND d.status='orphaned_missing_key')`, key).Scan(&x.Used, &x.Applied, &x.Pending, &x.Verified, &x.Unknown, &x.Orphans)
	x.Isolate = x.Used != x.Applied || x.Unknown > 0 || x.Orphans > 0
	return x, err
}

const verifiedDeltaSQL = `d.source_kind='usage_billing' AND d.source_ref LIKE 'usage:%' AND d.delta>0 AND (EXISTS(SELECT FROM usage_billing_quotes q
 WHERE q.api_key_id=d.api_key_id AND q.request_id=substr(d.source_ref,7) AND q.canonical_actual_cost=d.delta)
 OR EXISTS(SELECT FROM usage_logs u WHERE u.api_key_id=d.api_key_id AND u.request_id=substr(d.source_ref,7) AND u.actual_cost=d.delta))`

// ReconcileVerifiableQuotaBackfill consumes one original receipt. No caller
// supplied amount can be added and an already consumed receipt is a no-op.
func (r *usageBillingRepository) ReconcileVerifiableQuotaBackfill(ctx context.Context, key, id int64, auth service.APIKeyAuthCacheInvalidator) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var epoch int64
	if err = tx.QueryRowContext(ctx, "SELECT quota_reset_epoch FROM api_keys WHERE id=$1 FOR NO KEY UPDATE", key).Scan(&epoch); err != nil {
		return false, err
	}
	var delta, status string
	err = tx.QueryRowContext(ctx, `SELECT delta,status FROM api_key_quota_delta_ledger d WHERE api_key_id=$1 AND id=$2 AND quota_epoch=$3 AND `+verifiedDeltaSQL+` FOR UPDATE`, key, id, epoch).Scan(&delta, &status)
	if err != nil || status != "pending" {
		return false, err
	}
	var credential string
	if err = tx.QueryRowContext(ctx, `UPDATE api_keys SET quota_used=quota_used+$2::numeric,
 status=CASE WHEN status='active' AND quota>0 AND quota_used+$2::numeric>=quota THEN 'quota_exhausted' ELSE status END,
 updated_at=now() WHERE id=$1 RETURNING key`, key, delta).Scan(&credential); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE api_key_quota_delta_ledger SET status='deduped_manual',applied=true,applied_at=now() WHERE id=$1", id); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if auth != nil {
		auth.InvalidateAuthCacheByKey(ctx, credential)
	}
	return true, nil
}

// ReserveGatewayQuota fences estimates across processes. A crash leaves a
// bounded lease, and the release operation never mutates billed usage.
func (r *apiKeyRepository) ReserveGatewayQuota(ctx context.Context, key, epoch int64, ref string, amount float64, seconds int) error {
	var ok bool
	if err := scanSingleRow(ctx, r.sql, "SELECT reserve_key_quota($1,$2,$3,$4,$5)", []any{key, epoch, ref, amount, seconds}, &ok); err != nil {
		return err
	}
	if !ok {
		return service.ErrAPIKeyQuotaExhausted
	}
	return nil
}
func (r *apiKeyRepository) ReleaseGatewayQuota(ctx context.Context, ref string) error {
	_, err := r.sql.ExecContext(ctx, "DELETE FROM api_key_quota_reservations WHERE request_id=$1", ref)
	return err
}

func (r *apiKeyRepository) RenewGatewayQuota(ctx context.Context, ref string, seconds int) error {
	_, err := r.sql.ExecContext(ctx, "UPDATE api_key_quota_reservations SET expires_at=now()+make_interval(secs=>$2) WHERE request_id=$1 AND expires_at>now()", ref, seconds)
	return err
}

func (r *usageBillingRepository) HasPendingQuota(ctx context.Context) (bool, error) {
	var pending bool
	err := r.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM api_key_quota_delta_ledger WHERE status='pending' AND NOT applied)").Scan(&pending)
	return pending, err
}
