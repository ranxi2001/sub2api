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
func TestCatalogSourceKeepsDomesticLedgerPrices(t *testing.T) {
	// LiteLLM publishes domestic list prices FX-converted to USD: its bundled
	// snapshot carries deepseek-v4-flash at $0.15/$0.60 per MTok while the
	// official CNY list is ¥1/¥4 per MTok. The catalog must price the model
	// at the CNY numeric (this fork takes CNY amounts 1:1), not at ~1/6.7.
	// Foreign models keep the source USD numeric, also taken 1:1.
	cards, _, err := parseCatalogSource("custom", []byte(`{
		"deepseek-v4-flash":{"input_cost_per_token":1.5e-7,"output_cost_per_token":6e-7,"cache_read_input_token_cost":3e-9,"litellm_provider":"deepseek","mode":"chat"},
		"gpt-5.5":{"input_cost_per_token":5e-6,"output_cost_per_token":3e-5,"litellm_provider":"openai","mode":"chat"}
	}`))
	require.NoError(t, err)
	ds := cards["deepseek-v4-flash"]
	require.Equal(t, 1e-6, ds.InputCostPerToken)
	require.Equal(t, 4e-6, ds.OutputCostPerToken)
	require.Equal(t, 2e-8, ds.CacheReadInputTokenCost)
	require.Equal(t, "deepseek-v4-flash", ds.Domestic)
	require.Equal(t, "synced", ds.Source)
	gpt := cards["gpt-5.5"]
	require.Equal(t, 5e-6, gpt.InputCostPerToken)
	require.Equal(t, 3e-5, gpt.OutputCostPerToken)
	require.Empty(t, gpt.Domestic)
}
func TestCatalogModelsDevKeepsDomesticLedgerPrices(t *testing.T) {
	// models.dev rates are USD per MTok as well: native domestic entries are
	// replaced by the ledger card, while a provider-prefixed reseller route
	// for the same model keeps the source price (exact ledger IDs only).
	cards, _, err := parseCatalogSource(modelsDevURL, []byte(`{
		"deepseek":{"models":{"deepseek-v4-flash":{"cost":{"input":0.15,"output":0.6,"cache_read":0.003}}}},
		"zai":{"models":{"glm-5.3":{"cost":{"input":1.18,"output":4.12,"cache_read":0.29}}}},
		"alibaba":{"models":{"deepseek-v4-flash":{"cost":{"input":0.2,"output":0.8}}}}
	}`))
	require.NoError(t, err)
	ds := cards["deepseek-v4-flash"]
	require.Equal(t, 1e-6, ds.InputCostPerToken)
	require.Equal(t, 4e-6, ds.OutputCostPerToken)
	glm := cards["glm-5.3"]
	require.Equal(t, 8e-6, glm.InputCostPerToken)
	require.Equal(t, 2.8e-5, glm.OutputCostPerToken)
	require.Equal(t, 2e-6, glm.CacheReadInputTokenCost)
	require.Equal(t, "glm-5.3", glm.Domestic)
	resold := cards["alibaba/deepseek-v4-flash"]
	require.InEpsilon(t, 2e-7, resold.InputCostPerToken, 1e-9)
	require.Empty(t, resold.Domestic)
}
func TestCatalogAppliedDomesticPriceBillsAtCNYNumeric(t *testing.T) {
	// End to end: a synced card approved from a USD source must bill at the
	// ledger numeric, because the pricing service entry wins over the
	// billing fallback table whenever the catalog provides one.
	cards, _, err := parseCatalogSource("custom", []byte(`{
		"glm-5.3":{"input_cost_per_token":1.18e-6,"output_cost_per_token":4.12e-6,"cache_read_input_token_cost":2.9e-7,"litellm_provider":"zai","mode":"chat"},
		"gpt-5.5":{"input_cost_per_token":5e-6,"output_cost_per_token":3e-5,"litellm_provider":"openai","mode":"chat"}
	}`))
	require.NoError(t, err)
	st := catalogState{Revision: 1, Active: catalogLayers{Base: catalogCards{}, Synced: cards}}
	svc := NewPricingService(nil, nil)
	svc.installPriceCatalog(&st)
	billing := NewBillingService(nil, svc)
	p, err := billing.GetModelPricing("glm-5.3")
	require.NoError(t, err)
	require.Equal(t, 8e-6, p.InputPricePerToken)
	require.Equal(t, 2.8e-5, p.OutputPricePerToken)
	require.Equal(t, 2e-6, p.CacheReadPricePerToken)
	f, err := billing.GetModelPricing("gpt-5.5")
	require.NoError(t, err)
	require.Equal(t, 5e-6, f.InputPricePerToken)
	require.Equal(t, 3e-5, f.OutputPricePerToken)
	// The plaza official column must know each numeric's own currency, or a
	// CNY ledger price displayed as CNY would be multiplied by the USD rate
	// a second time (¥7 shown as ¥49).
	plaza := NewModelPlazaService(nil, nil, svc, billing, nil, nil)
	domesticRef := plaza.lookupOfficialPricing(context.Background(), "glm-5.3", map[string]*PlazaOfficialPricing{})
	require.NotNil(t, domesticRef)
	require.Equal(t, "CNY", domesticRef.Currency)
	require.Equal(t, 8e-6, *domesticRef.InputPrice)
	foreignRef := plaza.lookupOfficialPricing(context.Background(), "gpt-5.5", map[string]*PlazaOfficialPricing{})
	require.NotNil(t, foreignRef)
	require.Equal(t, "USD", foreignRef.Currency)
	require.Equal(t, 5e-6, *foreignRef.InputPrice)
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
