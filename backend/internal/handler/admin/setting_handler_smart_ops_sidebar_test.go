package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestSidebarVisibilitySettings(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	update := func(body map[string]any, want string) {
		t.Helper()
		rec := doUpdateSettings(t, h, body, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.JSONEq(t, want, gjson.Get(rec.Body.String(), "data.sidebar_hidden_menu_items").Raw)
	}
	update(map[string]any{"site_name": "demo"}, "[]")
	require.NotContains(t, repo.values, service.SettingKeySidebarHiddenMenuItems)

	want := `["/connect","/admin/ip-audit"]`
	update(map[string]any{"sidebar_hidden_menu_items": []string{
		"/connect", "/admin/ip-audit", "/connect", "/keys", "/admin/settings", "/custom/unknown",
	}}, want)
	update(map[string]any{"site_name": "changed"}, want)
	require.JSONEq(t, want, repo.values[service.SettingKeySidebarHiddenMenuItems])
	injected, err := h.settingService.GetPublicSettingsForInjection(t.Context())
	require.NoError(t, err)
	payload, ok := injected.(*service.PublicSettingsInjectionPayload)
	require.True(t, ok)
	require.Equal(t, []string{"/connect"}, payload.SidebarHiddenMenuItems)

	update(map[string]any{"sidebar_hidden_menu_items": []string{}}, "[]")
	public, err := h.settingService.GetPublicSettings(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{}, public.SidebarHiddenMenuItems)
}

func TestSmartOpsSidebarSettingsRoundTripAndOmission(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	get := func() string {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return gjson.Get(rec.Body.String(), "data.smart_ops_hidden_menu_items").Raw
	}
	defaults := get()
	require.JSONEq(t, `["/admin/lottery","/admin/qqbot/overview","/admin/controlled-experiments","/admin/group-cache-tests","/admin/request-captures","/admin/oauth-apps"]`, defaults, "unconfigured installations display only the six default entries")
	rec := doUpdateSettings(t, h, map[string]any{"site_name": "example"}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, repo.values, service.SettingKeySmartOpsHiddenMenuItems, "omitted fields remain unconfigured")
	require.JSONEq(t, defaults, get(), "older clients retain the defaults when saving other settings")
	require.JSONEq(t, defaults, gjson.Get(rec.Body.String(), "data.smart_ops_hidden_menu_items").Raw)
	// Retired paths in saved preferences remain harmless and round-trip for old clients.
	rec = doUpdateSettings(t, h, map[string]any{"smart_ops_hidden_menu_items": []string{"/admin/token-guard", "/admin/token-guard", "/admin/harvest-flow", "/admin/qqbot/overview"}}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `["/admin/token-guard","/admin/harvest-flow","/admin/qqbot/overview"]`, get())
	require.JSONEq(t, get(), gjson.Get(rec.Body.String(), "data.smart_ops_hidden_menu_items").Raw)
	saved := repo.values[service.SettingKeySmartOpsHiddenMenuItems]
	rec = doUpdateSettings(t, h, map[string]any{"site_name": "example"}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, saved, repo.values[service.SettingKeySmartOpsHiddenMenuItems], "older clients must not clear visibility preferences")
	rec = doUpdateSettings(t, h, map[string]any{"smart_ops_hidden_menu_items": []string{}}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `[]`, get(), "explicit empty array restores all entries")
	rec = doUpdateSettings(t, h, map[string]any{"site_name": "example"}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, `[]`, get(), "older clients retain an explicit choice to show all entries")
}
