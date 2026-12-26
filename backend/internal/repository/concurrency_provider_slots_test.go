//go:build unit

package repository

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestProviderSlots(t *testing.T) {
	mem := miniredis.RunT(t)
	start := time.Unix(1_800_000_000, 0)
	mem.SetTime(start)
	client := redis.NewClient(&redis.Options{Addr: mem.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	// Two gateways share one Redis.
	a, b := NewConcurrencyCache(client, 10, 60).(*concurrencyCache), NewConcurrencyCache(client, 10, 60).(*concurrencyCache)
	ctx := context.Background()

	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := range 60 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := a
			if i%2 == 1 {
				c = b
			}
			if ok, err := c.AcquireProviderSlot(ctx, 7, 40, fmt.Sprint("r", i)); err == nil && ok {
				admitted.Add(1)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 40, admitted.Load())
	loads, err := b.GetProviderLoads(ctx, []int64{7, 8})
	require.NoError(t, err)
	require.Equal(t, map[int64]int{7: 40, 8: 0}, loads)

	ok, err := a.AcquireProviderSlot(ctx, 8, 2, "keep")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = a.AcquireProviderSlot(ctx, 8, 2, "crashed")
	require.NoError(t, err)
	require.True(t, ok)
	// Renewal works after the limit was lowered; new requests wait.
	mem.SetTime(start.Add(6 * time.Minute))
	ok, err = a.AcquireProviderSlot(ctx, 8, 1, "keep")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = a.AcquireProviderSlot(ctx, 8, 1, "new")
	require.NoError(t, err)
	require.False(t, ok)
	// A lease that nobody renews expires.
	mem.SetTime(start.Add(11 * time.Minute))
	loads, err = a.GetProviderLoads(ctx, []int64{8})
	require.NoError(t, err)
	require.Equal(t, 1, loads[8])
	require.NoError(t, a.ReleaseProviderSlot(ctx, 8, "keep"))
	ok, err = b.AcquireProviderSlot(ctx, 8, 1, "new")
	require.NoError(t, err)
	require.True(t, ok)
}

func TestRegionalNodeRefusesProviderSlots(t *testing.T) {
	c := &regionalConcurrencyCache{}
	_, err := c.AcquireProviderSlot(context.Background(), 1, 1, "r")
	require.ErrorIs(t, err, errProviderSlotsUnavailable)
}
