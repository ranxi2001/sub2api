package repository

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newAccountAntiDistillationTestCache(t *testing.T) (*accountAntiDistillationCache, *miniredis.Miniredis) {
	t.Helper()
	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1_800_000_000, 0))
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache, ok := NewAccountAntiDistillationCache(client).(*accountAntiDistillationCache)
	require.True(t, ok)
	return cache, server
}

func accountProtectionScope(accountID int64) service.AccountAntiDistillationScope {
	return service.AccountAntiDistillationScope{UserID: 7, AccountID: accountID, Model: "requested-model"}
}

func TestAccountAntiDistillationCacheIsolationThresholdAndCoexistence(t *testing.T) {
	cache, server := newAccountAntiDistillationTestCache(t)
	ctx := context.Background()
	scopeA, scopeB := accountProtectionScope(41), accountProtectionScope(42)
	groupCache, ok := NewGroupAntiDistillationCache(cache.rdb).(*groupAntiDistillationCache)
	require.True(t, ok)
	groupScope := service.GroupAntiDistillationScope{UserID: 7, GroupID: 41, Model: "requested-model"}

	t.Run("account scopes and group scope are isolated", func(t *testing.T) {
		for i := 0; i < 19; i++ {
			_, _, err := cache.Observe(ctx, scopeA, fmt.Sprintf("a-%d", i), true, 5*time.Minute, time.Time{})
			require.NoError(t, err)
		}
		for _, scope := range []service.AccountAntiDistillationScope{scopeB} {
			remaining, err := cache.PauseRemaining(ctx, scope)
			require.NoError(t, err)
			require.Zero(t, remaining)
		}
		remaining, err := groupCache.PauseRemaining(ctx, groupScope)
		require.NoError(t, err)
		require.Zero(t, remaining)
	})

	t.Run("eighteen of twenty triggers only account A", func(t *testing.T) {
		triggered, until, err := cache.Observe(ctx, scopeA, "a-19", true, 5*time.Minute, time.Time{})
		require.NoError(t, err)
		require.True(t, triggered)
		require.Equal(t, time.Unix(1_800_000_000, 0).Add(5*time.Minute), until)
		remaining, err := cache.PauseRemaining(ctx, scopeA)
		require.NoError(t, err)
		require.Equal(t, 5*time.Minute, remaining)
		remaining, err = cache.PauseRemaining(ctx, scopeB)
		require.NoError(t, err)
		require.Zero(t, remaining)
		remaining, err = groupCache.PauseRemaining(ctx, groupScope)
		require.NoError(t, err)
		require.Zero(t, remaining)
	})

	t.Run("account pause does not renew or affect group pause", func(t *testing.T) {
		accountKeys := accountAntiDistillationRedisKeys(scopeA)
		firstTTL := server.TTL(accountKeys[2])
		for i := 20; i < 25; i++ {
			triggered, _, err := cache.Observe(ctx, scopeA, fmt.Sprintf("a-%d", i), true, 20*time.Minute, time.Time{})
			require.NoError(t, err)
			require.False(t, triggered)
		}
		require.Equal(t, firstTTL, server.TTL(accountKeys[2]))
		for i := 0; i < 20; i++ {
			_, _, err := groupCache.Observe(ctx, groupScope, fmt.Sprintf("g-%d", i), true, 2*time.Minute, time.Time{})
			require.NoError(t, err)
		}
		accountRemaining, err := cache.PauseRemaining(ctx, scopeA)
		require.NoError(t, err)
		groupRemaining, err := groupCache.PauseRemaining(ctx, groupScope)
		require.NoError(t, err)
		require.Greater(t, accountRemaining, groupRemaining)
	})
}

func TestAccountAntiDistillationCacheRequiresEighteenZeroSamples(t *testing.T) {
	for _, test := range []struct {
		name        string
		zeroSamples int
		wantPause   bool
	}{
		{name: "seventeen does not trigger", zeroSamples: 17, wantPause: false},
		{name: "eighteen triggers", zeroSamples: 18, wantPause: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			cache, _ := newAccountAntiDistillationTestCache(t)
			for i := 0; i < 20; i++ {
				zero := i < test.zeroSamples
				triggered, _, err := cache.Observe(context.Background(), accountProtectionScope(50), fmt.Sprintf("request-%d", i), zero, time.Minute, time.Time{})
				require.NoError(t, err)
				if i < 19 {
					require.False(t, triggered)
				} else {
					require.Equal(t, test.wantPause, triggered)
				}
			}
		})
	}
}
