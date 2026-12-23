// Package emailguardtest creates independent clients against isolated test Redis.
package emailguardtest

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/emailguard"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func New(t *testing.T, server *miniredis.Miniredis) *emailguard.Limiter {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1, ContextTimeoutEnabled: true})
	t.Cleanup(func() { _ = client.Close() })
	return emailguard.New(client)
}
