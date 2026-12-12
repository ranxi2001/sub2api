//go:build integration

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Regression test for #1312: a single hot user issuing many concurrent
// requests serializes on the users balance row lock in the synchronous
// billing path. Transactions queue behind the lock, hit the context
// timeout, and roll back the whole usage record — the upstream request
// already succeeded and was charged, but no usage/billing row survives
// (lost billing). The merge-settlement path must not lose any record
// under the same conditions.
func TestBillingLockTimeoutLeakRegression(t *testing.T) {
	const requests = 64
	cost := 0.01

	runConcurrent := func(t *testing.T, repo *usageBillingRepository, cmd0 service.UsageBillingCommand, usage0 service.UsageLog, timeout time.Duration) []error {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		var wg sync.WaitGroup
		errs := make([]error, requests)
		start := make(chan struct{})
		for i := range requests {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				cmd, usage := cmd0, usage0
				cmd.RequestID = fmt.Sprintf("lock-timeout-%d", i)
				usage.RequestID = cmd.RequestID
				_, errs[i] = repo.ApplyUsage(ctx, &cmd, &usage)
			}()
		}
		close(start)
		wg.Wait()
		return errs
	}

	t.Run("synchronous path loses billing under hot-row lock", func(t *testing.T) {
		repo, cmd, usage, _ := durableBillingFixture(t)
		cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost, usage.ActualCost = cost, 0, &cost, cost
		db := repo.db
		ctx := context.Background()

		// Hold the wallet row lock, simulating the queue of in-flight
		// synchronous deductions observed in production.
		holder, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = holder.Rollback() }()
		_, err = holder.ExecContext(ctx, "SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE", cmd.UserID)
		require.NoError(t, err)

		started := time.Now()
		errs := runConcurrent(t, repo, cmd, usage, 2*time.Second)
		require.GreaterOrEqual(t, time.Since(started), 2*time.Second, "an immediate error must not stand in for lock contention")
		failed := 0
		for _, e := range errs {
			if e != nil {
				failed++
			}
		}
		// Every request queues behind the held lock and times out; none
		// may leave a usage row behind. This documents the leak: the
		// upstream call already succeeded, yet nothing is billed.
		require.Equal(t, requests, failed, "synchronous billing must time out behind a held wallet lock")
		var logs int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM usage_logs WHERE user_id=$1", cmd.UserID).Scan(&logs))
		require.Zero(t, logs)
		require.NoError(t, holder.Rollback())
	})

	t.Run("merge settlement loses nothing under hot-row lock", func(t *testing.T) {
		repo, cmd, usage, _ := durableBillingFixture(t)
		repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
		cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost, usage.ActualCost = cost, 0, &cost, cost
		db := repo.db
		ctx := context.Background()

		holder, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = holder.Rollback() }()
		_, err = holder.ExecContext(ctx, "SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE", cmd.UserID)
		require.NoError(t, err)

		errs := runConcurrent(t, repo, cmd, usage, 30*time.Second)
		for _, e := range errs {
			require.NoError(t, e)
		}
		var logs, pending int
		require.NoError(t, db.QueryRowContext(ctx,
			"SELECT (SELECT count(*) FROM usage_logs WHERE user_id=$1), (SELECT count(*) FROM billing_balance_settlements WHERE user_id=$1)",
			cmd.UserID).Scan(&logs, &pending))
		require.Equal(t, requests, logs, "every successful request must leave a usage row")
		require.Equal(t, requests, pending)

		require.NoError(t, holder.Rollback())
		batch, err := repo.FlushBalanceSettlements(ctx)
		require.NoError(t, err)
		require.Equal(t, requests, batch.Selected)
		require.Zero(t, batch.Deferred)
		var receipts int
		require.NoError(t, db.QueryRowContext(ctx,
			`SELECT (SELECT count(*) FROM usage_billing_quotes WHERE debited_user_id=$1 AND wallet_debit=0.01),
			        (SELECT count(*) FROM billing_balance_settlements WHERE user_id=$1)`,
			cmd.UserID).Scan(&receipts, &pending))
		require.Equal(t, requests, receipts)
		require.Zero(t, pending)
		var balance string
		require.NoError(t, db.QueryRowContext(ctx, "SELECT balance::text FROM users WHERE id=$1", cmd.UserID).Scan(&balance))
		require.Equal(t, "99.36000000", balance, "64 x 0.01 must be deducted exactly once")
	})
}
