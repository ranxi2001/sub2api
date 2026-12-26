package repository

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	"time"
)

func (c *gatewayCache) GetRouteGroupBinding(ctx context.Context, key string) (string, error) {
	return c.rdb.Get(ctx, "route_group:v1:"+key).Result()
}

// ReadRouteGroupBinding distinguishes an absent preference from a failed cache
// read. Never overwrite a binding based on an unknown (outage) observation.
func (c *gatewayCache) ReadRouteGroupBinding(ctx context.Context, key string) (string, error) {
	value, err := c.GetRouteGroupBinding(ctx, key)
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	return value, err
}

// Success-only CAS compares the full generation-bearing value. Even an A-B-A
// change must not let a late A observer replace the latest A. Expiry allows a
// newly successful request to establish a fresh pair with one shared TTL.
func (c *gatewayCache) CompareAndSwapRouteGroupBinding(ctx context.Context, key, expected, value string, ttl time.Duration) (bool, error) {
	n, err := c.rdb.Eval(ctx, `local current=redis.call('GET',KEYS[1]); if not current or current==ARGV[1] then redis.call('SET',KEYS[1],ARGV[2],'PX',ARGV[3]); return 1 end; return 0`, []string{"route_group:v1:" + key}, expected, value, ttl.Milliseconds()).Int64()
	return n == 1, err
}

func (c *gatewayCache) SetRouteGroupBinding(ctx context.Context, key, value string, ttl time.Duration) error {
	return c.rdb.Set(ctx, "route_group:v1:"+key, value, ttl).Err()
}

var deleteRouteGroupBinding = redis.NewScript(`if redis.call('GET',KEYS[1]) == ARGV[1] then return redis.call('DEL',KEYS[1]) end return 0`)

func (c *gatewayCache) DeleteRouteGroupBinding(ctx context.Context, key, expected string) error {
	return deleteRouteGroupBinding.Run(ctx, c.rdb, []string{"route_group:v1:" + key}, expected).Err()
}
