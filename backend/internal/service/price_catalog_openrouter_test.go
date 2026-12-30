package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

const openRouterModelsFixture = `{"data":[
 {"id":"vendor/decimal","pricing":{"prompt":"0.000000123456789","completion":"0.00000417","input_cache_read":"0","input_cache_write":"0.0000000000000056","request":"0"}},
 {"id":"vendor/output-only","pricing":{"prompt":"0","completion":"2.3e-7"}},
 {"id":"vendor/decimal:free","pricing":{"prompt":"0","completion":"0"}},
 {"id":"deepseek/deepseek-v4-flash","pricing":{"prompt":"1.5e-7","completion":"6e-7"}},
 {"id":"vendor/different","pricing":{"prompt":"0.000002","completion":"0.000008"}},
 {"id":"vendor/missing","pricing":{"prompt":"0.000002"}},
 {"id":"vendor/no-pricing"},
 {"id":"openrouter/auto","pricing":{"prompt":"-1","completion":"-1"}},
 {"id":"openrouter/free","pricing":{"prompt":"0","completion":"0"}},
 {"id":"~vendor/decimal-latest","pricing":{"prompt":"0.000001","completion":"0.000002"}},
 {"id":"vendor/request","pricing":{"prompt":"0.000001","completion":"0.000002","request":"0.01"}},
 {"id":"vendor/media","pricing":{"prompt":"0.000001","completion":"0.000002","image":"0.01"}},
 {"id":"vendor/search","pricing":{"prompt":"0.000001","completion":"0.000002","web_search":"0.01"}},
 {"id":"vendor/reasoning","pricing":{"prompt":"0.000001","completion":"0.000002","internal_reasoning":"0.01"}},
 {"id":"vendor/cache-tier","pricing":{"prompt":"0.000001","completion":"0.000002","input_cache_write_1h":"0.01"}},
 {"id":"vendor/tiered","pricing":{"prompt":"0.000001","completion":"0.000002","overrides":[{"min_prompt_tokens":100000,"prompt":"0.000004"}]}},
 {"id":"vendor/future","pricing":{"prompt":"0.000001","completion":"0.000002","future_rate":{"amount":"0.01"}}}
]}`

func TestOpenRouterCatalogSourceUsesPerTokenUSD(t *testing.T) {
	cards, ignored, err := parseCatalogSource("https://openrouter.ai/api/v1/models", []byte(openRouterModelsFixture))
	require.NoError(t, err)
	require.Len(t, cards, 5)
	require.Len(t, ignored, 12)
	p := cards["vendor/decimal"]
	require.Equal(t, 0.000000123456789, p.InputCostPerToken)
	require.Equal(t, 0.00000417, p.OutputCostPerToken)
	require.Zero(t, p.CacheReadInputTokenCost)
	require.Equal(t, 0.0000000000000056, p.CacheCreationInputTokenCost)
	require.True(t, p.ExplicitWrite)
	require.Equal(t, "synced", p.Source)
	require.Equal(t, "openrouter", p.LiteLLMProvider)
	require.Zero(t, cards["vendor/output-only"].InputCostPerToken)
	require.Equal(t, 2.3e-7, cards["vendor/output-only"].OutputCostPerToken)
	require.Zero(t, cards["vendor/decimal:free"].OutputCostPerToken)
	require.Equal(t, 2e-6, cards["vendor/different"].CacheReadInputTokenCost)
	require.Equal(t, 2e-6, cards["vendor/different"].CacheCreationInputTokenCost)
	require.False(t, cards["vendor/different"].ExplicitWrite)
	require.Empty(t, cards["deepseek/deepseek-v4-flash"].Domestic)
	require.Equal(t, 1.5e-7, cards["deepseek/deepseek-v4-flash"].InputCostPerToken)
	require.NotContains(t, cards, "deepseek-v4-flash")
	for _, id := range []string{"vendor/missing", "vendor/no-pricing", "openrouter/auto", "openrouter/free", "~vendor/decimal-latest", "vendor/request", "vendor/media", "vendor/search", "vendor/reasoning", "vendor/cache-tier", "vendor/tiered", "vendor/future"} {
		require.True(t, ignored[id], id)
	}
}

