package middleware

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func OpenAIWebSocketIngress(settings *service.SettingService, _ any) gin.HandlerFunc {
	return func(c *gin.Context) {
		if settings == nil || !isResponsesWebSocketRoute(c) || !isWebSocketUpgradeRequest(c) {
			c.Next()
			return
		}
		mode := settings.ResolveOpenAIWebSocketIngressMode(c.Request.Context())
		if mode == service.OpenAIWebSocketIngressModeDisabled {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatusJSON(http.StatusUpgradeRequired, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "openai_websocket_ingress_disabled", "message": "Responses WebSocket is disabled. Use HTTP POST /v1/responses instead."}})
			return
		}
		if mode == service.OpenAIWebSocketIngressModeEnabled {
			c.Next()
			return
		}
		ctx := service.WithOpenAIWSAdaptiveIngress(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		// auto now admits HTTP-only groups as a bridged WS ingress. The gateway
		// scheduler still prefers native WS accounts and selects an HTTP/SSE
		// fallback when no native transport is eligible for the requested turn.
		c.Next()
	}
}
