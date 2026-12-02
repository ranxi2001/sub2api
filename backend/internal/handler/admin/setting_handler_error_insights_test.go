package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSettingsErrorRequestModeRoundTrip(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	get := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(get)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	require.Equal(t, http.StatusOK, get.Code)
	require.Contains(t, get.Body.String(), `"error_requests_balance_mode":"hide"`)
	for _, mode := range []string{"collapse", "hide"} {
		rec := doUpdateSettings(t, h, map[string]any{"error_requests_balance_mode": mode}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, mode, repo.values[service.SettingKeyErrorRequestsBalanceMode])
		require.Contains(t, rec.Body.String(), `"error_requests_balance_mode":"`+mode+`"`)
		rec = doUpdateSettings(t, h, map[string]any{"registration_enabled": true}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, mode, repo.values[service.SettingKeyErrorRequestsBalanceMode], "omitted fields preserve the previous setting")
	}
	rec := doUpdateSettings(t, h, map[string]any{"error_requests_balance_mode": "invalid"}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "hide", repo.values[service.SettingKeyErrorRequestsBalanceMode])
	require.Contains(t, diffSettings(&service.SystemSettings{ErrorRequestsBalanceMode: "hide"}, &service.SystemSettings{ErrorRequestsBalanceMode: "collapse"}, nil, nil, UpdateSettingsRequest{}), service.SettingKeyErrorRequestsBalanceMode)
}
