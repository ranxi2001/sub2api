//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type errorInsightsSettingsRepo struct {
	SettingRepository
	value string
}

func (r *errorInsightsSettingsRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	return map[string]string{SettingKeyErrorRequestsBalanceMode: r.value}, nil
}
func TestErrorInsightsSettingsDefaultAndExplicitStatus(t *testing.T) {
	for _, mode := range []string{"", "hide", "collapse", "unknown"} {
		s := &OpsService{settingRepo: &errorInsightsSettingsRepo{value: mode}}
		f := &OpsErrorLogFilter{UsageInsights: true}
		require.NoError(t, s.applyErrorInsightsSettings(context.Background(), f))
		expected := "hide"
		if mode == "collapse" {
			expected = mode
		}
		require.Equal(t, expected, f.BalanceMode)
		f.StatusCodes = []int{403}
		require.NoError(t, s.applyErrorInsightsSettings(context.Background(), f))
		require.Empty(t, f.BalanceMode)
		f = &OpsErrorLogFilter{}
		require.NoError(t, s.applyErrorInsightsSettings(context.Background(), f))
		require.Empty(t, f.BalanceMode, "other ops/user lists retain their previous semantics")
	}
}
func TestErrorInsightsSettingsPersist(t *testing.T) {
	for _, mode := range []string{"", "hide", "collapse"} {
		repo := &bmUpdateRepoStub{}
		svc := NewSettingService(repo, &config.Config{})
		require.NoError(t, svc.UpdateSettings(context.Background(), &SystemSettings{ErrorRequestsBalanceMode: mode}))
		require.Equal(t, NormalizeErrorRequestsBalanceMode(mode), repo.updates[SettingKeyErrorRequestsBalanceMode])
		require.Equal(t, NormalizeErrorRequestsBalanceMode(mode), svc.parseSettings(repo.updates).ErrorRequestsBalanceMode)
	}
}
