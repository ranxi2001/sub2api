package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const quotaDeltaBatchSize = 256

func enqueueAPIKeyQuotaDelta(ctx context.Context, tx *sql.Tx, keyID int64, delta float64, idempotencyKey, source string, epochs ...*int64) error {
	var epoch *int64
	if len(epochs) > 0 {
		epoch = epochs[0]
	}
	return writeQuotaDelta(ctx, tx, keyID, delta, idempotencyKey, source, epoch, "")
}

func writeQuotaDelta(ctx context.Context, tx *sql.Tx, keyID int64, delta float64, idempotencyKey, source string, epoch *int64, parent string) error {
	if keyID <= 0 || delta == 0 || idempotencyKey == "" || source == "" {
		return errors.New("invalid api key quota delta")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO api_key_quota_delta_ledger(api_key_id,delta,idempotency_key,source,quota_epoch,source_kind,source_ref,parent_ref)
 SELECT $1,$2::numeric,$3,$4,coalesce($5::bigint,k.quota_reset_epoch,0),$4,$3,$6
 FROM (VALUES(1)) seed(n) LEFT JOIN (SELECT quota_reset_epoch FROM api_keys WHERE id=$1 FOR NO KEY UPDATE) k ON true
 ON CONFLICT (api_key_id,idempotency_key) DO NOTHING`, keyID, delta, idempotencyKey, source, epoch, parent)
	if err == nil && syncQuotaSettlement() {
		_, err = consumeQuotaReceipts(ctx, tx, make(map[int64]string), `SELECT id,api_key_id,(delta>0 AND delta=round(delta,8)),quota_epoch FROM api_key_quota_delta_ledger
 WHERE api_key_id=$1 AND NOT applied AND status='pending' ORDER BY id`, keyID)
	}
	return err
}

func syncQuotaSettlement() bool { return os.Getenv("SUB2API_QUOTA_SETTLEMENT") == "sync" }

// Both modes run after the same usage request claim. A mode change cannot
// replay the charge. Video and regional receipts always retain their lineage.
func settleCommandQuota(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand, result *service.UsageBillingApplyResult) error {
	if cmd.CustomTaskHoldID != "" {
		var epoch int64
		if err := tx.QueryRowContext(ctx, "SELECT quota_epoch FROM custom_api_task_holds WHERE id=$1 AND api_key_id=$2", cmd.CustomTaskHoldID, cmd.APIKeyID).Scan(&epoch); err != nil {
			return err
		}
		copy := *cmd
		copy.QuotaEpoch = &epoch
		cmd = &copy
	}
	if syncQuotaSettlement() {
		err := tx.QueryRowContext(ctx, `UPDATE api_keys SET quota_used=quota_used+$1::numeric,
 status=CASE WHEN deleted_at IS NULL AND status='active' AND quota>0 AND quota_used+$1::numeric>=quota THEN 'quota_exhausted' ELSE status END,updated_at=now()
 WHERE id=$2 AND ($3::bigint IS NULL OR quota_reset_epoch=$3)
 RETURNING status='quota_exhausted'`, cmd.APIKeyQuotaCost, cmd.APIKeyID, cmd.QuotaEpoch).Scan(&result.APIKeyQuotaExhausted)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}

	return enqueueAPIKeyQuotaDelta(ctx, tx, cmd.APIKeyID, cmd.APIKeyQuotaCost,
		"usage:"+cmd.RequestID, "usage_billing", cmd.QuotaEpoch)
}

func (r *usageBillingRepository) FlushAPIKeyQuotaDeltas(ctx context.Context, auth service.APIKeyAuthCacheInvalidator) (int, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1)`, int64(0x53554232514c444c)).Scan(&locked); err != nil || !locked {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, `SET LOCAL lock_timeout='100ms'`); err != nil {
		return 0, err
	}
	flips := make(map[int64]string)
	n, err := consumeQuotaReceipts(ctx, tx, flips, `SELECT id,api_key_id,(delta>0 AND delta=round(delta,8)),quota_epoch FROM api_key_quota_delta_ledger
 WHERE applied=FALSE AND status='pending' ORDER BY id LIMIT $1`, quotaDeltaBatchSize)
	if err != nil || n == 0 {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	if len(flips) > 0 && auth != nil {
		finalize, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		for id, key := range flips {
			auth.InvalidateAuthCacheByKey(finalize, key)
			slog.Info("api key quota changed", "api_key_id", id, "source", "quota_delta_ledger")
		}
	}
	return n, nil
}

// One round contains at most one run per key. A refund has its own round:
// clamping at zero and forwarding late positive charges are order-sensitive.
// Sub-cent precision beyond the key column's scale also needs its original
// per-write rounding and quota comparison.
func consumeQuotaReceipts(ctx context.Context, tx *sql.Tx, flips map[int64]string, query string, arg any) (int, error) {
	rows, err := tx.QueryContext(ctx, query, arg)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	type cursor struct {
		epoch    int64
		round    int
		positive bool
	}
	positions := make(map[int64]cursor)
	var keys []int64
	var rounds [][]int64
	count := 0
	for rows.Next() {
		var id, key, epoch int64
		var positive bool
		if err = rows.Scan(&id, &key, &positive, &epoch); err != nil {
			return 0, err
		}
		pos, seen := positions[key]
		if !seen {
			keys = append(keys, key)
		} else if !positive || !pos.positive || epoch != pos.epoch {
			pos.round++
		}
		if pos.round == len(rounds) {
			rounds = append(rounds, nil)
		}
		rounds[pos.round] = append(rounds[pos.round], id)
		positions[key] = cursor{epoch, pos.round, positive}
		count++
	}
	if err = rows.Err(); err != nil || count == 0 {
		return 0, err
	}
	// Reset and synchronous settlement also lock keys before receipts.
	// Take a new statement snapshot after waiting, then recheck pending rows.
	if _, err = tx.ExecContext(ctx, `SELECT id FROM api_keys WHERE id=ANY($1::bigint[]) ORDER BY id FOR NO KEY UPDATE`, pq.Array(keys)); err != nil {
		return 0, err
	}
	for _, ids := range rounds {
		if err = applyQuotaRound(ctx, tx, ids, flips); err != nil {
			return 0, err
		}
	}
	return count, nil
}

func applyQuotaRound(ctx context.Context, tx *sql.Tx, ids []int64, flips map[int64]string) error {
	rows, err := tx.QueryContext(ctx, `WITH pending AS MATERIALIZED (
 SELECT id,api_key_id,quota_epoch,delta FROM api_key_quota_delta_ledger
 WHERE id=ANY($1::bigint[]) AND status='pending' AND NOT applied ORDER BY id FOR UPDATE
 ), totals AS (
 SELECT api_key_id,quota_epoch,sum(delta) AS amount FROM pending GROUP BY api_key_id,quota_epoch
 ), changed AS (
 UPDATE api_keys k SET quota_used=GREATEST(0,k.quota_used+t.amount),
 status=CASE WHEN k.deleted_at IS NOT NULL THEN k.status
 WHEN k.status=$2::varchar AND k.quota>0 AND GREATEST(0,k.quota_used+t.amount)>=k.quota THEN $3::varchar
 WHEN k.status=$3::varchar AND (k.quota<=0 OR GREATEST(0,k.quota_used+t.amount)<k.quota) THEN $2::varchar ELSE k.status END,
 updated_at=now() FROM totals t WHERE k.id=t.api_key_id AND k.quota_reset_epoch=t.quota_epoch
 RETURNING k.id,k.key
 ), outcomes AS (
 SELECT p.id,CASE WHEN c.id IS NOT NULL THEN 'applied'
 WHEN k.id IS NULL THEN 'orphaned_missing_key' ELSE 'discarded_stale_epoch' END AS result
 FROM pending p LEFT JOIN changed c ON c.id=p.api_key_id LEFT JOIN api_keys k ON k.id=p.api_key_id
 ), marked AS (
 UPDATE api_key_quota_delta_ledger d SET status=o.result,attempts=d.attempts+1,
 applied=o.result<>'orphaned_missing_key',applied_at=CASE WHEN o.result<>'orphaned_missing_key' THEN now() END,
 discard_reason=CASE WHEN o.result='applied' THEN d.discard_reason ELSE o.result END,
 error_message=CASE o.result WHEN 'orphaned_missing_key' THEN 'API key row does not exist'
 WHEN 'discarded_stale_epoch' THEN 'quota reset epoch changed' ELSE d.error_message END
 FROM outcomes o WHERE d.id=o.id
 ) SELECT id,key FROM changed`, pq.Array(ids), service.StatusAPIKeyActive, service.StatusAPIKeyQuotaExhausted)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var key string
		if err = rows.Scan(&id, &key); err != nil {
			return err
		}
		if key != "" {
			flips[id] = key
		}
	}
	return rows.Err()
}

