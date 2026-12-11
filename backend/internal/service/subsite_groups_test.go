//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type siteCatalogRepo struct {
	SubsiteRepository
	groups []SubsiteGroup
	status string
}

func (r *siteCatalogRepo) Get(context.Context, int64) (*Subsite, error) {
	return &Subsite{ID: 9, Status: r.status}, nil
}
func (r *siteCatalogRepo) Groups(context.Context, int64) ([]SubsiteGroup, error) {
	return r.groups, nil
}

type siteCatalogGroupRepo struct{ visibilityGroupRepo }

func (r *siteCatalogGroupRepo) GetByID(_ context.Context, id int64) (*Group, error) {
	for _, g := range r.groups {
		if g.ID == id {
			return &g, nil
		}
	}
	return nil, ErrGroupNotFound
}

func TestSubsiteCatalogVisibilityBindingAndSalePriceAgree(t *testing.T) {
	ctx := context.Background()
	id := int64(9)
	user := &User{ID: 1, SubsiteID: &id}
	groups := &siteCatalogGroupRepo{visibilityGroupRepo{groups: []Group{{ID: 5, RateMultiplier: 1}, {ID: 6, RateMultiplier: 1}, {ID: 7, RateMultiplier: 1}}}}
	sites := &siteCatalogRepo{status: "active", groups: []SubsiteGroup{{GroupID: 5, Enabled: true, PurchaseMultiplier: .7, SellMultiplier: 1.1}, {GroupID: 6, Enabled: false, SellMultiplier: 2}}}
	settings := NewSettingService(&stubTeamSettingRepo{values: map[string]string{"subsites_enabled": "true"}}, nil)
	svc := &APIKeyService{userRepo: &visibilityUserRepo{user: user}, groupRepo: groups, userSubRepo: &visibilitySubRepo{}, subsites: NewSubsiteService(sites, settings)}
	available, err := svc.GetAvailableGroups(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, available, 1)
	require.Equal(t, int64(5), available[0].ID)
	visible, restricted, err := svc.GetUserGroupVisibility(ctx, user.ID)
	require.NoError(t, err)
	require.True(t, restricted)
	require.Equal(t, map[int64]struct{}{5: {}}, visible)
	rates, err := svc.GetAgentSellingMultipliers(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, map[int64]float64{5: 1.1}, rates)
	require.True(t, svc.canUserBindGroup(ctx, user, &groups.groups[0]))
	require.False(t, svc.canUserBindGroup(ctx, user, &groups.groups[1]))
	require.False(t, svc.canUserBindGroup(ctx, user, &groups.groups[2]))
	sites.status = "suspended"
	_, err = svc.GetAvailableGroups(ctx, user.ID)
	require.ErrorIs(t, err, ErrSubsiteUnavailable)
	_, _, err = svc.GetUserGroupVisibility(ctx, user.ID)
	require.ErrorIs(t, err, ErrSubsiteUnavailable)
	require.False(t, svc.canUserBindGroup(ctx, user, &groups.groups[0]))
}
