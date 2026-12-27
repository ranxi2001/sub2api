package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func requireModelPlazaMode(t *testing.T, h *SettingHandler, want string) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, want, gjson.Get(rec.Body.String(), "data.model_plaza_mode").String())

	public, err := h.settingService.GetPublicSettings(context.Background())
	require.NoError(t, err)
	require.Equal(t, want, public.ModelPlazaMode)
	injected, err := h.settingService.GetPublicSettingsForInjection(context.Background())
	require.NoError(t, err)
	payload, ok := injected.(*service.PublicSettingsInjectionPayload)
	require.True(t, ok)
	require.Equal(t, want, payload.ModelPlazaMode)
}

func TestSettingsModelPlazaModeFallback(t *testing.T) {
	for _, stored := range []map[string]string{{}, {"model_plaza_mode": ""}, {"model_plaza_mode": "v3"}} {
		h, _ := newStepUpSwitchTestHandler(t, stored)
		requireModelPlazaMode(t, h, "v1")
	}
}

func TestSettingsModelPlazaModeRoundTrip(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		"model_plaza_enabled":      "true",
		"model_plaza_require_auth": "true",
		"channel_monitor_mode":     "v3",
	})
	for _, mode := range []string{"v2", "v1"} {
		rec := doUpdateSettings(t, h, map[string]any{"model_plaza_mode": mode}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, mode, gjson.Get(rec.Body.String(), "data.model_plaza_mode").String())
		require.Equal(t, mode, repo.values[service.SettingKeyModelPlazaMode])
		require.Equal(t, "true", repo.values[service.SettingKeyModelPlazaEnabled])
		require.Equal(t, "true", repo.values[service.SettingKeyModelPlazaRequireAuth])
		require.Equal(t, "v3", repo.values[service.SettingKeyChannelMonitorMode])
		requireModelPlazaMode(t, h, mode)

		rec = doUpdateSettings(t, h, map[string]any{"site_name": "Gateway"}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.NotContains(t, repo.lastUpdates, service.SettingKeyModelPlazaMode)
		require.Equal(t, mode, gjson.Get(rec.Body.String(), "data.model_plaza_mode").String())
	}
	before := &service.SystemSettings{ModelPlazaMode: "v1"}
	after := &service.SystemSettings{ModelPlazaMode: "v2"}
	require.Contains(t, diffSettings(before, after, nil, nil, UpdateSettingsRequest{}), service.SettingKeyModelPlazaMode)
}

func TestSettingsModelPlazaModeRejectsInvalidValues(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{"model_plaza_mode": "v2"})
	for _, value := range []any{nil, "", "v3", "V2", " v1 ", 2} {
		rec := doUpdateSettings(t, h, map[string]any{"model_plaza_mode": value}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, "value %v", value)
		require.Nil(t, repo.lastUpdates)
		require.Equal(t, "v2", repo.values[service.SettingKeyModelPlazaMode])
	}
}

func TestSettingsModelPlazaPerformanceOptIn(t *testing.T) {
	const key = service.SettingKeyModelPlazaPerformanceEnabled
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyModelPlazaMode: "v2"})
	check := func(want bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, want, gjson.Get(rec.Body.String(), "data.model_plaza_performance_enabled").Value())
	}
	check(false)
	for _, enabled := range []bool{true, false} {
		w := doUpdateSettings(t, h, map[string]any{key: enabled}, nil)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, enabled, gjson.Get(w.Body.String(), "data.model_plaza_performance_enabled").Value())
		w = doUpdateSettings(t, h, map[string]any{"site_name": "Fixture"}, nil)
		require.Equal(t, http.StatusOK, w.Code)
		require.NotContains(t, repo.lastUpdates, key)
		require.Equal(t, "v2", repo.values[service.SettingKeyModelPlazaMode])
		check(enabled)
	}
	for _, bad := range []any{nil, "true", 1} {
		require.Equal(t, http.StatusBadRequest, doUpdateSettings(t, h, map[string]any{key: bad}, nil).Code)
	}
	require.Contains(t, diffSettings(&service.SystemSettings{}, &service.SystemSettings{ModelPlazaPerformanceEnabled: true}, nil, nil, UpdateSettingsRequest{}), key)
}

func TestSettingsModelPlazaScoresDefaultOnAndCanBeTurnedOff(t *testing.T) {
	const key = service.SettingKeyModelPlazaScoresEnabled
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeyModelPlazaMode: "v2"})
	w := doUpdateSettings(t, h, map[string]any{"site_name": "Fixture"}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.NotContains(t, repo.lastUpdates, key)
	require.Equal(t, true, gjson.Get(w.Body.String(), "data."+key).Value())
	w = doUpdateSettings(t, h, map[string]any{key: false}, nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, false, gjson.Get(w.Body.String(), "data."+key).Value())
	require.Equal(t, http.StatusBadRequest, doUpdateSettings(t, h, map[string]any{key: nil}, nil).Code)
	require.Contains(t, diffSettings(&service.SystemSettings{}, &service.SystemSettings{ModelPlazaScoresEnabled: true}, nil, nil, UpdateSettingsRequest{}), key)
}
