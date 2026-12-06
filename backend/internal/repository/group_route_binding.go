package repository

import (
	"context"
	"github.com/redis/go-redis/v9"
	"time"
)

func (c *gatewayCache) GetRouteGroupBinding(ctx context.Context, key string) (string, error) {
	return c.rdb.Get(ctx, "route_group:v1:"+key).Result()
}
func (c *gatewayCache) SetRouteGroupBinding(ctx context.Context, key, value string, ttl time.Duration) error {
	return c.rdb.Set(ctx, "route_group:v1:"+key, value, ttl).Err()
}

var deleteRouteGroupBinding = redis.NewScript(`if redis.call('GET',KEYS[1]) == ARGV[1] then return redis.call('DEL',KEYS[1]) end return 0`)

func (c *gatewayCache) DeleteRouteGroupBinding(ctx context.Context, key, expected string) error {
	return deleteRouteGroupBinding.Run(ctx, c.rdb, []string{"route_group:v1:" + key}, expected).Err()
}
