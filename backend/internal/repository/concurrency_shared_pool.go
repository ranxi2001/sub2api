package repository

import (
	"context"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// Shared pool keys use the same hash tag so the Lua scripts work on Redis Cluster.
func sharedPoolKeys(poolID, accountID int64) []string {
	tag := "{" + strconv.FormatInt(poolID, 10) + "}"
	return []string{"concurrency:upstream_pool:" + tag, "concurrency:upstream_pool:" + tag + ":account:" + strconv.FormatInt(accountID, 10)}
}

var acquireSharedPoolScript = redis.NewScript(`
 redis.replicate_commands()
 local t = redis.call('TIME'); local now = tonumber(t[1]); local ttl = tonumber(ARGV[3]); local id = ARGV[4]
 for i=1,2 do redis.call('ZREMRANGEBYSCORE', KEYS[i], '-inf', now-ttl) end
 local p = redis.call('ZSCORE', KEYS[1], id); local c = redis.call('ZSCORE', KEYS[2], id)
 if (p and not c) or (c and not p) then return redis.error_reply('inconsistent shared pool lease') end
 if not p then
   if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[1]) then return 0 end
   if tonumber(ARGV[2]) > 0 and redis.call('ZCARD', KEYS[2]) >= tonumber(ARGV[2]) then return 0 end
 end
 for i=1,2 do redis.call('ZADD', KEYS[i], now, id); redis.call('EXPIRE', KEYS[i], ttl) end
 return 1
`)
var releaseSharedPoolScript = redis.NewScript(`
 for i=1,2 do redis.call('ZREM', KEYS[i], ARGV[1]) end
 return 1
`)
var loadSharedPoolScript = redis.NewScript(`
 redis.replicate_commands()
 local now=tonumber(redis.call('TIME')[1]); local ttl=tonumber(ARGV[1])
 for i=1,2 do redis.call('ZREMRANGEBYSCORE', KEYS[i], '-inf', now-ttl) end
 return {redis.call('ZCARD', KEYS[1]),redis.call('ZCARD', KEYS[2])}
`)

// AcquireSharedPoolSlot atomically reserves the pool and account dimensions.
// requestID must be globally unique and remain stable for retries and release.
func (c *concurrencyCache) AcquireSharedPoolSlot(ctx context.Context, poolID, accountID int64, poolMax, accountMax int, requestID string) (bool, error) {
	if poolID <= 0 || accountID <= 0 || poolMax <= 0 || requestID == "" {
		return false, fmt.Errorf("invalid shared pool lease")
	}
	n, err := acquireSharedPoolScript.Run(ctx, c.rdb, sharedPoolKeys(poolID, accountID), poolMax, accountMax, c.slotTTLSeconds, requestID).Int()
	return n == 1, err
}
func (c *concurrencyCache) ReleaseSharedPoolSlot(ctx context.Context, poolID, accountID int64, requestID string) error {
	if poolID <= 0 || accountID <= 0 || requestID == "" {
		return fmt.Errorf("invalid shared pool lease")
	}
	return releaseSharedPoolScript.Run(ctx, c.rdb, sharedPoolKeys(poolID, accountID), requestID).Err()
}
func (c *concurrencyCache) GetSharedPoolLoad(ctx context.Context, poolID, accountID int64) (int, int, error) {
	if poolID <= 0 || accountID <= 0 {
		return 0, 0, fmt.Errorf("invalid shared pool")
	}
	p, a, err := runScriptInt64Pair(ctx, c.rdb, loadSharedPoolScript, sharedPoolKeys(poolID, accountID), c.slotTTLSeconds)
	return int(p), int(a), err
}

var refreshSharedPoolScript = redis.NewScript(`
 redis.replicate_commands()
 local now=tonumber(redis.call('TIME')[1]); local ttl=tonumber(ARGV[1]); local id=ARGV[2]
 for i=1,2 do redis.call('ZREMRANGEBYSCORE', KEYS[i], '-inf', now-ttl) end
 if not redis.call('ZSCORE', KEYS[1], id) or not redis.call('ZSCORE', KEYS[2], id) then return 0 end
 for i=1,2 do redis.call('ZADD', KEYS[i], now, id); redis.call('EXPIRE', KEYS[i], ttl) end
 return 1
`)

func (c *concurrencyCache) RefreshSharedPoolSlot(ctx context.Context, poolID, accountID int64, requestID string) (bool, error) {
	n, err := refreshSharedPoolScript.Run(ctx, c.rdb, sharedPoolKeys(poolID, accountID), c.slotTTLSeconds, requestID).Int()
	return n == 1, err
}
