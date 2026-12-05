//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestInitialProxyDatabaseFence(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	p := mustCreateProxy(t, tx.Client(), &service.Proxy{Name: "required-proxy-fixture", Protocol: "http", Host: "192.0.2.41", Port: 8080, Status: service.StatusActive, FallbackMode: service.FallbackModeNone})
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	a := &service.Account{Name: "required-oauth-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, Schedulable: true, Concurrency: 1, ProxyID: &p.ID, Extra: map[string]any{service.OAuthInitialProxyRequiredExtraKey: true}}
	require.NoError(t, repo.Create(ctx, a))
	assertRejected := func(query string, args ...any) {
		t.Helper()
		_, err := tx.ExecContext(ctx, "SAVEPOINT proxy_guard")
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, query, args...)
		require.Error(t, err)
		_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT proxy_guard")
		require.NoError(t, err)
	}
	assertRejected("UPDATE accounts SET proxy_id=NULL WHERE id=$1", a.ID)
	assertRejected("UPDATE proxies SET fallback_mode='direct' WHERE id=$1", p.ID)
	assertRejected("UPDATE proxies SET host='127.0.0.1' WHERE id=$1", p.ID)
	_, err := tx.ExecContext(ctx, "UPDATE accounts SET extra='{}'::jsonb WHERE id=$1", a.ID)
	require.NoError(t, err)
	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, got.RequireInitialProxy(), "ordinary replacement cannot erase requirement")
	_, err = tx.ExecContext(ctx, "UPDATE proxies SET status='disabled' WHERE id=$1", p.ID)
	require.NoError(t, err)
	got, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Error(t, got.ValidateInitialProxy())
	_, _, err = proxyurl.Parse(got.Proxy.URL())
	require.Error(t, err)
	_, err = tx.ExecContext(ctx, "UPDATE accounts SET schedulable=false WHERE id=$1", a.ID)
	require.NoError(t, err)
	assertRejected("UPDATE accounts SET schedulable=true WHERE id=$1", a.ID)
	// Soft deletion leaves the durable requirement and blocks the route as well.
	_, err = tx.ExecContext(ctx, "UPDATE proxies SET deleted_at=NOW() WHERE id=$1", p.ID)
	require.NoError(t, err)
	got, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, got.Proxy)
	require.Error(t, got.ValidateInitialProxy())
	_, _, err = proxyurl.Parse(got.Proxy.URL())
	require.Error(t, err)
}
