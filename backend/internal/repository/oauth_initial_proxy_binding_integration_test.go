//go:build integration

package repository

import (
	"context"
	"sync"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestOAuthReauthBindingIsDurableUniqueAndIdempotent(t *testing.T) {
	ctx := t.Context()
	p := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "reauth-binding", Host: "198.51.100.201"})
	a := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "local-bind-before-auth", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Schedulable: false})
	b := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "daily-exhaustion", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Schedulable: false})
	t.Cleanup(func() {
		ctx := context.Background()
		ids := pq.Array([]int64{a.ID, b.ID})
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM scheduler_outbox WHERE account_id=ANY($1)`, ids)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=ANY($1)`, ids)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_daily_usage WHERE ip=$1::inet`, p.Host)
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM proxies WHERE id=$1`, p.ID)
	})
	// The shared fixture defaults accounts to schedulable=true. Explicitly
	// establish a paused account before checking that binding preserves it.
	_, err := integrationDB.ExecContext(ctx, `UPDATE accounts SET schedulable=false WHERE id=$1`, a.ID)
	require.NoError(t, err)
	var wg sync.WaitGroup
	errors := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := newAccountRepositoryWithSQL(integrationEntClient, integrationDB, nil)
			_, err := r.BindInitialOAuthProxy(ctx, a.ID, []int64{p.ID})
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	r := newAccountRepositoryWithSQL(integrationEntClient, integrationDB, nil)
	got, err := r.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, p.ID, *got.ProxyID)
	require.True(t, got.RequireInitialProxy())
	require.False(t, got.Schedulable)
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT usage_count FROM oauth_initial_proxy_daily_usage WHERE ip=$1::inet`, p.Host).Scan(&count))
	require.Equal(t, 1, count)
	_, err = r.BindInitialOAuthProxy(ctx, b.ID, []int64{p.ID})
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyPoolExhausted)
	got, err = r.GetByID(ctx, b.ID)
	require.NoError(t, err)
	require.Nil(t, got.ProxyID)
	require.False(t, got.RequireInitialProxy())
}
