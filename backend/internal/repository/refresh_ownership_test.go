//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestRefreshLockExpiredOwnerCannotReleaseSuccessor(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	first := NewGeminiTokenCache(client)
	second := NewGeminiTokenCache(client)
	ctx := context.Background()
	acquired, err := first.AcquireRefreshLock(ctx, "fixture", time.Second)
	require.NoError(t, err)
	require.True(t, acquired)
	server.FastForward(2 * time.Second)
	// The first caller has not released: an in-process acquisition must not replace its owner.
	acquired, err = first.AcquireRefreshLock(ctx, "fixture", time.Minute)
	require.NoError(t, err)
	require.False(t, acquired)
	acquired, err = second.AcquireRefreshLock(ctx, "fixture", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired)
	successor, err := client.Get(ctx, oauthRefreshLockKeyPrefix+"fixture").Result()
	require.NoError(t, err)
	require.NoError(t, first.ReleaseRefreshLock(ctx, "fixture"))
	current, err := client.Get(ctx, oauthRefreshLockKeyPrefix+"fixture").Result()
	require.NoError(t, err)
	require.Equal(t, successor, current)
	require.NoError(t, second.ReleaseRefreshLock(ctx, "fixture"))
	acquired, err = first.AcquireRefreshLock(ctx, "fixture", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired)
	require.NoError(t, first.ReleaseRefreshLock(ctx, "fixture"))
}

func TestRefreshCooldownCachePreservesConcurrentReplacement(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	cache := &tempUnschedCache{rdb: client}
	ctx := context.Background()
	old := &service.TempUnschedState{UntilUnix: time.Now().Add(time.Hour).Unix(), StatusCode: 401}
	require.NoError(t, cache.SetTempUnsched(ctx, 7, old))
	snapshot, err := cache.GetTempUnsched(ctx, 7)
	require.NoError(t, err)
	newer := &service.TempUnschedState{UntilUnix: old.UntilUnix + 60, StatusCode: 429, ErrorMessage: "oauth quota exhausted"}
	require.NoError(t, cache.SetTempUnsched(ctx, 7, newer))
	require.NoError(t, cache.DeleteTempUnschedIfMatch(ctx, 7, snapshot))
	got, err := cache.GetTempUnsched(ctx, 7)
	require.NoError(t, err)
	require.Equal(t, newer, got)
	require.NoError(t, cache.DeleteTempUnschedIfMatch(ctx, 7, newer))
	got, err = cache.GetTempUnsched(ctx, 7)
	require.NoError(t, err)
	require.Nil(t, got)
}
