//go:build integration

package repository

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBalanceSettlementHotWallet(t *testing.T) {
	repo, cmd, usage, _ := durableBillingFixture(t)
	db := repo.db
	ctx := context.Background()
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	cost := 0.10000001
	cmd.BalanceCost, cmd.APIKeyQuotaCost, cmd.QuotedActualCost, usage.ActualCost = cost, 0, &cost, cost
	_, err := db.ExecContext(ctx, `CREATE TABLE wallet_writes (uid bigint);
        CREATE FUNCTION count_wallet_write() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN INSERT INTO wallet_writes VALUES(NEW.id); RETURN NEW; END $$;
        CREATE TRIGGER count_wallet_write AFTER UPDATE OF balance ON users
        FOR EACH ROW EXECUTE FUNCTION count_wallet_write()`)
	require.NoError(t, err)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, "SELECT id FROM users WHERE id=$1 FOR NO KEY UPDATE", cmd.UserID)
	require.NoError(t, err)

	// Requests must finish while another connection still owns the wallet.
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	const requests = 32
	var wg sync.WaitGroup
	errs := make([]error, requests)
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, u := cmd, usage
			c.RequestID = fmt.Sprintf("hot-%d", i)
			u.RequestID = c.RequestID
			got, e := repo.ApplyUsage(writeCtx, &c, &u)
			if e == nil && (!got.Result.BalanceQueued || !got.Result.Applied || got.Result.NewBalance != nil) {
				e = fmt.Errorf("expected a queued debit for request %d", i)
			}
			errs[i] = e
		}()
	}
	wg.Wait()
	for _, e := range errs {
		require.NoError(t, e)
	}
	var pending, quotes, logs, claims int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
        (SELECT count(*) FROM billing_balance_settlements),
        (SELECT count(*) FROM usage_billing_quotes WHERE wallet_debit IS NULL AND debited_user_id IS NULL),
        (SELECT count(*) FROM usage_logs),(SELECT count(*) FROM usage_billing_dedup)`).Scan(&pending, &quotes, &logs, &claims))
	require.Equal(t, []int{requests, requests, requests, requests}, []int{pending, quotes, logs, claims})
	require.NoError(t, tx.Rollback())

	// Backlog age must never switch iteration to synchronous writes or block admission.
	_, err = db.ExecContext(ctx, "UPDATE billing_balance_settlements SET created_at=now()-interval '1 hour'")
	require.NoError(t, err)
	available, err := repo.EffectiveBillingBalance(ctx, cmd.UserID)
	require.NoError(t, err)
	require.InDelta(t, 96.79999968, available, 1e-10)
	cmd.RequestID, usage.RequestID = "hot-0", "hot-0"
	replay, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.False(t, replay.Result.Applied)
	other := &usageBillingRepository{db: db}
	batches := make([]service.BalanceSettlementBatch, 2)
	for i, worker := range []*usageBillingRepository{repo, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			batches[i], errs[i] = worker.FlushBalanceSettlements(ctx)
		}()
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, requests, batches[0].Selected+batches[1].Selected)
	var balance string
	var writes int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance::text,(SELECT count(*) FROM wallet_writes),
        (SELECT count(*) FROM billing_balance_settlements),
        (SELECT count(*) FROM usage_billing_quotes WHERE wallet_debit=0.10000001 AND debited_user_id=$1)
        FROM users WHERE id=$1`, cmd.UserID).Scan(&balance, &writes, &pending, &quotes))
	require.Equal(t, "96.79999968", balance)
	require.Equal(t, 1, writes)
	require.Zero(t, pending)
	require.Equal(t, requests, quotes)
}

