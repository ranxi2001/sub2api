//go:build unit

package upstreamroute

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNativeIPv6NotRegionalProxy(t *testing.T) {
	t.Setenv("TEST_REGION_PROXY", "ipv6://[2001:db8::1]")
	_, err := New(Config{Enabled: true, Regions: []Region{{ID: "test", ProxyURLEnv: "TEST_REGION_PROXY"}}})
	require.ErrorContains(t, err, "HTTP(S) or SOCKS5")
	require.NotContains(t, err.Error(), "2001:db8")
}
