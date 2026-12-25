//go:build unit

package proxyurl

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Parse(t *testing.T) {
	raw, parsed, err := Parse(" IPv6://[2001:0DB8:0::1] ")
	require.NoError(t, err)
	require.Equal(t, "ipv6://[2001:db8::1]", raw)
	require.Equal(t, raw, parsed.String())
	for _, invalid := range []string{"ipv6://[2001:db8::1]:0", "ipv6://[2001:db8::1]#", "ipv6://2001:db8::abcd", "ipv6://[::1]"} {
		_, _, err := Parse(invalid)
		require.Error(t, err, invalid)
	}
}
