//go:build unit

package routes

import (
	"context"
	"encoding/csv"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/managementmcp"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Adapted from kiss-kedaya/sub2api@7d4d77cc29daa98b674eeefa65505d9282a1c34b:
// buildFullAdminRouteTree, Route/UnclassifiedAdminRoutes and the injected-route
// regression. This fork checks existing authorization; it does not adopt the
// source's machine allowlist or its prefix-based classification fallback.
func policyAdminAuth(c *gin.Context) { c.Next() }
func policyUserAuth(c *gin.Context)  { c.Next() }
func policyStepUp(c *gin.Context)    { c.Next() }

// Populate all handler pointers, including optional features. New optional
// handlers cannot silently disappear from coverage just because a fixture was
// not updated. Their services remain nil: the inspection middleware aborts
// before authentication, rate limiting or any business handler can execute.
func policyHandlers() *handler.Handlers {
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
	return h
}

func buildPolicyRouteTree(t *testing.T, inspect gin.HandlerFunc) *gin.Engine {
	t.Helper()
	return buildPolicyRouteTreeWithAuth(t, inspect, policyAdminAuth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), policyStepUp)
}

func buildPolicyRouteTreeWithAuth(t *testing.T, inspect gin.HandlerFunc, auth middleware.AdminAuthMiddleware, audit middleware.AuditLogMiddleware, step middleware.StepUpAuthMiddleware) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(inspect)
	h := policyHandlers()
	v1 := r.Group("/api/v1")
	RegisterAdminRoutes(v1, h, auth, audit, step, nil, nil)
	RegisterPaymentRoutes(v1, h.Payment, h.PaymentWebhook, h.Admin.Payment, policyUserAuth, auth, audit, nil, nil, nil)
	handler.RegisterPageRoutes(v1, t.TempDir(), policyUserAuth, gin.HandlerFunc(auth), nil)
	return r
}

type routePolicy struct {
	Method, Path, Class, Auth, StepUp, Observer, FullKey, Permissions string
}

func (p routePolicy) key() string { return p.Method + " " + p.Path }

func readRoutePolicies(t *testing.T) map[string]routePolicy {
	t.Helper()
	f, err := os.Open("testdata/admin-route-policy.tsv")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.Close()) })
	reader := csv.NewReader(f)
	reader.Comma = '\t'
	reader.Comment = '#'
	reader.FieldsPerRecord = 8
	records, err := reader.ReadAll()
	require.NoError(t, err)
	out := make(map[string]routePolicy, len(records))
	for _, row := range records {
		p := routePolicy{row[0], row[1], row[2], row[3], row[4], row[5], row[6], row[7]}
		require.NotContains(t, out, p.key(), "duplicate classification")
		require.Contains(t, []string{"read", "write", "secret", "dangerous", "public", "user", "worker", "capability"}, p.Class, p.key())
		require.Contains(t, []string{"admin", "user", "handler"}, p.Auth, p.key())
		require.Contains(t, []string{"route", "handler", "none"}, p.StepUp, p.key())
		require.Contains(t, []string{"true", "false"}, p.Observer, p.key())
		require.Contains(t, []string{"true", "false"}, p.FullKey, p.key())
		out[p.key()] = p
	}
	return out
}

// An exact lookup deliberately has no directory, method or role fallback.
func unclassifiedPolicyRoutes(routes gin.RoutesInfo, policies map[string]routePolicy) []string {
	var missing []string
	for _, route := range routes {
		key := route.Method + " " + route.Path
		if _, ok := policies[key]; !ok {
			missing = append(missing, key)
		}
	}
	sort.Strings(missing)
	return missing
}

func concretePolicyPath(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ":") {
			parts[i] = "1"
		}
		if strings.HasPrefix(part, "*") {
			parts[i] = "fixture"
		}
	}
	return strings.Join(parts, "/")
}

func policyHandlerName(fn gin.HandlerFunc) string {
	return runtime.FuncForPC(reflect.ValueOf(fn).Pointer()).Name()
}

// Each permission is checked independently, so adding an existing endpoint to
// another permission is visible even if its overall allow/deny stays unchanged.
func policyRoutePermissions(method, path string) string {
	var allowed []string
	for _, permission := range adminaccess.PermissionCatalog() {
		p := adminaccess.Policy{}
		if permission.Scope == "global" {
			p.GlobalPermissions = []string{permission.ID}
		} else {
			p.Rules = []adminaccess.Rule{{Permissions: []string{permission.ID}, AllGroups: true, AccountTypes: []string{"oauth"}}}
		}
		if adminaccess.RouteAllowed(p, method, path) {
			allowed = append(allowed, permission.ID)
		}
	}
	sort.Strings(allowed)
	if len(allowed) == 0 {
		return "-"
	}
	return strings.Join(allowed, ",")
}

