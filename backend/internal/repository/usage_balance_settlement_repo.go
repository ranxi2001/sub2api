package repository

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

// Adapted from kiss-kedaya/sub2api@8ec681680d6f22711ac1cd796ad69ccd833c427d.
func (r *usageBillingRepository) EnableBalanceMerge(scope service.BalanceMergeScope) {
	r.mergeScope.Store(&scope)
}

func (r *usageBillingRepository) balanceMergeEnabled(id int64) bool {
	scope := r.mergeScope.Load()
	return scope != nil && scope.Includes(id)
}

// Limit the canary to quoted personal token usage. Team transfers, agent
// commissions, subscriptions, media receipts and legacy journals stay atomic
// with the actual debit. The INSERT also checks authoritative subsite ownership.
// Key quota/rate, account quota and platform quota writes remain synchronous
// and can still serialize a hot key or account. Check limits before expansion.
func canQueueBalance(cmd *service.UsageBillingCommand, usage *service.UsageLog) bool {
	return usage != nil && cmd.CustomTaskHoldID == "" && cmd.QuotedActualCost != nil && cmd.BalanceCost > 0 && !math.IsInf(cmd.BalanceCost, 0) &&
		cmd.TeamID == nil && cmd.FundingLeaseID == "" && cmd.AgentPricing == nil && usage.AgentPricing == nil &&
		cmd.SubscriptionID == nil && cmd.SubscriptionCost == 0 && cmd.BillingType == service.BillingTypeBalance &&
		cmd.ImageCount == 0 && cmd.MediaType == "" && usage.ImageCount == 0 && usage.VideoCount == 0 && usage.MediaType == nil &&
		(usage.BillingMode == nil || *usage.BillingMode == string(service.BillingModeToken))
}

func enqueueBalanceSettlement(ctx context.Context, tx *sql.Tx, cmd *service.UsageBillingCommand) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `INSERT INTO billing_balance_settlements
        (request_id,api_key_id,request_fingerprint,user_id,amount_usd)
        SELECT $1,$2,$3,u.id,$5 FROM users u
        WHERE u.id=$4 AND u.deleted_at IS NULL AND u.subsite_id IS NULL FOR KEY SHARE OF u RETURNING id`,
		cmd.RequestID, cmd.APIKeyID, cmd.RequestFingerprint, cmd.UserID, cmd.BalanceCost).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// A restart with a missing/shortened allowlist must still account for, and
// drain, the old users. Their presence never opts them into new queue writes.
func (r *usageBillingRepository) PendingBalanceUsers(ctx context.Context) ([]int64, error) {
	var ids pq.Int64Array
	err := r.db.QueryRowContext(ctx, `SELECT ARRAY(SELECT DISTINCT user_id FROM billing_balance_pending WHERE event_count>0)`).Scan(&ids)
	return ids, err
}

var lastBalanceLagWarning atomic.Int64

