//go:build integration

package repository

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestPendingWalletSpendingAndDeletion(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, client := durableBillingFixture(t)
	users := newUserRepositoryWithSQL(client, repo.db)
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	cmd.BalanceCost, cmd.APIKeyQuotaCost, usage.ActualCost = 90, 0, 90
	cmd.QuotedActualCost = &cmd.BalanceCost
	got, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.True(t, got.Result.BalanceQueued)
	_, err = repo.db.ExecContext(ctx, "UPDATE billing_balance_settlements SET attempts=2, available_at=now()+interval '1 hour'")
	require.NoError(t, err)
	available, err := users.RefundableBalance(ctx, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, 10.0, available)
	deducted, err := users.DeductRefundBalance(ctx, cmd.UserID, 100, false)
	require.NoError(t, err)
	require.Zero(t, deducted)
	require.Error(t, users.Delete(ctx, cmd.UserID))
	hold := &service.BatchImageBalanceHoldCommand{UserID: cmd.UserID, APIKeyID: cmd.APIKeyID, BatchID: "hold", RequestID: service.BatchImageHoldRequestID("hold"), MonetaryVersion: 2, HoldAmount: 11}
	_, err = repo.ReserveBatchImageBalance(ctx, hold)
	require.ErrorIs(t, err, service.ErrBatchImageInsufficientBalance)
	_, err = repo.db.ExecContext(ctx, "UPDATE billing_balance_settlements SET available_at=now()")
	require.NoError(t, err)
	hold.HoldAmount, hold.RequestFingerprint = 4, ""
	var wg sync.WaitGroup
	var flush, refund, freeze error
	var batch service.BalanceSettlementBatch
	wg.Add(3)
	go func() { defer wg.Done(); batch, flush = repo.FlushBalanceSettlements(ctx) }()
	go func() { defer wg.Done(); deducted, refund = users.DeductRefundBalance(ctx, cmd.UserID, 6, false) }()
	go func() { defer wg.Done(); _, freeze = repo.ReserveBatchImageBalance(ctx, hold) }()
	wg.Wait()
	require.NoError(t, flush)
	require.NoError(t, refund)
	require.NoError(t, freeze)
	require.Equal(t, 6.0, deducted)
	if batch.Deferred > 0 {
		_, err = repo.db.ExecContext(ctx, "UPDATE billing_balance_settlements SET available_at=now()")
		require.NoError(t, err)
		batch, err = repo.FlushBalanceSettlements(ctx)
		require.NoError(t, err)
	}
	require.Zero(t, batch.Deferred)
	var balance, frozen float64
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT balance,frozen_balance FROM users WHERE id=$1", cmd.UserID).Scan(&balance, &frozen))
	require.Zero(t, balance)
	require.Equal(t, 4.0, frozen)
}

type scanTimeoutWallet struct {
	*usageBillingRepository
	scans atomic.Int32
}

func (w *scanTimeoutWallet) PendingBalanceUsers(ctx context.Context) ([]int64, error) {
	if w.scans.Add(1) == 1 {
		return nil, context.DeadlineExceeded
	}
	return w.usageBillingRepository.PendingBalanceUsers(ctx)
}

func TestPendingWalletEmptyListScanRecovers(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, _ := durableBillingFixture(t)
	cmd.QuotedActualCost = &cmd.BalanceCost
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	_, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	fresh := &scanTimeoutWallet{usageBillingRepository: &usageBillingRepository{db: repo.db}}
	cache := &service.BillingCacheService{}
	worker := service.ProvideUsageRecordWorkerPool(&config.Config{}, fresh, cache, nil, nil)
	defer worker.Stop()
	available, err := cache.GetUserBalance(ctx, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, 99.0, available)
	require.Eventually(t, func() bool {
		var done bool
		err := repo.db.QueryRowContext(ctx, `SELECT balance=99 AND NOT EXISTS(SELECT 1 FROM billing_balance_settlements)
            FROM users WHERE id=$1`, cmd.UserID).Scan(&done)
		return err == nil && done && fresh.scans.Load() >= 2
	}, 6*time.Second, 50*time.Millisecond)
	require.False(t, fresh.balanceMergeEnabled(cmd.UserID))
}

func TestPendingWalletCreditCrossingsAndCap(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, _ := durableBillingFixture(t)
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	_, err := repo.db.ExecContext(ctx, "UPDATE users SET balance=2 WHERE id=$1", cmd.UserID)
	require.NoError(t, err)
	_, err = repo.db.ExecContext(ctx, "INSERT INTO auto_credit_config(user_id,enabled,threshold,amount,cap) VALUES($1,true,1,5,20)", cmd.UserID)
	require.NoError(t, err)
	cmd.BalanceCost, cmd.APIKeyQuotaCost, usage.ActualCost = 4, 0, 4
	cmd.QuotedActualCost = &cmd.BalanceCost
	for _, id := range []string{"one", "two"} {
		cmd.RequestID, usage.RequestID = id, id
		_, err = repo.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, err)
	}
	for range 2 {
		batch, err := repo.FlushBalanceSettlements(ctx)
		require.NoError(t, err)
		require.Zero(t, batch.Deferred)
		var balance float64
		var epochs, triggers int
		require.NoError(t, repo.db.QueryRowContext(ctx, `SELECT balance,
            (SELECT count(DISTINCT epoch) FROM auto_credit_ledger),
            (SELECT count(DISTINCT trigger_identity) FROM auto_credit_ledger)
            FROM users WHERE id=$1`, cmd.UserID).Scan(&balance, &epochs, &triggers))
		require.Equal(t, 4.0, balance)
		require.Equal(t, 2, epochs)
		require.Equal(t, 2, triggers)
	}
	_, err = repo.db.ExecContext(ctx, "UPDATE auto_credit_config SET cap=15 WHERE user_id=$1", cmd.UserID)
	require.NoError(t, err)
	for _, id := range []string{"three", "four", "five"} {
		cmd.RequestID, usage.RequestID = id, id
		_, err = repo.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, err)
	}
	batch, err := repo.FlushBalanceSettlements(ctx)
	require.NoError(t, err)
	require.Zero(t, batch.Deferred)
	var issued int
	require.NoError(t, repo.db.QueryRowContext(ctx, "SELECT count(*) FROM auto_credit_ledger").Scan(&issued))
	require.Equal(t, 3, issued)
}
