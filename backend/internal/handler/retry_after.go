package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// applyRateLimitRetryAfter forwards an upstream rate-limit cooldown hint to the
// downstream error response. Only explicit upstream 429s qualify: capacity-shed
// and generic 5xx responses advertise long windows that clients would honor by
// sleeping through a transient blip (#8560, #8938).
func applyRateLimitRetryAfter(c *gin.Context, failoverErr *service.UpstreamFailoverError, cfg *config.Config) {
	if c == nil || failoverErr == nil || failoverErr.IsOpenAICapacityShed() {
		return
	}
	service.SetUpstreamRateLimitRetryAfter(c, failoverErr.StatusCode, failoverErr.ResponseHeaders, failoverErr.ResponseBody, cfg)
}

// handleFailoverExhaustedSimple 简化版本，用于没有响应体的情况