// Both terms use one MVCC snapshot, including rows in retry backoff. A pending
// credit receivable has already increased users.balance, so never add it again.
func (r *usageBillingRepository) EffectiveBillingBalance(ctx context.Context, userID int64) (float64, error) {
	start := time.Now()
	var balance float64
	var pending int64
	err := r.db.QueryRowContext(ctx, `SELECT u.balance-p.amount,p.events FROM users u
        CROSS JOIN (SELECT COALESCE(sum(amount_usd),0) AS amount, COALESCE(sum(event_count),0) AS events
            FROM billing_balance_pending WHERE user_id=$1) p
        WHERE u.id=$1 AND u.deleted_at IS NULL`, userID).Scan(&balance, &pending)
	elapsed := time.Since(start)
	if pending >= 1024 || elapsed >= 50*time.Millisecond {
		now := time.Now().Unix()
		if last := lastBalanceLagWarning.Load(); now-last >= 10 && lastBalanceLagWarning.CompareAndSwap(last, now) {
			slog.Warn("billing balance admission lag", "pending", pending, "duration_ms", elapsed.Milliseconds())
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = service.ErrUserNotFound
	}
	return balance, err
}

const settlementLock int64 = 0x5355423242414c // SUB2BAL

func (r *usageBillingRepository) FlushBalanceSettlements(ctx context.Context) (service.BalanceSettlementBatch, error) {
	return r.flushBalanceSettlements(ctx, 0)
}

// On a low balance, try one ready batch for an enabled auto-credit wallet.
// Never issue speculative credit against a receivable or replay pending debits.
func (r *usageBillingRepository) FlushBalanceForCredit(ctx context.Context, userID int64) (service.BalanceSettlementBatch, error) {
	var eligible bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM auto_credit_config c
        WHERE c.user_id=$1 AND c.enabled AND EXISTS (SELECT 1 FROM billing_balance_pending
            WHERE user_id=c.user_id AND event_count>0))`, userID).Scan(&eligible)
	if err != nil || !eligible {
		return service.BalanceSettlementBatch{}, err
	}
	return r.flushBalanceSettlements(ctx, userID)
}

func (r *usageBillingRepository) flushBalanceSettlements(ctx context.Context, userID int64) (service.BalanceSettlementBatch, error) {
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
	// The worker commits after at most 64 events, hence at most 64
	// distinct wallet rows. Preserve the single-wallet admission window.
	limit := service.BalanceSettlementBatchSize
	if userID != 0 {
		limit = 256
	}
	var ids pq.Int64Array
	var batch service.BalanceSettlementBatch
	err = tx.QueryRowContext(ctx, `SELECT array_agg(id ORDER BY user_id,id),
        COALESCE(EXTRACT(epoch FROM now()-min(created_at)),0)
        FROM (SELECT id,user_id,created_at FROM billing_balance_settlements
        WHERE available_at<=now() AND ($2::bigint=0 OR user_id=$2)
        ORDER BY available_at,id LIMIT $1 FOR UPDATE SKIP LOCKED) ready`,
		limit, userID).Scan(&ids, &batch.OldestAgeSeconds)
	if err != nil || len(ids) == 0 {
		return empty, err
	}
	batch.Selected = len(ids)
	// One bulk UPDATE on the normal path. Bound isolation work during an outage.
	budget := 24
	if userID != 0 {
		// A failing admission assist is rolled back. Only the regular worker
		// performs poison isolation, with its own bounded retry budget.
		batch.Results, err = applyBalanceGroup(ctx, tx, ids)
	} else {
		err = settleBalanceGroup(ctx, tx, ids, &batch, &budget)
	}
	if err != nil {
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
		// A hot wallet can span every half. Do not spend the poison
		// isolation budget repeatedly waiting on the same lock.
		var state interface{ SQLState() string }
		locked := errors.As(err, &state) && state.SQLState() == "55P03"
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT wallet_batch"); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT wallet_batch"); err != nil {
			return err
		}
		if !locked && len(ids) > 1 {
			half := len(ids) / 2
			if err = settleBalanceGroup(ctx, tx, ids[:half], batch, budget); err != nil {
				return err
			}
			return settleBalanceGroup(ctx, tx, ids[half:], batch, budget)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE billing_balance_settlements SET attempts=attempts+1,
        available_at=clock_timestamp() + interval '1 second' * (1 << least(attempts,8)) + random() * interval '500 milliseconds'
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
    ) SELECT count(*), ARRAY(SELECT user_id FROM auto_credit_config
        WHERE user_id IN (SELECT user_id FROM billing_balance_settlements WHERE id=ANY($1::bigint[]))) FROM proven`, pq.Array(ids)).Scan(&n, &configured)
	if err != nil {
		return nil, err
	}
	if n != len(ids) {
		return nil, service.ErrUsageBillingRequestConflict
	}

	// Recover eligible debit identities without reapplying wallet deductions.
	// Reuse its epoch, ledger, audit and outboxes while the wallet is locked.
	for i := range results {
		item := &results[i]
		if !slices.Contains(configured, item.UserID) {
			continue
		}
		triggers, err := settlementCreditTriggers(ctx, tx, ids, item)
		if err != nil {
			return nil, err
		}
		for _, key := range triggers {
			cmd := service.UsageBillingCommand{UserID: item.UserID, RequestID: key.RequestID, APIKeyID: key.APIKeyID}
			var result service.UsageBillingApplyResult
			if err = advanceAutoCreditAfterDebit(ctx, tx, &cmd, &result); err != nil {
				return nil, err
			}
			if !result.AutoCreditIssued {
				// Disabled/inactive or capped. Further debits cannot create cap room.
				break
			}
			item.NewBalance = *result.NewBalance
		}
	}
	// Release only these exact events, after all credit work. Conditional
	// count checks and the nonnegative constraints guard against ledger drift.
	err = tx.QueryRowContext(ctx, `WITH removed AS (
        DELETE FROM billing_balance_settlements WHERE id=ANY($1::bigint[])
        RETURNING user_id,id%128 AS stripe,amount_usd
    ), totals AS (
        SELECT user_id,stripe,sum(amount_usd) AS amount,count(*) AS n FROM removed GROUP BY user_id,stripe
    ), adjusted AS (
        UPDATE billing_balance_pending p SET amount_usd=p.amount_usd-t.amount,event_count=p.event_count-t.n
        FROM totals t WHERE p.user_id=t.user_id AND p.stripe=t.stripe RETURNING t.n
    ) SELECT COALESCE(sum(n),0) FROM adjusted`, pq.Array(ids)).Scan(&n)
	if err != nil {
		return nil, err
	}
	if n != len(ids) {
		return nil, service.ErrUsageBillingRequestConflict
	}
	return results, nil
}

// Reconstruct each post-debit balance from the locked closing balance plus
// later charges. Only a real debit can trigger one grant. Prior grants shift
// the next threshold comparison. The actual issuance still checks the cap,
// writes the ledger and outboxes and advances the epoch in this transaction.
func settlementCreditTriggers(ctx context.Context, tx *sql.Tx, ids []int64, item *service.BalanceSettlementResult) ([]service.UsageBillingEventKey, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.api_key_id,s.request_id,c.amount,
        c.threshold-u.balance-COALESCE(sum(s.amount_usd) OVER (
            ORDER BY s.id ROWS BETWEEN 1 FOLLOWING AND UNBOUNDED FOLLOWING),0)
        FROM billing_balance_settlements s JOIN users u ON u.id=s.user_id
        JOIN auto_credit_config c ON c.user_id=u.id AND c.enabled
        WHERE s.user_id=$1 AND s.id=ANY($2::bigint[]) AND u.balance<c.threshold
        ORDER BY s.id`, item.UserID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []service.UsageBillingEventKey
	credited := decimal.Zero
	for rows.Next() {
		var key service.UsageBillingEventKey
		var amount, shortfall decimal.Decimal
		if err = rows.Scan(&key.APIKeyID, &key.RequestID, &amount, &shortfall); err != nil {
			return nil, err
		}
		if shortfall.GreaterThan(credited) {
			keys = append(keys, key)
			credited = credited.Add(amount)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		// Preserve the normal debit epoch even above threshold or while disabled.
		keys = append(keys, item.LastKey)
	}
	return keys, nil
}
