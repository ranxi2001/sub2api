//go:build integration

package repository

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Migration(t *testing.T) {
	ctx := t.Context()
	tx := testEntTx(t)
	repo := newProxyRepositoryWithSQL(tx.Client(), tx)
	sql, err := migrations.FS.ReadFile("445_native_ipv6_egress.sql")
	require.NoError(t, err)
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := tx.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	reject := func(query string, args ...any) {
		t.Helper()
		exec("SAVEPOINT ipv6_guard")
		_, err := tx.ExecContext(ctx, query, args...)
		require.Error(t, err, query)
		exec("ROLLBACK TO SAVEPOINT ipv6_guard")
		exec("RELEASE SAVEPOINT ipv6_guard")
	}
	exec(string(sql))
	exec(string(sql))
	p, err := tx.Client().Proxy.Create().SetName("native").SetProtocol("ipv6").SetHost("2001:db8::1").SetPort(0).Save(ctx)
	require.NoError(t, err)
	ordinary := mustCreateProxy(t, tx.Client(), &service.Proxy{Name: "ordinary", Protocol: "http", Host: "2001:db8::2", Port: 8080})
	accounts := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	root := &service.Account{Name: "root", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive, ProxyID: &p.ID}
	require.NoError(t, accounts.Create(ctx, root))
	shadow := &service.Account{Name: "shadow", Platform: root.Platform, Type: root.Type, Status: service.StatusActive,
		ProxyID: &p.ID, ParentAccountID: &root.ID, QuotaDimension: service.QuotaDimensionSpark}
	require.NoError(t, accounts.Create(ctx, shadow))
	other := &service.Account{Name: "other", Platform: root.Platform, Type: root.Type, Status: service.StatusActive, ProxyID: &ordinary.ID}
	require.NoError(t, accounts.Create(ctx, other))
	reject("UPDATE accounts SET proxy_id=$1 WHERE id=$2", p.ID, other.ID)
	reject("UPDATE accounts SET parent_account_id=$1 WHERE id=$2", other.ID, shadow.ID)
	reject("UPDATE proxies SET deleted_at=NOW() WHERE id=$1", p.ID)
	reject("DELETE FROM proxies WHERE id=$1", p.ID)
	reject("UPDATE proxies SET host='2001:db8::3' WHERE id=$1", p.ID)
	reject("UPDATE proxies SET port=80 WHERE id=$1", p.ID)
	reject("UPDATE proxies SET protocol='http' WHERE id=$1", p.ID)
	reject("UPDATE proxies SET fallback_mode='direct' WHERE id=$1", p.ID)
	reject("UPDATE proxies SET backup_proxy_id=$1 WHERE id=$2", p.ID, ordinary.ID)
	reject("UPDATE proxies SET protocol='ipv6', port=0 WHERE id=$1", ordinary.ID)
	exec("UPDATE proxies SET name='renamed',status='disabled' WHERE id=$1", p.ID)
	exec("UPDATE accounts SET priority=42 WHERE id=$1", root.ID)
	exec("UPDATE accounts SET proxy_id=$1 WHERE id=$2", ordinary.ID, root.ID)
	got, err := accounts.GetByID(ctx, shadow.ID)
	require.NoError(t, err)
	require.Equal(t, &ordinary.ID, got.ProxyID)
	exec("UPDATE proxies SET host='2001:db8::4',port=3128 WHERE id=$1", ordinary.ID)
	exec("UPDATE proxies SET status='active' WHERE id=$1", p.ID)
	require.NoError(t, repo.Delete(ctx, p.ID))
	items, err := repo.ListNativeIPv6Addresses(ctx)
	require.NoError(t, err)
	require.Contains(t, items, service.NativeIPv6Address{Host: p.Host, Deleted: true})
	reject("UPDATE proxies SET deleted_at=NULL WHERE id=$1", p.ID)
	reject("UPDATE accounts SET proxy_id=$1 WHERE id=$2", p.ID, root.ID)
	reject("INSERT INTO proxies(name, protocol, host, port) VALUES ('reuse','ipv6',$1,0)", p.Host)
	reject("INSERT INTO proxies(name, protocol, host, port) VALUES ('alias','ipv6','2001:0db8::1',0)")
}

func TestNativeIPv6ConcurrentAllocationAndBinding(t *testing.T) {
	// Distinct connections must observe committed claims; a shared testEntTx
	// would serialize the goroutines on a single connection.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	repo := newProxyRepositoryWithSQL(testEntClient(t), integrationDB)
	accounts := newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)
	const count = 4
	var exits [count]*service.Proxy
	var created [count]*service.Account
	var results [count]error
	defer func() {
		for _, a := range created {
			if a != nil && a.ID > 0 {
				_, _ = integrationDB.ExecContext(t.Context(), "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
				_, _ = integrationDB.ExecContext(t.Context(), "DELETE FROM accounts WHERE id=$1", a.ID)
			}
		}
		for _, p := range exits {
			if p != nil {
				_, _ = integrationDB.ExecContext(t.Context(), "DELETE FROM proxies WHERE id=$1", p.ID)
			}
		}
	}()
	race := func(run func(int)) {
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range count {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				run(i)
			}()
		}
		close(start)
		wg.Wait()
	}
	choose := func(_ context.Context, issued []service.NativeIPv6Address) (string, error) {
		used := make(map[string]bool, len(issued))
		for _, item := range issued {
			used[item.Host] = true
		}
		candidate := netip.MustParseAddr("2001:db8:445::1")
		for used[candidate.String()] {
			candidate = candidate.Next()
		}
		return candidate.String(), nil
	}
	race(func(i int) { exits[i], results[i] = repo.CreateNativeIPv6Proxy(ctx, choose) })
	unique := map[string]bool{}
	for i, p := range exits {
		require.NoError(t, results[i])
		require.Equal(t, 0, p.Port)
		require.True(t, p.IsNativeIPv6())
		unique[p.Host] = true
	}
	require.Len(t, unique, count)
	race(func(i int) {
		a := &service.Account{Name: fmt.Sprintf("native-%d", i), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, ProxyID: &exits[0].ID}
		created[i] = a
		results[i] = accounts.CreateWithAccountGroups(ctx, a, nil)
	})
	successes := 0
	for _, err := range results {
		if err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, service.ErrNativeIPv6Assigned)
		}
	}
	require.Equal(t, 1, successes)
	owners, err := repo.CountAccountsByProxyID(ctx, exits[0].ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, owners)
	_, err = repo.CreateNativeIPv6Proxy(ctx, func(context.Context, []service.NativeIPv6Address) (string, error) {
		return "", errors.New("interface error")
	})
	require.ErrorContains(t, err, "interface error")
}
