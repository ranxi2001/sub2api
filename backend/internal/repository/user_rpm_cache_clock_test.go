package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Override only TIME replies. Counter reads and MULTI/EXEC still use Redis.
type userRPMTestClock struct {
	mu        sync.Mutex
	now       time.Time
	next      time.Time
	err       error
	timeCalls int
}

func (h *userRPMTestClock) set(now time.Time, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.now, h.err = now, err
}

func (h *userRPMTestClock) DialHook(next redis.DialHook) redis.DialHook { return next }

func (h *userRPMTestClock) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() != "time" {
			return next(ctx, cmd)
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		h.timeCalls++
		if h.err != nil {
			cmd.SetErr(h.err)
			return h.err
		}
		timeCmd, ok := cmd.(*redis.TimeCmd)
		if !ok {
			return fmt.Errorf("unexpected TIME command type %T", cmd)
		}
		timeCmd.SetVal(h.now)
		if !h.next.IsZero() {
			// The sampled reply can cross a server second/minute in transit.
			h.now, h.next = h.next, time.Time{}
		}
		return nil
	}
}

func (h *userRPMTestClock) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func userRPMAssertClockBuckets(t *testing.T, client *redis.Client) {
	t.Helper()
	ctx := t.Context()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	baseMinute := base.Unix() / 60
	clock := &userRPMTestClock{
		now:  base.Add(time.Minute - time.Microsecond),
		next: base.Add(time.Minute + time.Microsecond),
	}
	client.AddHook(clock)
	// Each cache has independent process-local state, but shares the Redis keys.
	a, b := &userRPMCacheImpl{rdb: client}, &userRPMCacheImpl{rdb: client}
	const userID, groupID int64 = 42, 7
	oldKey := fmt.Sprintf("rpm:u:%d:%d", userID, baseMinute)
	count, err := a.IncrementUserRPM(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	newKey := fmt.Sprintf("rpm:u:%d:%d", userID, baseMinute+1)
	count, err = b.IncrementUserRPM(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	count, err = a.IncrementUserRPM(ctx, userID)
	require.NoError(t, err)
	require.Equal(t, 2, count, "a warm instance must join the other instance's authoritative minute")
	oldCount, err := client.Get(ctx, oldKey).Int()
	require.NoError(t, err)
	require.Equal(t, 1, oldCount, "a sampled old minute is charged once, not reused for later calls")
	newCount, err := client.Get(ctx, newKey).Int()
	require.NoError(t, err)
	require.Equal(t, 2, newCount)

	userCounts := make(map[int64]int)
	userCounts[baseMinute] = 1
	userCounts[baseMinute+1] = 2
	groupCounts := make(map[int64]int)
	for _, elapsed := range []time.Duration{
		time.Minute + time.Second - time.Microsecond,
		time.Minute + time.Second + time.Microsecond,
		2*time.Minute - time.Microsecond,
		2 * time.Minute,
		2*time.Minute + time.Microsecond,
		// Beyond the removed synchronization TTL and arbitrary drift.
		3 * time.Hour,
		// A backwards clock sample must select its own Redis bucket.
		30 * time.Second,
	} {
		now := base.Add(elapsed)
		clock.set(now, nil)
		minute := now.Unix() / 60
		for _, cache := range []*userRPMCacheImpl{a, b} {
			userCounts[minute]++
			count, err := cache.IncrementUserRPM(ctx, userID)
			require.NoError(t, err)
			require.Equal(t, userCounts[minute], count, "user bucket at %s", now)
			groupCounts[minute]++
			count, err = cache.IncrementUserGroupRPM(ctx, userID, groupID)
			require.NoError(t, err)
			require.Equal(t, groupCounts[minute], count, "group bucket at %s", now)
		}
		for _, cache := range []*userRPMCacheImpl{a, b} {
			count, err := cache.GetUserRPM(ctx, userID)
			require.NoError(t, err)
			require.Equal(t, userCounts[minute], count)
			count, err = cache.GetUserGroupRPM(ctx, userID, groupID)
			require.NoError(t, err)
			require.Equal(t, groupCounts[minute], count)
			counts, err := cache.GetUserRPMBatch(ctx, []int64{userID, 43, userID, 0, -1})
			require.NoError(t, err)
			require.Equal(t, map[int64]int{userID: userCounts[minute], 43: 0}, counts)
		}
		for _, bucket := range []struct {
			key   string
			count int
		}{
			{fmt.Sprintf("rpm:u:%d:%d", userID, minute), userCounts[minute]},
			{fmt.Sprintf("rpm:ug:%d:%d:%d", userID, groupID, minute), groupCounts[minute]},
		} {
			count, err := client.Get(ctx, bucket.key).Int()
			require.NoError(t, err)
			require.Equal(t, bucket.count, count, "actual Redis key %s", bucket.key)
			ttl, err := client.PTTL(ctx, bucket.key).Result()
			require.NoError(t, err)
			require.Greater(t, ttl, time.Duration(0))
			require.LessOrEqual(t, ttl, 120*time.Second)
		}
	}
}

func TestUserRPMClockUsesRedisBucketsAcrossInstances(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	userRPMAssertClockBuckets(t, client)
}

func TestUserRPMClockFailureAfterWarmupStaysUnknown(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	now := time.Date(2026, 12, 7, 12, 0, 30, 0, time.UTC)
	clock := &userRPMTestClock{now: now}
	client.AddHook(clock)
	cache := &userRPMCacheImpl{rdb: client}
	ctx := t.Context()
	_, err := cache.IncrementUserRPM(ctx, 42)
	require.NoError(t, err)
	_, err = cache.IncrementUserGroupRPM(ctx, 42, 7)
	require.NoError(t, err)
	failure := errors.New("synthetic Redis TIME failure")
	clock.set(now, failure)
	for _, operation := range []func() (int, error){
		func() (int, error) { return cache.IncrementUserRPM(ctx, 42) },
		func() (int, error) { return cache.IncrementUserGroupRPM(ctx, 42, 7) },
		func() (int, error) { return cache.GetUserRPM(ctx, 42) },
		func() (int, error) { return cache.GetUserGroupRPM(ctx, 42, 7) },
	} {
		count, err := operation()
		require.ErrorIs(t, err, failure)
		require.Zero(t, count)
	}
	counts, err := cache.GetUserRPMBatch(ctx, []int64{42})
	require.ErrorIs(t, err, failure)
	require.Nil(t, counts, "a failed sample must remain unknown rather than measured zero")
	for _, key := range []string{
		fmt.Sprintf("rpm:u:42:%d", now.Unix()/60),
		fmt.Sprintf("rpm:ug:42:7:%d", now.Unix()/60),
	} {
		count, err := client.Get(ctx, key).Int()
		require.NoError(t, err)
		require.Equal(t, 1, count, "TIME failure must not mutate a warmed bucket")
	}
	clock.set(now, nil)
	count, err := cache.IncrementUserRPM(ctx, 42)
	require.NoError(t, err)
	require.Equal(t, 2, count, "recovery must resume from the authoritative counter")
}

func TestUserRPMClockEmptyBatchDoesNotSampleRedis(t *testing.T) {
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:0", MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	clock := &userRPMTestClock{err: errors.New("TIME must not be called for an empty batch")}
	client.AddHook(clock)
	cache := &userRPMCacheImpl{rdb: client}
	counts, err := cache.GetUserRPMBatch(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, counts)
	require.Zero(t, clock.timeCalls)
}
