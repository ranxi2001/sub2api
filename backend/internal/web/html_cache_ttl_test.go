//go:build embed

package web

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestWebReplicaHTMLCacheExpiresPeerSettings(t *testing.T) {
	cache := NewHTMLCache()
	cache.SetTTL(5 * time.Second)
	cache.Set([]byte("old site title"), []byte("{}"))
	require.NotNil(t, cache.Get())
	cache.mu.Lock()
	cache.storedAt = time.Now().Add(-6 * time.Second)
	cache.mu.Unlock()
	require.Nil(t, cache.Get(), "peer writes must not remain cached indefinitely")
	cache.Set([]byte("new site title"), []byte("{}"))
	require.Equal(t, "new site title", string(cache.Get().Content))
}

func TestDefaultHTMLCacheKeepsCallbackInvalidation(t *testing.T) {
	cache := NewHTMLCache()
	cache.Set([]byte("existing behavior"), []byte("{}"))
	cache.mu.Lock()
	cache.storedAt = time.Now().Add(-time.Hour)
	cache.mu.Unlock()
	require.NotNil(t, cache.Get())
	cache.Invalidate()
	require.Nil(t, cache.Get())
}
