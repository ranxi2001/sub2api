//go:build integration

package repository

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUserRPMClockRealRedisTransactionsAcrossInstances(t *testing.T) {
	client := testRedis(t)
	info, err := client.Info(t.Context(), "server").Result()
	require.NoError(t, err)
	require.Contains(t, info, "redis_version:")
	// TIME is injected for deterministic boundaries; GET, INCR and EXPIRE use
	// the existing isolated real Redis fixture. This does not alter its clock.
	userRPMAssertClockBuckets(t, client)
}
