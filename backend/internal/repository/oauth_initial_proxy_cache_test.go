//go:build unit

package repository

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/proxyurl"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestInitialProxyCacheHydrationAndMetadata(t *testing.T) {
	id := int64(41)
	a := service.Account{ID: 5, ProxyID: &id, Proxy: &service.Proxy{ID: id, Host: "192.0.2.41", Protocol: "http", Port: 8080, Status: service.StatusActive, Username: "fixture", Password: "fixture"}, Extra: map[string]any{service.OAuthInitialProxyRequiredExtraKey: true}}
	meta := buildSchedulerMetadataAccount(a)
	require.Empty(t, meta.Proxy.Password)
	require.Empty(t, meta.Proxy.Username)
	for _, v := range []service.Account{a, meta} {
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		saved, err := decodeCachedAccountPayload(string(raw))
		require.NoError(t, err)
		require.True(t, saved.RequireInitialProxy())
		require.NoError(t, saved.ValidateInitialProxy())
		require.True(t, saved.Proxy.RequireValid)
	}
	a.Proxy = nil
	raw, err := json.Marshal(a)
	require.NoError(t, err)
	saved, err := decodeCachedAccountPayload(string(raw))
	require.NoError(t, err)
	_, _, err = proxyurl.Parse(saved.Proxy.URL())
	require.Error(t, err)
}
