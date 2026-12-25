//go:build unit

package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNativeIPv6AdminWrites(t *testing.T) {
	const path = "/api/v1/admin/proxies/native-ipv6"
	cfg := &config.Config{JWT: config.JWTConfig{Secret: t.Name(), ExpireHour: 1}}
	auth := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	actor := &service.User{ID: 17, Status: service.StatusActive}
	users := &stubUserRepo{getByID: func(context.Context, int64) (*service.User, error) { return actor, nil }}
	logs := &auditCaptureRepository{}
	audit := service.NewAuditLogService(logs, nil)
	audit.Start()
	router := gin.New()
	router.Use(gin.HandlerFunc(NewAdminAuthMiddleware(auth, service.NewUserService(users, nil, nil, nil), nil, nil)))
	router.Use(gin.HandlerFunc(NewAuditLogMiddleware(audit)))
	for method, route := range map[string]string{"PUT": path, "POST": path + "/allocate"} {
		require.False(t, ObserverAccountRouteAllowed(method, route))
		require.False(t, adminaccess.RouteAllowed(adminaccess.Policy{GlobalPermissions: []string{"proxies.read"}}, method, route))
		require.True(t, adminaccess.RouteAllowed(adminaccess.Policy{FullAccess: true}, method, route))
		router.Handle(method, route, func(c *gin.Context) { c.Status(http.StatusNoContent) })
		for _, role := range []string{service.RoleObserver, "operator", service.RoleUser, service.RoleAdmin} {
			actor.Role = role
			token, err := auth.GenerateToken(t.Context(), actor)
			require.NoError(t, err)
			req := httptest.NewRequest(method, route, strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if role == service.RoleAdmin {
				require.Equal(t, http.StatusNoContent, w.Code)
			} else {
				require.Equal(t, http.StatusForbidden, w.Code)
			}
		}
	}
	audit.Stop()
	require.Len(t, logs.logs, 2)
	require.ElementsMatch(t, []string{"admin.proxies.native_ipv6.update", "admin.proxies.native_ipv6.allocate"}, []string{logs.logs[0].Action, logs.logs[1].Action})
}
