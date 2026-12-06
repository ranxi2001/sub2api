//go:build unit

package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func waitUserDisplay(t *testing.T, c *UserDisplayCache) {
	t.Helper()
	require.Eventually(t, func() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.active == 0 }, time.Second, time.Millisecond)
}
func TestUserDisplayCacheColdReadNeverWaitsAndCoalesces(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{}, 2)
	var calls atomic.Int32
	reader := func(ctx context.Context, ids []int64) (map[int64]int, error) {
		calls.Add(1)
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return map[int64]int{42: 0}, nil
	}
	c := NewUserDisplayCache(reader, reader)
	require.Nil(t, c.Read([]int64{42}, false)[42].Concurrency.Value)
	require.Zero(t, calls.Load())
	first := c.Read([]int64{42, 42}, true)[42]
	require.True(t, first.Refreshing)
	require.Nil(t, first.Concurrency.Value)
	<-started
	<-started
	for range 20 {
		require.True(t, c.Read([]int64{42}, true)[42].Refreshing)
	}
	require.EqualValues(t, 2, calls.Load())
}
func TestUserDisplayCacheStaleFailureExpiryAndIndependentMetrics(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 6, 0, 0, 10, 0, time.UTC).UnixNano())
	var failed atomic.Bool
	reader := func(context.Context, []int64) (map[int64]int, error) {
		if failed.Load() {
			return nil, errors.New("unavailable")
		}
		return map[int64]int{42: 0}, nil
	}
	rpm := func(context.Context, []int64) (map[int64]int, error) { return map[int64]int{42: 7}, nil }
	c := NewUserDisplayCache(reader, rpm)
	c.now = func() time.Time { return time.Unix(0, clock.Load()) }
	c.Read([]int64{42}, true)
	waitUserDisplay(t, c)
	fresh := c.Read([]int64{42}, false)[42]
	require.Equal(t, 0, *fresh.Concurrency.Value)
	require.False(t, fresh.Concurrency.Stale)
	*fresh.Concurrency.Value = 999
	require.Equal(t, 0, *c.Read([]int64{42}, false)[42].Concurrency.Value)
	failed.Store(true)
	clock.Add(int64(16 * time.Second))
	stale := c.Read([]int64{42}, true)[42]
	require.True(t, stale.Concurrency.Stale)
	waitUserDisplay(t, c)
	updated := c.Read([]int64{42}, false)[42]
	require.Equal(t, stale.Concurrency.SampledAt, updated.Concurrency.SampledAt)
	require.True(t, updated.RPM.SampledAt.After(*stale.RPM.SampledAt))
	clock.Add(int64(45 * time.Second))
	expired := c.Read([]int64{42}, false)[42]
	require.Nil(t, expired.Concurrency.Value)
	require.NotNil(t, expired.RPM.Value)
	require.True(t, expired.RPM.Stale)
}
func TestUserDisplayCacheBoundsWorkAndMemory(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	reader := func(ctx context.Context, ids []int64) (map[int64]int, error) {
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return nil, ctx.Err()
	}
	c := NewUserDisplayCache(reader, nil)
	ids := make([]int64, userDisplayCapacity+500)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	c.Read(ids, true)
	c.mu.Lock()
	require.Equal(t, 2, c.active)
	require.Len(t, c.entries, userDisplayCapacity)
	c.mu.Unlock()
	c.Read(ids, true)
	c.mu.Lock()
	require.Equal(t, 2, c.active)
	c.mu.Unlock()
}
func TestUserDisplayCacheTimeoutAndRetryBackoff(t *testing.T) {
	var calls atomic.Int32
	reader := func(ctx context.Context, _ []int64) (map[int64]int, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	c := NewUserDisplayCache(reader, nil)
	c.timeout = 10 * time.Millisecond
	c.Read([]int64{42}, true)
	waitUserDisplay(t, c)
	require.Nil(t, c.Read([]int64{42}, true)[42].Concurrency.Value)
	require.EqualValues(t, 1, calls.Load())
}
func TestUserDisplayMetricMinuteRollover(t *testing.T) {
	at := time.Date(2026, 12, 6, 0, 0, 59, 0, time.UTC)
	zero := 0
	sample := UserDisplayMetric{Value: &zero, SampledAt: &at}
	require.True(t, displayMetricAt(sample, at.Add(time.Second), true).Stale)
	require.False(t, displayMetricAt(sample, at.Add(time.Second), false).Stale)
}

func TestUserDisplayCacheRejectsLateSuccess(t *testing.T) {
	reader := func(ctx context.Context, _ []int64) (map[int64]int, error) {
		<-ctx.Done()
		return map[int64]int{42: 99}, nil
	}
	c := NewUserDisplayCache(reader, nil)
	c.timeout = 10 * time.Millisecond
	c.Read([]int64{42}, true)
	waitUserDisplay(t, c)
	require.Nil(t, c.Read([]int64{42}, false)[42].Concurrency.Value)
}
