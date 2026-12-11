//go:build unit

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// TestProvideHTTPServerAppliesGatewayPathAlias 确认生产 HTTP handler 真的套了
// 网关路径规范化层（0~N 个 /v1 前缀都能命中同一个普通路由）。
func TestProvideHTTPServerAppliesGatewayPathAlias(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/v1/messages", func(c *gin.Context) {
		c.String(http.StatusOK, "canonical")
	})

	srv := ProvideHTTPServer(&config.Config{}, router, NewLifecycle())
	require.NotNil(t, srv.Handler)

	for _, requestPath := range []string{
		"/v1/messages",
		"/v1/v1/messages",
		"/v1/v1/v1/v1/v1/v1/messages",
		"/messages",
	} {
		req := httptest.NewRequest(http.MethodPost, requestPath, strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		srv.Handler.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, "path=%q", requestPath)
		require.Equal(t, "canonical", w.Body.String(), "path=%q", requestPath)
	}

	// 折叠后仍然不存在的子路径要拿到 JSON 诊断，而不是空 404。
	req := httptest.NewRequest(http.MethodPost, "/v1/v1/definitely-not-a-route", strings.NewReader(`{}`))
	w := httptest.NewRecorder()
	srv.Handler.ServeHTTP(w, req)
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Contains(t, w.Header().Get("Content-Type"), "application/json")
	require.Contains(t, w.Body.String(), "Base URL")
}

func TestProvideHTTPServerCountsAndRejectsNormalizedBusinessPaths(t *testing.T) {
	for _, h2c := range []bool{false, true} {
		for _, path := range []string{"//v1/chat/completions", "/v1//chat/completions/", "/chat/completions", "/v1/v1/chat/completions"} {
			t.Run(path+fmt.Sprint(h2c), func(t *testing.T) {
				l := NewLifecycle()
				router := gin.New()
				calls := 0
				router.POST("/v1/chat/completions", func(c *gin.Context) {
					calls++
					require.Equal(t, "/v1/chat/completions", c.Request.URL.Path)
					l.mu.Lock()
					count := l.businessActive
					l.mu.Unlock()
					require.Equal(t, 1, count)
					c.Status(http.StatusOK)
				})
				router.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
				router.GET("/api/v1/admin/system/load-balancer", func(c *gin.Context) { c.Status(http.StatusOK) })
				cfg := ingressTestConfig()
				cfg.Server.H2C.Enabled = h2c
				srv := ProvideHTTPServer(cfg, router, l)
				request := func(method, target string) *httptest.ResponseRecorder {
					w := httptest.NewRecorder()
					srv.Handler.ServeHTTP(w, httptest.NewRequest(method, target, nil))
					return w
				}
				require.Equal(t, http.StatusOK, request(http.MethodPost, path).Code)
				l.SetMaintenance(true)
				require.Equal(t, http.StatusServiceUnavailable, request(http.MethodPost, path).Code)
				require.Equal(t, 1, calls)
				health := request(http.MethodGet, "/health")
				require.Equal(t, http.StatusOK, health.Code)
				require.Equal(t, "0", health.Header().Get("X-Sub2API-Active-Requests"))
				require.Equal(t, http.StatusServiceUnavailable, request(http.MethodGet, "/readyz").Code)
				require.Equal(t, http.StatusOK, request(http.MethodGet, "/api/v1/admin/system/load-balancer").Code)
				l.SetMaintenance(false)
				require.Equal(t, http.StatusOK, request(http.MethodGet, "/readyz").Code)
			})
		}
	}
}
