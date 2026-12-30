//go:build unit

package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/taskprice"
	"github.com/stretchr/testify/require"
)

func TestPlazaTaskPricesOnlyEligibleInterfacesAndPublicFields(t *testing.T) {
	ctx := context.Background()
	group := &Group{ID: 10, Platform: PlatformOpenAI}
	account := plazaMappedAccount(1, PlatformOpenAI, "video-model")
	account.Credentials["base_url"] = "https://private.example"
	account.Credentials[openAIEndpointCapabilitiesCredentialKey] = []any{"custom:video"}
	profile := taskprice.Profile{Expression: `u("seconds") * 0.2`, Fields: []taskprice.Field{{
		Key: "seconds", Type: "number", Unit: "second", RequestPath: "private.request", ResponsePath: "private.response", Default: 5,
	}}}
	api := &CustomAPIRoute{CustomAPI: CustomAPI{ID: "video", Name: "Video", TaskPrices: []taskprice.Profile{profile}}}
	routes := map[string]*CustomAPIRoute{"video": api}
	s := &ModelPlazaService{billingService: &BillingService{}}
	key := plazaModelKey{platform: PlatformOpenAI, name: "video-model"}
	quotes := s.plazaTaskPrices(ctx, group, []Account{account}, key, routes)
	require.Len(t, quotes, 1)
	require.Equal(t, "USD", quotes[0].Currency)
	require.Equal(t, float64(1), quotes[0].SettlementRate)
	require.Equal(t, float64(1), quotes[0].Estimate.Amount)
	serialized, err := json.Marshal(quotes)
	require.NoError(t, err)
	require.NotContains(t, string(serialized), "private")
	require.NotContains(t, string(serialized), "request_path")
	require.NotContains(t, string(serialized), "response_path")

	cnyWallet := withBillingSettlement(ctx, BillingSettlementConfig{Currency: "CNY", USDToCNYRate: 7})
	require.Equal(t, float64(7), s.plazaTaskPrices(cnyWallet, group, []Account{account}, key, routes)[0].SettlementRate)
	api.TaskPrices[0].Currency = "CNY"
	require.Equal(t, float64(1), s.plazaTaskPrices(cnyWallet, group, []Account{account}, key, routes)[0].SettlementRate)

	for _, tc := range []struct {
		name    string
		api     *CustomAPIRoute
		account Account
		key     plazaModelKey
	}{
		{"disabled interface", &CustomAPIRoute{CustomAPI: CustomAPI{ID: "video", Disabled: true, TaskPrices: []taskprice.Profile{profile}}}, account, key},
		{"no task price", &CustomAPIRoute{CustomAPI: CustomAPI{ID: "video"}}, account, key},
		{"different model", api, account, plazaModelKey{PlatformOpenAI, "other"}},
		{"other platform", api, account, plazaModelKey{PlatformAnthropic, "video-model"}},
		{"no capability", api, plazaMappedAccount(2, PlatformOpenAI, "video-model"), key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Empty(t, s.plazaTaskPrices(ctx, group, []Account{tc.account}, tc.key, map[string]*CustomAPIRoute{"video": tc.api}))
		})
	}
}

func TestPlazaTaskOnlyModelRequiresAllowedAccount(t *testing.T) {
	group := &Group{ID: 10, Platform: PlatformOpenAI}
	account := plazaMappedAccount(1, PlatformOpenAI, "task-only-example")
	account.Credentials["base_url"] = "https://private.example"
	account.Credentials[openAIEndpointCapabilitiesCredentialKey] = []any{"custom:video"}
	profile := taskprice.Profile{Expression: "0.5", Models: []string{"task-only-example"}}
	routes := map[string]*CustomAPIRoute{"video": {CustomAPI: CustomAPI{ID: "video", Name: "Video", TaskPrices: []taskprice.Profile{profile}}}}
	s := &ModelPlazaService{billingService: &BillingService{}}
	models := s.pricedGroupModels(context.Background(), group, nil, []Account{account}, nil, make(plazaDefaultPrices), routes)
	require.Len(t, models, 1)
	require.Equal(t, "task-only-example", models[0].Name)
	require.Len(t, models[0].TaskPricing, 1)
	group.ModelAllowlist = GroupModelAllowlist{Enabled: true, Models: []string{"different"}}
	require.Empty(t, s.pricedGroupModels(context.Background(), group, nil, []Account{account}, nil, make(plazaDefaultPrices), routes))
}
