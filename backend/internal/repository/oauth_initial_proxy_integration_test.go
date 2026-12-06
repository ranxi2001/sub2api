//go:build integration

package repository

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestInitialProxyConcurrentAllocationAndAtomicPublication(t *testing.T) {
	ctx := t.Context()
	p1 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "static-one", Host: "203.0.113.10"})
	p2 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "static-two", Host: "203.0.113.11"})
	pool := []int64{p1.ID, p2.ID}
	defer func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_daily_usage WHERE ip=ANY($1::inet[])`, pq.Array([]string{p1.Host, p2.Host}))
		for _, id := range pool {
			_, _ = integrationDB.ExecContext(ctx, "DELETE FROM proxies WHERE id=$1", id)
		}
	}()
	accounts := make([]*service.Account, 20)
	errs := make(chan error, len(accounts))
	var wg sync.WaitGroup
	for i := range accounts {
		a := &service.Account{Name: fmt.Sprintf("static-allocation-%d-%d", time.Now().UnixNano(), i), Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true, Concurrency: 1, InitialProxyIDs: pool}
		accounts[i] = a
		wg.Add(1)
		go func() {
			defer wg.Done()
			repo := newAccountRepositoryWithSQL(integrationEntClient, integrationDB, nil)
			errs <- repo.Create(ctx, a)
		}()
	}
	wg.Wait()
	close(errs)
	defer func() {
		for _, a := range accounts {
			if a.ID > 0 {
				_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
				_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", a.ID)
			}
		}
	}()
	succeeded, exhausted := 0, 0
	for err := range errs {
		if err == nil {
			succeeded++
		} else {
			require.ErrorIs(t, err, service.ErrOAuthInitialProxyPoolExhausted)
			exhausted++
		}
	}
	require.Equal(t, 2, succeeded)
	require.Equal(t, 18, exhausted)
	counts := map[int64]int{}
	repo := newAccountRepositoryWithSQL(integrationEntClient, integrationDB, nil)
	for _, a := range accounts {
		if a.ID == 0 {
			continue
		}
		stored, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		require.NotNil(t, stored.ProxyID)
		require.True(t, stored.Schedulable)
		require.Equal(t, true, stored.Extra[service.OAuthInitialProxyRequiredExtraKey])
		counts[*stored.ProxyID]++
		var outbox int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM scheduler_outbox WHERE account_id=$1", a.ID).Scan(&outbox))
		require.Positive(t, outbox)
	}
	require.Equal(t, 1, counts[p1.ID])
	require.Equal(t, 1, counts[p2.ID])
	// Existing bound rows, including paused accounts, count towards load.
	var paused *service.Account
	for _, a := range accounts {
		if a.ID > 0 {
			paused = a
			break
		}
	}
	require.NotNil(t, paused)
	_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET schedulable=false WHERE id=$1", paused.ID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE proxies SET status='inactive' WHERE id=ANY($1)", pq.Array(pool))
	require.NoError(t, err)
	failed := &service.Account{Name: "must-not-publish", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true, Concurrency: 1, InitialProxyIDs: pool}
	require.Error(t, repo.Create(ctx, failed))
	require.Zero(t, failed.ID)
	var n int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COUNT(*) FROM accounts WHERE name='must-not-publish'").Scan(&n))
	require.Zero(t, n)
}

func TestInitialProxyMinimumAndRandomTies(t *testing.T) {
	ctx := t.Context()
	p1 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "minimum-one", Host: "203.0.113.21"})
	p2 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "minimum-two", Host: "203.0.113.22"})
	defer func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM proxies WHERE id=ANY($1)", pq.Array([]int64{p1.ID, p2.ID}))
	}()
	// Roll back each selection to keep both binding counts equal. Random tie
	// breaking must be able to reach both members, independent of row/ID order.
	seen := map[int64]bool{}
	for range 32 {
		tx, err := integrationEntClient.Tx(ctx)
		require.NoError(t, err)
		a := &service.Account{InitialProxyIDs: []int64{p1.ID, p2.ID}}
		err = allocateInitialStaticProxy(ctx, tx.Client(), a)
		rollbackErr := tx.Rollback()
		require.NoError(t, err)
		require.NoError(t, rollbackErr)
		seen[*a.ProxyID] = true
	}
	require.Len(t, seen, 2)
	bound := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "paused-still-bound", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, ProxyID: &p1.ID, Schedulable: false})
	defer func() { _, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", bound.ID) }()
	// Once both IPs have been used today, no fallback to an already used IP.
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO oauth_initial_proxy_daily_usage(ip,usage_date,usage_count)
 VALUES ($1::inet,(clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date,1),($2::inet,(clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date,1)
 ON CONFLICT(ip) DO UPDATE SET usage_date=EXCLUDED.usage_date,usage_count=1`, p1.Host, p2.Host)
	require.NoError(t, err)
	defer func() {
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_daily_usage WHERE ip=ANY($1::inet[])`, pq.Array([]string{p1.Host, p2.Host}))
	}()
	tx, err := integrationEntClient.Tx(ctx)
	require.NoError(t, err)
	a := &service.Account{InitialProxyIDs: []int64{p1.ID, p2.ID}, ProxyID: &p1.ID}
	err = allocateInitialStaticProxy(ctx, tx.Client(), a)
	rollbackErr := tx.Rollback()
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyPoolExhausted)
	require.NoError(t, rollbackErr)
	require.Equal(t, p1.ID, *a.ProxyID, "failure must not allocate or replace the imported proxy")
}