func TestAdminRoutePolicyCoverage(t *testing.T) {
	policies := readRoutePolicies(t)
	var inspected string
	r := buildPolicyRouteTree(t, func(c *gin.Context) {
		inspected = c.Request.Method + " " + c.FullPath()
		p, ok := policies[inspected]
		require.True(t, ok, "unclassified: %s", inspected)
		names := c.HandlerNames()
		require.Equal(t, p.Auth == "admin", slices.Contains(names, policyHandlerName(policyAdminAuth)), inspected)
		require.Equal(t, p.Auth == "user", slices.Contains(names, policyHandlerName(policyUserAuth)), inspected)
		require.Equal(t, p.StepUp == "route", slices.Contains(names, policyHandlerName(policyStepUp)), inspected)
		c.AbortWithStatus(http.StatusNoContent)
	})
	routes := r.Routes()
	require.Empty(t, unclassifiedPolicyRoutes(routes, policies), "classify every new method + Gin path in testdata/admin-route-policy.tsv")
	require.Len(t, routes, len(policies), "remove obsolete policy entries only after reviewing the route removal")
	for _, route := range routes {
		p := policies[route.Method+" "+route.Path]
		require.Equal(t, p.Observer == "true", middleware.ObserverAccountRouteAllowed(route.Method, route.Path), p.key())
		require.Equal(t, p.FullKey == "true", adminaccess.RouteAllowed(adminaccess.Policy{FullAccess: true}, route.Method, route.Path), p.key())
		require.False(t, adminaccess.RouteAllowed(adminaccess.Policy{}, route.Method, route.Path), p.key())
		require.Equal(t, p.Permissions, policyRoutePermissions(route.Method, route.Path), p.key())
		inspected = ""
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(route.Method, concretePolicyPath(route.Path), nil))
		require.Equal(t, p.key(), inspected, "request must resolve to the enumerated route")
		require.Equal(t, http.StatusNoContent, w.Code, p.key())
	}
	t.Logf("classified %d actual routes including explicit public, worker and user exceptions", len(routes))
}

func TestAdminRoutePolicyRejectsUnclassifiedRoutes(t *testing.T) {
	policies := readRoutePolicies(t)
	r := buildPolicyRouteTree(t, func(c *gin.Context) { c.Abort() })
	// Test a new family, a new child in an existing family, a new method, and
	// an accidentally public route. No prefix/catch-all can count as coverage.
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/v1/admin/new-feature"},
		{"GET", "/api/v1/admin/accounts/:id/new-secret"},
		{"PATCH", "/api/v1/admin/settings"},
		{"GET", "/api/v1/new-public-secret"},
	} {
		r.Handle(route.method, route.path, func(c *gin.Context) { c.Status(204) })
	}
	require.Equal(t, []string{
		"GET /api/v1/admin/accounts/:id/new-secret", "GET /api/v1/admin/new-feature",
		"GET /api/v1/new-public-secret", "PATCH /api/v1/admin/settings",
	}, unclassifiedPolicyRoutes(r.Routes(), policies))
}

type policySettingsRepository struct{ service.SettingRepository }

func (*policySettingsRepository) GetValue(context.Context, string) (string, error) {
	return "false", nil
}

type policyUserRepository struct {
	service.UserRepository
	user *service.User
}

func (*policyUserRepository) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	return nil, nil
}

func (r *policyUserRepository) GetByID(context.Context, int64) (*service.User, error) {
	return r.user, nil
}

