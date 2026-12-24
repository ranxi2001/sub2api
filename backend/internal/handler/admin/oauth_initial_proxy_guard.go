package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type initialOAuthProxyPreparer interface {
	PrepareInitialOAuthProxy(context.Context, string) (context.Context, *int64, error)
}

// These endpoints have no persisted account yet and can issue upstream traffic
// before CreateAccount. Account-scoped refresh/reauth continues its own policy.
func initialOAuthRequestPlatform(path string) string {
	switch strings.TrimPrefix(path, "/api/v1/admin") {
	case "/accounts/generate-auth-url", "/accounts/generate-setup-token-url", "/accounts/exchange-code", "/accounts/exchange-setup-token-code", "/accounts/cookie-auth", "/accounts/setup-token-cookie-auth":
		return service.PlatformAnthropic
	case "/openai/generate-auth-url", "/openai/exchange-code", "/openai/refresh-token", "/openai/create-from-oauth", "/openai/create-from-codex-pat":
		return service.PlatformOpenAI
	case "/gemini/oauth/auth-url", "/gemini/oauth/exchange-code":
		return service.PlatformGemini
	case "/antigravity/oauth/auth-url", "/antigravity/oauth/exchange-code", "/antigravity/oauth/refresh-token":
		return service.PlatformAntigravity
	case "/grok/oauth/auth-url", "/grok/oauth/exchange-code", "/grok/oauth/refresh-token", "/grok/oauth/sso-token", "/grok/oauth/password", "/grok/oauth/create-from-oauth", "/grok/sso-to-oauth":
		return service.PlatformGrok
	default:
		return ""
	}
}

func (h *AccountHandler) InitialOAuthProxyGuard(c *gin.Context) {
	if c.Request.Method != http.MethodPost {
		c.Next()
		return
	}
	platform := initialOAuthRequestPlatform(c.FullPath())
	if platform == "" {
		c.Next()
		return
	}
	preparer, ok := h.adminService.(initialOAuthProxyPreparer)
	if !ok {
		response.InternalError(c, "OAuth proxy policy service unavailable")
		c.Abort()
		return
	}
	// On native-enabled hosts a manual choice, including zero, precedes
	// the static pool. Do not consume a reservation for these requests.
	if provider, ok := h.adminService.(nativeIPv6Provider); ok && provider.NativeIPv6() != nil && provider.NativeIPv6().Configured() {
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20+1))
		var selected struct {
			ProxyID *int64 `json:"proxy_id"`
		}
		if err != nil || len(raw) > 8<<20 || json.Unmarshal(raw, &selected) != nil ||
			(selected.ProxyID != nil && *selected.ProxyID < 0) {
			response.BadRequest(c, "Invalid OAuth request")
			c.Abort()
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))
		if selected.ProxyID != nil {
			ctx := service.WithExplicitOAuthProxy(c.Request.Context(), *selected.ProxyID)
			c.Request = c.Request.WithContext(ctx)
			c.Next()
			return
		}
	}
	ctx, id, err := preparer.PrepareInitialOAuthProxy(c.Request.Context(), platform)
	if err != nil {
		response.ErrorFrom(c, err)
		c.Abort()
		return
	}
	if id == nil {
		c.Next()
		return
	}
	// Bound body reads avoid copying arbitrary account backup payloads. These
	// endpoints are small authentication requests; no credentials are logged.
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 8<<20+1))
	if err != nil || len(raw) > 8<<20 {
		response.BadRequest(c, "OAuth request too large or unreadable")
		c.Abort()
		return
	}
	payload := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err = json.Unmarshal(raw, &payload); err != nil || payload == nil {
			response.BadRequest(c, "Invalid OAuth request")
			c.Abort()
			return
		}
	}
	payload["proxy_id"], _ = json.Marshal(*id)
	payload["proxy_mode"] = json.RawMessage(`"single"`)
	delete(payload, "proxy_ids")
	body, err := json.Marshal(payload)
	if err != nil {
		response.BadRequest(c, "Invalid OAuth request")
		c.Abort()
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 14*time.Minute)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	c.Request.ContentLength = int64(len(body))
	c.Next()
}
