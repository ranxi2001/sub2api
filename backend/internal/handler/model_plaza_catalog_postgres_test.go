//go:build unit

package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type plazaPublicationRepo struct{ service.AccountRepository }

func (plazaPublicationRepo) ListSchedulableModelCatalogByGroupIDs(context.Context, []int64) (map[int64][]service.Account, error) {
	models := map[string]any{}
	for _, name := range []string{"demo-call", "demo-tokens", "demo-rule", "demo-hidden", "demo-private"} {
		models[name] = name
	}
	account := service.Account{ID: 44, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"model_mapping": models}}
	return map[int64][]service.Account{10: {account}, 20: {account}}, nil
}

// Exercise both HTTP handlers and PostgreSQL persistence. Keep this database
// separate from the service integration test, which also needs an empty schema.
func TestModelPlazaCatalogPostgresHTTP(t *testing.T) {
	dsn := os.Getenv("SUB2API_PLAZA_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable loopback PostgreSQL")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", u.Hostname())
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	var count int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM pg_tables WHERE schemaname='public'").Scan(&count))
	require.Zero(t, count)
	ddl, err := os.ReadFile("../../migrations/434_global_price_catalog.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(ddl))
	require.NoError(t, err)
	// Seed an empty managed catalog so pricing startup never contacts a provider.
	_, err = db.Exec(`UPDATE global_price_catalog SET active='{"base":{}}', revision=1 WHERE id=1`)
	require.NoError(t, err)
	cfg := &config.Config{}
	cfg.Pricing.DataDir = t.TempDir()
	open := func() *service.PricingService {
		pricing, err := service.ProvidePricingService(cfg, nil, db)
		require.NoError(t, err)
		t.Cleanup(pricing.Stop)
		return pricing
	}
	w := open()
	editor := admin.NewChannelHandler(nil, service.NewBillingService(cfg, w), w)
	save := func(body gin.H) {
		payload, err := json.Marshal(body)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
		c.Request = httptest.NewRequest(http.MethodPut, "/api/v1/admin/price-catalog/model", strings.NewReader(string(payload)))
		editor.EditPriceCatalog(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}
	for i, fixture := range []struct {
		name   string
		tariff gin.H
	}{
		{"demo-call", gin.H{"mode": "per_request", "per_request": 2.5}},
		{"demo-tokens", gin.H{"mode": "token", "write_5m": 0, "write_12h": 7, "audio_cached": 0, "audio_input": 4, "image_output": 8}},
		{"demo-rule", gin.H{"mode": "expression", "expression": "choose(hour < 8, base * 0.5, base)", "timezone": "Asia/Shanghai"}},
		{"demo-hidden", gin.H{"mode": "token"}},
		{"demo-private", gin.H{"mode": "token"}},
	} {
		save(gin.H{"revision": i + 1, "model": fixture.name, "provider": "vendor", "input": 1, "output": 2, "read": 0.1, "write": 3, "tariff": fixture.tariff})
	}
	save(gin.H{"model": "demo-hidden", "profile_only": true, "revision": 6, "profile": gin.H{"status": "hidden"}})
	save(gin.H{"model": "demo-tokens", "profile_only": true, "revision": 7, "profile": gin.H{"status": "preview", "provider": "Brand", "display_name": "Demo Name", "tags": []string{"vision"}, "endpoints": []string{"/v1/responses"}}})
	// Load through a second pricing service to catch private in-memory-only state.
	pricing := open()
	billing := service.NewBillingService(cfg, pricing)
	group := service.Group{ID: 10, Platform: service.PlatformOpenAI, RateMultiplier: 1,
		ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"demo-call", "demo-tokens", "demo-hidden", "demo-rule"}}}
	exclusive := group
	exclusive.ID, exclusive.IsExclusive = 20, true
	groups := plazaVaryGroupRepo{groups: []service.Group{group, exclusive}}
	accounts := newGatewayModelsHandlerForTest(plazaPublicationRepo{}).gatewayService
	plaza := service.NewModelPlazaService(plazaVaryChannelRepo{}, groups, pricing, billing, service.NewModelPricingResolver(nil, billing), accounts)
	for _, mode := range []string{"v1", "v2"} {
		settings := &settingHandlerPublicRepoStub{values: map[string]string{service.SettingKeyModelPlazaEnabled: "true", service.SettingKeyModelPlazaMode: mode}}
		h := NewModelPlazaHandler(plaza, nil, service.NewSettingService(settings, cfg), nil)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza", nil)
		h.Get(c)
		require.Equal(t, http.StatusOK, rec.Code)
		raw := rec.Body.String()
		require.NotContains(t, raw, "demo-hidden")
		require.NotContains(t, raw, "demo-private")
		require.NotContains(t, raw, "choose(")
		require.Equal(t, int64(1), gjson.Get(raw, "data.groups.#").Int())
		models := gjson.Get(raw, "data.groups.0.models")
		require.Len(t, models.Array(), 3, raw)
		require.Equal(t, 2.5, models.Get(`#(name=="demo-call").pricing.per_request_price`).Float())
		rule := models.Get(`#(name=="demo-rule")`)
		require.Equal(t, "expression", rule.Get("tariff_mode").String())
		require.Equal(t, "Asia/Shanghai", rule.Get("expression_pricing.tiers.0.when.0.timezone").String())
		require.InDelta(t, 0.5e-6, rule.Get("expression_pricing.tiers.0.prices.input").Float(), 1e-15)
		require.Equal(t, "USD", rule.Get("default_price_currency").String())
		tokens := models.Get(`#(name=="demo-tokens")`)
		require.Equal(t, "Brand", tokens.Get("provider").String())
		require.Equal(t, "Demo Name", tokens.Get("profile.display_name").String())
		require.Equal(t, "/v1/responses", tokens.Get("profile.endpoints.0").String())
		require.True(t, tokens.Get("token_rates.write_5m").Exists())
		require.Zero(t, tokens.Get("token_rates.write_5m").Float())
		require.True(t, tokens.Get("token_rates.audio_cached").Exists())
		require.Equal(t, 7e-6, tokens.Get("token_rates.write_12h").Float())
		require.Equal(t, 8e-6, tokens.Get("pricing.image_output_price").Float())
		require.Equal(t, mode == "v2", tokens.Get("default_token_rates").Exists())
		require.False(t, tokens.Get("official_pricing.input_price").Exists())
	}
}
