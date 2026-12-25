package repository

import (
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestGatewayCacheRenewedSession(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache, ok := NewGatewayCache(client).(*gatewayCache)
	require.True(t, ok)
	ctx := t.Context()

	got, err := cache.GetRenewedSession(ctx, 7, "1:abc", time.Hour)
	require.NoError(t, err)
	require.Empty(t, got)

	require.NoError(t, cache.SetRenewedSession(ctx, 7, "1:abc", "seed-1", time.Hour))
	for _, key := range mr.Keys() {
		require.False(t, strings.Contains(key, "abc"), "the customer's session must not appear in a key")
	}
	mr.FastForward(50 * time.Minute)
	got, err = cache.GetRenewedSession(ctx, 7, "1:abc", time.Hour)
	require.NoError(t, err)
	require.Equal(t, "seed-1", got)
	mr.FastForward(50 * time.Minute)
	got, err = cache.GetRenewedSession(ctx, 7, "1:abc", time.Hour)
	require.NoError(t, err)
	require.Equal(t, "seed-1", got, "use extends the lifetime")

	for _, other := range []struct {
		account      int64
		conversation string
	}{{8, "1:abc"}, {7, "2:abc"}} {
		got, err = cache.GetRenewedSession(ctx, other.account, other.conversation, time.Hour)
		require.NoError(t, err)
		require.Empty(t, got)
	}
	mr.FastForward(61 * time.Minute)
	got, err = cache.GetRenewedSession(ctx, 7, "1:abc", time.Hour)
	require.NoError(t, err)
	require.Empty(t, got)
}