func TestOpenRouterCatalogExactModelJSONContract(t *testing.T) {
	const id = "vendor/decimal"
	cards, _, err := parseCatalogSource(openRouterCatalogURL, []byte(openRouterModelsFixture))
	require.NoError(t, err)
	openRouter := cards[id]
	standard := catalogCard{Source: "builtin", LiteLLMModelPricing: LiteLLMModelPricing{InputCostPerToken: 1e-6}}
	state := catalogState{URL: openRouterCatalogURL, Active: catalogLayers{Base: catalogCards{id: standard}}, Pending: catalogCards{id: openRouter}}

	wire, err := json.Marshal(map[string]any{
		"rows":    []catalogRow{{Model: "standard-model", catalogCard: standard}, {Model: id, catalogCard: openRouter}},
		"changes": state.changes(),
	})
	require.NoError(t, err)
	var response struct {
		Rows    []map[string]json.RawMessage `json:"rows"`
		Changes []struct {
			Before map[string]json.RawMessage `json:"before"`
			After  map[string]json.RawMessage `json:"after"`
		} `json:"changes"`
	}
	require.NoError(t, json.Unmarshal(wire, &response))
	require.Len(t, response.Rows, 2)
	require.Len(t, response.Changes, 1)
	require.Contains(t, response.Rows[0], "input_cost_per_token")
	require.Contains(t, response.Changes[0].Before, "input_cost_per_token")
	require.NotContains(t, response.Rows[0], "exact_model")
	require.NotContains(t, response.Changes[0].Before, "exact_model")
	require.Equal(t, json.RawMessage(`true`), response.Rows[1]["exact_model"])
	require.Equal(t, json.RawMessage(`true`), response.Changes[0].After["exact_model"])
}

func TestOpenRouterCatalogRejectsMalformedCandidate(t *testing.T) {
	const url = "https://openrouter.ai/api/v1/models"
	const valid = `{"id":"vendor/model","pricing":{"prompt":"0","completion":"0"}}`
	for _, row := range []string{
		valid,
		`{"id":"BOGUS"}`,
		`{"id":"vendor/rate","pricing":[]}`,
		`{"id":"vendor/rate","pricing":{"prompt":0,"completion":"0"}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"NaN","completion":"0"}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"Infinity","completion":"0"}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"1e-400","completion":"0"}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"1e100","completion":"0"}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"-0.1","completion":"0"}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"0","completion":"0","input_cache_write":null}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"0","completion":"0","input_cache_read":""}}`,
		`{"id":"vendor/rate","pricing":{"prompt":"0","completion":"0","overrides":{}}}`,
	} {
		cards, _, err := parseCatalogSource(url, []byte(`{"data":[`+valid+`,`+row+`]}`))
		require.Error(t, err, row)
		require.Nil(t, cards)
	}
	for _, payload := range []string{`{}`, `[]`, `{"data":[]}`, `{"data":[{"id":"vendor/model","pricing":{"prompt":"0"}}]}`} {
		_, _, err := parseCatalogSource(url, []byte(payload))
		require.Error(t, err, payload)
	}
}

func TestOpenRouterCatalogOnlyAllowsFixedPublicEndpoint(t *testing.T) {
	svc := NewPricingService(&config.Config{}, nil)
	const endpoint = "https://openrouter.ai/api/v1/models"
	chosen, err := svc.catalogURL(endpoint)
	require.NoError(t, err)
	require.Equal(t, endpoint, chosen)
	for _, bad := range []string{
		"http://openrouter.ai/api/v1/models", "https://openrouter.ai/api/v1/models/",
		endpoint + "?output_modalities=text", endpoint + "#fragment",
		"https://demo@openrouter.ai/api/v1/models", "https://openrouter.ai.example.test/api/v1/models",
	} {
		_, err := svc.catalogURL(bad)
		require.Error(t, err, bad)
	}
}

