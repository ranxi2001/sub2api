package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

const quotaDeltaBatchSize = 256

func enqueueAPIKeyQuotaDelta(ctx context.Context, tx *sql.Tx, keyID int64, delta float64, idempotencyKey, source string) error {
	if keyID <= 0 || delta == 0 || idempotencyKey == "" || source == "" {
		return errors.New("invalid api key quota delta")
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO api_key_quota_delta_ledger(api_key_id,delta,idempotency_key,source)
        VALUES($1,$2::numeric,$3,$4) ON CONFLICT (api_key_id,idempotency_key) DO NOTHING`, keyID, delta, idempotencyKey, source)
	return err
}

func enqueueAPIKeyQuotaDeltaForCommand(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand) error {
	return enqueueAPIKeyQuotaDelta(ctx, tx, cmd.APIKeyID, cmd.APIKeyQuotaCost,
		"usage:"+cmd.RequestID, "usage_billing")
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
	rows, err := tx.QueryContext(ctx, `SELECT id,api_key_id,delta FROM api_key_quota_delta_ledger
        WHERE applied=FALSE ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, quotaDeltaBatchSize)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	type item struct {
		id, key int64
		delta   string
	}
	var items []item
	for rows.Next() {
		var x item
		if err = rows.Scan(&x.id, &x.key, &x.delta); err != nil {
			return 0, err
		}
		items = append(items, x)
	}
	if err = rows.Err(); err != nil || len(items) == 0 {
		return 0, err
	}
	flips := make(map[int64]string)
	for _, x := range items {
		var key string
		err = tx.QueryRowContext(ctx, `WITH prior AS (
            SELECT id, quota_used >= quota AS exhausted,
                   (quota_used + $1::numeric)::numeric(20,8) AS next_used
            FROM api_keys WHERE id=$4 AND deleted_at IS NULL FOR UPDATE
        ) UPDATE api_keys k SET quota_used=prior.next_used,
            status=CASE
                WHEN quota>0 AND status=$2::varchar AND NOT prior.exhausted AND prior.next_used>=quota THEN $3::varchar
                WHEN quota>0 AND status=$3::varchar AND prior.exhausted AND prior.next_used<quota THEN $2::varchar
                ELSE status END,
            updated_at=NOW()
        FROM prior WHERE k.id=prior.id
        RETURNING CASE WHEN quota>0 AND prior.exhausted<>(k.quota_used>=quota) THEN k.key ELSE '' END`, x.delta, service.StatusAPIKeyActive, service.StatusAPIKeyQuotaExhausted, x.key).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err != nil {
			return 0, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE api_key_quota_delta_ledger SET applied=TRUE,applied_at=NOW() WHERE id=$1`, x.id); err != nil {
			return 0, err
		}
		if key != "" {
			flips[x.key] = key
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	if len(flips) > 0 && auth != nil {
		finalize, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		for id, key := range flips {
			auth.InvalidateAuthCacheByKey(finalize, key)
			slog.Info("api key quota threshold crossed", "api_key_id", id, "source", "quota_delta_ledger")
		}
	}
	return len(items), nil
}

func StartAPIKeyQuotaDeltaWorker(ctx context.Context, repo *usageBillingRepository, auth service.APIKeyAuthCacheInvalidator) {
	if repo == nil || repo.db == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		cleanup := time.NewTicker(time.Second)
		defer cleanup.Stop()
		for {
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
				cycle, cancel := context.WithTimeout(ctx, 4*time.Second)
				n, err := repo.FlushAPIKeyQuotaDeltas(cycle, auth)
				cancel()
				if err != nil {
					slog.Warn("api key quota delta flush failed", "error_type", fmt.Sprintf("%T", err))
				} else if n > 0 {
					slog.Info("api key quota deltas flushed", "count", n)
				}
			}
		}
	}()
}

func (r *usageBillingRepository) StartQuotaDeltaWorker(ctx context.Context, auth service.APIKeyAuthCacheInvalidator) {
	StartAPIKeyQuotaDeltaWorker(ctx, r, auth)
}

const quotaDeltaRetentionDays = 90

func (r *usageBillingRepository) cleanupQuotaDeltas(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM api_key_quota_delta_ledger WHERE id IN (
        SELECT id FROM api_key_quota_delta_ledger WHERE applied AND applied_at < NOW() - $1::int * interval '1 day'
        ORDER BY applied_at,id LIMIT 2048 FOR UPDATE SKIP LOCKED)`, quotaDeltaRetentionDays)
	return err
}
