package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/semaphore"
)

// Approximate one decoded body, a rewrite, compressed output and scratch.
// This is an admission weight for large inline histories, not a heap bound.
// Divide the capacity up front so request sizes cannot overflow on multiplication.
const (
	responsesForwardCopies    = 4
	responsesForwardThreshold = 8 << 20
)

type responsesForwardBudget struct {
	maxBodyBytes int64
	available    *semaphore.Weighted
}

func newResponsesForwardBudget(cfg *config.Config) *responsesForwardBudget {
	if cfg == nil || cfg.Gateway.ResponsesForwardMemoryBudgetBytes <= 0 {
		return nil
	}
	limit := cfg.Gateway.ResponsesForwardMemoryBudgetBytes / responsesForwardCopies
	return &responsesForwardBudget{maxBodyBytes: limit, available: semaphore.NewWeighted(limit)}
}

// Do not queue requests that already hold the entire body in memory. The
// handler owns the reservation until it returns, even during upstream drain.
func (h *OpenAIGatewayHandler) admitResponsesForward(c *gin.Context, size int) (release func(), admitted bool) {
	budget := h.responsesForwardBudget
	if budget == nil || size < responsesForwardThreshold {
		return nil, true
	}
	n := int64(size)
	if n <= budget.maxBodyBytes && budget.available.TryAcquire(n) {
		return func() { budget.available.Release(n) }, true
	}

	committed := service.StopOpenAICompactSSEKeepaliveCommitted(c) || c.Writer.Written()
	if n > budget.maxBodyBytes {
		const code = "responses_forward_too_large"
		service.SetOpsLocalErrorType(c, "invalid_request_error", code)
		if !committed {
			c.Header("X-Should-Retry", "false")
		}
		h.handleStreamingAwareErrorWithCode(c, http.StatusRequestEntityTooLarge, "invalid_request_error", code,
			"Request exceeds the Responses forwarding budget. Reduce the input size.", committed, false)
	} else {
		const code = "responses_forward_busy"
		service.SetOpsLocalErrorType(c, "api_error", code)
		if !committed {
			c.Header("Retry-After", "1")
		}
		h.handleStreamingAwareErrorWithCode(c, http.StatusServiceUnavailable, "api_error", code,
			"Responses forwarding capacity is temporarily exhausted. Retry later.", committed, false)
	}
	return nil, false
}
