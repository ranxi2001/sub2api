//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type siteCatalogRepo struct {
	SubsiteRepository
	groups   []SubsiteGroup
	status   string
	personal *float64
}

func (r *siteCatalogRepo) GetUserGroupRate(context.Context, int64, int64, int64) (*float64, error) {
	return r.personal, nil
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
	groups := &siteCatalogGroupRepo{visibilityGroupRepo{groups: []Group{{ID: 5, Name: "Main-1.08x", RateMultiplier: 1}, {ID: 6, RateMultiplier: 1}, {ID: 7, RateMultiplier: 1}}}}
	groups.groups[0].SubsiteDistributable = true
	groups.groups[1].SubsiteDistributable = true
	sites := &siteCatalogRepo{status: "active", groups: []SubsiteGroup{
		{GroupID: 5, DisplayName: "Local", PricingGroup: &groups.groups[0], Enabled: true, PurchaseMultiplier: .7, SellMultiplier: 1.1},
		{GroupID: 6, PricingGroup: &groups.groups[1], Enabled: false, SellMultiplier: 2},
		{GroupID: 7, PricingGroup: &groups.groups[2], Enabled: true, SellMultiplier: 2},
	}}
	settings := NewSettingService(&stubTeamSettingRepo{values: map[string]string{"subsites_enabled": "true"}}, nil)
	svc := &APIKeyService{userRepo: &visibilityUserRepo{user: user}, groupRepo: groups, userSubRepo: &visibilitySubRepo{}, subsites: NewSubsiteService(sites, settings)}
	available, err := svc.GetAvailableGroups(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, available, 1)
	require.Equal(t, int64(5), available[0].ID)
	require.Equal(t, "Local", available[0].Name)
	require.Equal(t, 1.1, available[0].RateMultiplier)
	require.Equal(t, 1.0, groups.groups[0].RateMultiplier)
	sites.groups[0].DisplayName = ""
	available, err = svc.GetAvailableGroups(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, "Main", available[0].Name)
	require.Equal(t, 1.1, available[0].RateMultiplier)
	sites.groups[0].DisplayName = "Local"
	visible, restricted, err := svc.GetUserGroupVisibility(ctx, user.ID)
	require.NoError(t, err)
	require.True(t, restricted)
	require.Equal(t, map[int64]struct{}{5: {}}, visible)
	rates, err := svc.GetAgentSellingMultipliers(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, map[int64]float64{5: 1.1}, rates)
	groups.groups[0].RateMultiplier = .8
	sites.groups[0].SellMultiplier = 0
	sites.groups[0].MarkupOverride = new(.25)
	rates, err = svc.GetUserGroupRates(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, map[int64]float64{5: 1}, rates)
	sites.personal = new(1.5)
	rates, err = svc.GetUserGroupRates(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, map[int64]float64{5: 1.5}, rates)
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

func TestSubsiteBatchImageAppliesAbsoluteSaleOnce(t *testing.T) {
	svc, _, _, _, _ := newTestBatchImagePublicService(true)
	group := &Group{ID: 7, RateMultiplier: 2, AllowBatchImageGeneration: true, ImagePrice1K: new(.5), BatchImageDiscountMultiplier: 1, BatchImageHoldMultiplier: 1}
	svc.GroupRepo = &publicBatchImageGroupRepo{groups: map[int64]*Group{group.ID: group}}
	terms := &AgentBillingSnapshot{SubsiteID: new(int64(3)), GroupID: group.ID, CustomerRateMultiplier: 1, SellMultiplier: 1.5}
	owner := BatchImageOwner{GroupID: &group.ID, AgentPricing: terms}
	req := validBatchImageSubmitRequest()
	req.ImageSize = "1K"
	price, err := svc.resolvePricingSnapshot(t.Context(), owner, req, BatchImageProviderGeminiAPI, nil)
	require.NoError(t, err)
	require.Equal(t, 1.5, price.GroupRateMultiplier)
	require.Equal(t, .75, price.BillableUnitPrice)
}

func TestSubsitePlazaUsesLocalPublicAndPersonalPrices(t *testing.T) {
	site := &Subsite{ID: 9, Status: "active"}
	ctx := WithSubsiteTenant(t.Context(), site)
	settings := NewSettingService(&stubTeamSettingRepo{values: map[string]string{"subsites_enabled": "true"}}, nil)
	user := &User{ID: 1, SubsiteID: &site.ID}
	group := &Group{ID: 5, RateMultiplier: 0.08, SubsiteDistributable: true}
	repo := &siteCatalogRepo{status: "active", personal: new(0.1)}
	var groups []PlazaGroup
	for id := int64(5); id < 10; id++ {
		g := PlazaGroup{ID: id, Name: "Main-2x", SubscriptionType: SubscriptionTypeStandard, IsExclusive: id == 6, RateMultiplier: 0.08, I18n: GroupI18n{"en": {Name: "Standard", Description: "Info"}}}
		if id == 7 {
			g.SubscriptionType = SubscriptionTypeSubscription
		}
		groups = append(groups, g)
		if id != 9 {
			alias := "Local"
			if id == 8 {
				alias = ""
			}
			repo.groups = append(repo.groups, SubsiteGroup{GroupID: id, Enabled: id != 8, DisplayName: alias, PricingGroup: group, MarkupOverride: new(0.5)})
		}
	}
	svc := &APIKeyService{userRepo: &visibilityUserRepo{user: user}, subsites: NewSubsiteService(repo, settings)}
	visible, rates, err := svc.SubsitePlaza(ctx, 0, groups)
	require.NoError(t, err)
	require.Len(t, visible, 1)
	require.Equal(t, 0.12, visible[0].RateMultiplier)
	require.Equal(t, map[int64]float64{5: 0.12}, rates)
	name, desc := visible[0].I18n.Localize("en", visible[0].Name, "")
	require.Equal(t, "Local", name)
	require.Equal(t, "Info", desc)
	require.Equal(t, "Standard", groups[0].I18n["en"].Name)
	require.Equal(t, 0.08, groups[0].RateMultiplier)
	require.Equal(t, "Main-2x", groups[0].Name)
	user.AllowedGroups = []int64{6}
	visible, rates, err = svc.SubsitePlaza(ctx, 1, groups)
	require.NoError(t, err)
	require.Len(t, visible, 2)
	require.Equal(t, 0.12, visible[0].RateMultiplier)
	require.Equal(t, map[int64]float64{5: 0.1, 6: 0.1}, rates)
	_, _, err = svc.SubsitePlaza(WithSubsiteTenant(ctx, &Subsite{ID: 10, Status: "active"}), 1, groups)
	require.ErrorIs(t, err, ErrSubsiteForbidden)
	visible, rates, err = svc.SubsitePlaza(t.Context(), 0, groups)
	require.NoError(t, err)
	require.Nil(t, rates)
	require.Equal(t, groups, visible)
	repo.groups = nil
	visible, rates, err = svc.SubsitePlaza(ctx, 0, groups)
	require.NoError(t, err)
	require.Empty(t, visible)
	require.NotNil(t, rates)
}

func TestSubsiteGroupDisplayName(t *testing.T) {
	for _, tc := range []struct{ name, alias, want string }{
		{"【常规-stand】混池-1.08x", "", "【常规-stand】混池"},
		{"【SSS】PRO500-企业高级-0.17x", "  ", "【SSS】PRO500-企业高级"},
		{"【大厂-stand】CCMAX-现签-0注入-可蒸馏-2.4x", "", "【大厂-stand】CCMAX-现签-0注入-可蒸馏"},
		{"【S】PRO100-缓存99-0.11x", "", "【S】PRO100-缓存99"},
		{"混池-1.3x-缓存99 2x - ", "", "混池-缓存99"},
		{"Basic 0.098x Plus", "", "Basic Plus"},
		{" PRO500-0注入-缓存99- ", "", " PRO500-0注入-缓存99- "},
		{"2x", "", "2x"},
		{"【-0.15x】 ", "", "【-0.15x】 "},
		{"混池-1.08x", " 本地-2x ", "本地-2x"},
	} {
		name, translations := (SubsiteGroup{DisplayName: tc.alias}).displayName(tc.name, nil)
		require.Equal(t, tc.want, name, tc.name)
		require.Nil(t, translations)
	}
}

func TestSubsiteGroupDisplayNameLocales(t *testing.T) {
	shared := GroupI18n{
		"en": {Name: "Standard 2x", Description: "Info 2x"},
		"ja": {Name: "標準-0.15x-限定"},
		"fr": {Name: "1.3x"},
	}
	name, local := (SubsiteGroup{}).displayName("Main", shared)
	require.Equal(t, "Main", name)
	require.Equal(t, GroupI18n{
		"en": {Name: "Standard", Description: "Info 2x"},
		"ja": {Name: "標準-限定"},
		"fr": {Name: "1.3x"},
	}, local)
	require.Equal(t, "Standard 2x", shared["en"].Name)
	require.Equal(t, "標準-0.15x-限定", shared["ja"].Name)
}
