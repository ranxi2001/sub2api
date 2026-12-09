//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrepareAgentUsageBillingAppliesMultiplierToCustomerOnly(t *testing.T) {
	groupID := int64(7)
	terms := &AgentBillingSnapshot{AgentUserID: 9, GroupID: groupID, PurchaseMultiplier: .7, SellMultiplier: .9}
	usage := &UsageLog{UserID: 11, APIKeyID: 13, RequestID: "agent-billing", GroupID: &groupID, TotalCost: 10, ActualCost: 9, RateMultiplier: .8, AgentPricing: terms}
	cost := &CostBreakdown{TotalCost: 10, ActualCost: 10, BillingMode: string(BillingModeToken)}
	account := &Account{}
	p := &postUsageBillingParams{Cost: cost, APIKey: &APIKey{ID: 13}, User: &User{ID: 11}, Account: account}
	require.NoError(t, prepareAgentUsageBilling(context.Background(), usage.RequestID, usage, p, &billingDeps{}))
	require.Equal(t, 9.0, p.Cost.ActualCost)
	require.Equal(t, 7.0, usage.AgentPricing.PurchaseAmount)
	require.Equal(t, 2.0, usage.AgentPricing.CommissionAmount)
	require.Equal(t, 9.0, usage.ActualCost)
	require.InDelta(t, .72, usage.RateMultiplier, 1e-12)
	require.Equal(t, 10.0, usage.TotalCost, "account-side model cost remains the existing base cost")
}

func TestAgentBillingTermsFreezeCustomerRateAndRejectBadMultipliers(t *testing.T) {
	terms := &AgentBillingSnapshot{AgentUserID: 3, GroupID: 4, PurchaseMultiplier: .7, SellMultiplier: .9, CustomerRateMultiplier: 1.2}
	ctx := WithAgentBillingTerms(context.Background(), terms)
	require.Same(t, terms, AgentBillingTermsFromContext(ctx))
	require.Equal(t, 1.08, terms.CustomerRateMultiplier*terms.SellMultiplier)
	for _, rate := range []float64{-1, 101} {
		require.Error(t, validateAgentRateMultiplier(rate))
	}
	require.NoError(t, validateAgentRateMultiplier(.123456))
	require.Error(t, validateAgentRateMultiplier(.1234567))
}

func TestAgentGatewayRecordUsageKeepsProcurementAndAppliesSaleOnce(t *testing.T) {
	for _, platform := range []string{PlatformAnthropic, PlatformOpenAI} {
		t.Run(platform, func(t *testing.T) {
			logs := &openAIRecordUsageLogRepoStub{inserted: true}
			billing := &openAIRecordUsageBillingRepoStub{}
			users := &openAIRecordUsageUserRepoStub{}
			subs := &openAIRecordUsageSubRepoStub{}
			group := &Group{ID: 7, Platform: platform, RateMultiplier: 1, SubscriptionType: SubscriptionTypeStandard, ImageRateMultiplier: 1, VideoRateMultiplier: 1}
			key := &APIKey{ID: 13, UserID: 11, GroupID: &group.ID, Group: group, Quota: 100}
			account := &Account{ID: 21, Platform: platform, Type: AccountTypeAPIKey}
			user := &User{ID: 11}
			var run func() error
			if platform == PlatformAnthropic {
				gateway := newGatewayRecordUsageServiceWithBillingRepoForTest(logs, billing, users, subs)
				run = func() error {
					return gateway.RecordUsage(context.Background(), &RecordUsageInput{APIKey: key, User: user, Account: account, Result: &ForwardResult{RequestID: "agent-request", Model: "claude-sonnet-4", Usage: ClaudeUsage{InputTokens: 1000000, OutputTokens: 1000}}})
				}
			} else {
				gateway := newOpenAIRecordUsageServiceForTest(logs, users, subs, nil)
				gateway.usageBillingRepo = billing
				run = func() error {
					return gateway.RecordUsage(context.Background(), &OpenAIRecordUsageInput{APIKey: key, User: user, Account: account, Result: &OpenAIForwardResult{RequestID: "agent-request", Model: "gpt-5", Usage: OpenAIUsage{InputTokens: 1000000, OutputTokens: 1000}}})
				}
			}
			require.NoError(t, run())
			base := billing.lastCmd.BalanceCost
			procurement := logs.lastLog.TotalCost
			require.Greater(t, base, 0.0)
			key.AgentPricing = &AgentBillingSnapshot{AgentUserID: 9, GroupID: 7, PurchaseMultiplier: .7, SellMultiplier: .9, CustomerRateMultiplier: 1}
			require.NoError(t, run())
			require.Equal(t, QuantizeUsageBillingAmount(base*.9), billing.lastCmd.BalanceCost)
			require.Equal(t, procurement, logs.lastLog.TotalCost)
			require.Equal(t, QuantizeUsageBillingAmount(base*.7), billing.lastCmd.AgentPricing.PurchaseAmount)
			require.InDelta(t, billing.lastCmd.BalanceCost, billing.lastCmd.AgentPricing.PurchaseAmount+billing.lastCmd.AgentPricing.CommissionAmount, 1e-12)
			require.Zero(t, key.AgentPricing.CustomerCost, "the shared request terms are immutable")
		})
	}
}

