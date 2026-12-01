//go:build unit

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

func TestAutoConfigRPMSaveReadAndLegacyClient(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &opsHandlerWritableSettings{raw: `{"enabled":false,"platform":"openai"}`}
	cfg := &config.Config{}
	cfg.Runtime.Role = config.RuntimeRoleGateway
	svc := service.ProvideAccountOpsService(repo, opsHandlerQueue{}, nil, nil, modelBillingHandlerGroups{}, cfg, nil, nil, nil, nil, nil)
	svc.Stop()
	handler := NewAccountOpsHandler(svc, nil)
	router := gin.New()
	router.PUT("/config", handler.SaveAutoConfig)
	router.GET("/config", handler.GetAutoConfig)
	for _, tc := range []struct {
		name, body   string
		status, want int
	}{
		{"legacy default", `{"priority":6}`, 200, 200},
		{"custom", `{"base_rpm":75}`, 200, 75},
		{"older client preserves custom", `{"priority":7}`, 200, 75},
		{"disable", `{"base_rpm":0}`, 200, 0},
		{"older client preserves zero", `{"priority":8}`, 200, 0},
		{"negative", `{"base_rpm":-1}`, 400, 0},
		{"too high", `{"base_rpm":10001}`, 400, 0},
		{"fraction", `{"base_rpm":1.5}`, 400, 0},
		{"null", `{"base_rpm":null}`, 400, 0},
		{"string", `{"base_rpm":"200"}`, 400, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := repo.raw
			written := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPut, "/config", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(written, request)
			require.Equal(t, tc.status, written.Code, written.Body.String())
			if tc.status != http.StatusOK {
				require.Equal(t, before, repo.raw)
			}
			read := httptest.NewRecorder()
			router.ServeHTTP(read, httptest.NewRequest(http.MethodGet, "/config", nil))
			require.Equal(t, http.StatusOK, read.Code)
			var payload struct {
				Data service.OAuthAutoConfig `json:"data"`
			}
			require.NoError(t, json.Unmarshal(read.Body.Bytes(), &payload))
			require.Equal(t, tc.want, payload.Data.BaseRPM)
		})
	}
}
