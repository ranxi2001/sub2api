package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpstreamCostGuardSaveRejectsRuntimeAndUnknownFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &AccountHandler{upstreamBillingProbe: service.NewUpstreamBillingProbeService(nil, nil, nil)}
	router := gin.New()
	router.PUT("/accounts/:id/cost-guard", h.SaveUpstreamCostGuard)
	for _, body := range []string{
		`{"revision":"2026-12-06T12:00:00Z","config":{"enabled":false},"held":false}`,
		`{"revision":"2026-12-06T12:00:00Z","config":{"enabled":true,"max_rate_multiplier":2,"held":false}}`,
		`{"revision":"2026-12-06T12:00:00Z","config":{"enabled":true,"max_rate_multiplier":2,"mode":"selling_price"}}`,
		`{"revision":"2026-12-06T12:00:00Z","config":null}`,
		`{"config":{"enabled":true,"max_rate_multiplier":2}}`,
		`{"config":{}} {}`,
		strings.Repeat(" ", 16385),
	} {
		req := httptest.NewRequest(http.MethodPut, "/accounts/7/cost-guard", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code, body)
	}
}