// These requests pass through the real registered admin authentication. Abort
// at the audit seam after admission: no services, credentials or outbound I/O.
// Resource/field filtering stays covered by custom_admin_key_access_test.go.
func TestAdminRoutePolicyAuthenticationContract(t *testing.T) {
	for _, identity := range []string{"admin", "observer", "restricted", "full", "anonymous"} {
		t.Run(identity, func(t *testing.T) {
			user := &service.User{ID: 9, Role: service.RoleAdmin, Status: service.StatusActive, ObserverGroupIDs: []int64{1}}
			if identity == "observer" {
				user.Role = service.RoleObserver
			}
			users := service.NewUserService(&policyUserRepository{user: user}, nil, nil, nil)
			authService := service.NewAuthService(nil, nil, nil, nil, &config.Config{JWT: config.JWTConfig{Secret: "route-policy-fixture", ExpireHour: 1}}, nil, nil, nil, nil, nil, nil, nil, nil)
			settings := service.NewSettingService(&policySettingsRepository{}, nil)
			settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
			header, credential := "Authorization", ""
			switch identity {
			case "admin", "observer":
				token, err := authService.GenerateToken(context.Background(), user)
				require.NoError(t, err)
				credential = "Bearer " + token
			case "restricted", "full":
				p := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.read"}, GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}}}}
				p.FullAccess = identity == "full"
				key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "policy-fixture", Enabled: true, ConfirmFullAccess: p.FullAccess, Policy: p}, 9)
				require.NoError(t, err)
				header = "x-api-key"
				credential = key
			}
			auth := middleware.NewAdminAuthMiddleware(authService, users, settings, nil)
			r := buildPolicyRouteTreeWithAuth(t, func(c *gin.Context) { c.Next() }, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.AbortWithStatus(204) }), policyStepUp)
			for _, tc := range []struct {
				method, path               string
				observer, restricted, full bool
			}{
				{"GET", "/api/v1/admin/accounts", true, true, true},
				{"GET", "/api/v1/admin/accounts/1/cost-guard", false, false, true},
				{"PUT", "/api/v1/admin/accounts/1/cost-guard", false, false, true},
				{"GET", "/api/v1/admin/settings", false, false, true},
				{"GET", "/api/v1/admin/settings/admin-api-keys", false, false, false},
				{"GET", "/api/v1/admin/accounts/data", true, false, true},
				{"POST", "/api/v1/admin/system/restart", false, false, true},
				{"GET", "/api/v1/admin/payment/orders", false, false, true},
			} {
				want := 403
				if identity == "admin" || identity == "observer" && tc.observer || identity == "restricted" && tc.restricted || identity == "full" && tc.full {
					want = 204
				}
				if identity == "anonymous" {
					want = 401
				}
				req := httptest.NewRequest(tc.method, tc.path, nil)
				if credential != "" {
					req.Header.Set(header, credential)
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, want, w.Code, tc.method+" "+tc.path+": "+w.Body.String())
			}
		})
	}
}

func TestAdminRoutePolicySensitiveContracts(t *testing.T) {
	policies := readRoutePolicies(t)
	for _, key := range []string{
		"GET /api/v1/admin/accounts/data", "POST /api/v1/admin/accounts/:id/export-session",
		"GET /api/v1/admin/accounts/:id/export-session/:task_id/download", "GET /api/v1/admin/proxies/data",
		"GET /api/v1/admin/backups/:id/download-url", "POST /api/v1/admin/settings/admin-api-keys",
		"POST /api/v1/admin/settings/admin-api-keys/:id/rotate",
	} {
		p, ok := policies[key]
		require.True(t, ok, key)
		require.Equal(t, "secret", p.Class, key)
		require.Equal(t, "admin", p.Auth, key)
		require.Equal(t, "route", p.StepUp, key)
		require.Equal(t, "-", p.Permissions, key)
	}
	for _, key := range []string{"POST /api/v1/admin/users", "PUT /api/v1/admin/users/:id", "PUT /api/v1/admin/settings"} {
		require.Equal(t, "handler", policies[key].StepUp, key)
	}
}

func TestAdminRoutePolicyStepUpWiring(t *testing.T) {
	policies := readRoutePolicies(t)
	var gated string
	step := middleware.StepUpAuthMiddleware(func(c *gin.Context) {
		gated = c.Request.Method + " " + c.FullPath()
		c.AbortWithStatusJSON(403, gin.H{"code": "STEP_UP_REQUIRED"})
	})
	r := buildPolicyRouteTreeWithAuth(t, func(c *gin.Context) { c.Next() }, policyAdminAuth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), step)
	for _, p := range policies {
		if p.StepUp != "route" {
			continue
		}
		gated = ""
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(p.Method, concretePolicyPath(p.Path), nil))
		require.Equal(t, p.key(), gated, "registered route must reach its step-up guard before its handler")
		require.Equal(t, 403, w.Code, p.key())
		require.Contains(t, w.Body.String(), "STEP_UP_REQUIRED", p.key())
	}
}

// MCP has a separate dispatch identity and deliberately narrower tool catalog.
// Every admin tool must still target a classified real management route.
func TestAdminRoutePolicyMCPTools(t *testing.T) {
	policies := readRoutePolicies(t)
	count := 0
	for _, tool := range managementmcp.ToolCatalog() {
		if !tool.Admin {
			continue
		}
		key := tool.Method + " " + tool.Path
		p, ok := policies[key]
		require.True(t, ok, "MCP tool %s targets an unclassified route: %s", tool.Name, key)
		require.Equal(t, "admin", p.Auth, key)
		count++
	}
	require.Positive(t, count)
}
