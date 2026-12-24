package middleware

import (
	"context"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type OpenAIWebSocketIngressDecider interface {
	ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(context.Context, *service.APIKey) bool
}

func OpenAIWebSocketIngress(settings *service.SettingService, openAIGateway OpenAIWebSocketIngressDecider) gin.HandlerFunc {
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
		if openAIGateway != nil {
			if apiKey, ok := GetAPIKeyFromContext(c); ok && openAIGateway.ShouldDeclineOpenAIWebSocketUpgradeInAutoMode(ctx, apiKey) {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.Header("Cache-Control", "no-store")
				c.AbortWithStatusJSON(http.StatusUpgradeRequired, gin.H{"error": gin.H{"type": "invalid_request_error", "code": "openai_websocket_ingress_prefer_http", "message": "No upstream WebSocket account is currently available for this group. Retry with HTTP POST /v1/responses."}})
				return
			}
		}
		c.Next()
	}
}
