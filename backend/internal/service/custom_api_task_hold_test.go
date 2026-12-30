//go:build unit

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type customTaskUsageLedger struct {
	UsageBillingRepository
	DurableUsageBillingRepository
	settled bool
	command *UsageBillingCommand
	usage   *UsageLog
}

func (r *customTaskUsageLedger) ApplyUsage(_ context.Context, command *UsageBillingCommand, usage *UsageLog) (*UsageBillingRecovery, error) {
	r.command, r.usage = command, usage
	return &UsageBillingRecovery{Settled: r.settled}, nil
}

func TestQuoteCustomTaskHold(t *testing.T) {
	ctx := context.Background()
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", Unit: "second", PerRequest: catalogUSD(.1)})
	_, billing := catalogBilling(t, edit)
	group := &Group{ID: 4, RateMultiplier: 2}
	key := &APIKey{ID: 8, UserID: 17, User: &User{ID: 17}, Group: group, GroupID: &group.ID}
	gateway := &OpenAIGatewayService{billingService: billing, resolver: NewModelPricingResolver(nil, billing), usageBillingRepo: &customTaskUsageLedger{}}
	for _, tc := range []struct {
		name          string
		units, amount float64
	}{
		{name: "measured on submit", units: 5, amount: 1},
		{name: "response-only metric", units: 0, amount: .2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meter := CustomAPIMeter{Kind: CustomAPIPerUnit, Unit: "second", Units: tc.units}
			task := &CustomAPITask{API: "video", UserID: 17, APIKeyID: 8, GroupID: &group.ID, Model: edit.Model,
				CreatedAt: time.Now(), Data: CustomAPITaskData{Meter: meter}}
			require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, task, key, &Account{}, nil, nil))
			hold, err := gateway.QuoteCustomTaskHold(ctx, task, key, nil, 100, 0)
			require.NoError(t, err)
			require.NotEmpty(t, hold.ID)
			require.Equal(t, tc.amount, hold.Amount)
			require.Equal(t, int64(17), hold.UserID)
			require.Equal(t, int64(8), hold.APIKeyID)
			require.Equal(t, &group.ID, hold.GroupID)
			require.Equal(t, meter, task.Data.Meter, "admission guessing must not change measured usage")
		})
	}

	simple := &OpenAIGatewayService{cfg: &config.Config{RunMode: config.RunModeSimple}}
	hold, err := simple.QuoteCustomTaskHold(ctx, &CustomAPITask{}, key, nil, 0, 0)
	require.NoError(t, err)
	require.Nil(t, hold)
	standard := &OpenAIGatewayService{}
	_, err = standard.QuoteCustomTaskHold(ctx, &CustomAPITask{}, key, nil, 0, 0)
	require.ErrorIs(t, err, ErrBillingServiceUnavailable)
}

func TestCustomTaskHoldRequiresCanonicalSettlement(t *testing.T) {
	ctx := context.Background()
	edit := testCatalogEdit(&CatalogTariff{Mode: "per_request", Unit: "second", PerRequest: catalogUSD(.1)})
	_, billing := catalogBilling(t, edit)
	logs := &openAIRecordUsageLogRepoStub{}
	gateway := newOpenAIRecordUsageServiceForTest(logs, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	gateway.cfg.Default.RateMultiplier = 1.1
	gateway.billingService, gateway.resolver = billing, NewModelPricingResolver(nil, billing)
	ledger := &customTaskUsageLedger{}
	gateway.usageBillingRepo = ledger
	key := &APIKey{ID: 8, UserID: 17, User: &User{ID: 17}}
	task := &CustomAPITask{ID: 7, API: "video", UserID: 17, APIKeyID: 8, Model: edit.Model, CreatedAt: time.Now(),
		Data: CustomAPITaskData{FundingLeaseID: "old-lease", Meter: CustomAPIMeter{Kind: CustomAPIPerUnit, Unit: "second", Units: 5}}}
	require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, task, key, &Account{}, nil, nil))
	hold, err := gateway.QuoteCustomTaskHold(ctx, task, key, nil, 0, 0)
	require.NoError(t, err)
	require.Equal(t, .55, hold.Amount, "five estimated seconds use the captured customer rate")
	task.Data.HoldID = hold.ID
	gateway.cfg.Default.RateMultiplier = 2
	task.Data.Meter.Units = 8
	tasks := NewCustomUpstreamService(nil, &customAPITasks{key: key}, nil, nil, customAPIAccounts{})
	input, err := tasks.Settlement(ctx, task)
	require.NoError(t, err)
	ctx = WithCustomTaskHold(ctx, task.Data.HoldID)
	require.ErrorIs(t, gateway.RecordUsage(ctx, input), ErrUsageBillingOutcomeUnknown)
	ledger.settled = true
	require.NoError(t, gateway.RecordUsage(ctx, input))
	require.Equal(t, task.Data.HoldID, ledger.command.CustomTaskHoldID)
	require.Equal(t, "custom-api:video:7", ledger.command.RequestID)
	require.Empty(t, ledger.command.FundingLeaseID)
	require.Equal(t, .8, ledger.usage.TotalCost)
	require.Equal(t, .88, ledger.command.BalanceCost, "eight measured seconds use the same frozen rate")
	require.Equal(t, .88, ledger.usage.ActualCost)
	require.Zero(t, logs.calls)
}
