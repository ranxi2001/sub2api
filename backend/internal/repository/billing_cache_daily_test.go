//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBillingCacheAPIKeyBeijingMidnight(t *testing.T) {
	c, mr := newMiniRedisCache(t)
	defer c.rdb.Close()
	ctx := context.Background()
	const id = 42
	midnight := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	before := midnight.Add(-time.Second)
	legacy := before.Add(-time.Minute).Unix()
	update := func(at time.Time, cost float64) {
		t.Helper()
		require.NoError(t, c.updateAPIKeyRateLimitUsageAt(ctx, id, cost, at))
	}
	check := func(day time.Time, daily, total float64) {
		t.Helper()
		got, err := c.GetAPIKeyRateLimit(ctx, id)
		require.NoError(t, err)
		require.Equal(t, day.Unix(), got.Window1d)
		require.Equal(t, daily, got.Usage1d)
		require.Equal(t, legacy, got.Window5h)
		require.Equal(t, legacy, got.Window7d)
		require.Equal(t, total, got.Usage5h)
		require.Equal(t, total, got.Usage7d)
	}
	update(before, 1)
	require.False(t, mr.Exists(billingRateLimitKey(id)))
	require.NoError(t, c.SetAPIKeyRateLimit(ctx, id, &service.APIKeyRateLimitCacheData{
		Window1d: legacy, Window5h: legacy, Window7d: legacy,
		Usage1d: 8, Usage5h: 8, Usage7d: 8,
	}))
	update(before, 0.5)
	check(midnight.Add(-24*time.Hour), 8.5, 8.5)
	update(midnight, 1)
	check(midnight, 1, 9.5)
	update(midnight.Add(time.Minute), 0.25)
	check(midnight, 1.25, 9.75)
	update(before, 0.25)
	check(midnight, 1.25, 10)
}

func TestBillingCacheAPIKeyDailyFirstCharge(t *testing.T) {
	c, _ := newMiniRedisCache(t)
	defer c.rdb.Close()
	ctx := context.Background()
	midnight := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	for _, start := range []int64{0, midnight.Unix() - 1} {
		require.NoError(t, c.SetAPIKeyRateLimit(ctx, 1, &service.APIKeyRateLimitCacheData{
			Window1d: start, Usage1d: 9,
		}))
		require.NoError(t, c.updateAPIKeyRateLimitUsageAt(ctx, 1, 0.75, midnight.Add(2*time.Hour)))
		got, err := c.GetAPIKeyRateLimit(ctx, 1)
		require.NoError(t, err)
		require.Equal(t, midnight.Unix(), got.Window1d)
		require.Equal(t, 0.75, got.Usage1d)
	}
}
