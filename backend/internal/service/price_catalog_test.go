package service

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCatalogSourceParsers(t *testing.T) {
	cards, _, err := parseCatalogSource("custom", []byte(`{"Brand-New":{"input_cost_per_token":0.000001,"output_cost_per_token":0.000003}}`))
	require.NoError(t, err)
	require.Equal(t, 3e-6, cards["brand-new"].OutputCostPerToken)
	for _, bad := range []string{`{}`, `{"x": {"input_cost_per_token":1},"y":{"input_cost_per_token":"oops"}}`, `{"x":{"input_cost_per_token":-1}}`} {
		_, _, err = parseCatalogSource("custom", []byte(bad))
		require.Error(t, err)
	}
	fixture, err := json.Marshal(map[string]any{"success": true, "data": map[string]any{"billing_expr": map[string]string{"A": `tier("standard", p * 2 + cr * 0.2 + cc1h * 5 + c * 4)`, "B": `tier("other", c * 4)`}}})
	require.NoError(t, err)
	cards, skip, err := parseCatalogSource(baseLLMURL, fixture)
	require.NoError(t, err)
	require.True(t, skip["b"])
	require.Equal(t, 5e-6, cards["a"].CacheCreationInputTokenCostAbove1hr)
	cards, _, err = parseCatalogSource(modelsDevURL, []byte(`{"moonshotai":{"models":{"kimi-new":{"cost":{"input":2,"output":8}}}},"alibaba":{"models":{"kimi-new":{"cost":{"input":3,"output":9}}}}}`))
	require.NoError(t, err)
	require.Equal(t, 2e-6, cards["kimi-new"].InputCostPerToken)
	require.Equal(t, 3e-6, cards["alibaba/kimi-new"].InputCostPerToken)
}
func TestCatalogApprovalKeepsManualAndUnrelatedPrices(t *testing.T) {
	old := catalogCard{LiteLLMModelPricing: LiteLLMModelPricing{InputCostPerToken: 1e-6, OutputCostPerToken: 2e-6}, Source: "builtin"}
	updated := old
	updated.InputCostPerToken = 3e-6
	updated.Source = "synced"
	manual := old
	manual.Source = "manual"
	manual.InputCostPerToken = 4e-6
	st := catalogState{Revision: 1, Active: catalogLayers{Base: catalogCards{"a": old, "unrelated": old}, Synced: catalogCards{"withdrawn": old}}, Manual: catalogCards{"a": manual}, Pending: catalogCards{"a": updated, "brand-new": updated}}
	changes := st.changes()
	require.Len(t, changes, 3)
	require.True(t, changes[0].Conflict)
	require.Equal(t, "added", changes[1].Kind)
	require.Equal(t, "removed", changes[2].Kind)
	svc := NewPricingService(nil, nil)
	svc.installPriceCatalog(&st)
	billing := NewBillingService(nil, svc)
	_, err := billing.GetModelPricing("brand-new")
	require.Error(t, err)
	st.Active.Synced = st.Pending
	st.Revision++
	svc.installPriceCatalog(&st)
	p, err := billing.GetModelPricing("brand-new")
	require.NoError(t, err)
	require.Equal(t, 3e-6, p.InputPricePerToken)
	plaza := NewModelPlazaService(nil, nil, svc, billing, nil, nil)
	ref := plaza.lookupOfficialPricing(context.Background(), "brand-new", map[string]*PlazaOfficialPricing{})
	require.Equal(t, p.InputPricePerToken, *ref.InputPrice)
	require.Equal(t, manual.InputCostPerToken, svc.GetModelPricing("a").InputCostPerToken)
	require.NotNil(t, svc.GetModelPricing("unrelated"))
	require.Nil(t, svc.GetModelPricing("withdrawn"))
}
func TestPriceCatalogSnapshotPreservesBillingFlags(t *testing.T) {
	p := &LiteLLMModelPricing{TokenPricingAbsent: true, CacheCreationInputTokenCostExplicit: true, priceOverrides: tokenPriceOverrides{input: true}, domesticLedgerModel: "domestic", catalogSource: "file"}
	body, err := json.Marshal(snapshotCard(p))
	require.NoError(t, err)
	var decoded catalogCard
	require.NoError(t, json.Unmarshal(body, &decoded))
	require.Equal(t, p, decoded.price())
}
