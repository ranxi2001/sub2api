//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestVideoReadInflightTurnPricing(t *testing.T) {
	ctx := context.Background()
	id := int64(7)
	const model = "gpt-6.3-astra"
	in, out, fast, perRequest := 1e-6, 2e-6, 3.0, 0.25
	pricing := ChannelModelPricing{Models: []string{model}, BillingMode: BillingModeToken, InputPrice: &in, OutputPrice: &out, FastMultiplier: &fast}
	group := &Group{ID: id, Platform: PlatformOpenAI, RateMultiplier: 2, ModelPricing: []ChannelModelPricing{pricing}}
	key := &APIKey{User: &User{ID: 1}, GroupID: &id, Group: group}
	svc := newInflightEstimateGateway(t, nil)
	// The gateway fixture reserves 1,000 output tokens for each turn.
	req := InflightEstimateRequest{Model: model, BodyBytes: 4000, Turns: 3, ExtraTurnBodyBytes: 2000}
	check := func(want float64) {
		t.Helper()
		got, ok := svc.EstimateInflightReservation(ctx, key, req)
		require.True(t, ok)
		require.InDelta(t, want, got, 1e-10)
	}
	// 1000 original tokens, then 500 frame tokens + the preceding outputs.
	total := float64(1000+2500+3500)*in + 3000*out
	check(total * 2)
	req.ServiceTier = "priority"
	check(total * 2 * fast)
	group.FreeOpenAIFast = true
	check(total * 2)
	group.FreeOpenAIFast = false
	group.ForceOpenAIFast = true
	req.ServiceTier = ""
	check(total * 2 * fast)
	group.ForceOpenAIFast = false
	req.ExtraTurnBodyBytes = 16 << 20
	check((float64(1000+202000+203000)*in + 3000*out) * 2)
	group.ModelPricing = []ChannelModelPricing{{Models: []string{model}, BillingMode: BillingModePerRequest, PerRequestPrice: &perRequest}}
	check(perRequest * 2)
}

func TestVideoReadTurnTierAndPartialUsageSettlement(t *testing.T) {
	for _, tc := range []struct {
		name                string
		freeFast, freeUltra bool
		wantCustomer        float64
	}{
		{"neither_free", false, false, 0.9},
		{"only_fast", true, false, 0.7},
		{"only_ultrafast", false, true, 0.5},
		{"both_free", true, true, 0.3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := &openAIRecordUsageLogRepoStub{inserted: true}
			users := &openAIRecordUsageUserRepoStub{}
			svc := newOpenAIRecordUsageServiceForTest(logs, users, &openAIRecordUsageSubRepoStub{}, nil)
			svc.resolver = NewModelPricingResolver(nil, svc.billingService)
			id := int64(8)
			const model = "gpt-6.2-astra"
			price, fast, ultra := 0.001, 3.0, 5.0
			key := &APIKey{ID: 2, GroupID: &id, Group: &Group{ID: id, Platform: PlatformOpenAI, Hydrated: true, Status: StatusActive, RateMultiplier: 1,
				FreeOpenAIFast: tc.freeFast, FreeOpenAIUltrafast: tc.freeUltra,
				ModelPricing: []ChannelModelPricing{{Models: []string{model}, BillingMode: BillingModeToken, InputPrice: &price, FastMultiplier: &fast, UltrafastMultiplier: &ultra}}}}
			// A failed final turn still reported usage. The aggregate must not be
			// charged a second time or billed at the last (standard) tier.
			result := &OpenAIForwardResult{RequestID: "video_partial", Model: model, ObservedUsageOnError: true, SLAExcluded: true, Usage: OpenAIUsage{InputTokens: 300},
				TurnUsages: []OpenAIUsage{
					{InputTokens: 100, RequestedServiceTier: "priority", ObservedServiceTier: "default", HasTurnServiceTier: true},
					{InputTokens: 100, RequestedServiceTier: "ultrafast", ObservedServiceTier: "default", HasTurnServiceTier: true},
					{InputTokens: 100, HasTurnServiceTier: true},
				}}
			err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{Result: result, APIKey: key, User: &User{ID: 11}, Account: &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeOAuth}})
			require.NoError(t, err)
			require.Equal(t, 1, logs.calls)
			require.Equal(t, 1, users.deductCalls)
			require.NotNil(t, logs.lastLog)
			require.True(t, logs.lastLog.SLAExcluded)
			require.Equal(t, 300, logs.lastLog.InputTokens)
			require.InDelta(t, 0.9, logs.lastLog.TotalCost, 1e-10)
			require.InDelta(t, tc.wantCustomer, logs.lastLog.ActualCost, 1e-10)
			require.Equal(t, "priority", result.TurnUsages[0].BillingServiceTier)
			require.Equal(t, "ultrafast", result.TurnUsages[1].BillingServiceTier)
			if tc.freeFast || tc.freeUltra {
				require.NotNil(t, logs.lastLog.CustomerCostDetails)
				require.Equal(t, tc.freeFast, logs.lastLog.CustomerCostDetails.FreeFast)
				require.Equal(t, tc.freeUltra, logs.lastLog.CustomerCostDetails.FreeUltrafast)
			}
		})
	}
}

func TestVideoReadAccountStatsTurns(t *testing.T) {
	id := int64(9)
	const model = "gpt-6.3-astra"
	low, high, flat := 0.001, 0.01, 0.35
	for _, tc := range []struct {
		name    string
		pricing ChannelModelPricing
		want    float64
	}{
		{"intervals_per_turn", ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: &low, Intervals: []PricingInterval{{MinTokens: 150, InputPrice: &high}}}, 0.2},
		{"flat_once", ChannelModelPricing{BillingMode: BillingModePerRequest, PerRequestPrice: &flat}, flat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.pricing
			p.Models = []string{model}
			p.Platform = PlatformOpenAI
			ch := Channel{ID: 1, Status: StatusActive, GroupIDs: []int64{id}, AccountStatsPricingRules: []AccountStatsPricingRule{{AccountIDs: []int64{1}, Pricing: []ChannelModelPricing{p}}}}
			channels := newTestChannelService(makeStandardRepo(ch, map[int64]string{id: PlatformOpenAI}))
			log := &UsageLog{}
			turns := []OpenAIUsage{{InputTokens: 100}, {InputTokens: 100}}
			applyAccountStatsCostWithTurns(context.Background(), log, channels, nil, 1, id, model, model, UsageTokens{InputTokens: 200}, turns, 7, time.Now(), true, 1)
			require.NotNil(t, log.AccountStatsCost)
			require.InDelta(t, tc.want, *log.AccountStatsCost, 1e-10)
		})
	}
}
