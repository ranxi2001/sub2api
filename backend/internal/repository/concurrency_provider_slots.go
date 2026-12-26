package repository

import (
	"context"
	"errors"
	"strconv"

	"github.com/redis/go-redis/v9"
)

func providerSlotKey(providerID int64) string {
	return "concurrency:provider:" + strconv.FormatInt(providerID, 10)
}

// Re-acquiring with the same request ID renews the lease, even when the limit
// has been lowered since the request was admitted.
var acquireProviderSlotScript = redis.NewScript(`
 redis.replicate_commands()
 local now = tonumber(redis.call('TIME')[1]); local ttl = tonumber(ARGV[2])
 redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - ttl)
 if not redis.call('ZSCORE', KEYS[1], ARGV[3]) and redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[1]) then return 0 end
 redis.call('ZADD', KEYS[1], now, ARGV[3])
 redis.call('EXPIRE', KEYS[1], ttl)
 return 1
`)

func (c *concurrencyCache) AcquireProviderSlot(ctx context.Context, providerID int64, limit int, requestID string) (bool, error) {
	if providerID <= 0 || limit <= 0 || requestID == "" {
		return false, errors.New("invalid provider slot")
	}
	n, err := acquireProviderSlotScript.Run(ctx, c.rdb, []string{providerSlotKey(providerID)}, limit, c.slotTTLSeconds, requestID).Int()
	return n == 1, err
}

func (c *concurrencyCache) ReleaseProviderSlot(ctx context.Context, providerID int64, requestID string) error {
	return c.rdb.ZRem(ctx, providerSlotKey(providerID), requestID).Err()
}

func (c *concurrencyCache) GetProviderLoads(ctx context.Context, providerIDs []int64) (map[int64]int, error) {
	loads := make(map[int64]int, len(providerIDs))
	if len(providerIDs) == 0 {
		return loads, nil
	}
	now, err := c.rdb.Time(ctx).Result()
	if err != nil {
		return nil, err
	}
	oldest := "(" + strconv.FormatInt(now.Unix()-int64(c.slotTTLSeconds), 10)
	pipe := c.rdb.Pipeline()
	counts := make([]*redis.IntCmd, len(providerIDs))
	for i, id := range providerIDs {
		counts[i] = pipe.ZCount(ctx, providerSlotKey(id), oldest, "+inf")
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, err
	}
	for i, id := range providerIDs {
		loads[id] = int(counts[i].Val())
	}
	return loads, nil
}

var errProviderSlotsUnavailable = errors.New("provider slots are unavailable on a regional node")

// The primary shares Redis with the full nodes. A regional node has only its
// local cache and must not pretend to enforce a global limit.
func (c *regionalConcurrencyCache) providerSlots() (*concurrencyCache, error) {
	base, ok := c.ConcurrencyCache.(*concurrencyCache)
	if c.primary == nil || !ok {
		return nil, errProviderSlotsUnavailable
	}
	return base, nil
}

func (c *regionalConcurrencyCache) AcquireProviderSlot(ctx context.Context, providerID int64, limit int, requestID string) (bool, error) {
	base, err := c.providerSlots()
	if err != nil {
		return false, err
	}
	return base.AcquireProviderSlot(ctx, providerID, limit, requestID)
}

func (c *regionalConcurrencyCache) ReleaseProviderSlot(ctx context.Context, providerID int64, requestID string) error {
	base, err := c.providerSlots()
	if err != nil {
		return err
	}
	return base.ReleaseProviderSlot(ctx, providerID, requestID)
}

func (c *regionalConcurrencyCache) GetProviderLoads(ctx context.Context, providerIDs []int64) (map[int64]int, error) {
	base, err := c.providerSlots()
	if err != nil {
		return nil, err
	}
	return base.GetProviderLoads(ctx, providerIDs)
}
