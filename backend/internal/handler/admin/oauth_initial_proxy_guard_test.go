package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type initialProxyPreparerStub struct {
	service.AdminService
	id       *int64
	err      error
	calls    int
	platform string
}

func (s *initialProxyPreparerStub) PrepareInitialOAuthProxy(ctx context.Context, platform string) (context.Context, *int64, error) {
	s.calls++
	s.platform = platform
	return ctx, s.id, s.err
}
func TestInitialOAuthProxyGuardPersistsBeforeAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	id := int64(73)
	for _, platform := range []string{"anthropic", "openai", "gemini", "antigravity", "grok"} {
		paths := map[string]string{"anthropic": "/accounts/cookie-auth", "openai": "/openai/refresh-token", "gemini": "/gemini/oauth/exchange-code", "antigravity": "/antigravity/oauth/refresh-token", "grok": "/grok/oauth/password"}
		t.Run(platform, func(t *testing.T) {
			repo := &initialProxyPreparerStub{id: &id}
			h := &AccountHandler{adminService: repo}
			r := gin.New()
			r.Use(h.InitialOAuthProxyGuard)
			path := "/api/v1/admin" + paths[platform]
			reached := false
			r.POST(path, func(c *gin.Context) {
				reached = true
				require.Equal(t, 1, repo.calls, "reservation must precede token and probe handler")
				require.Equal(t, platform, repo.platform)
				var payload map[string]any
				require.NoError(t, c.ShouldBindJSON(&payload))
				require.Equal(t, float64(id), payload["proxy_id"])
				require.Equal(t, "single", payload["proxy_mode"])
				require.NotContains(t, payload, "proxy_ids")
				require.Equal(t, "fixture-refresh", payload["refresh_token"])
				require.Equal(t, "fixture-state", payload["state"])
				_, ok := c.Request.Context().Deadline()
				require.True(t, ok)
				c.Status(204)
			})
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"proxy_id":999,"proxy_mode":"request","proxy_ids":[999],"refresh_token":"fixture-refresh","state":"fixture-state"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, 204, w.Code)
			require.True(t, reached)
		})
	}
}
func TestInitialOAuthProxyGuardFailureAndDisabled(t *testing.T) {
	for _, mode := range []string{"failure", "disabled", "account_scoped"} {
		t.Run(mode, func(t *testing.T) {
			repo := &initialProxyPreparerStub{}
			if mode == "failure" {
				repo.err = errors.New("pool unavailable")
			}
			h := &AccountHandler{adminService: repo}
			r := gin.New()
			r.Use(h.InitialOAuthProxyGuard)
			path := "/api/v1/admin/openai/refresh-token"
			if mode == "account_scoped" {
				path = "/api/v1/admin/openai/accounts/:id/refresh"
			}
			reached := false
			r.POST(path, func(c *gin.Context) {
				reached = true
				var data map[string]any
				require.NoError(t, json.NewDecoder(c.Request.Body).Decode(&data))
				require.Equal(t, float64(99), data["proxy_id"])
				c.Status(204)
			})
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, strings.ReplaceAll(path, ":id", "42"), strings.NewReader(`{"proxy_id":99}`)))
			if mode == "failure" {
				require.False(t, reached)
				require.GreaterOrEqual(t, w.Code, 400)
			} else {
				require.True(t, reached)
				require.Equal(t, 204, w.Code)
			}
			if mode == "account_scoped" {
				require.Zero(t, repo.calls)
			}
		})
	}
}

func TestInitialOAuthSetupTokenRoutesUseSamePolicy(t *testing.T) {
	for _, path := range []string{"/accounts/generate-setup-token-url", "/accounts/exchange-setup-token-code", "/accounts/setup-token-cookie-auth"} {
		require.Equal(t, service.PlatformAnthropic, initialOAuthRequestPlatform("/api/v1/admin"+path))
	}
}

func TestInitialOAuthProxyGuardPoolExhaustionIsActionable(t *testing.T) {
	repo := &initialProxyPreparerStub{err: service.ErrOAuthInitialProxyPoolExhausted}
	h := &AccountHandler{adminService: repo}
	r := gin.New()
	r.Use(h.InitialOAuthProxyGuard)
	reached := false
	r.POST("/api/v1/admin/openai/refresh-token", func(c *gin.Context) { reached = true; c.Status(204) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/admin/openai/refresh-token", strings.NewReader(`{}`)))
	require.Equal(t, http.StatusConflict, w.Code)
	require.False(t, reached, "no OAuth request may be issued after pool exhaustion")
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, "OAUTH_INITIAL_PROXY_POOL_EXHAUSTED", body["reason"])
	require.Equal(t, "无法自动分配 IP，请补充 IP 代理池后再添加 OAuth 账号", body["message"])
}
