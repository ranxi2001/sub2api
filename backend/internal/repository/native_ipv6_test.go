//go:build unit

package repository

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/nativeipv6"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/imroc/req/v3"
	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Transports(t *testing.T) {
	const raw = "ipv6://[2001:db8::a]"
	key, parsed, err := normalizeProxyURL("ipv6://[2001:0db8:0::a]")
	require.NoError(t, err)
	require.Equal(t, raw, key)
	require.Equal(t, "[2001:db8::a]", parsed.Host)
	tls, err := buildUpstreamTransportWithTLSFingerprint(poolSettings{}, parsed, &tlsfingerprint.Profile{})
	require.NoError(t, err)
	plain, err := buildUpstreamTransport(poolSettings{}, parsed, upstreamProtocolModeDefault)
	require.NoError(t, err)
	grok, err := createGrokHTTPClient(raw, true)
	require.NoError(t, err)
	const target = "[2001:db8::2]:443"
	for _, tr := range []*http.Transport{plain, tls, grok.Transport.(*http.Transport)} {
		require.Nil(t, tr.Proxy)
		require.NotNil(t, tr.DialContext)
		_, err := tr.DialContext(t.Context(), "tcp", target)
		require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	}
	require.NotNil(t, tls.DialTLSContext)
	_, err = tls.DialTLSContext(t.Context(), "tcp", target)
	require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	_, err = createGrokHTTPClient("ipv6://[::1]", true)
	require.Error(t, err)
	// Check both entry points before a cached client or host lookup is used.
	up := &httpUpstreamService{}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+target, nil)
	require.NoError(t, err)
	_, err = up.Do(request, raw, 1, 1)
	require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	_, err = up.DoWithTLS(request, raw, 1, 1, &tlsfingerprint.Profile{})
	require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
}

func TestNativeIPv6ReqClients(t *testing.T) {
	const raw = "ipv6://[2001:db8::a]"
	claude, err := createReqClient(raw)
	require.NoError(t, err)
	privacy, err := CreatePrivacyReqClient(raw)
	require.NoError(t, err)
	grok, err := createGrokReqClient(raw)
	require.NoError(t, err)
	for _, client := range []*req.Client{claude, privacy, grok} {
		tr := client.GetTransport()
		require.Nil(t, tr.Proxy)
		require.NotNil(t, tr.DialContext)
		_, err := tr.DialContext(t.Context(), "tcp", "[2001:db8::2]:443")
		require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
		_, err = client.R().SetContext(t.Context()).Get("https://[2001:db8::2]/")
		require.ErrorIs(t, err, nativeipv6.ErrSourceNotReady)
	}
	_, err = createReqClient("ipv6://[::1]")
	require.Error(t, err)
}

func TestNativeIPv6SchedulerMetadata(t *testing.T) {
	p := &service.Proxy{ID: 3, Host: "2001:db8::3", Protocol: nativeipv6.Scheme, Status: service.StatusActive}
	a := buildSchedulerMetadataAccount(service.Account{ID: 1, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Proxy: p, ProxyID: &p.ID, Status: service.StatusActive, Schedulable: true})
	require.Equal(t, p, a.Proxy)
	require.False(t, a.IsSchedulable())
	addr := netip.MustParseAddr(p.Host)
	nativeipv6.SetReady(addr, true)
	t.Cleanup(func() { nativeipv6.SetReady(addr, false) })
	require.True(t, a.IsSchedulable())
	require.NoError(t, a.ValidateInitialProxy())
}
