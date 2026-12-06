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

func TestOAuthPreauthReservationsNeverReuseAcrossInstances(t *testing.T) {
	ctx := t.Context()
	p1 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "preauth-static-one", Host: "203.0.113.31"})
	p2 := mustCreateProxy(t, integrationEntClient, &service.Proxy{Name: "preauth-static-two", Host: "203.0.113.32"})
	ids := []int64{p1.ID, p2.ID}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_reservations WHERE proxy_id=ANY($1)`, pq.Array(ids))
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM oauth_initial_proxy_daily_usage WHERE ip=ANY($1::inet[])`, pq.Array([]string{p1.Host, p2.Host}))
		_, _ = integrationDB.ExecContext(ctx, `DELETE FROM proxies WHERE id=ANY($1)`, pq.Array(ids))
	})
	results := make(chan *service.Proxy, 20)
	failures := make(chan error, 20)
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			repo := newProxyRepositoryWithSQL(integrationEntClient, integrationDB)
			p, err := repo.ReserveInitialOAuthProxy(ctx, ids)
			results <- p
			failures <- err
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	succeeded, exhausted := 0, 0
	for err := range failures {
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
	for p := range results {
		if p != nil {
			counts[p.ID]++
		}
	}
	require.Equal(t, 1, counts[p1.ID])
	require.Equal(t, 1, counts[p2.ID])
	// The calling authentication handler sees an already committed reservation.
	var n int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM oauth_initial_proxy_reservations WHERE proxy_id=ANY($1) AND expires_at>NOW()`, pq.Array(ids)).Scan(&n))
	require.Equal(t, 2, n)
	var uses int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT SUM(usage_count) FROM oauth_initial_proxy_daily_usage WHERE ip=ANY($1::inet[]) AND usage_date=(clock_timestamp() AT TIME ZONE 'Asia/Shanghai')::date`, pq.Array([]string{p1.Host, p2.Host})).Scan(&uses))
	require.Equal(t, 2, uses, "concurrent reservations must never reuse a daily IP")
	// Expired reservations neither concentrate future auth traffic nor persist
	// credentials. Daily use survives their expiration.
	_, err := integrationDB.ExecContext(ctx, `UPDATE oauth_initial_proxy_reservations SET expires_at=NOW()-INTERVAL '1 minute' WHERE proxy_id=$1`, p1.ID)
	require.NoError(t, err)
	repo := newProxyRepositoryWithSQL(integrationEntClient, integrationDB)
	next, err := repo.ReserveInitialOAuthProxy(ctx, ids)
	require.ErrorIs(t, err, service.ErrOAuthInitialProxyPoolExhausted)
	require.Nil(t, next)
	_, err = integrationDB.ExecContext(ctx, `UPDATE proxies SET status='inactive' WHERE id=ANY($1)`, pq.Array(ids))
	require.NoError(t, err)
	_, err = repo.ReserveInitialOAuthProxy(ctx, ids)
	require.Error(t, err)
}
