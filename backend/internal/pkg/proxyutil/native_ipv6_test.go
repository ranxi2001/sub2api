//go:build unit

package proxyutil

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Transport(t *testing.T) {
	u, err := url.Parse("ipv6://[2001:db8::1]")
	require.NoError(t, err)
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	require.NoError(t, ConfigureTransportProxy(tr, u))
	require.Nil(t, tr.Proxy)
	_, err = tr.DialContext(t.Context(), "tcp", "[2001:db8::2]:443")
	require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	u.Host = "[::1]"
	require.Error(t, ConfigureTransportProxy(tr, u))
}
