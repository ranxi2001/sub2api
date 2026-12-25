package handler

import (
	"net/http"

	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func (h *OpenAIGatewayHandler) prepareResponsesHistoryImages(c *gin.Context, log *zap.Logger, key *service.APIKey, body []byte) ([]byte, bool) {
	next, report, err := h.gatewayService.PrepareResponsesHistoryImages(c.Request, key, body, h.cfg.Gateway.ResponsesHistoryImages)
	if err != nil {
		if !middleware.RejectRequestBodyReadError(c, err) {
			h.errorResponse(c, http.StatusServiceUnavailable, "api_error", "Unable to prepare the request. Please try again later.")
		}
		return nil, false
	}
	if report.Outcome == "" {
		return next, true
	}
	log.Warn("openai.responses_history_images",
		zap.String("outcome", report.Outcome), zap.Int("before_bytes", report.Before),
		zap.Int("after_bytes", report.After), zap.Int("images_reduced", report.Reduced), zap.Int("images_omitted", report.Omitted))
	c.Header("X-Responses-History-Images", report.Outcome)
	if report.Outcome == "too_large" {
		const code = "responses_history_too_large"
		service.SetOpsLocalErrorType(c, "invalid_request_error", code)
		c.Header("X-Should-Retry", "false")
		h.handleStreamingAwareErrorWithCode(c, http.StatusRequestEntityTooLarge, "invalid_request_error", code,
			"Request history is too large. Use smaller image previews or start a new conversation with a text summary.", false, false)
		return nil, false
	}
	return next, true
}
