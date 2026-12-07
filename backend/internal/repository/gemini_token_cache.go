package repository

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const (
	oauthTokenKeyPrefix       = "oauth:token:"
	oauthRefreshLockKeyPrefix = "oauth:refresh_lock:"
)

var releaseOAuthRefreshLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

type geminiTokenCache struct {
	rdb        *redis.Client
	lockTokens sync.Map // map[string]string (key -> ownerToken)
}

func NewGeminiTokenCache(rdb *redis.Client) service.GeminiTokenCache {
	return &geminiTokenCache{rdb: rdb}
}

func (c *geminiTokenCache) GetAccessToken(ctx context.Context, cacheKey string) (string, error) {
	key := fmt.Sprintf("%s%s", oauthTokenKeyPrefix, cacheKey)
	return c.rdb.Get(ctx, key).Result()
}

func (c *geminiTokenCache) SetAccessToken(ctx context.Context, cacheKey string, token string, ttl time.Duration) error {
	key := fmt.Sprintf("%s%s", oauthTokenKeyPrefix, cacheKey)
	return c.rdb.Set(ctx, key, token, ttl).Err()
}

func (c *geminiTokenCache) DeleteAccessToken(ctx context.Context, cacheKey string) error {
	key := fmt.Sprintf("%s%s", oauthTokenKeyPrefix, cacheKey)
	return c.rdb.Del(ctx, key).Err()
}

func (c *geminiTokenCache) AcquireRefreshLock(ctx context.Context, cacheKey string, ttl time.Duration) (bool, error) {
	key := fmt.Sprintf("%s%s", oauthRefreshLockKeyPrefix, cacheKey)
	ownerToken := uuid.NewString()
	// Do not let another acquisition on this cache replace an outstanding
	// caller's owner, even after its Redis TTL expires. Other instances may
	// acquire the expired lease; the Lua comparison still protects them.
	if _, loaded := c.lockTokens.LoadOrStore(key, ownerToken); loaded {
		return false, nil
	}
	ok, err := c.rdb.SetNX(ctx, key, ownerToken, ttl).Result()
	if err != nil || !ok {
		c.lockTokens.CompareAndDelete(key, ownerToken)
	}
	return ok, err
}

func (c *geminiTokenCache) ReleaseRefreshLock(ctx context.Context, cacheKey string) error {
	key := fmt.Sprintf("%s%s", oauthRefreshLockKeyPrefix, cacheKey)
	ownerToken, ok := c.lockTokens.Load(key)
	if !ok {
		return nil
	}
	defer c.lockTokens.CompareAndDelete(key, ownerToken)
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return releaseOAuthRefreshLockScript.Run(releaseCtx, c.rdb, []string{key}, ownerToken).Err()
}
