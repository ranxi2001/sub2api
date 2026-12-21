package repository

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newSharedPoolTestCache(t *testing.T, server *miniredis.Miniredis) *concurrencyCache {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	cache, ok := NewConcurrencyCache(client, 15, 60).(*concurrencyCache)
	require.True(t, ok, "expected Redis concurrency cache")
	return cache
}

func TestSharedPoolAtomicCapacity(t *testing.T) {
	m := miniredis.RunT(t)
	c := newSharedPoolTestCache(t, m)
	ctx := context.Background()
	var successes atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 60; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ok, err := c.AcquireSharedPoolSlot(ctx, 7, int64(i%3+1), 10, 8, fmt.Sprintf("req-%d", i))
			if err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			if ok {
				successes.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if successes.Load() != 10 {
		t.Fatalf("got %d slots", successes.Load())
	}
	p, _, err := c.GetSharedPoolLoad(ctx, 7, 1)
	if err != nil || p != 10 {
		t.Fatalf("pool=%d err=%v", p, err)
	}
}
func TestSharedPoolIdempotency(t *testing.T) {
	m := miniredis.RunT(t)
	c := newSharedPoolTestCache(t, m)
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		ok, err := c.AcquireSharedPoolSlot(ctx, 1, 2, 1, 1, "same")
		if err != nil || !ok {
			t.Fatalf("acquire %v %v", ok, err)
		}
	}
	if ok, err := c.AcquireSharedPoolSlot(ctx, 1, 3, 1, 1, "different"); err != nil || ok {
		t.Fatalf("pool limit: %v %v", ok, err)
	}
	for i := 0; i < 2; i++ {
		if err := c.ReleaseSharedPoolSlot(ctx, 1, 2, "same"); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := c.RefreshSharedPoolSlot(ctx, 1, 2, "same"); err != nil || ok {
		t.Fatalf("resurrect: %v %v", ok, err)
	}
}

func TestSharedPoolSnapshotProjection(t *testing.T) {
	extra := map[string]any{"upstream_pool_id": 1, "upstream_pool_concurrency": 3, "upstream_cost_first": true, "upstream_model_costs": map[string]any{"m": 1}, "upstream_capability_hold": map[string]any{"mode": "model"}, "secret": "hidden"}
	got := filterSchedulerExtra(extra)
	for _, key := range []string{"upstream_pool_id", "upstream_pool_concurrency", "upstream_cost_first", "upstream_model_costs", "upstream_capability_hold"} {
		if _, ok := got[key]; !ok {
			t.Errorf("missing %s", key)
		}
	}
	if _, ok := got["secret"]; ok {
		t.Fatal("secret leaked into snapshot")
	}
}

// Exercise the two independent gateway instances in the 400/300/300 case
// without sending any inference requests or consuming production quota.
func TestSharedPoolFourHundredAcrossGateways(t *testing.T) {
	m := miniredis.RunT(t)
	clients := make([]*concurrencyCache, 2)
	for i := range clients {
		clients[i] = newSharedPoolTestCache(t, m)
	}
	ctx := context.Background()
	for i := 0; i < 300; i++ {
		ok, err := clients[i%2].AcquireSharedPoolSlot(ctx, 77, 1, 400, 300, fmt.Sprintf("a%d", i))
		if err != nil || !ok {
			t.Fatalf("first line failed at %d, %v", i, err)
		}
	}
	if ok, err := clients[1].AcquireSharedPoolSlot(ctx, 77, 1, 400, 300, "excess"); ok || err != nil {
		t.Fatalf("child limit failed %v", err)
	}
	var accepted int
	for i := 0; i < 300; i++ {
		ok, err := clients[i%2].AcquireSharedPoolSlot(ctx, 77, 2, 400, 300, fmt.Sprintf("b%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			accepted++
		}
	}
	if accepted != 100 {
		t.Fatalf("second line got %d instead of 100", accepted)
	}
	total, second, err := clients[0].GetSharedPoolLoad(ctx, 77, 2)
	if err != nil || total != 400 || second != 100 {
		t.Fatalf("unexpected load %d/%d %v", total, second, err)
	}
	if err := clients[0].ReleaseSharedPoolSlot(ctx, 77, 1, "a0"); err != nil {
		t.Fatal(err)
	}
	if ok, err := clients[1].AcquireSharedPoolSlot(ctx, 77, 2, 400, 300, "after-release"); !ok || err != nil {
		t.Fatalf("capacity not returned %v", err)
	}
}
