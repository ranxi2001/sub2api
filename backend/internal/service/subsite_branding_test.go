//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestSubsitePublicSettingsAreIsolatedAndFeaturesDefaultOff(t *testing.T) {
	repo := &settingPublicRepoStub{values: map[string]string{SettingKeySiteName: "Main brand", SettingKeyCustomMenuItems: `[{"url":"https://main.example.org"}]`, SettingKeyBalanceLowNotifyRechargeURL: "https://main.example.org/pay", "subsites_enabled": "true", SettingKeyTeamsEnabled: "true"}}
	svc := NewSettingService(repo, &config.Config{})
	ctx := context.Background()
	site := &Subsite{ID: 7, Status: "active", SiteName: "Synthetic brand", LogoURL: "https://example.com/logo.png"}
	branded, err := svc.GetPublicSettings(WithSubsiteTenant(ctx, site))
	require.NoError(t, err)
	require.Equal(t, "Synthetic brand", branded.SiteName)
	require.Equal(t, &site.ID, branded.SubsiteID)
	require.Equal(t, "[]", branded.CustomMenuItems)
	require.Equal(t, "/purchase", branded.BalanceLowNotifyRechargeURL)
	require.True(t, branded.TeamsEnabled)
	require.True(t, branded.SubsitesEnabled)
	main, err := svc.GetPublicSettings(ctx)
	require.NoError(t, err)
	require.Equal(t, "Main brand", main.SiteName)
	require.Nil(t, main.SubsiteID)
	require.Contains(t, main.CustomMenuItems, "main.example.org")
	require.Equal(t, "https://main.example.org/pay", main.BalanceLowNotifyRechargeURL)
	repo.values["subsites_enabled"] = "false"
	_, err = svc.GetPublicSettings(WithSubsiteTenant(ctx, site))
	require.ErrorIs(t, err, ErrSubsiteUnavailable)
	off, err := NewSettingService(&settingPublicRepoStub{values: map[string]string{}}, &config.Config{}).GetPublicSettings(ctx)
	require.NoError(t, err)
	require.False(t, off.TeamsEnabled)
	require.False(t, off.SubsitesEnabled)
}
