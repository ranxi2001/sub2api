//go:build unit

package server

import (
	"reflect"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestWebReplicaRegistersFullHTTPRoutesWithoutStartingGlobalJobs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	build := func(role string, web bool) map[string]bool {
		h := &handler.Handlers{}
		fill := func(v reflect.Value) {
			for i := 0; i < v.NumField(); i++ {
				f := v.Field(i)
				if f.Kind() == reflect.Pointer && f.Type().Elem().Kind() == reflect.Struct {
					f.Set(reflect.New(f.Type().Elem()))
				}
			}
		}
		fill(reflect.ValueOf(h).Elem())
		fill(reflect.ValueOf(h.Admin).Elem())
		cfg := &config.Config{Runtime: config.RuntimeConfig{Role: role, ServeWeb: web}}
		cfg.Pricing.DataDir = t.TempDir()
		router := gin.New()
		pass := func(c *gin.Context) { c.Next() }
		registerRoutes(router, h, pass, pass, pass, pass, pass, pass, nil, nil, nil, nil, nil, cfg, nil)
		result := map[string]bool{}
		for _, route := range router.Routes() {
			result[route.Method+" "+route.Path] = true
		}
		require.Equal(t, role != config.RuntimeRoleGateway, cfg.RunsBackgroundJobs())
		return result
	}
	full := build(config.RuntimeRoleFull, false)
	replica := build(config.RuntimeRoleGateway, true)
	require.Equal(t, full, replica)
	require.True(t, replica["GET /api/v1/settings/public"])
	require.True(t, replica["POST /api/v1/auth/login"])
	require.True(t, replica["GET /api/v1/user/profile"])
	require.True(t, replica["POST /v1/responses"])
	gateway := build(config.RuntimeRoleGateway, false)
	require.False(t, gateway["POST /api/v1/auth/login"])
	require.True(t, gateway["POST /v1/responses"])
}