func TestAgentFinalPricingHandlesZeroAndMediaMinimum(t *testing.T) {
	for _, price := range []struct{ purchase, sale float64 }{{0, 0}, {.7, .9}, {1, 1}, {1, 2}} {
		gid := int64(7)
		terms := &AgentBillingSnapshot{AgentUserID: 9, GroupID: gid, PurchaseMultiplier: price.purchase, SellMultiplier: price.sale}
		cost := &CostBreakdown{TotalCost: .005, ActualCost: .01, BillingMode: string(BillingModeToken)}
		usage := &UsageLog{GroupID: &gid, AgentPricing: terms, RateMultiplier: 1, CustomerCostDetails: &CustomerCostDetails{ActualCost: .01, Multiplier: 1, ImageMinimumCharge: .01, ImageMinimumChargeAdjustment: .005}}
		params := &postUsageBillingParams{User: &User{ID: 11}, APIKey: &APIKey{ID: 13}, Cost: cost}
		require.NoError(t, prepareAgentUsageBilling(context.Background(), "minimum", usage, params, &billingDeps{}))
		require.Equal(t, QuantizeUsageBillingAmount(.01*price.sale), cost.ActualCost)
		require.Equal(t, .005, cost.TotalCost)
		require.InDelta(t, cost.ActualCost, usage.AgentPricing.PurchaseAmount+usage.AgentPricing.CommissionAmount, 1e-12)
	}
}

func TestAgentPriceKeepsPenaltyReceiptConsistent(t *testing.T) {
	gid := int64(7)
	original := &ProbePenaltyReceipt{ActualCost: 10, MinimumCharge: 10, Adjustment: 4, OriginalOutputTokens: 2, BillingOutputTokens: 6, OutputTokenPrice: 1}
	details := &CustomerCostDetails{Version: 4, TotalCost: 6, Multiplier: 1, ActualCost: 10, ProbePenalty: original}
	usage := &UsageLog{GroupID: &gid, RateMultiplier: 1, CustomerCostDetails: details, AgentPricing: &AgentBillingSnapshot{AgentUserID: 9, GroupID: gid, PurchaseMultiplier: .7, SellMultiplier: .9}}
	params := &postUsageBillingParams{Cost: &CostBreakdown{ActualCost: 10}, User: &User{ID: 11}, APIKey: &APIKey{ID: 13}}
	require.NoError(t, prepareAgentUsageBilling(context.Background(), "penalty", usage, params, &billingDeps{}))
	require.Equal(t, 9.0, usage.CustomerCostDetails.ProbePenalty.ActualCost)
	require.Equal(t, 3.6, usage.CustomerCostDetails.ProbePenalty.Adjustment)
	require.Equal(t, 10.0, original.ActualCost, "do not mutate the original receipt")
}