func StartAPIKeyQuotaDeltaWorker(ctx context.Context, repo *usageBillingRepository, auth service.APIKeyAuthCacheInvalidator) {
	if repo == nil || repo.db == nil {
		return
	}
	run := func() {
		ticker := time.NewTimer(250 * time.Millisecond)
		defer ticker.Stop()
		cleanup := time.NewTicker(time.Second)
		defer cleanup.Stop()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-cleanup.C:
				cycle, cancel := context.WithTimeout(ctx, time.Second)
				err := repo.cleanupQuotaDeltas(cycle)
				cancel()
				if err != nil && ctx.Err() == nil {
					slog.Warn("quota delta cleanup failed", "error_type", fmt.Sprintf("%T", err))
				}
			case <-ticker.C:
				delay := 250 * time.Millisecond
				cycle, cancel := context.WithTimeout(ctx, 4*time.Second)
				n, err := repo.FlushAPIKeyQuotaDeltas(cycle, auth)
				cancel()
				if err != nil {
					slog.Warn("api key quota delta flush failed", "error_type", fmt.Sprintf("%T", err))
				} else if n > 0 {
					slog.Info("api key quota deltas flushed", "count", n)
					if n == quotaDeltaBatchSize {
						delay = 0
					}
				}
				ticker.Reset(delay)
			}
		}
	}
	if wg := service.QuotaWorkerGroup(ctx); wg != nil {
		wg.Add(1)
		go func() { defer wg.Done(); run() }()
		return
	}
	go run()
}

func (r *usageBillingRepository) StartQuotaDeltaWorker(ctx context.Context, auth service.APIKeyAuthCacheInvalidator) {
	StartAPIKeyQuotaDeltaWorker(ctx, r, auth)
}

const quotaDeltaRetentionDays = 90

func (r *usageBillingRepository) cleanupQuotaDeltas(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `WITH expired AS (
 DELETE FROM api_key_quota_reservations WHERE request_id IN (SELECT request_id FROM api_key_quota_reservations
 WHERE expires_at<now() ORDER BY expires_at LIMIT 2048 FOR UPDATE SKIP LOCKED))
 DELETE FROM api_key_quota_delta_ledger WHERE id IN (
        SELECT id FROM api_key_quota_delta_ledger WHERE source_kind NOT IN ('video_precharge','video_precharge_refund') AND applied AND applied_at < NOW() - $1::int * interval '1 day'
        ORDER BY applied_at,id LIMIT 2048 FOR UPDATE SKIP LOCKED)`, quotaDeltaRetentionDays)
	return err
}
