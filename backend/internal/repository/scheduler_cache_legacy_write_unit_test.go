//go:build unit

package repository

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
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

// Advance only the Redis clock after the real MGET has returned its payload.
// No DEL, replacement writer or fabricated Redis reply creates this expiry.
type schedulerCacheExpireAfterMGetHook struct {
	server   *miniredis.Miniredis
	key      string
	once     sync.Once
	observed any
}

func (h *schedulerCacheExpireAfterMGetHook) DialHook(next redis.DialHook) redis.DialHook {
	return next
}

func (h *schedulerCacheExpireAfterMGetHook) expireAfterRead(cmd redis.Cmder) {
	values, ok := cmd.(*redis.SliceCmd)
	if !ok || cmd.Name() != "mget" || cmd.Err() != nil {
		return
	}
	for index, arg := range cmd.Args()[1:] {
		if arg == h.key && index < len(values.Val()) && values.Val()[index] != nil {
			h.once.Do(func() {
				h.observed = values.Val()[index]
				h.server.FastForward(2 * time.Minute)
			})
			return
		}
	}
}

func (h *schedulerCacheExpireAfterMGetHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		if err == nil {
			h.expireAfterRead(cmd)
		}
		return err
	}
}

func (h *schedulerCacheExpireAfterMGetHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		err := next(ctx, cmds)
		if err == nil {
			for _, cmd := range cmds {
				h.expireAfterRead(cmd)
			}
		}
		return err
	}
}

func TestSchedulerCacheUnchangedPayloadExpiryBeforePersistFailsClosed(t *testing.T) {
	for _, method := range []string{"SetAccount", "SetSnapshot"} {
		for _, field := range []string{"full", "meta"} {
			t.Run(method+"/"+field, func(t *testing.T) {
				ctx := context.Background()
				cache, server, recorder := newSchedulerCacheMemoUnit(t, 1)
				account := memoTestAccount(971, "unchanged")
				bucket := memoTestBucket(971)
				memoPublish(t, cache, bucket, account)
				memoRead(t, cache, bucket)
				activeKey := schedulerBucketKey(schedulerActivePrefix, bucket)
				activeBefore := cache.rdb.Get(ctx, activeKey).Val()
				globalBefore := memoRevision(t, cache, schedulerAccountMetaRevisionKey)
				platformBefore := memoRevision(t, cache, memoAnthropicRevisionKey)
				usedAt := time.Now().UTC().Truncate(time.Millisecond)
				require.NoError(t, cache.UpdateLastUsed(ctx, map[int64]time.Time{account.ID: usedAt}))
				lastUsedBefore := cache.rdb.Get(ctx, schedulerLastUsedKey("971")).Val()
				key := schedulerAccountKey("971")
				if field == "meta" {
					key = schedulerAccountMetaKey("971")
				}
				payloadBefore, err := cache.rdb.Get(ctx, key).Result()
				require.NoError(t, err)
				require.NoError(t, cache.rdb.Expire(ctx, key, time.Minute).Err())
				token, err := cache.CaptureBucketWriteToken(ctx, bucket)
				require.NoError(t, err)
				hook := &schedulerCacheExpireAfterMGetHook{server: server, key: key}
				cache.rdb.AddHook(hook)
				recorder.reset()

				if method == "SetAccount" {
					err = cache.SetAccount(ctx, &account)
				} else {
					err = cache.SetSnapshot(ctx, bucket, token, []service.Account{account})
				}
				require.Equal(t, payloadBefore, hook.observed, "actual MGET must observe the equal payload before natural expiry")
				require.ErrorContains(t, err, "scheduler cache payload disappeared during persistence")
				require.ErrorContains(t, err, key)
				require.EqualValues(t, 0, cache.rdb.Exists(ctx, key).Val(), "PERSIST cannot recreate the expired payload")
				require.Equal(t, activeBefore, cache.rdb.Get(ctx, activeKey).Val())
				require.EqualValues(t, 0, cache.rdb.Exists(ctx, schedulerSnapshotKey(bucket, "2")).Val(), "failed persistence must stop before snapshot publication")
				require.Equal(t, platformBefore, memoRevision(t, cache, memoAnthropicRevisionKey))
				require.Equal(t, lastUsedBefore, cache.rdb.Get(ctx, schedulerLastUsedKey("971")).Val())
				require.Equal(t, 0, recorder.countPrefix("set "+schedulerAccountPrefix), "no JSON replacement on the unchanged path")
				require.Equal(t, 0, recorder.countPrefix("getset "+schedulerAccountMetaPrefix))
				require.Eventually(t, func() bool {
					return !cache.globalRevisionWriting.Load() && memoRevisionValue(cache, schedulerAccountMetaRevisionKey) != globalBefore
				}, 2*time.Second, 5*time.Millisecond, "failure must invalidate warm snapshot memos")

				// Both presence checks share the original bounded persistence batch.
				var batchesWithPersist int
				for _, batch := range recorder.pipelineBatches() {
					if strings.Contains(strings.Join(batch, "\n"), "persist ") {
						batchesWithPersist++
						require.Equal(t, []string{
							"persist " + schedulerAccountKey("971"),
							"exists " + schedulerAccountKey("971"),
							"persist " + schedulerAccountMetaKey("971"),
							"exists " + schedulerAccountMetaKey("971"),
						}, batch)
					}
				}
				require.Equal(t, 1, batchesWithPersist, "existence checks add commands, not a round trip")
			})
		}
	}
}
