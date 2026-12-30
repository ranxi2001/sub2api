//go:build unit

package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/taskprice"
	"github.com/stretchr/testify/require"
)

func testTaskFormulaRoute(t *testing.T) *CustomAPIRoute {
	t.Helper()
	route := testCustomAPI(t, customVideoAPI)
	route.TaskPrices = []taskprice.Profile{
		{Models: []string{"cinema"}, Currency: "USD", Expression: `u("audio") ? tier("sound",u("seconds") * 0.2) : tier("silent",u("seconds") * 0.1)`, Fields: []taskprice.Field{
			{Key: "audio", Type: "boolean", RequestPath: "audio", Default: false},
			{Key: "seconds", Type: "number", Unit: "second", RequestPath: "seconds", ResponsePath: "usage.ms", Divide: 1000, RequestDivide: 1},
		}},
		{Models: []string{"free"}, Expression: "0"},
		{Models: []string{"local"}, Currency: "CNY", Expression: "1.5"},
	}
	compiled, err := compileCustomAPI(&route.CustomAPI)
	require.NoError(t, err)
	return compiled
}

func TestCustomAPIFormulaSnapshotAndBalance(t *testing.T) {
	ctx := withBillingSettlement(t.Context(), BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7})
	route := testTaskFormulaRoute(t)
	gateway := &OpenAIGatewayService{billingService: &BillingService{}}
	m, err := gateway.ExpectCustomAPI(ctx, route, "cinema", []byte(`{"audio":true,"seconds":3}`))
	require.NoError(t, err)
	require.True(t, m.Measured())
	require.InDelta(t, 0.6, m.TaskPrice.Amount, 1e-10)
	cost, err := gateway.QuoteCustomAPI(ctx, "cinema", m)
	require.NoError(t, err)
	require.InDelta(t, 4.2, cost.TotalCost, 1e-10)
	gid := int64(9)
	key := &APIKey{GroupID: &gid, Group: &Group{ID: gid, RateMultiplier: 2}, User: &User{ID: 10}}
	task := CustomAPITask{ID: 42, API: "video", GroupID: &gid, Model: "cinema", CreatedAt: time.Now(), Data: CustomAPITaskData{Meter: m}}
	require.NoError(t, gateway.CaptureCustomTaskPricing(ctx, &task, key, &Account{}, nil, nil))
	gateway.usageBillingRepo = &customTaskUsageLedger{}
	hold, err := gateway.QuoteCustomTaskHold(ctx, &task, key, nil, 0, 0)
	require.NoError(t, err)
	require.NotNil(t, hold)
	require.InDelta(t, 8.4, hold.Amount, 1e-10, "reserve only the submitted three seconds at 7 CNY/USD and 2x")
	raw, err := json.Marshal(task.Data)
	require.NoError(t, err)
	task.Data = CustomAPITaskData{}
	require.NoError(t, json.Unmarshal(raw, &task.Data))
	route.TaskPrices = nil
	task.Data.Meter = route.Measure(task.Data.Meter, []byte(`{"usage":{"ms":5000}}`))
	require.Equal(t, "sound", task.Data.Meter.TaskPrice.Tier)
	require.Equal(t, 1.0, task.Data.Meter.TaskPrice.Amount)
	key.Group.RateMultiplier = 10
	tasks := NewCustomUpstreamService(nil, &customAPITasks{key: key}, customAPIGroups{}, nil, customAPIAccounts{})
	ctx = withBillingSettlement(ctx, BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 8})
	input, err := tasks.Settlement(ctx, &task)
	require.NoError(t, err)
	cost, err = gateway.calculateOpenAIRecordUsageCost(WithPricingTask(ctx, input.Result.PricingTask), input.Result, input.APIKey, []string{"cinema"}, 10, 1, 1, 1, UsageTokens{}, "", nil, false, input.PricingAt)
	require.NoError(t, err)
	require.Equal(t, 7.0, cost.TotalCost)
	require.Equal(t, 14.0, cost.ActualCost)
	require.Equal(t, "sound", cost.PricingRule)
}

func TestCustomAPIFormulaAdmissionAndFallback(t *testing.T) {
	ctx := withBillingSettlement(t.Context(), BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7})
	gateway := &OpenAIGatewayService{billingService: &BillingService{}}
	route := testTaskFormulaRoute(t)
	_, err := gateway.ExpectCustomAPI(ctx, route, "cinema", []byte(`{"audio":true}`))
	require.Error(t, err)
	for model, want := range map[string]float64{"local": 1.5, "free": 0} {
		m, err := gateway.ExpectCustomAPI(ctx, route, model, nil)
		require.NoError(t, err)
		require.True(t, gateway.CustomAPIPriced(ctx, nil, "", model, "", m))
		cost, err := gateway.QuoteCustomAPI(ctx, model, m)
		require.NoError(t, err)
		require.Equal(t, want, cost.TotalCost)
	}
	body := []byte(`{"seconds":5}`)
	legacy, err := gateway.ExpectCustomAPI(ctx, route, "other", body)
	require.NoError(t, err)
	require.Equal(t, route.Expect(body), legacy)
	m, err := gateway.ExpectCustomAPI(ctx, route, "cinema", body)
	require.NoError(t, err)
	invalid := route.Measure(m, []byte(`{"usage":{"ms":-1}}`))
	require.True(t, invalid.EstimateRetained)
	require.Equal(t, 0.5, invalid.TaskPrice.Amount)
	valid := route.Measure(m, []byte(`{"usage":{"ms":0}}`))
	require.True(t, valid.Measured())
	require.Equal(t, 0.0, valid.TaskPrice.Amount)
	valid.TaskPrice.Amount = 9
	_, err = gateway.QuoteCustomAPI(ctx, "cinema", valid)
	require.Error(t, err)
	route.TaskPrices[0].Expression = "p"
	_, err = compileCustomAPI(&route.CustomAPI)
	require.Error(t, err)
}
