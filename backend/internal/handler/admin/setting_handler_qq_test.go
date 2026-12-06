package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQQSettingsAdminRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &settingHandlerRepoStub{values: map[string]string{}}
	settings := service.NewSettingService(repo, &config.Config{Default: config.DefaultConfig{UserConcurrency: 5}})
	handler := NewSettingHandler(settings, nil, nil, nil, nil, nil, nil)
	request := func(method, body string, handle gin.HandlerFunc, status int) map[string]any {
		recorder := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(recorder)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/settings", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		handle(c)
		require.Equal(t, status, recorder.Code, recorder.Body.String())
		var result struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
		return result.Data
	}
	request(http.MethodPut, `{"qq_connect_enabled":true}`, handler.UpdateSettings, http.StatusBadRequest)
	request(http.MethodPut, `{"qq_connect_enabled":true,"qq_connect_app_id":"123","qq_connect_app_key":"secret","qq_connect_redirect_url":"https://example.com/api/v1/auth/oauth/qq/callback"}`, handler.UpdateSettings, http.StatusOK)
	data := request(http.MethodGet, "", handler.GetSettings, http.StatusOK)
	require.Equal(t, true, data["qq_connect_enabled"])
	require.Equal(t, "123", data["qq_connect_app_id"])
	require.Equal(t, true, data["qq_connect_app_key_configured"])
	require.Equal(t, "https://example.com/api/v1/auth/oauth/qq/callback", data["qq_connect_redirect_url"])
	require.NotContains(t, data, "qq_connect_app_key")

	data = request(http.MethodPut, `{"qq_connect_app_id":"456","qq_connect_app_key":" "}`, handler.UpdateSettings, http.StatusOK)
	require.Equal(t, true, data["qq_connect_enabled"])
	require.Equal(t, "456", data["qq_connect_app_id"])
	require.Equal(t, "secret", repo.values[service.SettingKeyQQConnectAppKey])
	require.NotContains(t, data, "qq_connect_app_key")
	cfg, err := settings.GetQQConnectOAuthConfig(t.Context())
	require.NoError(t, err)
	require.Equal(t, "/auth/qq/callback", cfg.FrontendRedirectURL)

	public, err := settings.GetPublicSettings(t.Context())
	require.NoError(t, err)
	require.True(t, public.QQOAuthEnabled)
	delete(repo.values, service.SettingKeyQQConnectAppKey)
	public, err = settings.GetPublicSettings(t.Context())
	require.NoError(t, err)
	require.False(t, public.QQOAuthEnabled)
}
