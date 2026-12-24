//go:build unit

package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNativeIPv6Routes(t *testing.T) {
	router := gin.New()
	group := router.Group("/api/v1/admin")
	group.Use(gin.HandlerFunc(middleware.NewAdminAuthMiddleware(nil, nil, nil, nil)))
	registerProxyRoutes(group, &handler.Handlers{Admin: &handler.AdminHandlers{Proxy: admin.NewProxyHandler(nil)}}, func(c *gin.Context) { c.Next() })
	const path = "/api/v1/admin/proxies/native-ipv6"
	for method, route := range map[string]string{"GET": path, "PUT": path, "POST": path + "/allocate"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, route, nil))
		require.Equal(t, http.StatusUnauthorized, w.Code)
	}
}