func TestBalanceSettlementRollbackAndPoisonIsolation(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, _ := durableBillingFixture(t)
	db := repo.db
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	cmd.QuotedActualCost = &cmd.BalanceCost
	cmd.PlatformQuotaCost, cmd.PlatformQuotaPlatform = 1, "openai"
	// Missing event timestamp fails after the intent and API key increment.
	_, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.ErrorIs(t, err, service.ErrUsageBillingRequestConflict)
	var n int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM billing_balance_settlements").Scan(&n))
	require.Zero(t, n)
	cmd.PlatformUsageAt = usage.CreatedAt
	_, err = db.ExecContext(ctx, `INSERT INTO user_platform_quotas(user_id,platform,daily_limit_usd)
        VALUES($1,'openai',100)`, cmd.UserID)
	require.NoError(t, err)
	for _, id := range []string{"good", "bad", "another"} {
		cmd.RequestID, usage.RequestID = id, id
		got, e := repo.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, e)
		require.True(t, got.Result.BalanceQueued && got.Result.PlatformQuotaApplied)
	}
	_, err = db.ExecContext(ctx, `CREATE FUNCTION fail_proof() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN IF NEW.request_id='bad' THEN RAISE EXCEPTION 'injected'; END IF; RETURN NEW; END $$;
        CREATE TRIGGER fail_proof BEFORE UPDATE ON usage_billing_quotes FOR EACH ROW EXECUTE FUNCTION fail_proof()`)
	require.NoError(t, err)
	batch, err := repo.FlushBalanceSettlements(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, batch.Deferred)
	var balance, quota, platform float64
	FlushBillingKeyQuota(t, db)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT balance,
        (SELECT quota_used FROM api_keys WHERE id=$2),
        (SELECT daily_usage_usd FROM usage_platform_quota_totals),
        (SELECT count(*) FROM billing_balance_settlements WHERE request_id='bad' AND attempts=1 AND available_at>created_at)
        FROM users WHERE id=$1`, cmd.UserID, cmd.APIKeyID).Scan(&balance, &quota, &platform, &n))
	require.Equal(t, []float64{98, 3, 3}, []float64{balance, quota, platform})
	require.Equal(t, 1, n)
	available, err := repo.EffectiveBillingBalance(ctx, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, 97.0, available, "a deferred debit still counts against the wallet")
	_, err = db.ExecContext(ctx, `DROP TRIGGER fail_proof ON usage_billing_quotes;
        UPDATE billing_balance_settlements SET available_at=now()`)
	require.NoError(t, err)
	// Fresh process, enqueue disabled. The pending row must remain collectible.
	fresh := &usageBillingRepository{db: db}
	batch, err = fresh.FlushBalanceSettlements(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, batch.Selected)
	require.Zero(t, batch.Deferred)
	require.NoError(t, db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", cmd.UserID).Scan(&balance))
	require.Equal(t, 97.0, balance)
}

func TestBalanceSettlementWorkerWiringAndCredit(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, _ := durableBillingFixture(t)
	db := repo.db
	cmd.QuotedActualCost = &cmd.BalanceCost
	got, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.False(t, got.Result.BalanceQueued)
	require.Equal(t, 99.0, *got.Result.NewBalance)
	_, err = db.ExecContext(ctx, `INSERT INTO auto_credit_config(user_id,enabled,threshold,amount,cap) VALUES($1,true,99,5,10)`, cmd.UserID)
	require.NoError(t, err)
	fence, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = fence.Rollback() }()
	_, err = fence.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", settlementLock)
	require.NoError(t, err)
	cfg := &config.Config{}
	cfg.Billing.BalanceMergeSettlementEnabled = true
	lanes := service.NewUsageBillingLaneCombiner(repo)
	defer lanes.Stop()
	billing := service.ProvideUsageBillingRepository(lanes)
	cache := &service.BillingCacheService{}
	worker := service.ProvideUsageRecordWorkerPool(cfg, billing, cache, nil, nil)
	defer worker.Stop()
	for _, id := range []string{"one", "two"} {
		cmd.RequestID, usage.RequestID = id, id
		got, err = repo.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, err)
		require.True(t, got.Result.BalanceQueued)
	}
	available, err := cache.GetUserBalance(ctx, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, 97.0, available)
	require.NoError(t, fence.Rollback())
	require.Eventually(t, func() bool {
		var done bool
		e := db.QueryRowContext(ctx, `SELECT balance=102 AND (SELECT count(*) FROM auto_credit_ledger)=1
            AND (SELECT debit_epoch FROM auto_credit_config WHERE user_id=$1)=1
            AND NOT EXISTS(SELECT 1 FROM billing_balance_settlements) FROM users WHERE id=$1`, cmd.UserID).Scan(&done)
		return e == nil && done
	}, 5*time.Second, 50*time.Millisecond)
}

func TestBalanceSettlementDrainAndAdmissionCredit(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, client := durableBillingFixture(t)
	db := repo.db
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	_, err := db.ExecContext(ctx, `INSERT INTO auto_credit_config(user_id,enabled,threshold,amount,cap) VALUES($1,true,1,5,5)`, cmd.UserID)
	require.NoError(t, err)
	cmd.BalanceCost, cmd.APIKeyQuotaCost, usage.ActualCost = 101, 0, 101
	cmd.QuotedActualCost = &cmd.BalanceCost
	got, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.True(t, got.Result.BalanceQueued)
	fence, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = fence.Rollback() }()
	_, err = fence.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", settlementLock)
	require.NoError(t, err)

	// Simulate a restart that inadvertently removed this wallet from the list.
	fresh := &usageBillingRepository{db: db}
	cfg := &config.Config{}
	users := NewUserRepository(client, db)
	cache := service.NewBillingCacheService(nil, users, nil, nil, nil, nil, cfg, nil)
	defer cache.Stop()
	keys := &service.APIKeyService{}
	keys.SetAutoCredit(NewAutoCreditRepository(db), cache)
	worker := service.ProvideUsageRecordWorkerPool(cfg, fresh, cache, nil, nil)
	worker.Stop() // deterministic: admission must perform the urgent batch
	require.False(t, fresh.balanceMergeEnabled(cmd.UserID))
	available, err := cache.GetUserBalance(ctx, cmd.UserID)
	require.NoError(t, err)
	require.Equal(t, -1.0, available)
	require.NoError(t, fence.Rollback())
	user, err := users.GetByID(ctx, cmd.UserID)
	require.NoError(t, err)
	key := &service.APIKey{ID: cmd.APIKeyID, UserID: cmd.UserID}
	for range 2 {
		require.NoError(t, cache.CheckBillingEligibility(ctx, user, key, nil, nil, ""))
		available, err = cache.GetUserBalance(ctx, cmd.UserID)
		require.NoError(t, err)
		require.Equal(t, 4.0, available, "the pending receivable is already part of the credited wallet")
	}
	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM auto_credit_ledger WHERE status='pending'").Scan(&count))
	require.Equal(t, 1, count)
}

func TestBalanceSettlementBoundedAdmission(t *testing.T) {
	ctx := context.Background()
	repo, cmd, usage, _ := durableBillingFixture(t)
	db := repo.db
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	cmd.BalanceCost, cmd.APIKeyQuotaCost, usage.ActualCost = 0.01, 0, 0.01
	cmd.QuotedActualCost = &cmd.BalanceCost
	const events = 257
	for i := range events {
		cmd.RequestID = fmt.Sprintf("pending-%d", i)
		usage.RequestID = cmd.RequestID
		got, err := repo.ApplyUsage(ctx, &cmd, &usage)
		require.NoError(t, err)
		require.True(t, got.Result.BalanceQueued)
	}
	for want := events; ; want = max(0, want-service.BalanceSettlementBatchSize) {
		var rows, total int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*),sum(event_count) FROM billing_balance_pending WHERE user_id=$1`, cmd.UserID).Scan(&rows, &total))
		require.LessOrEqual(t, rows, 128)
		require.Equal(t, want, total)
		available, err := repo.EffectiveBillingBalance(ctx, cmd.UserID)
		require.NoError(t, err)
		require.InDelta(t, 97.43, available, 1e-9)
		batch, err := repo.FlushBalanceSettlements(ctx)
		require.NoError(t, err)
		require.Equal(t, min(want, service.BalanceSettlementBatchSize), batch.Selected)
		if want == 0 {
			break
		}
		require.Zero(t, batch.Deferred)
	}
}

