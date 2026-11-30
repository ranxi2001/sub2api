package config

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestDeepseekFileQuotaDefaultsAndBounds(t *testing.T) {
	count, size, err := (GatewayConfig{}).DeepseekFileQuota()
	require.NoError(t, err)
	require.Equal(t, 100, count)
	require.EqualValues(t, 1<<30, size)
	for _, cfg := range []GatewayConfig{
		{DeepseekFileMaxCount: -1}, {DeepseekFileMaxBytes: -1},
		{DeepseekFileMaxCount: 10001}, {DeepseekFileMaxBytes: 1<<50 + 1},
	} {
		_, _, err := cfg.DeepseekFileQuota()
		require.Error(t, err)
	}
	count, size, err = (GatewayConfig{DeepseekFileMaxCount: 8, DeepseekFileMaxBytes: 512}).DeepseekFileQuota()
	require.NoError(t, err)
	require.Equal(t, 8, count)
	require.EqualValues(t, 512, size)
}
