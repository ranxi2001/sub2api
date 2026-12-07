//go:build unit

package bepusdt

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestBEpusdtStopRejectsSubsequentEnsureAndResume(t *testing.T) {
	cleanup, err := InitializeForTest(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(cleanup)

	Stop()

	require.ErrorIs(t, Ensure(), errEngineStopped)
	require.ErrorIs(t, Resume(), errEngineStopped)
}

func TestPaymentNetworkStatusRespectsCachedErrorTTL(t *testing.T) {
	cleanup, err := InitializeForTest(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(cleanup)

	invalidateNodeChecks()
	t.Cleanup(invalidateNodeChecks)

	now := time.Now()
	nodeChecks.Lock()
	nodeChecks.values["bsc"] = cachedNodeCheck{
		result: NodeCheck{
			Status:    "error",
			CheckedAt: now.Unix(),
			Error:     "transient rpc timeout",
		},
		expires: now.Add(5 * time.Second),
	}
	nodeChecks.Unlock()
	require.Equal(t, "delayed", PaymentNetworkStatus("usdt.bep20"))

	// Once the error cache entry expires, PaymentNetworkStatus must not remain
	// permanently stuck in "delayed".
	nodeChecks.Lock()
	nodeChecks.values["bsc"] = cachedNodeCheck{
		result: NodeCheck{
			Status:    "error",
			CheckedAt: now.Unix(),
			Error:     "transient rpc timeout",
		},
		expires: now.Add(-time.Second),
	}
	nodeChecks.Unlock()
	require.NotEqual(t, "delayed", PaymentNetworkStatus("usdt.bep20"))
}