func TestOpenRouterCatalogPreviewProtectsManualAndUnlistedPrices(t *testing.T) {
	const endpoint = "https://openrouter.ai/api/v1/models"
	old := catalogCard{Source: "synced", LiteLLMModelPricing: LiteLLMModelPricing{InputCostPerToken: 12e-6}}
	manual := old
	manual.Source = "manual"
	st := catalogState{URL: endpoint, Active: catalogLayers{Base: catalogCards{}, Synced: catalogCards{
		"vendor/missing": old, "previous-source": old, "vendor/different": old,
	}}, Manual: catalogCards{"vendor/decimal": manual}}
	var err error
	st.Pending, _, err = parseCatalogSource(endpoint, []byte(openRouterModelsFixture))
	require.NoError(t, err)
	changes := st.changes()
	require.Len(t, changes, 4)
	_, err = st.selectedPrices(changes, map[string]string{"vendor/decimal": "primary"})
	require.Error(t, err)
	_, err = st.selectedPrices(changes, map[string]string{"previous-source": "primary"})
	require.Error(t, err)
	next, err := st.selectedPrices(changes, map[string]string{"vendor/output-only": "primary"})
	require.NoError(t, err)
	require.Equal(t, old, next["vendor/missing"])
	require.Equal(t, old, next["previous-source"])
	require.Equal(t, old, next["vendor/different"])
	require.Zero(t, next["vendor/output-only"].InputCostPerToken)
	require.Equal(t, 2.3e-7, next["vendor/output-only"].OutputCostPerToken)
	require.Empty(t, st.Active.Synced["vendor/output-only"].Source)
}

func TestOpenRouterCatalogPriceSurvivesRestartAndRequiresExactRoute(t *testing.T) {
	cards, _, err := parseCatalogSource("https://openrouter.ai/api/v1/models", []byte(`{"data":[
	 {"id":"vendor/custom-model-20261231","pricing":{"prompt":"0.000001","completion":"0.000002"}},
	 {"id":"vendor/claude-opus-4-6","pricing":{"prompt":"0.000001","completion":"0.000002"}},
	 {"id":"deepseek/deepseek-v4-flash","pricing":{"prompt":"0.0000015","completion":"0.000006"}}
	]}`))
	require.NoError(t, err)
	persisted, err := json.Marshal(cards)
	require.NoError(t, err)
	var synced catalogCards
	require.NoError(t, json.Unmarshal(persisted, &synced))
	svc := NewPricingService(nil, nil)
	svc.installPriceCatalog(&catalogState{Revision: 1, Active: catalogLayers{Base: catalogCards{}, Synced: synced}})
	billing := NewBillingService(nil, svc)
	p, err := billing.GetModelPricing("deepseek/deepseek-v4-flash")
	require.NoError(t, err)
	require.Equal(t, 1.5e-6, p.InputPricePerToken)
	p, err = billing.GetModelPricing("deepseek-v4-flash")
	require.NoError(t, err)
	require.Equal(t, 1e-6, p.InputPricePerToken)
	for _, alias := range []string{"vendor/custom-model", "vendor/custom-model-20261230", "other/vendor/custom-model-20261231", "vendor/custom-model-20261231:unknown"} {
		_, err = billing.GetModelPricing(alias)
		require.Error(t, err, alias)
	}
	require.Nil(t, svc.GetModelPricing("claude-opus-4-6"))
}

type openRouterCatalogRemote struct {
	PricingRemoteClient
	bodies  map[string]string
	block   chan struct{}
	release chan struct{}
}

func (r *openRouterCatalogRemote) FetchCatalogJSON(ctx context.Context, url string) ([]byte, error) {
	if url == openRouterCatalogURL && r.block != nil {
		close(r.block)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-r.release:
		}
	}
	if body, ok := r.bodies[url]; ok {
		return []byte(body), nil
	}
	return nil, fmt.Errorf("HTTP 404")
}

