//go:build integration

package repository

import (
	"context"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	dbproxy "github.com/Wei-Shaw/sub2api/ent/proxy"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestInitialProxyDailyUsagePreferencePersistenceAndRollover(t *testing.T) {
	ctx := t.Context()
	p1 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "daily-used", Host: "198.51.100.181"})
	// This IP already has a paused account, but must still win while unused today.
	p2 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "daily-unused", Host: "198.51.100.182"})
	alias := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "daily-same-ip", Host: p1.Host, Port: 8081})
	ids := []int64{p1.ID, p2.ID, alias.ID}
	ips := []string{p1.Host, p2.Host}
	bound := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "daily-paused", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, ProxyID: &p2.ID, Schedulable: false})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM accounts WHERE id=$1`, bound.ID)
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM oauth_initial_proxy_reservations WHERE proxy_id=ANY($1)`, pq.Array(ids))
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM oauth_initial_proxy_daily_usage WHERE ip=ANY($1::inet[])`, pq.Array(ips))
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM proxies WHERE id=ANY($1)`, pq.Array(ids))
	})
	_, err := integrationDB.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_daily_usage WHERE ip=ANY($1::inet[])`, pq.Array(ips))
	require.NoError(t, err)
	repo := newProxyRepositoryWithSQL(integrationEntClient, integrationDB)
	first, err := repo.ReserveInitialOAuthProxy(ctx, []int64{p1.ID})
	require.NoError(t, err)
	require.Equal(t, p1.ID, first.ID)
	// Expiration removes the temporary reservation, not its daily usage.
	_, err = integrationDB.ExecContext(ctx, `UPDATE oauth_initial_proxy_reservations SET expires_at=NOW()-INTERVAL '1 minute' WHERE proxy_id=$1`, p1.ID)
	require.NoError(t, err)
	next, err := repo.ReserveInitialOAuthProxy(ctx, ids)
	require.NoError(t, err)
	require.Equal(t, p2.ID, next.ID, "unused IP wins despite more bound accounts; duplicate used IP is excluded")
	proxies, err := integrationEntClient.Proxy.Query().Where(dbproxy.IDIn(ids...)).All(ctx)
	require.NoError(t, err)
	counts, err := repo.initialOAuthDailyCounts(ctx, proxies)
	require.NoError(t, err)
	require.Equal(t, map[int64]int64{p1.ID: 1, p2.ID: 1, alias.ID: 1}, counts)
	// A new repository instance and account deletion cannot reset the count.
	_, err = integrationDB.ExecContext(ctx, `DELETE FROM accounts WHERE id=$1`, bound.ID)
	require.NoError(t, err)
	restarted := newProxyRepositoryWithSQL(integrationEntClient, integrationDB)
	counts, err = restarted.initialOAuthDailyCounts(ctx, proxies)
	require.NoError(t, err)
	require.EqualValues(t, 1, counts[p2.ID])
	// Exhaustion includes aliases of a used IP and does not bump the count.
	_, err = restarted.ReserveInitialOAuthProxy(ctx, ids)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyPoolExhausted)
	// A rolled-back account allocation must not consume yesterday's IP today.
	_, err = integrationDB.ExecContext(ctx, `UPDATE oauth_initial_proxy_daily_usage SET usage_date=(clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date-1 WHERE ip=$1::inet`, p2.Host)
	require.NoError(t, err)
	tx, err := integrationEntClient.Tx(ctx)
	require.NoError(t, err)
	err = allocateInitialStaticProxy(ctx, tx.Client(), &service.Account{InitialProxyIDs: []int64{p2.ID}})
	rollbackErr := tx.Rollback()
	require.NoError(t, err)
	require.NoError(t, rollbackErr)
	counts, err = restarted.initialOAuthDailyCounts(ctx, proxies)
	require.NoError(t, err)
	require.Zero(t, counts[p2.ID])
	_, err = restarted.ReserveInitialOAuthProxy(ctx, []int64{p2.ID})
	require.NoError(t, err)
	// Simulate yesterday without changing process or database session timezones.
	_, err = integrationDB.ExecContext(ctx, `UPDATE oauth_initial_proxy_daily_usage SET usage_date=(clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date-1 WHERE ip=$1::inet`, p1.Host)
	require.NoError(t, err)
	counts, err = restarted.initialOAuthDailyCounts(ctx, proxies)
	require.NoError(t, err)
	require.Zero(t, counts[p1.ID])
	require.Zero(t, counts[alias.ID])
	next, err = restarted.ReserveInitialOAuthProxy(ctx, []int64{p1.ID, p2.ID})
	require.NoError(t, err)
	require.Equal(t, p1.ID, next.ID)
	counts, err = restarted.initialOAuthDailyCounts(ctx, proxies)
	require.NoError(t, err)
	require.EqualValues(t, 1, counts[p1.ID])
}

func TestInitialProxyUnusedRandomChoiceIgnoresExistingBindings(t *testing.T) {
	ctx := t.Context()
	p1 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "daily-random-one", Host: "198.51.100.183"})
	p2 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "daily-random-two", Host: "198.51.100.184"})
	bound := mustCreateAccount(t, integrationEntClient, &service.Account{Name: "daily-random-bound", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, ProxyID: &p1.ID, Schedulable: false})
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM accounts WHERE id=$1`, bound.ID)
		_, _ = integrationDB.ExecContext(context.Background(), `DELETE FROM proxies WHERE id=ANY($1)`, pq.Array([]int64{p1.ID, p2.ID}))
	})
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
	require.Len(t, seen, 2, "all unused IPs participate even when historical bindings differ")
	// Domains and interface-scoped IPv6 cannot break the IP management list.
	repo := newProxyRepositoryWithSQL(integrationEntClient, integrationDB)
	counts, err := repo.initialOAuthDailyCounts(ctx, []*dbent.Proxy{{ID: 999, Host: "proxy.example.test"}, {ID: 1000, Host: "fe80::1%eth0"}})
	require.NoError(t, err)
	require.Empty(t, counts)
}
