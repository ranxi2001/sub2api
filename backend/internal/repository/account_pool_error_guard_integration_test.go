//go:build integration

package repository

import (
	"context"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/poolguard"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPoolGuardPostgresSharedPauseAndExplicitRecovery(t *testing.T) {
	ctx := context.Background()
	var id int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO accounts(name,platform,type,status,schedulable,credentials,extra) VALUES('pool-guard-fixture','anthropic','apikey','active',true,'{"pool_mode":true,"pool_error_guard":{"enabled":true,"threshold_percent":90,"window_minutes":5,"min_samples":20}}','{}') RETURNING id`).Scan(&id))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM scheduler_outbox WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM account_auto_config_events WHERE account_id=$1`, id)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, id)
	})
	srv := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer func() { _ = rdb.Close() }()
	repo := newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)
	first := newAccountPoolErrorGuard(integrationDB, rdb, "fixture", repo)
	second := newAccountPoolErrorGuard(integrationDB, rdb, "fixture", repo)
	second.collectOnly = true
	for i := 0; i < 19; i++ {
		g := first
		if i%2 == 0 {
			g = second
		}
		done := g.begin(ctx, id)
		require.NotNil(t, done)
		done(poolguard.Outcome{Known: true, Failed: i < 18})
	}
	a, err := repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, a.IsSchedulable(), "19 samples are insufficient")
	staleEditor := *a
	stale, err := first.load(ctx, id)
	require.NoError(t, err)
	done := second.begin(ctx, id)
	require.NotNil(t, done)
	done(poolguard.Outcome{Known: true, Failed: false})
	first.evaluate(ctx) // only the gateway received the threshold-crossing response
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, service.StatusError, a.Status)
	require.False(t, a.IsSchedulable())
	require.True(t, a.Schedulable, "preserve manual scheduling switch")
	require.Contains(t, a.ErrorMessage, "90.00% (18/20)")
	staleEditor.Name = "pool-guard-edited"
	require.NoError(t, repo.Update(ctx, &staleEditor))
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, service.StatusError, a.Status)
	require.True(t, a.Schedulable)
	var events int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM account_auto_config_events WHERE account_id=$1 AND kind='pool_error_rate_paused'`, id).Scan(&events))
	require.Equal(t, 1, events)
	require.NoError(t, repo.ClearError(ctx, id))
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, a.IsSchedulable())
	// Late results on multiple nodes must not undo an explicit recovery.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- first.pause(ctx, id, stale, poolguard.Evidence{Ready: true, Total: 20, Failures: 20})
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.True(t, a.IsSchedulable())
	fresh := newAccountPoolErrorGuard(integrationDB, rdb, "fixture", repo)
	current, err := fresh.load(ctx, id)
	require.NoError(t, err)
	require.NotEqual(t, stale.version, current.version)
	e, err := fresh.store.Snapshot(ctx, id, current.version, 5)
	require.NoError(t, err)
	require.Zero(t, e.Total)
	require.NoError(t, repo.SetSchedulable(ctx, id, false))
	require.NoError(t, repo.ClearError(ctx, id))
	a, err = repo.GetByID(ctx, id)
	require.NoError(t, err)
	require.False(t, a.Schedulable, "clear error cannot reopen a manual pause")
}