func TestOpenRouterCatalogPostgresReview(t *testing.T) {
	dsn := os.Getenv("SUB2API_OPENROUTER_CATALOG_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	var empty bool
	require.NoError(t, db.QueryRowContext(ctx, "SELECT NOT EXISTS (SELECT FROM pg_tables WHERE schemaname='public')").Scan(&empty))
	require.True(t, empty, "requires an empty test database")
	ddl, err := os.ReadFile("../../migrations/434_global_price_catalog.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(ddl))
	require.NoError(t, err)
	remote := &openRouterCatalogRemote{bodies: map[string]string{
		openRouterCatalogURL: openRouterModelsFixture,
		modelsDevURL:         `{"vendor":{"models":{"output-only":{"cost":{"input":0,"output":0.36}}}},"demo":{"models":{"original":{"cost":{"input":3,"output":4}}}}}`,
	}}
	svc := NewPricingService(&config.Config{}, remote)
	svc.catalog.db = db
	bill := NewBillingService(nil, svc)
	revision := func() *catalogState {
		st, err := svc.readPriceCatalog(ctx)
		require.NoError(t, err)
		return st
	}

	require.NoError(t, svc.ConfigurePriceCatalog(ctx, 0, 1, modelsDevURL, 0))
	require.NoError(t, svc.CheckPriceCatalog(ctx, 1, 1))
	st := revision()
	require.NoError(t, svc.ApplyPriceCatalog(ctx, st.Revision, 1, st.PendingHash, map[string]string{"demo/original": "primary"}))
	input, zero := 7.0, 0.0
	require.NoError(t, svc.EditPriceCatalog(ctx, 1, CatalogEdit{Model: "vendor/decimal", Revision: 3, Input: &input, Output: &input, Read: &zero, Write: &zero}, bill))
	require.NoError(t, svc.ConfigurePriceCatalog(ctx, 4, 1, openRouterCatalogURL, 0))
	require.NoError(t, svc.CheckPriceCatalog(ctx, 5, 1))
	st = revision()
	_, err = bill.GetModelPricing("vendor/output-only")
	require.Error(t, err)
	require.Error(t, svc.ApplyPriceCatalog(ctx, 5, 1, st.PendingHash, map[string]string{"vendor/decimal:free": "primary"}))
	require.Error(t, svc.ApplyPriceCatalog(ctx, 6, 1, st.PendingHash, map[string]string{"vendor/decimal": "primary"}))
	require.NoError(t, svc.ApplyPriceCatalog(ctx, 6, 1, st.PendingHash, map[string]string{"vendor/decimal:free": "primary", "vendor/output-only": modelsDevURL}))
	p, err := bill.GetModelPricing("vendor/decimal:free")
	require.NoError(t, err)
	require.Zero(t, p.OutputPricePerToken)
	p, err = bill.GetModelPricing("vendor/output-only")
	require.NoError(t, err)
	require.InDelta(t, 3.6e-7, p.OutputPricePerToken, 1e-20)
	_, err = bill.GetModelPricing("vendor/output-only:unknown")
	require.Error(t, err)
	p, err = bill.GetModelPricing("demo/original")
	require.NoError(t, err)
	require.Equal(t, 3e-6, p.InputPricePerToken)
	require.Equal(t, 7e-6, svc.GetIdentifiedModelPricing("vendor/decimal").InputCostPerToken)

	remote.block, remote.release = make(chan struct{}), make(chan struct{})
	check := make(chan error, 1)
	go func() { check <- svc.CheckPriceCatalog(ctx, 7, 0) }()
	select {
	case <-remote.block:
	case err := <-check:
		t.Fatalf("source check ended before fetching: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, svc.ConfigurePriceCatalog(ctx, 7, 1, modelsDevURL, 0))
	close(remote.release)
	require.Error(t, <-check)
	st = revision()
	require.Equal(t, modelsDevURL, st.URL)
	require.Empty(t, st.PendingHash)
	require.Error(t, svc.ApplyPriceCatalog(ctx, 8, 1, "old-preview", map[string]string{"vendor/different": "primary"}))
	require.NotNil(t, svc.GetIdentifiedModelPricing("vendor/decimal:free"))
}
