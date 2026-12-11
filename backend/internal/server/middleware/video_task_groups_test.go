//go:build unit

package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoTaskReadPinsOriginalGroupAndRejectsRevocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	primary, original := int64(1), int64(2)
	groups := map[int64]*service.Group{
		1: {ID: 1, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 0.1},
		2: {ID: 2, Status: service.StatusActive, Platform: service.PlatformOpenAI, RateMultiplier: 9},
	}
	key := &service.APIKey{ID: 7, UserID: 8, Status: service.StatusActive, GroupID: &primary, GroupIDs: []int64{1, 2}, Group: groups[1], User: &service.User{ID: 8, Status: service.StatusActive, Balance: 10}}
	cfg := &config.Config{}
	svc := service.NewAPIKeyService(nil, nil, creditFallbackGroups{groups: groups}, nil, nil, nil, cfg)
	svc.SetGroupPolicy(qualityMiddlewarePolicy(false))
	probe := &balanceGroupRouter{available: true}
	svc.SetGroupRouter(probe)
	task := &service.VideoTask{UserID: 8, APIKeyID: 7, GroupID: &original, Platform: service.PlatformOpenAI}
	router := gin.New()
	router.GET("/v1/videos/panel", func(c *gin.Context) {
		selected, err := selectAPIKeyRequestGroup(c, svc, nil, cfg, key, false)
		if groups[2].IsExclusive {
			require.Error(t, err)
			require.Nil(t, selected)
			return
		}
		require.NoError(t, err)
		require.Equal(t, original, *selected.GroupID)
		c.Status(204)
	})
	get := func() int {
		request := httptest.NewRequest("GET", "/v1/videos/panel", nil)
		request = request.WithContext(service.WithVideoTaskOwnerRoute(service.WithVideoTaskPanelRead(request.Context()), task))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, request)
		return w.Code
	}
	require.Equal(t, 204, get())
	require.Zero(t, probe.calls, "task reads must not reschedule by current prices")
	groups[2].IsExclusive = true
	require.Equal(t, 403, get())
	require.Zero(t, probe.calls, "revocation must not fall back to another group")
}
