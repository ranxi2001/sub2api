//go:build unit

package repository

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDiscoveryHistorySurvivesOrdinaryToolChurn(t *testing.T) {
	c, mr := newHTTPResponseOwnerTestCache(t)
	ctx := context.Background()
	principal := strings.Repeat("a", 64) + ":"
	add := func(i int, record string, ttl time.Duration) string {
		scope := principal + fmt.Sprintf("%064x", i)
		require.NoError(t, c.ReserveOpenAIToolProvenance(ctx, scope, "pending:test", ttl))
		require.NoError(t, c.FinishOpenAIToolProvenance(ctx, scope, "pending:test", record, true, ttl))
		return scope
	}
	const proof = `{"version":2,"http_task":"digest","search":true}`
	first := add(0, proof, time.Minute)
	key, index, err := openAIToolProvenanceKeys(first)
	require.NoError(t, err)
	for i := 1; i <= 140; i++ {
		add(i, `{"version":1}`, 10*time.Minute)
	}
	require.Equal(t, int64(128), c.rdb.ZCard(ctx, index).Val())
	raw, err := c.GetOpenAIToolProvenance(ctx, first)
	require.NoError(t, err)
	require.Equal(t, proof, raw)
	require.LessOrEqual(t, mr.TTL(key), time.Minute)
	require.NoError(t, c.ReserveOpenAIToolProvenance(ctx, first, "pending:other", time.Minute))
	raw, err = c.GetOpenAIToolProvenance(ctx, first)
	require.NoError(t, err)
	require.Equal(t, "conflict", raw)
	second := add(141, proof, time.Minute)
	mr.FastForward(2 * time.Minute)
	raw, err = c.GetOpenAIToolProvenance(ctx, second)
	require.NoError(t, err)
	require.Empty(t, raw)
	for i := 142; i <= 180; i++ {
		add(i, proof, time.Minute)
	}
	require.Equal(t, int64(128), c.rdb.ZCard(ctx, index).Val())
	require.Equal(t, int64(32), c.rdb.ZCount(ctx, index, "10000000000000", "+inf").Val())
}
