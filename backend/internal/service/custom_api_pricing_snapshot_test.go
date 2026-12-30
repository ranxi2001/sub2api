//go:build unit

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCustomAPISnapshotSubmittedTariff(t *testing.T) {
	ctx := context.Background()
	created := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", Unit: "second", PerRequest: catalogUSD(0.1)})
	_, billing := catalogBilling(t, edit)
	gateway := &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
	gid := int64(9)
	key := &APIKey{GroupID: &gid, Group: &Group{ID: gid, RateMultiplier: 2}, User: &User{ID: 10}}
	task := CustomAPITask{ID: 42, API: "video", GroupID: &gid, Model: edit.Model, CreatedAt: created,
		Data: CustomAPITaskData{Meter: CustomAPIMeter{Kind: CustomAPIPerUnit, Unit: "second", Units: 3}}}
	require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, &task, key, &Account{}, nil, nil))

	raw, err := json.Marshal(task.Data)
	require.NoError(t, err)
	task.Data = CustomAPITaskData{}
	require.NoError(t, json.Unmarshal(raw, &task.Data))
	task.Data.Meter.Units = 8

	edit.Tariff.PerRequest = catalogUSD(0.5)
	_, repriced := catalogBilling(t, edit)
	gateway = &OpenAIGatewayService{billingService: repriced, resolver: NewModelPricingResolver(nil, repriced)}
	tasks := NewCustomUpstreamService(nil, &customAPITasks{key: key}, customAPIGroups{}, nil, customAPIAccounts{})
	input, err := tasks.Settlement(ctx, &task)
	require.NoError(t, err)
	cost, err := gateway.calculateOpenAIRecordUsageCost(WithPricingTask(ctx, input.Result.PricingTask), input.Result,
		input.APIKey, []string{edit.Model}, 2, 1, 1, 1, UsageTokens{}, "", nil, false, input.PricingAt)
	require.NoError(t, err)
	require.InDelta(t, 0.8, cost.TotalCost, 1e-12)
	require.InDelta(t, 1.6, cost.ActualCost, 1e-12)
	require.Contains(t, cost.PricingRule, "8 second")
	task.Data.Pricing = nil
	legacy, err := tasks.Settlement(ctx, &task)
	require.NoError(t, err)
	cost, err = gateway.calculateOpenAIRecordUsageCost(ctx, legacy.Result, legacy.APIKey, []string{edit.Model},
		2, 1, 1, 1, UsageTokens{}, "", nil, false, legacy.PricingAt)
	require.NoError(t, err)
	require.InDelta(t, 4, cost.TotalCost, 1e-12, "a task created before the upgrade uses live pricing")
}

func TestCustomAPISnapshotAgentSettlementRetry(t *testing.T) {
	ctx := context.Background()
	created := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC",
		Expression: `choose(hour == 9 && param("size") == "large" && header("x-plan") == "gold", units * 0.1, units)`})
	_, bills := catalogBilling(t, edit)
	g := &Group{ID: 9, Platform: PlatformOpenAI, RateMultiplier: 4}
	agent := &AgentBillingSnapshot{GroupID: g.ID, AgentUserID: 8, CustomerRateMultiplier: 1.5, PurchaseMultiplier: .6, SellMultiplier: .8}
	key := &APIKey{ID: 1, GroupID: &g.ID, Group: g, User: &User{ID: 10}, AgentPricing: agent}
	task := CustomAPITask{ID: 2, API: "video", GroupID: &g.ID, AccountID: 7, Model: "custom-video-alias", UpstreamModel: edit.Model, CreatedAt: created,
		Data: CustomAPITaskData{Meter: CustomAPIMeter{Kind: CustomAPIPerUnit, Unit: "second", Units: 3}, AgentPricing: agent, FundingLeaseID: "fixture-lease"}}
	gateway := &OpenAIGatewayService{billingService: bills, resolver: NewModelPricingResolver(nil, bills)}
	require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, &task, key, &Account{}, http.Header{"X-Plan": {"gold"}}, []byte(`{"size":"large","prompt":"private"}`)))
	data, err := json.Marshal(task.Data)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private")
	task.Data = CustomAPITaskData{}
	require.NoError(t, json.Unmarshal(data, &task.Data))
	task.Data.Meter.Units = 8
	key.AgentPricing, g.RateMultiplier = nil, 99
	logs, ledger := &openAIRecordUsageLogRepoStub{inserted: true}, &openAIRecordUsageBillingRepoStub{}
	restarted := newOpenAIRecordUsageServiceForTest(logs, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	restarted.usageBillingRepo = ledger
	tasks := NewCustomUpstreamService(nil, &customAPITasks{key: key}, customAPIGroups{}, nil, customAPIAccounts{})
	var fingerprint string
	for attempt := 0; attempt < 2; attempt++ {
		input, err := tasks.Settlement(ctx, &task)
		require.NoError(t, err)
		require.NoError(t, restarted.RecordUsage(ctx, input))
		require.Equal(t, "custom-api:video:2", ledger.lastCmd.RequestID)
		require.Equal(t, "fixture-lease", ledger.lastCmd.FundingLeaseID)
		require.InDelta(t, .96, ledger.lastCmd.BalanceCost, 1e-12)
		require.InDelta(t, .72, ledger.lastCmd.AgentPricing.PurchaseAmount, 1e-12)
		if attempt == 0 {
			fingerprint = ledger.lastCmd.RequestFingerprint
		}
		require.NotEmpty(t, fingerprint)
		require.Equal(t, fingerprint, ledger.lastCmd.RequestFingerprint)
		ledger.result = &UsageBillingApplyResult{Applied: false} // The persisted ID was already charged.
	}
	require.Equal(t, 2, ledger.calls)
}

