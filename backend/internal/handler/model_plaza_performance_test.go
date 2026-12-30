//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type plazaRollups struct {
	enabled            bool
	configErr          error
	reads, configReads int
}

func (r *plazaRollups) V2Enabled(ctx context.Context) (bool, error) {
	r.configReads++
	return r.enabled, r.configErr
}

func (r *plazaRollups) Hourly(_ context.Context, _ int64, start time.Time, _ []service.PlazaPerformanceModel) ([]service.PlazaPerformanceHour, error) {
	r.reads++
	return []service.PlazaPerformanceHour{{Start: start.Add(23 * time.Hour), Success: 12, Errors: 4, TTFTSum: 150, TTFTCount: 2, DurationCount: 12, DurationSum: 12000, OutputTokens: 540}}, nil
}

func (r *plazaRollups) Totals(context.Context, time.Time) (map[service.PlazaPerformanceKey]service.PlazaPerformanceHour, error) {
	key := func(group int64, model string) service.PlazaPerformanceKey {
		return service.PlazaPerformanceKey{GroupID: group, PlazaPerformanceModel: service.PlazaPerformanceModel{Platform: "anthropic", Model: model}}
	}
	return map[service.PlazaPerformanceKey]service.PlazaPerformanceHour{
		key(10, "claude-sonnet-4"): {Success: 19, Errors: 1, TTFTSum: 3000, TTFTCount: 10, DurationCount: 19, DurationSum: 19000, OutputTokens: 760},
		key(10, "hidden-model"):    {Success: 500},
		key(11, "claude-sonnet-4"): {Success: 700},
	}, nil
}

func (r plazaVaryGroupRepo) GetByIDLite(_ context.Context, id int64) (*service.Group, error) {
	if id != r.groups[0].ID {
		return nil, service.ErrGroupNotFound
	}
	return &r.groups[0], nil
}
func (r plazaVaryChannelRepo) GetChannelIDByGroupID(context.Context, int64) (int64, error) {
	return r.channels[0].ID, nil
}
func (r plazaVaryChannelRepo) GetByID(context.Context, int64) (*service.Channel, error) {
	return &r.channels[0], nil
}

func TestModelPlazaPerformanceHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	values := map[string]string{service.SettingKeyModelPlazaEnabled: "true", service.SettingKeyChannelMonitorMode: "v2"}
	settings := service.NewSettingService(&settingHandlerPublicRepoStub{values: values}, &config.Config{})
	channels := plazaVaryChannelRepo{channels: []service.Channel{{
		ID: 1, Status: service.StatusActive, GroupIDs: []int64{10}, ModelPricing: []service.ChannelModelPricing{{
			Platform: "anthropic", Models: []string{"claude-sonnet-4"}, InputPrice: testPtr(1e-6),
		}},
	}}}
	groups := plazaVaryGroupRepo{groups: []service.Group{{ID: 10, Platform: "anthropic", Status: service.StatusActive}}}
	plaza := service.NewModelPlazaService(channels, groups, nil, nil, nil, newGatewayModelsHandlerForTest(plazaCatalogRepo{}).gatewayService)
	repo := &plazaRollups{}
	h := NewModelPlazaHandler(plaza, nil, settings, service.NewModelPlazaPerformanceService(plaza, repo, nil))
	get := func(query string, status int) gjson.Result {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/model-plaza"+query, nil)
		if query == "" {
			h.Get(c)
		} else {
			h.Performance(c)
			require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		}
		require.Equal(t, status, w.Code, w.Body.String())
		return gjson.ParseBytes(w.Body.Bytes())
	}
	const path = "/performance?group_id=10"
	checkAvailability := func(enabled bool) {
		t.Helper()
		data := get("", 200).Get("data")
		require.Equal(t, enabled, data.Get("performance_enabled").Bool())
		require.Equal(t, "claude-sonnet-4", data.Get("groups.0.models.0.name").String())
		require.Equal(t, enabled, data.Get("popular").Exists())
		require.Equal(t, enabled, data.Get("groups.0.models.0.stats").Exists())
		if !enabled {
			get(path, 404)
		} else {
			// Nothing about other groups, hidden models or request counts.
			require.JSONEq(t, `[{"platform":"anthropic","name":"claude-sonnet-4"}]`, data.Get("popular").Raw)
			require.JSONEq(t, `{"success_rate":95,"avg_ttft_ms":300,"avg_latency_ms":1000,"output_tokens_per_second":40}`, data.Get("groups.0.models.0.stats").Raw)
		}
		require.Zero(t, repo.reads)
	}
	checkAvailability(false)
	values[service.SettingKeyModelPlazaPerformanceEnabled] = "true"
	// Neither a legacy installation nor explicit V1 exposes the V2 feature,
	// even when an administrator previously enabled it on V2.
	repo.enabled = true
	values[service.SettingKeyChannelMonitorEnabled] = "true"
	checkAvailability(false)
	values[service.SettingKeyModelPlazaMode] = "v1"
	checkAvailability(false)
	require.False(t, get("", 200).Get("data.performance_enabled").Exists())
	require.Zero(t, repo.configReads)
	values[service.SettingKeyModelPlazaMode] = "v2"
	repo.enabled = false
	values[service.SettingKeyChannelMonitorMode] = "v1"
	checkAvailability(false)
	values[service.SettingKeyChannelMonitorMode] = "v2"
	values[service.SettingKeyChannelMonitorEnabled] = "false"
	checkAvailability(false)
	require.Zero(t, repo.configReads)
	values[service.SettingKeyChannelMonitorEnabled] = "true"
	checkAvailability(false)
	repo.enabled = true
	checkAvailability(true)
	repo.configErr = errors.New("monitor down")
	checkAvailability(false)
	values[service.SettingKeyChannelMonitorMode] = "v3"
	before := repo.configReads
	checkAvailability(true)
	require.Equal(t, before, repo.configReads)
	for _, bad := range []string{"/performance", "/performance?group_id=-1", path + "&model=m", path + "&platform=anthropic", path + "&group_id=2", path + "&model=&platform=a", path + "&model=a&model=b&platform=a"} {
		get(bad, 400)
	}
	missing := get("/performance?group_id=11", 404)
	groups.groups[0].IsExclusive = true
	require.JSONEq(t, missing.Raw, get(path, 404).Raw)
	groups.groups[0].IsExclusive = false
	values[service.SettingKeyModelPlazaRequireAuth] = "true"
	get(path, 404)
	values[service.SettingKeyModelPlazaRequireAuth] = "false"
	get(path+"&platform=openai&model=claude-sonnet-4", 404)
	require.Zero(t, repo.reads)
	for _, query := range []string{path, path + "&platform=anthropic&model=claude-sonnet-4"} {
		data := get(query, 200).Get("data")
		require.Len(t, data.Map(), 4)
		start, err := time.Parse(time.RFC3339, data.Get("start").String())
		require.NoError(t, err)
		require.True(t, start.Equal(start.Truncate(time.Hour)))
		require.Equal(t, int64(3600), data.Get("bucket_seconds").Int())
		require.Len(t, data.Get("buckets").Array(), 24)
		require.JSONEq(t, `{"success_rate":null,"avg_ttft_ms":null,"avg_latency_ms":null}`, data.Get("buckets.0").Raw)
		require.JSONEq(t, `{"success_rate":75,"avg_ttft_ms":75,"avg_latency_ms":1000,"output_tokens_per_second":45}`, data.Get("summary").Raw)
		require.JSONEq(t, data.Get("summary").Raw, data.Get("buckets.23").Raw)
	}
	require.Equal(t, 2, repo.reads)
}
