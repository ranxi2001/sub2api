package repository

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httpclient"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestInitialProxyBlockedRouteNeverUsesDirectTransport(t *testing.T) {
	var calls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { calls.Add(1); w.WriteHeader(http.StatusOK) }))
	t.Cleanup(upstream.Close)
	a := &service.Account{Extra: map[string]any{service.OAuthInitialProxyRequiredExtraKey: true}}
	a.GuardInitialProxy()
	blocked := a.Proxy.URL()
	require.NotEmpty(t, blocked)
	request, err := http.NewRequest(http.MethodGet, upstream.URL, nil)
	require.NoError(t, err)
	transport := NewHTTPUpstream(nil)
	response, err := transport.Do(request, blocked, 7, 1)
	require.Error(t, err)
	require.Nil(t, response)
	response, err = transport.DoWithTLS(request, blocked, 7, 1, &tlsfingerprint.Profile{Name: "synthetic"})
	require.Error(t, err)
	require.Nil(t, response)
	generic, err := httpclient.GetClient(httpclient.Options{ProxyURL: blocked})
	require.Error(t, err)
	require.Nil(t, generic)
	oauth, err := getSharedReqClient(reqClientOptions{ProxyURL: blocked})
	require.Error(t, err)
	require.Nil(t, oauth)
	claude, err := createReqClient(blocked)
	require.Error(t, err)
	require.Nil(t, claude)
	grok, err := createGrokHTTPClient(blocked, false)
	require.Error(t, err)
	require.Nil(t, grok)
	google, err := antigravity.NewClient(blocked)
	require.Error(t, err)
	require.Nil(t, google)
	require.Zero(t, calls.Load(), "none of the constructors may silently substitute a direct client")
}
