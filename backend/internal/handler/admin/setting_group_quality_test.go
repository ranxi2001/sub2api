//go:build unit

package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestGroupQualitySettingRoundTripAndOmission(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{service.SettingKeySiteName: "Fixture"})
	for _, enabled := range []bool{true, false} {
		rec := doUpdateSettings(t, h, map[string]any{"api_key_group_quality_routing_enabled": enabled}, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), `"api_key_group_quality_routing_enabled":`)
		want := "false"
		if enabled {
			want = "true"
		}
		require.Equal(t, want, repo.values[service.SettingKeyAPIKeyGroupQualityRoutingEnabled])
		rec = doUpdateSettings(t, h, map[string]any{"site_name": "Fixture"}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, want, repo.values[service.SettingKeyAPIKeyGroupQualityRoutingEnabled])
	}
}
