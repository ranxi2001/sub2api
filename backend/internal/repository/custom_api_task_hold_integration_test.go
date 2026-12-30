//go:build integration

package repository

import (
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func holdTaskFixture(t *testing.T, repo *customAPITaskRepository, h *service.CustomTaskHold, accountID int64) *service.CustomAPITask {
	t.Helper()
	task := &service.CustomAPITask{API: "video", TaskID: uuid.NewString(), UserID: h.UserID, APIKeyID: h.APIKeyID,
		GroupID: h.GroupID, AccountID: accountID, Model: "video", CreatedAt: time.Now(), Data: service.CustomAPITaskData{HoldID: h.ID}}
	if h.SubscriptionID != nil {
		task.Data.SubscriptionID = *h.SubscriptionID
	}
	require.NoError(t, repo.Create(t.Context(), task, time.Now()))
	return task
}

func requireTaskHoldWallet(t *testing.T, db *sql.DB, user int64, balance, frozen float64) {
	t.Helper()
	var available, reserved float64
	require.NoError(t, db.QueryRowContext(t.Context(), `SELECT balance,frozen_balance FROM users WHERE id=$1`, user).Scan(&available, &reserved))
	require.Equal(t, balance, available)
	require.Equal(t, frozen, reserved)
}

func TestCustomAPITaskHoldSettlementCommitsOnceWithReceipt(t *testing.T) {
	ctx := t.Context()
	billing, cmd, usage, client := durableBillingFixture(t)
	db := billing.db
	tasks := &customAPITaskRepository{db: db, client: client}
	h := &service.CustomTaskHold{ID: uuid.NewString(), UserID: cmd.UserID, APIKeyID: cmd.APIKeyID, Amount: 9}
	require.NoError(t, tasks.ReserveTaskHold(ctx, h))
	require.NoError(t, tasks.ReserveTaskHold(ctx, h))
	requireTaskHoldWallet(t, db, h.UserID, 91, 9)
	require.NoError(t, tasks.AckTaskHoldCache(ctx, h.ID, h.CacheVersion))

	task := holdTaskFixture(t, tasks, h, cmd.AccountID)
	duplicate := *task
	duplicate.ID = 0
	require.ErrorIs(t, tasks.Create(ctx, &duplicate, time.Now()), service.ErrCustomAPITaskExists)
	require.Equal(t, task.ID, duplicate.ID)
	released, err := tasks.ReleaseTaskHold(ctx, h.ID)
	require.NoError(t, err)
	require.Nil(t, released, "the binding transfers release authority to the task")
	changed, err := tasks.Finish(ctx, task.ID, service.CustomTaskSucceeded, "", task.Data, time.Now())
	require.NoError(t, err)
	require.True(t, changed)
	var visibleToOldWorker bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT state IN ('running','succeeded') FROM custom_api_tasks WHERE id=$1`, task.ID).Scan(&visibleToOldWorker))
	require.False(t, visibleToOldWorker)

	amount := 3.0
	cmd.RequestID, cmd.CustomTaskHoldID, cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost = task.BillingRequestID(), h.ID, amount, amount, &amount
	usage.RequestID, usage.ActualCost, usage.TotalCost = cmd.RequestID, amount, amount
	require.ErrorIs(t, billing.StageUsageBilling(ctx, &cmd, &usage), service.ErrUsageBillingRequestConflict)
	_, err = billing.ApplyBatch(ctx, []*service.UsageBillingCommand{&cmd})
	require.ErrorIs(t, err, service.ErrUsageBillingRequestConflict)
	withoutHold := cmd
	withoutHold.CustomTaskHoldID = ""
	_, err = billing.ApplyUsage(ctx, &withoutHold, &usage)
	require.ErrorIs(t, err, service.ErrUsageBillingRequestConflict)

	// Cause a real SQL error after capture but before the receipt commits.
	invalid := usage
	invalid.Model = string(make([]byte, 1))
	_, err = billing.ApplyUsage(ctx, &cmd, &invalid)
	require.Error(t, err)
	stillDue, err := tasks.Find(ctx, task.API, task.TaskID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.CustomTaskSucceeded, stillDue.State)
	requireTaskHoldWallet(t, db, h.UserID, 91, 9)
	_, err = db.ExecContext(ctx, `UPDATE users SET deleted_at=now() WHERE id=$1`, h.UserID)
	require.NoError(t, err)

	for attempt := range 2 {
		out, err := billing.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, err)
		require.Equal(t, attempt == 0, out.Result.Applied)
		require.True(t, out.Settled)
		require.False(t, out.Result.BalanceQueued)
	}
	requireTaskHoldWallet(t, db, h.UserID, 97, 0)
	settled, err := tasks.Find(ctx, task.API, task.TaskID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.CustomTaskSettled, settled.State)
	wrong := cmd
	wrong.CustomTaskHoldID, wrong.RequestFingerprint = uuid.NewString(), ""
	_, err = billing.ApplyUsage(ctx, &wrong, &usage)
	require.ErrorIs(t, err, service.ErrUsageBillingRequestConflict)
	var receipts int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM usage_logs WHERE request_id=$1 AND api_key_id=$2`, cmd.RequestID, cmd.APIKeyID).Scan(&receipts))
	require.Equal(t, 1, receipts)

	require.NoError(t, tasks.AckTaskHoldCache(ctx, h.ID, h.CacheVersion))
	dirty, err := tasks.PendingTaskHoldCache(ctx, 5)
	require.NoError(t, err)
	require.Len(t, dirty, 1, "a stale ack must not discard a capture invalidation")
	require.Equal(t, h.ID, dirty[0].ID)
	require.Greater(t, dirty[0].CacheVersion, h.CacheVersion)
	require.NoError(t, tasks.AckTaskHoldCache(ctx, h.ID, dirty[0].CacheVersion))
	dirty, err = tasks.PendingTaskHoldCache(ctx, 5)
	require.NoError(t, err)
	require.Empty(t, dirty)
}

