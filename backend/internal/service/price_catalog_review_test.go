package service

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCatalogReviewSavesOnlySelectedSourceQuotes(t *testing.T) {
	base := catalogCard{Source: "synced", LiteLLMModelPricing: LiteLLMModelPricing{InputCostPerToken: 0.3e-6, OutputCostPerToken: 2e-6}}
	corrupt := base
	corrupt.OutputCostPerToken *= 100
	st := catalogState{Active: catalogLayers{Base: catalogCards{}, Synced: catalogCards{"bad": base, "withdrawn": base}}, Pending: catalogCards{"new": base, "bad": corrupt, "unknown": base}, References: []catalogReference{{URL: modelsDevURL, Prices: catalogCards{"new": base, "bad": corrupt}}, {URL: liteLLMReferenceURL, Prices: catalogCards{"bad": base}}}}
	changes := st.changes()
	require.Len(t, changes, 4)
	require.Equal(t, "different", changes[0].Verification)
	require.Equal(t, "matched", changes[1].Verification)
	require.Equal(t, "unverified", changes[2].Verification)
	require.Equal(t, "unverified", changes[3].Verification)
	next, err := st.selectedPrices(changes, map[string]string{"unknown": "primary", "bad": liteLLMReferenceURL})
	require.NoError(t, err)
	require.Equal(t, catalogCards{"bad": base, "withdrawn": base, "unknown": base}, next)
	next, err = st.selectedPrices(changes, map[string]string{"new": "primary", "bad": "primary", "withdrawn": "primary"})
	require.NoError(t, err)
	require.Equal(t, catalogCards{"bad": corrupt, "new": base}, next)
	_, err = st.selectedPrices(changes, map[string]string{"unknown": liteLLMReferenceURL})
	require.Error(t, err)
	_, err = st.selectedPrices(changes, map[string]string{"unseen": "primary"})
	require.Error(t, err)
	_, err = st.selectedPrices(changes, nil)
	require.Error(t, err)
	st.References = []catalogReference{{URL: modelsDevURL, Error: "timeout"}}
	changes = st.changes()
	require.Equal(t, "unverified", changes[1].Verification)
	require.Equal(t, "unavailable", changes[1].Evidence[0].Status)
}
func TestDefaultCatalogReferencesExcludePrimaryAndKnownMirrors(t *testing.T) {
	require.Equal(t, []string{modelsDevURL, liteLLMReferenceURL}, defaultCatalogReferences("https://raw.githubusercontent.com/ranxi2001/sub2api/production/docs/pricing/new-models.json"))
	require.Equal(t, []string{modelsDevURL}, defaultCatalogReferences(liteLLMReferenceURL))
	require.Equal(t, []string{liteLLMReferenceURL}, defaultCatalogReferences(modelsDevURL))
	require.Equal(t, []string{modelsDevURL}, defaultCatalogReferences("https://raw.githubusercontent.com/Wei-Shaw/model-price-repo/main/prices.json"))
}
func TestCatalogReferenceSelectsExactModelAndIgnoresUnrelatedMetadata(t *testing.T) {
	quotes, err := referencePrices(liteLLMReferenceURL, []byte(`{"alpha":{"input_cost_per_token":0.000001,"search_context_cost_per_query":{"high":0.1}},"unrelated":{},"Unrelated":{}}`), []catalogChange{{Model: "alpha"}})
	require.NoError(t, err)
	require.Contains(t, quotes, "alpha")
	card := quotes["alpha"]
	rounded := card
	rounded.InputCostPerToken += 1e-22
	require.True(t, equivalentCatalogRates(card, rounded))
	rounded.LongContextInputTokenThreshold = 200000
	require.False(t, equivalentCatalogRates(card, rounded))
}