func TestBalanceSettlementDisabledWorkerColdStartRecovery(t *testing.T) {
	repo, cmd, usage, _ := durableBillingFixture(t)
	db := repo.db
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Simulate the previous process committing a debit while the canary was on.
	repo.EnableBalanceMerge(service.BalanceMergeScope{Users: map[int64]bool{cmd.UserID: true}})
	cmd.APIKeyQuotaCost = 0
	cmd.QuotedActualCost = &cmd.BalanceCost
	usage.ActualCost = cmd.BalanceCost
	queued, err := repo.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.True(t, queued.Result.Applied)
	require.True(t, queued.Result.BalanceQueued)

	var initialEvents, initialPending int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
	    (SELECT count(*) FROM billing_balance_settlements WHERE request_id=$2 AND api_key_id=$3),
	    (SELECT COALESCE(sum(event_count),0) FROM billing_balance_pending WHERE user_id=$1)`,
		cmd.UserID, cmd.RequestID, cmd.APIKeyID).Scan(&initialEvents, &initialPending))
	require.Equal(t, 1, initialEvents)
	require.Equal(t, 1, initialPending)

	// A fresh process has the global switch off and no allowlist. Exercise the
	// production billing wrapper and worker pool; no direct flush or admission
	// assist participates in recovery.
	cfg := &config.Config{}
	fresh := &usageBillingRepository{db: db}
	lanes := service.NewUsageBillingLaneCombiner(fresh)
	defer lanes.Stop()
	billing := service.ProvideUsageBillingRepository(lanes)
	worker := service.ProvideUsageRecordWorkerPool(cfg, billing, &service.BillingCacheService{}, nil, nil)
	defer worker.Stop()
	require.False(t, fresh.balanceMergeEnabled(cmd.UserID), "disabled cold start must not enqueue new events")

	var balance string
	var events, pending, receipts, claims int
	require.Eventually(t, func() bool {
		err = db.QueryRowContext(ctx, `SELECT
	        (SELECT balance::text FROM users WHERE id=$1),
	        (SELECT count(*) FROM billing_balance_settlements WHERE request_id=$2 AND api_key_id=$3),
	        (SELECT COALESCE(sum(event_count),0) FROM billing_balance_pending WHERE user_id=$1),
	        (SELECT count(*) FROM usage_billing_quotes WHERE request_id=$2 AND api_key_id=$3
	            AND debited_user_id=$1 AND wallet_debit=$4::numeric),
	        (SELECT count(*) FROM usage_billing_dedup WHERE request_id=$2 AND api_key_id=$3)`,
			cmd.UserID, cmd.RequestID, cmd.APIKeyID, cmd.BalanceCost).Scan(&balance, &events, &pending, &receipts, &claims)
		return err == nil && balance == "99.00000000" && events == 0 && pending == 0 && receipts == 1 && claims == 1
	}, 8*time.Second, 25*time.Millisecond)
	require.NoError(t, err)
	require.Equal(t, "99.00000000", balance)
	require.Zero(t, events)
	require.Zero(t, pending)
	require.Equal(t, 1, receipts)
	require.Equal(t, 1, claims)

	// Replaying the original request after collection must not enqueue or debit it again.
	replay, err := fresh.ApplyUsage(ctx, &cmd, &usage)
	require.NoError(t, err)
	require.False(t, replay.Result.Applied)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT
	    (SELECT balance::text FROM users WHERE id=$1),
	    (SELECT count(*) FROM billing_balance_settlements WHERE request_id=$2 AND api_key_id=$3),
	    (SELECT COALESCE(sum(event_count),0) FROM billing_balance_pending WHERE user_id=$1),
	    (SELECT count(*) FROM usage_billing_quotes WHERE request_id=$2 AND api_key_id=$3
	        AND debited_user_id=$1 AND wallet_debit=$4::numeric)`,
		cmd.UserID, cmd.RequestID, cmd.APIKeyID, cmd.BalanceCost).Scan(&balance, &events, &pending, &receipts))
	require.Equal(t, "99.00000000", balance)
	require.Zero(t, events)
	require.Zero(t, pending)
	require.Equal(t, 1, receipts)
}
