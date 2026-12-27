package middleware

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// clientAPIFormatPaths is what a customer has to call for each format.
var clientAPIFormatPaths = map[string]string{
	service.APIProtocolChatCompletions: "/v1/chat/completions",
	service.APIProtocolResponses:       "/v1/responses",
	service.APIProtocolAnthropic:       "/v1/messages",
	service.APIProtocolGemini:          "/v1beta/models/{model}:generateContent",
	service.APIFormatOpenAIImages:      "/v1/images/generations",
}

// clientAPIFormat derives the API format from the matched route. Listings,
// embeddings, audio, video and task queries belong to no format.
func clientAPIFormat(method, route string) string {
	if strings.Contains(route, "/v1beta/") {
		if method == http.MethodPost {
			return service.APIProtocolGemini
		}
		return ""
	}
	if strings.HasSuffix(route, "/responses") || strings.Contains(route, "/responses/") {
		return service.APIProtocolResponses // GET is the WebSocket entry.
	}
	if method != http.MethodPost {
		return ""
	}
	switch {
	case strings.HasSuffix(route, "/chat/completions"):
		return service.APIProtocolChatCompletions
	case strings.HasSuffix(route, "/messages"), strings.HasSuffix(route, "/messages/count_tokens"):
		return service.APIProtocolAnthropic
	case strings.Contains(route, "/images/generations"), strings.Contains(route, "/images/edits"):
		return service.APIFormatOpenAIImages
	}
	return ""
}

// GroupAPIFormats records the client's API format for account routes and
// rejects formats that the key's group does not offer. It runs after
// authentication and before any body is read or converted.
func GroupAPIFormats() gin.HandlerFunc {
	return func(c *gin.Context) {
		format := clientAPIFormat(c.Request.Method, c.FullPath())
		if format == "" {
			c.Next()
			return
		}
		c.Request = c.Request.WithContext(service.WithClientAPIFormat(c.Request.Context(), format))
		apiKey, ok := GetAPIKeyFromContext(c)
		if !ok || apiKey == nil || apiKey.Group.AcceptsAPIFormat(format) {
			c.Next()
			return
		}
		offered := make([]string, 0, len(apiKey.Group.APIFormats))
		for _, name := range apiKey.Group.APIFormats {
			offered = append(offered, clientAPIFormatPaths[name])
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
		MarkIngressRejected(c, IngressRejectAPIFormatNotOffered)
		message := fmt.Sprintf("This API key's group does not offer %s. Available: %s", clientAPIFormatPaths[format], strings.Join(offered, ", "))
		switch format {
		case service.APIProtocolGemini:
			GoogleErrorWriter(c, http.StatusForbidden, message)
		case service.APIProtocolAnthropic:
			c.JSON(http.StatusForbidden, gin.H{"type": "error", "error": gin.H{"type": "permission_error", "message": message}})
		default:
			c.JSON(http.StatusForbidden, gin.H{"error": gin.H{
				"message": message, "type": "permission_error", "param": nil, "code": "api_format_not_offered",
			}})
		}
		c.Abort()
	}
}
