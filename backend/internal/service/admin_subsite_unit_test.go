//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type adminSubsiteSettingsStub struct {
	SettingRepository
	written map[string]string
}

func (repo *adminSubsiteSettingsStub) SetMultiple(_ context.Context, values map[string]string) error {
	repo.written = values
	return nil
}

func TestAdminSubsiteSettingsIsolation(t *testing.T) {
	repo := &adminSubsiteSettingsStub{}
	sites := NewSubsiteService(nil, &SettingService{settingRepo: repo})
	ctx := context.Background()
	require.NoError(t, sites.SaveCollaborationSettings(ctx, CollaborationSettings{TeamsEnabled: true}))
	require.Equal(t, map[string]string{"teams_enabled": "true"}, repo.written)
	require.NoError(t, sites.SaveSubsiteSettings(ctx, SubsiteSettings{
		SubsitesEnabled:                true,
		SubsiteOpeningFee:              2.5,
		SubsitePlatformPrefixMinLength: 5,
	}))
	require.NotContains(t, repo.written, "teams_enabled")
	require.Equal(t, "true", repo.written["subsites_enabled"])
	require.Equal(t, "2.5", repo.written[SettingKeySubsiteOpeningFee])
}
