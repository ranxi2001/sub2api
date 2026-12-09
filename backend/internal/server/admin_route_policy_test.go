//go:build unit

package server

import (
	"encoding/csv"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func adminPolicyMarker(c *gin.Context) { c.Next() }

// Use the application's actual top-level registrar as a second boundary. A
// future RegisterFooRoutes containing admin APIs cannot escape the focused
// routes-package contract tests just because it uses a new registrar.
func TestAdminRoutePolicyFullRouterParity(t *testing.T) {
	assertAdminRoutePolicy(t, &config.Config{})
}

func TestAdminRoutePolicyWebReplicaParity(t *testing.T) {
	assertAdminRoutePolicy(t, &config.Config{Runtime: config.RuntimeConfig{
		Role: config.RuntimeRoleGateway, ServeWeb: true,
	}})
}

func assertAdminRoutePolicy(t *testing.T, cfg *config.Config) {
	t.Helper()
	gin.SetMode(gin.TestMode)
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
	f, err := os.Open("routes/testdata/admin-route-policy.tsv")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	reader := csv.NewReader(f)
	reader.Comma = '\t'
	reader.Comment = '#'
	reader.FieldsPerRecord = 8
	rows, err := reader.ReadAll()
	require.NoError(t, err)
	expected := map[string]bool{}
	for _, row := range rows {
		if row[3] == "admin" {
			expected[row[0]+" "+row[1]] = true
		}
	}
	seen := map[string]bool{}
	marker := runtime.FuncForPC(reflect.ValueOf(adminPolicyMarker).Pointer()).Name()
	r := gin.New()
	r.Use(func(c *gin.Context) {
		key := c.Request.Method + " " + c.FullPath()
		hasAdminAuth := slices.Contains(c.HandlerNames(), marker)
		// Include admin-prefixed routes even if their middleware was accidentally
		// removed; include non-prefixed admin-auth routes such as /api/v1/pages.
		if hasAdminAuth || c.FullPath() == "/api/v1/admin" || strings.HasPrefix(c.FullPath(), "/api/v1/admin/") || expected[key] {
			require.True(t, expected[key], "unclassified management route in the full router: %s", key)
			require.True(t, hasAdminAuth, "management route lost admin authentication: %s", key)
			seen[key] = true
		}
		c.AbortWithStatus(204)
	})
	pass := func(c *gin.Context) { c.Next() }
	cfg.Pricing.DataDir = t.TempDir()
	registerRoutes(r, h, pass, pass, adminPolicyMarker, pass, pass, pass, nil, nil, nil, nil, nil, cfg, nil)
	for _, route := range r.Routes() {
		parts := strings.Split(route.Path, "/")
		for i, p := range parts {
			if strings.HasPrefix(p, ":") {
				parts[i] = "1"
			}
			if strings.HasPrefix(p, "*") {
				parts[i] = "fixture"
			}
		}
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(route.Method, strings.Join(parts, "/"), nil))
	}
	require.Equal(t, expected, seen, "all classified admin routes must exist in the actual application router")
}
