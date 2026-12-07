package config

import (
	"context"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestRetiredAstraBorrowSettingsAreIgnored(t *testing.T) {
	old := AstraRoutingSettings{CookiePool: CodexGatewayPinConfig{Enabled: true, RotateNodes: true, SourceAccountIDs: []int64{299}, TargetAccountIDs: []int64{300}}, WSSession: CodexWSAnchorConfig{Enabled: true, AccountIDs: []int64{300}}}
	resolved, err := ResolveAstraDependencies(old)
	require.NoError(t, err)
	require.Empty(t, resolved.CookiePool)
	require.True(t, resolved.WSSession.Enabled)
	resolved.WSSession.AccountIDs[0] = 1
	require.Equal(t, int64(300), old.WSSession.AccountIDs[0])
	cfg := &Config{}
	cfg.Gateway.CodexGatewayPin = old.CookiePool
	require.Empty(t, cfg.AstraRouting(context.Background()).CookiePool)
	cfg.SetAstraRoutingLoader(func(context.Context) AstraRoutingSettings { return old })
	require.Empty(t, cfg.AstraRouting(context.Background()).CookiePool)
}
