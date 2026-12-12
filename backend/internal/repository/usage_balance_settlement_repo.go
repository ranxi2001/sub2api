package repository

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Adapted from kiss-kedaya/sub2api@8ec681680d6f22711ac1cd796ad69ccd833c427d.
// Configuration is shared read-only with admission after pool construction.
func (r *usageBillingRepository) EnableBalanceMerge(users map[int64]bool) {
	r.mergeUsers = users
}

// Limit the canary to quoted personal token usage. Team transfers, agent
// commissions, subscriptions, media receipts and legacy journals stay atomic
// with the actual debit. The INSERT also checks authoritative subsite ownership.
func canQueueBalance(cmd *service.UsageBillingCommand, usage *service.UsageLog) bool {
	return usage != nil && cmd.QuotedActualCost != nil && cmd.BalanceCost > 0 && !math.IsInf(cmd.BalanceCost, 0) &&
		cmd.TeamID == nil && cmd.FundingLeaseID == "" && cmd.AgentPricing == nil && usage.AgentPricing == nil &&
		cmd.SubscriptionID == nil && cmd.SubscriptionCost == 0 && cmd.BillingType == service.BillingTypeBalance &&
		cmd.ImageCount == 0 && cmd.MediaType == "" && usage.ImageCount == 0 && usage.VideoCount == 0 && usage.MediaType == nil &&
		(usage.BillingMode == nil || *usage.BillingMode == string(service.BillingModeToken))
}

func enqueueBalanceSettlement(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand) (bool, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO billing_balance_settlements
        (request_id,api_key_id,request_fingerprint,user_id,amount_usd)
        SELECT $1,$2,$3,u.id,$5 FROM users u
        WHERE u.id=$4 AND u.deleted_at IS NULL AND u.subsite_id IS NULL`,
		cmd.RequestID, cmd.APIKeyID, cmd.RequestFingerprint, cmd.UserID, cmd.BalanceCost)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Both terms must use one MVCC snapshot, including rows in retry backoff.
// The worker changes both terms together. Never subtract pending from Redis.
func (r *usageBillingRepository) EffectiveBillingBalance(ctx context.Context, userID int64) (float64, error) {
	var balance float64
	err := r.db.QueryRowContext(ctx, `SELECT balance -
        (SELECT COALESCE(sum(amount_usd),0) FROM billing_balance_settlements WHERE user_id=$1)
        FROM users WHERE id=$1 AND deleted_at IS NULL`, userID).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrUserNotFound
	}
	return balance, err
}

const settlementLock int64 = 0x5355423242414c // SUB2BAL

func (r *usageBillingRepository) FlushBalanceSettlements(ctx context.Context) (service.BalanceSettlementBatch, error) {
	var empty service.BalanceSettlementBatch
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer func() { _ = tx.Rollback() }()
	var leader bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock($1)", settlementLock).Scan(&leader); err != nil || !leader {
		return empty, err
	}
	// Bound row lock waits only in the retryable worker, never on request writes.
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='100ms'"); err != nil {
		return empty, err
	}
	var ids pq.Int64Array
	var batch service.BalanceSettlementBatch
	err = tx.QueryRowContext(ctx, `SELECT array_agg(id ORDER BY user_id,id),
        COALESCE(EXTRACT(epoch FROM now()-min(created_at)),0)
        FROM (SELECT id,user_id,created_at FROM billing_balance_settlements
        WHERE available_at<=now() ORDER BY available_at,id LIMIT $1 FOR UPDATE SKIP LOCKED) ready`,
		service.BalanceSettlementBatchSize).Scan(&ids, &batch.OldestAgeSeconds)
	if err != nil || len(ids) == 0 {
		return empty, err
	}
	batch.Selected = len(ids)
	// One bulk UPDATE on the normal path. Bound isolation work during an outage.
	budget := 24
	if err = settleBalanceGroup(ctx, tx, ids, &batch, &budget); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	return batch, nil
}

// The original row locks precede all savepoints. A failed group can be
// bisected without releasing the claim or replaying successful siblings.
func settleBalanceGroup(ctx context.Context, tx *sql.Tx, ids []int64, batch *service.BalanceSettlementBatch, budget *int) error {
	if *budget > 0 {
		*budget--
		if _, err := tx.ExecContext(ctx, "SAVEPOINT wallet_batch"); err != nil {
			return err
		}
		results, err := applyBalanceGroup(ctx, tx, ids)
		if err == nil {
			if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT wallet_batch"); err != nil {
				return err
			}
			batch.Results = append(batch.Results, results...)
			return nil
		}
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT wallet_batch"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT wallet_batch"); err != nil {
			return err
		}
		if len(ids) > 1 {
			half := len(ids) / 2
			if err = settleBalanceGroup(ctx, tx, ids[:half], batch, budget); err != nil {
				return err
			}
			return settleBalanceGroup(ctx, tx, ids[half:], batch, budget)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE billing_balance_settlements SET attempts=attempts+1,
        available_at=clock_timestamp() + interval '1 second' * (1 << least(attempts,8))
        WHERE id=ANY($1::bigint[])`, pq.Array(ids))
	batch.Deferred += len(ids)
	return err
}

