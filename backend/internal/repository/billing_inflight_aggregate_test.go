package repository

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestInflightAggregateLegacyBootstrapDuplicateAndRollback(t *testing.T) {
	_, cache, _ := newInflightTestEnv(t, true, 60)
	ctx := context.Background()
	legacy := &billingCache{rdb: cache.rdb}
	ok, _, err := legacy.ReserveInflightBalance(ctx, 19, "old", 3, 10, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	ok, sum, err := cache.ReserveInflightBalance(ctx, 19, "new", 4, 10, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.InDelta(t, 3, sum, 1e-9)
	// Reusing a reservation replaces its amount and does not charge it twice.
	ok, sum, err = cache.ReserveInflightBalance(ctx, 19, "new", 6, 10, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.InDelta(t, 3, sum, 1e-9)
	ok, _, err = cache.ReserveInflightBalance(ctx, 19, "denied", 2, 10, time.Minute)
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, cache.ReleaseInflightBalance(ctx, 19, "old"))
	require.NoError(t, cache.ReleaseInflightBalance(ctx, 19, "old"))
	// A coordinated rollback can still read both legacy keys. Re-enabling
	// after its writes uses a fresh epoch, never a potentially stale total.
	require.NoError(t, legacy.ReleaseInflightBalance(ctx, 19, "new"))
	ok, _, err = legacy.ReserveInflightBalance(ctx, 19, "rollback", 8, 10, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	cache.SetInflightAggregationEpoch("after-rollback")
	ok, sum, err = cache.ReserveInflightBalance(ctx, 19, "denied", 3, 10, time.Minute)
	require.NoError(t, err)
	require.False(t, ok)
	require.InDelta(t, 8, sum, 1e-9)
}

func TestInflightAggregateExpiryAndRenewalPreserveTotals(t *testing.T) {
	_, cache, _ := newInflightTestEnv(t, true, 60)
	ctx := context.Background()
	zkey, hkey := billingInflightKeys(20)
	pipe := cache.rdb.Pipeline()
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("expired-%d", i)
		pipe.ZAdd(ctx, zkey, redis.Z{Score: float64(time.Now().Add(-time.Minute).UnixMilli()), Member: id})
		pipe.HSet(ctx, hkey, id, "1")
	}
	_, err := pipe.Exec(ctx)
	require.NoError(t, err)
	ok, sum, err := cache.ReserveInflightBalance(ctx, 20, "live", 7, 10, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Zero(t, sum)
	ok, err = cache.RenewInflightBalance(ctx, 20, "live", time.Hour)
	require.NoError(t, err)
	require.True(t, ok)
	ok, sum, err = cache.ReserveInflightBalance(ctx, 20, "short", 2, 10, time.Second)
	require.NoError(t, err)
	require.True(t, ok)
	require.InDelta(t, 7, sum, 1e-9)
	ttl, err := cache.rdb.PTTL(ctx, hkey).Result()
	require.NoError(t, err)
	require.Greater(t, ttl, 59*time.Minute, "a short reservation must not expire another live member's keys")
	require.NoError(t, cache.ReleaseInflightBalance(ctx, 20, "short"))
	_, err = cache.rdb.ZAdd(ctx, zkey, redis.Z{Score: float64(time.Now().Add(-time.Second).UnixMilli()), Member: "live"}).Result()
	require.NoError(t, err)
	ok, err = cache.RenewInflightBalance(ctx, 20, "live", time.Minute)
	require.NoError(t, err)
	require.False(t, ok)
	ok, sum, err = cache.ReserveInflightBalance(ctx, 20, "fresh", 10, 10, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Zero(t, sum)
}

func TestInflightAggregateScopeDuplicateAndLostTotal(t *testing.T) {
	_, cache, _ := newInflightTestEnv(t, true, 60)
	ctx := context.Background()
	_, err := cache.ReserveInflightScope(ctx, "apikey:18", "one", 4, time.Minute)
	require.NoError(t, err)
	_, err = cache.ReserveInflightScope(ctx, "apikey:18", "two", 2, time.Minute)
	require.NoError(t, err)
	others, err := cache.ReserveInflightScope(ctx, "apikey:18", "one", 5, time.Minute)
	require.NoError(t, err)
	require.InDelta(t, 2, others, 1e-9)
	_, hkey := billingInflightScopeKeys("apikey:18")
	require.NoError(t, cache.rdb.Del(ctx, hkey+":total:test").Err())
	require.NoError(t, cache.ReleaseInflightScope(ctx, "apikey:18", "two"))
	others, err = cache.ReserveInflightScope(ctx, "apikey:18", "three", 1, time.Minute)
	require.NoError(t, err)
	require.InDelta(t, 5, others, 1e-9)
}

func TestInflightAggregateRealRedisHotPath(t *testing.T) {
	binary, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server is required for command-count and latency evidence")
	}
	socket := filepath.Join(t.TempDir(), "redis.sock")
	cmd := exec.Command(binary, "--port", "0", "--unixsocket", socket, "--unixsocketperm", "700", "--save", "", "--appendonly", "no")
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	require.NoError(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	rdb := redis.NewClient(&redis.Options{Network: "unix", Addr: socket, MaxRetries: -1})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	require.Eventually(t, func() bool { return rdb.Ping(ctx).Err() == nil }, 3*time.Second, 10*time.Millisecond)
	cache := &billingCache{rdb: rdb, inflightAggregationEpoch: "perf"}
	zkey, hkey := billingInflightKeys(99)
	pipe := rdb.Pipeline()
	for i := 0; i < 10000; i++ {
		id := strconv.Itoa(i)
		pipe.ZAdd(ctx, zkey, redis.Z{Score: float64(time.Now().Add(time.Hour).UnixMilli()), Member: id})
		pipe.HSet(ctx, hkey, id, "0.25")
	}
	_, err = pipe.Exec(ctx)
	require.NoError(t, err)
	_, sum, err := cache.ReserveInflightBalance(ctx, 99, "warm", 1, 10000, time.Hour)
	require.NoError(t, err)
	require.InDelta(t, 2500, sum, 1e-9)
	require.NoError(t, cache.ReleaseInflightBalance(ctx, 99, "warm"))
	calls := func() map[string]int64 {
		text, err := rdb.Info(ctx, "commandstats").Result()
		require.NoError(t, err)
		out := make(map[string]int64)
		for _, line := range strings.Split(text, "\n") {
			name, rest, ok := strings.Cut(line, ":calls=")
			if !ok {
				continue
			}
			value, _, _ := strings.Cut(rest, ",")
			out[name], err = strconv.ParseInt(value, 10, 64)
			require.NoError(t, err)
		}
		return out
	}
	run := func(c *billingCache) time.Duration {
		start := time.Now()
		for i := 0; i < 100; i++ {
			ok, sum, err := c.ReserveInflightBalance(ctx, 99, "temporary", 1, 10000, time.Hour)
			require.NoError(t, err)
			require.True(t, ok)
			require.InDelta(t, 2500, sum, 1e-9)
			require.NoError(t, c.ReleaseInflightBalance(ctx, 99, "temporary"))
		}
		return time.Since(start)
	}
	before := calls()
	fast := run(cache)
	after := calls()
	require.Equal(t, before["cmdstat_hvals"], after["cmdstat_hvals"])
	require.Equal(t, before["cmdstat_zrange"], after["cmdstat_zrange"], "warm admission must not scan live reservations")
	legacy := run(&billingCache{rdb: rdb})
	t.Logf("isolated Redis: 10000 live reservations; 100 admit/release pairs: legacy=%s aggregate=%s; no timing ratio assertion", legacy, fast)
	// Expiry larger than Lua's unpack limit is safe and fully frees capacity.
	pipe = rdb.Pipeline()
	for i := 0; i < 10000; i++ {
		pipe.ZAdd(ctx, zkey, redis.Z{Score: 0, Member: strconv.Itoa(i)})
	}
	_, err = pipe.Exec(ctx)
	require.NoError(t, err)
	ok, sum, err := cache.ReserveInflightBalance(ctx, 99, "after-expiry", 1, 1, time.Minute)
	require.NoError(t, err)
	require.True(t, ok)
	require.Zero(t, sum)
	require.Equal(t, int64(1), rdb.ZCard(ctx, zkey).Val())
}
