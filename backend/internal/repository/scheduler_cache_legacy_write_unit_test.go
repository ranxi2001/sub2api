//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSchedulerCacheUnchangedPayloadClearsLegacyTTL(t *testing.T) {
	ctx := context.Background()
	cache, server, _ := newSchedulerCacheMemoUnit(t, 1)
	account := memoTestAccount(961, "unchanged")
	_, err := cache.writeAccountIDs(ctx, []service.Account{account})
	require.NoError(t, err)
	revision := memoRevision(t, cache, memoAnthropicRevisionKey)
	for _, key := range []string{schedulerAccountKey("961"), schedulerAccountMetaKey("961")} {
		require.NoError(t, cache.rdb.Expire(ctx, key, time.Minute).Err())
	}

	_, err = cache.writeAccountIDs(ctx, []service.Account{account})
	require.NoError(t, err)
	for _, key := range []string{schedulerAccountKey("961"), schedulerAccountMetaKey("961")} {
		ttl, err := cache.rdb.PTTL(ctx, key).Result()
		require.NoError(t, err)
		require.Equal(t, -time.Nanosecond, ttl, "legacy expiry must not remove an unchanged scheduler account")
	}
	require.Equal(t, revision, memoRevision(t, cache, memoAnthropicRevisionKey), "TTL repair does not change the payload")
	require.Empty(t, memoRevision(t, cache, schedulerAccountMetaRevisionKey))
	server.FastForward(2 * time.Minute)
	got, err := cache.GetAccount(ctx, account.ID)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, account.Name, got.Name)
}

func TestSchedulerCacheWrongTypeMetadataCannotPublishPartialSnapshot(t *testing.T) {
	ctx := context.Background()
	cache, _, _ := newSchedulerCacheMemoUnit(t, 2)
	bucket := memoTestBucket(962)
	old := memoTestAccount(962, "active")
	memoPublish(t, cache, bucket, old)
	activeKey := schedulerBucketKey(schedulerActivePrefix, bucket)
	active := cache.rdb.Get(ctx, activeKey).Val()
	badKey := schedulerAccountMetaKey("964")
	require.NoError(t, cache.rdb.HSet(ctx, badKey, "corrupt", "metadata").Err())
	token, err := cache.CaptureBucketWriteToken(ctx, bucket)
	require.NoError(t, err)
	err = cache.SetSnapshot(ctx, bucket, token, []service.Account{
		memoTestAccount(963, "missing-metadata"), memoTestAccount(964, "wrong-type"),
	})
	require.ErrorContains(t, err, "WRONGTYPE", "MGET treats both missing and non-string keys as nil")
	require.Equal(t, active, cache.rdb.Get(ctx, activeKey).Val())
	require.Equal(t, "hash", cache.rdb.Type(ctx, badKey).Val())
	require.Eventually(t, func() bool {
		return memoRevisionValue(cache, schedulerAccountMetaRevisionKey) != ""
	}, 2*time.Second, 5*time.Millisecond)
	got := memoRead(t, cache, bucket)
	require.Len(t, got, 1)
	require.Equal(t, old.ID, got[0].ID)
}
