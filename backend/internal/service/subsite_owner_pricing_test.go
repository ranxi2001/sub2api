//go:build unit

package service

import (
	"context"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestSubsiteOpeningFieldErrors(t *testing.T) {
	repo := &openingFakeRepo{}
	settings := NewSettingService(&stubTeamSettingRepo{values: map[string]string{"subsites_enabled": "true"}}, nil)
	svc := NewSubsiteService(repo, settings)
	_, err := svc.OpenSite(context.Background(), 42, SubsiteOpeningInput{DomainMode: "platform"})
	require.Error(t, err)
	require.Equal(t, map[string]string{"site_name": "REQUIRED", "platform_prefix": "INVALID_PREFIX", "platform_suffix": "UNAVAILABLE"}, infraerrors.FromError(err).Metadata)
	require.Nil(t, repo.created)
}

type ownerPricingFake struct {
	SubsiteRepository
	SubsiteOwnerPricingStore
	override SubsiteOwnerOverride
	resolved []int64
}

func (repo *ownerPricingFake) OwnerGroups(context.Context, int64, int64) ([]SubsiteOwnerGroup, error) {
	return []SubsiteOwnerGroup{{GroupID: 7, DisplayName: "Local", MarkupOverride: repo.override.MarkupOverride, SellMultiplier: repo.override.SellMultiplier}}, nil
}

func (repo *ownerPricingFake) ResolveOwnerPrices(_ context.Context, _ int64, ids []int64) (map[int64]SubsiteOwnerPrice, error) {
	repo.resolved = ids
	return map[int64]SubsiteOwnerPrice{7: {Floor: 1.2, EffectiveSellMultiplier: 1.5, Source: "user"}}, nil
}

func (repo *ownerPricingFake) SetOwnerOverride(_ context.Context, _, _, _ int64, override SubsiteOwnerOverride) error {
	repo.override = override
	return nil
}

func TestSubsiteOwnerPricing(t *testing.T) {
	ctx := context.Background()
	repo := &ownerPricingFake{}
	svc := NewSubsiteService(repo, nil)
	zero, negative := 0.0, -1.0
	require.Error(t, svc.SetOwnerMarkup(ctx, 1, 2, nil))
	require.Error(t, svc.SetOwnerMarkup(ctx, 1, 2, &negative))
	require.Error(t, svc.SetOwnerOverride(ctx, 1, 2, 7, SubsiteOwnerOverride{MarkupOverride: &zero, SellMultiplier: &zero}))
	require.Error(t, svc.SetOwnerOverride(ctx, 1, 2, 7, SubsiteOwnerOverride{SellMultiplier: &negative}))
	require.Error(t, svc.SetOwnerOverride(ctx, 1, 2, 7, SubsiteOwnerOverride{SellMultiplier: &zero}))
	require.NoError(t, svc.SetOwnerOverride(ctx, 1, 2, 7, SubsiteOwnerOverride{MarkupOverride: &zero}))
	groups, err := svc.OwnerGroups(ctx, 1, 2)
	require.NoError(t, err)
	require.Equal(t, []int64{7}, repo.resolved)
	require.Len(t, groups, 1)
	require.Equal(t, &zero, groups[0].MarkupOverride)
	require.Equal(t, SubsiteOwnerPrice{Floor: 1.2, EffectiveSellMultiplier: 1.5, Source: "user"}, groups[0].SubsiteOwnerPrice)
	require.NoError(t, svc.SetOwnerOverride(ctx, 1, 2, 7, SubsiteOwnerOverride{}))
	require.Equal(t, SubsiteOwnerOverride{}, repo.override)
	alias := "Local label"
	require.NoError(t, svc.SetOwnerOverride(ctx, 1, 2, 7, SubsiteOwnerOverride{DisplayName: &alias}))
	require.Equal(t, &alias, repo.override.DisplayName)
}