func TestCustomAPISnapshotFailedRuleNeverRecordsFreeUsage(t *testing.T) {
	ctx := context.Background()
	edit := testCatalogEdit(&CatalogTariff{Mode: "expression", Timezone: "UTC", Expression: `choose(units > 5, -1, units)`})
	_, bills := catalogBilling(t, edit)
	logs, ledger := &openAIRecordUsageLogRepoStub{inserted: true}, &openAIRecordUsageBillingRepoStub{}
	gateway := newOpenAIRecordUsageServiceForTest(logs, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	gateway.billingService, gateway.usageBillingRepo = bills, ledger
	key := &APIKey{ID: 1, User: &User{ID: 10}}
	task := CustomAPITask{ID: 1, API: "video", Model: edit.Model, CreatedAt: time.Now(),
		Data: CustomAPITaskData{Meter: CustomAPIMeter{Kind: CustomAPIPerUnit, Units: 1}}}
	require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, &task, key, &Account{}, nil, nil))
	task.Data.Meter.Units = 6
	tasks := NewCustomUpstreamService(nil, &customAPITasks{key: key}, nil, nil, customAPIAccounts{})
	input, err := tasks.Settlement(ctx, &task)
	require.NoError(t, err)
	require.ErrorIs(t, gateway.RecordUsage(ctx, input), errUnbillableCatalogTariff)
	require.Zero(t, ledger.calls)
	require.Zero(t, logs.calls)
	task.Data.Pricing = json.RawMessage(`{"version":2}`)
	_, err = tasks.Settlement(ctx, &task)
	require.ErrorIs(t, err, errInvalidCustomAPITaskPrice)
}

func TestCustomAPISnapshotFrozenGroupRatesAndZero(t *testing.T) {
	for _, test := range []struct {
		name  string
		entry ChannelModelPricing
		meter CustomAPIMeter
		want  float64
	}{
		{name: "token", entry: ChannelModelPricing{BillingMode: BillingModeToken, InputPrice: catalogUSD(.002), OutputPrice: catalogUSD(.003), CacheReadPrice: catalogUSD(.001)},
			meter: CustomAPIMeter{Kind: CustomAPIPerToken, Input: 100, Cached: 20, Output: 30}, want: .27},
		{name: "explicit zero", entry: ChannelModelPricing{BillingMode: BillingModePerRequest, PerRequestPrice: catalogUSD(0)},
			meter: CustomAPIMeter{Kind: CustomAPIPerRequest, Units: 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			billing := NewBillingService(nil, nil)
			gateway := &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing)}
			test.entry.Models = []string{"custom-model"}
			group := &Group{ID: 9, RateMultiplier: 2, ModelPricing: []ChannelModelPricing{test.entry}}
			key := &APIKey{GroupID: &group.ID, Group: group, User: &User{ID: 10}}
			task := CustomAPITask{API: "custom", Model: "custom-model", GroupID: &group.ID, CreatedAt: time.Now(),
				Data: CustomAPITaskData{Meter: CustomAPIMeter{Kind: test.meter.Kind}}}
			require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, &task, key, &Account{}, nil, nil))
			task.Data.Meter = test.meter
			group.RateMultiplier, group.ModelPricing = 3, nil
			tasks := NewCustomUpstreamService(nil, &customAPITasks{key: key}, customAPIGroups{}, nil, customAPIAccounts{})
			input, err := tasks.Settlement(ctx, &task)
			require.NoError(t, err)
			cost, err := gateway.calculateOpenAIRecordUsageCost(ctx, input.Result, input.APIKey, []string{task.Model}, 3,
				1, 1, 1, input.Result.Usage.billingUsageTokens(), "", nil, false, input.PricingAt)
			require.NoError(t, err)
			require.InDelta(t, test.want, cost.TotalCost, 1e-12)
			require.InDelta(t, test.want*2, cost.ActualCost, 1e-12)
		})
	}
}
