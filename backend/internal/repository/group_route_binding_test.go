package repository

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestGroupQualityRedisBindingExpiryAndCompareDelete(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache, ok := NewGatewayCache(client).(service.RouteGroupBindingCache)
	require.True(t, ok)
	ctx := context.Background()
	require.NoError(t, cache.SetRouteGroupBinding(ctx, "synthetic-hash", "2:0.5:1", time.Hour))
	got, err := cache.GetRouteGroupBinding(ctx, "synthetic-hash")
	require.NoError(t, err)
	require.Equal(t, "2:0.5:1", got)
	require.NoError(t, cache.DeleteRouteGroupBinding(ctx, "synthetic-hash", "1:0.5:1"))
	got, err = cache.GetRouteGroupBinding(ctx, "synthetic-hash")
	require.NoError(t, err)
	require.Equal(t, "2:0.5:1", got)
	require.NoError(t, cache.DeleteRouteGroupBinding(ctx, "synthetic-hash", "2:0.5:1"))
	_, err = cache.GetRouteGroupBinding(ctx, "synthetic-hash")
	require.ErrorIs(t, err, redis.Nil)
	require.NoError(t, cache.SetRouteGroupBinding(ctx, "synthetic-hash", "2:0.5:1", time.Hour))
	server.FastForward(time.Hour + time.Second)
	_, err = cache.GetRouteGroupBinding(ctx, "synthetic-hash")
	require.ErrorIs(t, err, redis.Nil)
}