func applyBalanceGroup(ctx context.Context, tx *sql.Tx, ids []int64) ([]service.BalanceSettlementResult, error) {
	// SUM(NUMERIC) never crosses float64. Only notification DTOs use floats.
	rows, err := tx.QueryContext(ctx, `WITH totals AS (
        SELECT user_id,sum(amount_usd) AS amount,max(id) AS last_id,count(*) AS n
        FROM billing_balance_settlements WHERE id=ANY($1::bigint[]) GROUP BY user_id
    ), debits AS (
        UPDATE users u SET balance=u.balance-t.amount,updated_at=now()
        FROM totals t WHERE u.id=t.user_id AND u.deleted_at IS NULL
        RETURNING u.id,u.balance,u.balance_notify_enabled AND u.status='active' AS notify_user,t.amount,t.last_id,t.n
    ) SELECT d.id,d.balance,d.notify_user,d.amount,d.n,s.api_key_id,s.request_id
      FROM debits d JOIN billing_balance_settlements s ON s.id=d.last_id ORDER BY d.id`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var results []service.BalanceSettlementResult
	var applied int
	for rows.Next() {
		var item service.BalanceSettlementResult
		var n int
		if err = rows.Scan(&item.UserID, &item.NewBalance, &item.Notify, &item.Amount, &n, &item.LastKey.APIKeyID, &item.LastKey.RequestID); err != nil {
			return nil, err
		}
		applied += n
		results = append(results, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if applied != len(ids) {
		return nil, service.ErrUserNotFound
	}

	// Publish proof of debit only now. Missing or mismatched evidence rolls
	// the wallet back and leaves the original queue entry available to retry.
	var n int
	var configured pq.Int64Array
	err = tx.QueryRowContext(ctx, `WITH proven AS (
        UPDATE usage_billing_quotes q SET debited_user_id=s.user_id,wallet_debit=s.amount_usd
        FROM billing_balance_settlements s WHERE s.id=ANY($1::bigint[])
        AND q.request_id=s.request_id AND q.api_key_id=s.api_key_id
        AND q.request_fingerprint=s.request_fingerprint AND q.wallet_debit IS NULL
        RETURNING s.id
    ), removed AS (
        DELETE FROM billing_balance_settlements s USING proven p WHERE s.id=p.id RETURNING s.user_id
    ) SELECT count(*), ARRAY(SELECT user_id FROM auto_credit_config
        WHERE user_id IN (SELECT user_id FROM removed)) FROM removed`, pq.Array(ids)).Scan(&n, &configured)
	if err != nil {
		return nil, err
	}
	if n != len(ids) {
		return nil, service.ErrUsageBillingRequestConflict
	}

	// As in staged billing, evaluate auto-credit once at the closing balance.
	// Reuse its epoch, ledger, audit and outboxes while the wallet is locked.
	for i := range results {
		item := &results[i]
		if !slices.Contains(configured, item.UserID) {
			continue
		}
		cmd := service.UsageBillingCommand{UserID: item.UserID, RequestID: item.LastKey.RequestID, APIKeyID: item.LastKey.APIKeyID}
		var result service.UsageBillingApplyResult
		if err = advanceAutoCreditAfterDebit(ctx, tx, &cmd, &result); err != nil {
			return nil, err
		}
		if result.AutoCreditIssued {
			item.NewBalance = *result.NewBalance
		}
	}
	return results, nil
}
