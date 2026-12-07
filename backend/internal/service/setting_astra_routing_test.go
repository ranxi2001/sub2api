package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type astraSettingsRepo struct {
	*codexPolicyMigrationRepoStub
	failure error
}

func (r *astraSettingsRepo) Set(ctx context.Context, k, v string) error {
	if r.failure != nil {
		return r.failure
	}
	return r.codexPolicyMigrationRepoStub.Set(ctx, k, v)
}
func TestAstraGatewaySettingsPersistAndApply(t *testing.T) {
	repo := &astraSettingsRepo{codexPolicyMigrationRepoStub: &codexPolicyMigrationRepoStub{values: map[string]string{}}}
	cfg := &config.Config{}
	cfg.Gateway.OpenAIWS = config.GatewayOpenAIWSConfig{Enabled: true, OAuthEnabled: true, ResponsesWebsocketsV2: true}
	svc := NewSettingService(repo, cfg)
	initial, err := svc.GetAstraRouting(t.Context())
	require.NoError(t, err)
	require.False(t, initial.CookiePool.Enabled)
	require.False(t, initial.CookiePool.IPAffinity)
	initial.CookiePool = config.CodexGatewayPinConfig{Enabled: true, IPAffinity: true, SourceAccountIDs: []int64{299}, TargetAccountIDs: []int64{300}}
	initial.WSSession = config.CodexWSAnchorConfig{Enabled: true, AccountIDs: []int64{300}}
	saved, err := svc.SetAstraRouting(t.Context(), initial)
	require.NoError(t, err)
	require.NotEmpty(t, saved.Revision)
	require.False(t, cfg.AstraRouting(t.Context()).CookiePool.Enabled)
	require.False(t, cfg.Gateway.CodexGatewayPin.Enabled, "immutable startup config")
	cfg2 := &config.Config{}
	_ = NewSettingService(repo, cfg2)
	require.Equal(t, saved, cfg2.AstraRouting(t.Context()), "survives process initialization")
	repo.failure = errors.New("database unavailable")
	changed := saved
	changed.CookiePool.Enabled = false
	changed.WSSession.Enabled = false
	_, err = svc.SetAstraRouting(t.Context(), changed)
	require.Error(t, err)
	require.True(t, cfg.AstraRouting(t.Context()).WSSession.Enabled, "failed save must not change runtime")
	repo.failure = nil
	disabled, err := svc.SetAstraRouting(t.Context(), changed)
	require.NoError(t, err)
	require.NotEqual(t, saved.Revision, disabled.Revision)
	require.False(t, cfg.AstraRouting(t.Context()).CookiePool.Enabled)
	svc.astraRoutingExpires = time.Time{}
	require.Equal(t, disabled, cfg.AstraRouting(t.Context()))
	changed.CookiePool.Enabled = true
	changed.CookiePool.TargetAccountIDs = []int64{299}
	_, err = svc.SetAstraRouting(t.Context(), changed)
	require.NoError(t, err)
	require.Empty(t, cfg.AstraRouting(t.Context()).CookiePool)
}
