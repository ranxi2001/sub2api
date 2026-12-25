package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type subsiteRateStub struct {
	rate   *float64
	err    error
	lookup [3]int64
}

func (stub *subsiteRateStub) GetUserGroupRate(_ context.Context, siteID, userID, groupID int64) (*float64, error) {
	stub.lookup = [3]int64{siteID, userID, groupID}
	return stub.rate, stub.err
}

func TestResolveSubsiteRates(t *testing.T) {
	for _, test := range []struct {
		name                     string
		minimum, personal        *float64
		sell                     float64
		override                 *float64
		markup, floor, effective float64
	}{
		{"personal beats explicit sale", nil, new(2.1), 3, new(.4), .5, 2, 2.1},
		{"explicit sale beats markups", nil, nil, 3, new(.4), .5, 2, 3},
		{"group markup beats site", nil, nil, 0, new(.4), .5, 2, 2.8},
		{"zero override beats site", nil, nil, 0, new(0.0), .5, 2, 2},
		{"site markup", nil, nil, 0, nil, .5, 2, 3},
		{"minimum below default", new(.8), nil, 0, nil, .25, .8, 1},
		{"minimum above default", new(3.0), nil, 0, new(.1), .5, 3, 3.3},
		{"zero minimum", new(0.0), nil, 0, nil, .5, 2, 3},
		{"negative minimum", new(-1.0), nil, 0, nil, .5, 2, 3},
		{"clamp personal without falling through", nil, new(.1), 3, new(.4), .5, 2, 2},
		{"clamp explicit sale", nil, nil, 1, new(.4), .5, 2, 2},
		{"negative override", nil, nil, 0, new(-.2), .5, 2, 2},
		{"negative site markup", nil, nil, 0, nil, -.5, 2, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			site := &Subsite{ID: 3, MarkupRate: test.markup}
			group := &Group{ID: 7, RateMultiplier: 2, SubsiteDistributable: true, SubsiteMinRateMultiplier: test.minimum}
			offer := SubsiteGroup{GroupID: group.ID, PricingGroup: group, Enabled: true, PurchaseMultiplier: 99, SellMultiplier: test.sell, MarkupOverride: test.override}
			reader := &subsiteRateStub{rate: test.personal}
			floor, effective, applied, err := ResolveSubsiteRates(t.Context(), site, offer, 5, reader)
			require.NoError(t, err)
			require.True(t, applied)
			require.Equal(t, [3]int64{3, 5, 7}, reader.lookup)
			require.Equal(t, test.floor, floor)
			require.Equal(t, test.effective, effective)
		})
	}
}

func TestSubsiteDistributionGateAndReaderFailure(t *testing.T) {
	site := &Subsite{ID: 3, MarkupRate: .1}
	group := &Group{ID: 7, RateMultiplier: 2, SubsiteMinRateMultiplier: new(.8)}
	offer := SubsiteGroup{GroupID: group.ID, PricingGroup: group, Enabled: true, SellMultiplier: 3}
	reader := &subsiteRateStub{err: errors.New("rate unavailable")}
	floor, effective, applied, err := ResolveSubsiteRates(t.Context(), site, offer, 5, reader)
	require.NoError(t, err)
	require.False(t, applied)
	require.Equal(t, 2.0, floor)
	require.Equal(t, 2.0, effective)
	require.Zero(t, reader.lookup)

	group.SubsiteDistributable = true
	_, _, applied, err = ResolveSubsiteRates(t.Context(), site, offer, 5, reader)
	require.ErrorIs(t, err, reader.err)
	require.False(t, applied)
	_, effective, applied, err = ResolveSubsiteRates(t.Context(), site, offer, 5, nil)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, 3.0, effective)
}

func TestSubsiteUsageSplitUsesBilledAmount(t *testing.T) {
	terms := &AgentBillingSnapshot{SubsiteID: new(int64(3)), GroupID: 7, CustomerRateMultiplier: 1, PurchaseMultiplier: .7, SellMultiplier: 1.5}
	usage := &UsageLog{GroupID: &terms.GroupID, RateMultiplier: 1, AgentPricing: terms}
	params := &postUsageBillingParams{User: &User{}, APIKey: &APIKey{}, Cost: &CostBreakdown{ActualCost: .12345678}}
	require.NoError(t, prepareAgentUsageBilling(t.Context(), "subsite", usage, params, &billingDeps{}))
	require.Equal(t, .18518517, params.Cost.ActualCost)
	require.Equal(t, .08641974, usage.AgentPricing.PurchaseAmount)
	require.Equal(t, .09876543, usage.AgentPricing.CommissionAmount)
	require.Zero(t, terms.CustomerCost)

	terms.SellMultiplier = .7864192
	usage.AgentPricing = terms
	require.NoError(t, prepareAgentUsageBilling(t.Context(), "markup", usage, params, &billingDeps{}))
}
