//go:build unit

package routes

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLiandongRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	v1 := r.Group("/api/v1")
	h := &handler.Handlers{Admin: &handler.AdminHandlers{}, Catfk: handler.NewCatfkHandler(service.NewCatfkService(nil, nil))}
	auth := func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			c.AbortWithStatus(401)
			return
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 1})
		c.Next()
	}
	next := func(c *gin.Context) { c.Next() }
	RegisterUserRoutes(v1, h, auth, next, nil, nil)
	RegisterAdminRoutes(v1, h, auth, next, next, nil, nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
		contains           string
	}{
		{"POST", "admin/liandong/probe", "{}", 200, "unconfigured"},
		{"POST", "admin/liandong/probe", `{"proxy_id":42}`, 200, "proxy_error"},
		{"POST", "admin/liandong/probe", "{", 400, "Invalid Liandong"},
		{"POST", "admin/liandong/sync-pricing", "{}", 400, "LIANDONG_SHOP_REQUIRED"},
		{"POST", "admin/liandong/sync-pricing", "{", 400, "Invalid Liandong"},
		{"GET", "liandong/products", "", 404, "LIANDONG_DISABLED"},
		{"POST", "liandong/readiness", "{}", 200, "disabled"},
		{"POST", "liandong/order", "{}", 400, "Invalid order"},
		{"POST", "liandong/check", "{}", 400, "Invalid order"},
		{"POST", "liandong/cancel", "{}", 400, "Invalid order"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			for _, signed := range []bool{false, true} {
				req := httptest.NewRequest(tc.method, "/api/v1/"+tc.path, strings.NewReader(tc.body))
				if signed {
					req.Header.Set("Authorization", "fixture")
				}
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				if !signed {
					require.Equal(t, 401, rec.Code)
					continue
				}
				require.Equal(t, tc.status, rec.Code, rec.Body.String())
				require.Contains(t, rec.Body.String(), tc.contains)
			}
		})
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/liandong-assistant/poll", nil))
	require.Equal(t, 404, rec.Code)
}
