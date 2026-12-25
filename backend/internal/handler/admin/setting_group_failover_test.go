//go:build unit

package admin

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGroupFailoverSettingRoundTripAndOmission(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeySiteName: "Fixture"})
	get := func(want bool) {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), `"api_key_group_failover_enabled":`+strconv.FormatBool(want))
	}
	get(false)
	for _, enabled := range []bool{true, false} {
		rec := doUpdateSettings(t, h, map[string]any{"api_key_group_failover_enabled": enabled}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		want := strconv.FormatBool(enabled)
		require.Contains(t, rec.Body.String(), `"api_key_group_failover_enabled":`+want)
		require.Equal(t, want, repo.values[service.SettingKeyAPIKeyGroupFailoverEnabled])
		rec = doUpdateSettings(t, h, map[string]any{"site_name": "Fixture"}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, want, repo.values[service.SettingKeyAPIKeyGroupFailoverEnabled])
		get(enabled)
	}
	rec := doUpdateSettings(t, h, map[string]any{"api_key_group_failover_enabled": "true"}, nil)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "false", repo.values[service.SettingKeyAPIKeyGroupFailoverEnabled])
}