func TestCustomAPITaskHoldConcurrentFundsAndExpiry(t *testing.T) {
	ctx := t.Context()
	billing, cmd, _, _ := durableBillingFixture(t)
	db := billing.db
	tasks := &customAPITaskRepository{db: db}
	var wg sync.WaitGroup
	admitted := make(chan service.CustomTaskHold, 2)
	results := make(chan error, 2)
	start := make(chan struct{})
	for range 2 {
		wg.Go(func() {
			<-start
			h := service.CustomTaskHold{ID: uuid.NewString(), UserID: cmd.UserID, APIKeyID: cmd.APIKeyID, Amount: 60}
			err := tasks.ReserveTaskHold(ctx, &h)
			if err == nil {
				admitted <- h
			}
			results <- err
		})
	}
	close(start)
	wg.Wait()
	close(admitted)
	close(results)
	var denied int
	for err := range results {
		if err != nil {
			require.ErrorIs(t, err, service.ErrInsufficientBalance)
			denied++
		}
	}
	require.Equal(t, 1, denied)
	h, ok := <-admitted
	require.True(t, ok)
	requireTaskHoldWallet(t, db, cmd.UserID, 40, 60)
	_, err := db.ExecContext(ctx, `UPDATE custom_api_task_holds SET expires_at=now()-interval '1 second' WHERE id=$1`, h.ID)
	require.NoError(t, err)
	late := &service.CustomAPITask{API: "video", TaskID: "expired", UserID: h.UserID, APIKeyID: h.APIKeyID,
		AccountID: cmd.AccountID, Model: "video", CreatedAt: time.Now(), Data: service.CustomAPITaskData{HoldID: h.ID}}
	require.ErrorIs(t, tasks.Create(ctx, late, time.Now()), service.ErrUsageBillingRequestConflict)
	reaped, err := tasks.ReapTaskHolds(ctx, 16)
	require.NoError(t, err)
	require.Len(t, reaped, 1)
	require.Equal(t, h.ID, reaped[0].ID)
	requireTaskHoldWallet(t, db, cmd.UserID, 100, 0)
	secondRelease, err := tasks.ReleaseTaskHold(ctx, h.ID)
	require.NoError(t, err)
	require.Nil(t, secondRelease)
	require.ErrorIs(t, tasks.ReserveTaskHold(ctx, &h), service.ErrUsageBillingRequestConflict)
}

func TestCustomAPITaskHoldTeamReplacementAndTerminalRefund(t *testing.T) {
	ctx := t.Context()
	db, team, user, key := teamBillingFixture(t)
	tasks := &customAPITaskRepository{db: db}
	runtime := &teamRepository{db: db}
	require.NoError(t, runtime.BeginRequest(ctx, team, user, key, "short-admission"))
	require.NoError(t, runtime.ReserveRequest(ctx, "short-admission", 6))
	h := &service.CustomTaskHold{ID: uuid.NewString(), UserID: user, APIKeyID: key, TeamID: &team, Amount: 6, FundingLeaseID: "short-admission"}
	require.NoError(t, tasks.ReserveTaskHold(ctx, h))
	require.NoError(t, tasks.ReserveTaskHold(ctx, h))
	var leaseCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM team_request_leases WHERE id='short-admission'`).Scan(&leaseCount))
	require.Zero(t, leaseCount)
	other := &service.CustomTaskHold{ID: uuid.NewString(), UserID: user, APIKeyID: key, TeamID: &team, Amount: 5}
	require.ErrorIs(t, tasks.ReserveTaskHold(ctx, other), service.ErrAPIKeyQuotaExhausted)

	task := holdTaskFixture(t, tasks, h, 7)
	for attempt := range 2 {
		changed, err := tasks.Finish(ctx, task.ID, service.CustomTaskFailed, "upstream failed", task.Data, time.Now())
		require.NoError(t, err)
		require.Equal(t, attempt == 0, changed)
	}
	var balance, frozen float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM teams WHERE id=$1`, team).Scan(&balance, &frozen))
	require.Equal(t, 20.0, balance)
	require.Zero(t, frozen)
	requireTaskHoldWallet(t, db, user, 100, 0)
}

func TestCustomAPITaskHoldSubscriptionRefundKeepsReplacementWindow(t *testing.T) {
	ctx := t.Context()
	billing, cmd, usage, client := durableBillingFixture(t)
	db := billing.db
	tasks := &customAPITaskRepository{db: db}
	limit := 5.0
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), SubscriptionType: service.SubscriptionTypeSubscription, DailyLimitUSD: &limit})
	_, err := db.ExecContext(ctx, `UPDATE api_keys SET group_id=$2 WHERE id=$1`, cmd.APIKeyID, group.ID)
	require.NoError(t, err)
	sub := mustCreateSubscription(t, client, &service.UserSubscription{UserID: cmd.UserID, GroupID: group.ID, ExpiresAt: time.Now().Add(30 * 24 * time.Hour)})
	h := &service.CustomTaskHold{ID: uuid.NewString(), UserID: cmd.UserID, APIKeyID: cmd.APIKeyID, GroupID: &group.ID, SubscriptionID: &sub.ID, Amount: 4}
	require.NoError(t, tasks.ReserveTaskHold(ctx, h))
	other := *h
	other.ID, other.Amount = uuid.NewString(), 2
	require.ErrorIs(t, tasks.ReserveTaskHold(ctx, &other), service.ErrDailyLimitExceeded)

	// Simulate a manual reset followed by some unrelated usage. The other
	// two windows retain this task's reservation until the real charge.
	_, err = db.ExecContext(ctx, `UPDATE user_subscriptions SET daily_window_start=now()+interval '1 minute',daily_usage_usd=1 WHERE id=$1`, sub.ID)
	require.NoError(t, err)
	task := holdTaskFixture(t, tasks, h, cmd.AccountID)
	changed, err := tasks.Finish(ctx, task.ID, service.CustomTaskSucceeded, "", task.Data, time.Now())
	require.NoError(t, err)
	require.True(t, changed)
	cmd.RequestID, cmd.SubscriptionID, cmd.CustomTaskHoldID = task.BillingRequestID(), &sub.ID, h.ID
	cmd.BalanceCost, cmd.SubscriptionCost, cmd.APIKeyQuotaCost, cmd.BillingType = 0, 2, 2, service.BillingTypeSubscription
	usage.RequestID, usage.GroupID, usage.SubscriptionID, usage.ActualCost, usage.TotalCost = cmd.RequestID, &group.ID, &sub.ID, 2, 2
	usage.BillingType = service.BillingTypeSubscription
	out, err := billing.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.True(t, out.Settled)
	var daily, weekly, monthly float64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT daily_usage_usd,weekly_usage_usd,monthly_usage_usd FROM user_subscriptions WHERE id=$1`, sub.ID).Scan(&daily, &weekly, &monthly))
	require.Equal(t, 3.0, daily)
	require.Equal(t, 2.0, weekly)
	require.Equal(t, 2.0, monthly)
	requireTaskHoldWallet(t, db, cmd.UserID, 100, 0)
}
